// Package app wires the identity service together: configuration from the
// environment, startup (guard, clock, migrations, stream, outbox), and the
// HTTP handler with every Connect service and interceptor.
package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/SpencerPergande/momentum/gen/go/momentum/dev/v1/devv1connect"
	"github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1/identityv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/pkg/config"
	"github.com/SpencerPergande/momentum/pkg/db"
	"github.com/SpencerPergande/momentum/pkg/devmode"
	"github.com/SpencerPergande/momentum/pkg/events"
	"github.com/SpencerPergande/momentum/pkg/outbox"
	"github.com/SpencerPergande/momentum/pkg/server"
	"github.com/SpencerPergande/momentum/services/identity/internal/identity"
	"github.com/SpencerPergande/momentum/services/identity/internal/store"
	"github.com/SpencerPergande/momentum/services/identity/migrations"
)

// Name is the service name.
const Name = "identity"

// Deps are what Handler needs.
type Deps struct {
	Pool         *pgxpool.Pool
	JS           jetstream.JetStream
	Clock        clock.Clock
	PrivateKey   ed25519.PrivateKey
	PublicKey    ed25519.PublicKey
	CookieSecure bool
	// DevAuth registers DevAuthService (MOMENTUM_DEV_AUTH=1).
	DevAuth bool
	// DevClock registers ClockService (MOMENTUM_DEV_CLOCK=1).
	DevClock bool
	// Google verifies Google ID tokens; nil makes SignInWithGoogle answer
	// UNIMPLEMENTED.
	Google identity.GoogleVerifier
	Log    *slog.Logger
}

// Handler returns the Connect handler for IdentityService and, when their
// flags are set, the dev services.
func Handler(ctx context.Context, d Deps) (http.Handler, error) {
	anyone := append([]string(nil), identity.AnyoneProcedures...)
	if d.DevAuth {
		anyone = append(anyone, devv1connect.DevAuthServiceDevSignInProcedure)
	}
	if d.DevClock {
		anyone = append(anyone, "/"+devv1connect.ClockServiceName+"/")
	}
	opts := connect.WithInterceptors(
		auth.NewInterceptor(auth.NewVerifier(d.PublicKey, d.Clock), anyone...),
		identity.ValidationInterceptor{},
	)

	svc := &identity.Service{
		Store:   store.New(d.Pool),
		Signer:  auth.NewSigner(d.PrivateKey, d.Clock),
		Clock:   d.Clock,
		Cookies: auth.Cookies{Secure: d.CookieSecure},
		Google:  d.Google,
		Log:     d.Log,
	}
	mux := http.NewServeMux()
	mux.Handle(identityv1connect.NewIdentityServiceHandler(svc, opts))
	if d.DevAuth {
		mux.Handle(devv1connect.NewDevAuthServiceHandler(identity.DevAuth{Service: svc}, opts))
	}
	if d.DevClock {
		kv, err := devmode.ClockKV(ctx, d.JS)
		if err != nil {
			return nil, err
		}
		mux.Handle(devv1connect.NewClockServiceHandler(&identity.Clock{KV: kv}, opts))
	}
	return mux, nil
}

// Run starts identity from the environment and serves until ctx is done.
// It refuses to start when MOMENTUM_ENV=prod and any MOMENTUM_DEV_* flag
// is set.
func Run(ctx context.Context, log *slog.Logger) error {
	if err := devmode.Guard(); err != nil {
		return err
	}

	natsURL, err := config.Required("NATS_URL")
	if err != nil {
		return err
	}
	nc, err := nats.Connect(natsURL, nats.Name(Name), nats.MaxReconnects(-1))
	if err != nil {
		return fmt.Errorf("connect to NATS: %w", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("jetstream: %w", err)
	}

	clk, err := devmode.NewClock(ctx, js, log)
	if err != nil {
		return err
	}

	pool, err := db.ConnectFromEnv(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool, migrations.FS, ".", outbox.Migration, events.ProcessedEventsMigration); err != nil {
		return err
	}
	if _, err := events.EnsureStream(ctx, js); err != nil {
		return err
	}
	go func() { _ = outbox.NewPublisher(pool, js, outbox.PublisherOptions{Logger: log}).Run(ctx) }()

	priv, err := auth.PrivateKeyFromEnv()
	if err != nil {
		return err
	}
	pub, err := auth.PublicKeyFromEnv()
	if err != nil {
		return err
	}
	secure, err := auth.CookieSecureFromEnv()
	if err != nil {
		return err
	}

	h, err := Handler(ctx, Deps{
		Pool:         pool,
		JS:           js,
		Clock:        clk,
		PrivateKey:   priv,
		PublicKey:    pub,
		CookieSecure: secure,
		DevAuth:      devmode.AuthEnabled(),
		DevClock:     devmode.ClockEnabled(),
		Log:          log,
	})
	if err != nil {
		return err
	}

	dbReady := db.Ready(pool)
	return server.Run(ctx, server.Options{
		Name:    Name,
		Addr:    config.String("MOMENTUM_ADDR", ":8080"),
		Handler: h,
		Logger:  log,
		Ready: func(ctx context.Context) error {
			if !nc.IsConnected() {
				return errors.New("NATS not connected")
			}
			return dbReady(ctx)
		},
	})
}
