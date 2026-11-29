// Command server runs the momentum service: scores, squares and the day
// close (docs/contracts.md, momentum).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/config"
	"github.com/SpencerPergande/momentum/pkg/db"
	"github.com/SpencerPergande/momentum/pkg/devmode"
	"github.com/SpencerPergande/momentum/pkg/events"
	"github.com/SpencerPergande/momentum/pkg/outbox"
	"github.com/SpencerPergande/momentum/pkg/server"
	"github.com/SpencerPergande/momentum/services/momentum/internal/momentum"
	"github.com/SpencerPergande/momentum/services/momentum/migrations"
)

func main() {
	log := server.NewLogger("momentum")
	if err := run(log); err != nil {
		log.Error("momentum stopped", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	if err := devmode.Guard(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	natsURL, err := config.Required("NATS_URL")
	if err != nil {
		return err
	}
	nc, err := nats.Connect(natsURL, nats.Name("momentum"), nats.MaxReconnects(-1), nats.Timeout(10*time.Second))
	if err != nil {
		return fmt.Errorf("connect to NATS: %w", err)
	}
	defer func() { _ = nc.Drain() }()
	js, err := jetstream.New(nc)
	if err != nil {
		return err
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
	pubDone := make(chan struct{})
	go func() {
		defer close(pubDone)
		_ = outbox.NewPublisher(pool, js, outbox.PublisherOptions{Logger: log}).Run(ctx)
	}()
	// The publisher holds a pooled connection: stop it before pool.Close
	// (defers run last-in first-out), or Close waits forever.
	defer func() {
		stop()
		<-pubDone
	}()

	pub, err := auth.PublicKeyFromEnv()
	if err != nil {
		return err
	}
	verifier := auth.NewVerifier(pub, clk)

	svc := momentum.New(pool, clk, log)
	if err := svc.Subscribe(ctx, js); err != nil {
		return err
	}

	closerDone := make(chan struct{})
	go func() {
		defer close(closerDone)
		svc.RunCloser(ctx)
	}()
	defer func() {
		stop()
		<-closerDone
	}()

	path, handler, err := momentum.NewHandler(svc, verifier)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle(path, handler)

	dbReady := db.Ready(pool)
	return server.Run(ctx, server.Options{
		Name:    "momentum",
		Addr:    config.String("MOMENTUM_ADDR", ":8080"),
		Handler: mux,
		Logger:  log,
		Ready: func(ctx context.Context) error {
			if !nc.IsConnected() {
				return errors.New("nats: not connected")
			}
			return dbReady(ctx)
		},
	})
}
