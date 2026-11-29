//go:build integration

package app

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/testcontainers/testcontainers-go"
	tcnats "github.com/testcontainers/testcontainers-go/modules/nats"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	devv1 "github.com/SpencerPergande/momentum/gen/go/momentum/dev/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/dev/v1/devv1connect"
	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1/identityv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/pkg/db"
	"github.com/SpencerPergande/momentum/pkg/events"
	"github.com/SpencerPergande/momentum/pkg/outbox"
	"github.com/SpencerPergande/momentum/services/identity/internal/identity"
	"github.com/SpencerPergande/momentum/services/identity/migrations"
)

// infra is one Postgres and one NATS shared by every test in this file.
type infra struct {
	pgURL, natsURL string
	pool           *pgxpool.Pool
	js             jetstream.JetStream
	clock          *clock.Fake
	pub            ed25519.PublicKey
	priv           ed25519.PrivateKey
	srvURL         string
}

func startInfra(t *testing.T) *infra {
	t.Helper()
	ctx := context.Background()
	pg, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("identity"), tcpostgres.WithUsername("identity"), tcpostgres.WithPassword("identity"),
		tcpostgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, pg)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	nc, err := tcnats.Run(ctx, "nats:2.11-alpine")
	testcontainers.CleanupContainer(t, nc)
	if err != nil {
		t.Fatalf("start nats: %v", err)
	}
	in := &infra{clock: clock.NewFake(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))}
	if in.pgURL, err = pg.ConnectionString(ctx, "sslmode=disable"); err != nil {
		t.Fatal(err)
	}
	if in.natsURL, err = nc.ConnectionString(ctx); err != nil {
		t.Fatal(err)
	}
	if in.pool, err = db.Connect(ctx, in.pgURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(in.pool.Close)
	conn, err := nats.Connect(in.natsURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	if in.js, err = jetstream.New(conn); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, in.pool, migrations.FS, ".", outbox.Migration, events.ProcessedEventsMigration); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := events.EnsureStream(ctx, in.js); err != nil {
		t.Fatal(err)
	}
	pubCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	go func() {
		_ = outbox.NewPublisher(in.pool, in.js, outbox.PublisherOptions{PollInterval: 50 * time.Millisecond}).Run(pubCtx)
	}()

	if in.pub, in.priv, err = ed25519.GenerateKey(nil); err != nil {
		t.Fatal(err)
	}
	h, err := Handler(ctx, Deps{
		Pool: in.pool, JS: in.js, Clock: in.clock, PrivateKey: in.priv, PublicKey: in.pub,
		DevAuth: true, DevClock: true, Log: slog.Default(),
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	in.srvURL = srv.URL
	return in
}

// browser is a client with its own cookie jar.
type browser struct {
	jar      *cookiejar.Jar
	base     string
	identity identityv1connect.IdentityServiceClient
	dev      devv1connect.DevAuthServiceClient
	clock    devv1connect.ClockServiceClient
}

func (in *infra) browser() *browser {
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar}
	return &browser{
		jar:      jar,
		base:     in.srvURL,
		identity: identityv1connect.NewIdentityServiceClient(hc, in.srvURL),
		dev:      devv1connect.NewDevAuthServiceClient(hc, in.srvURL),
		clock:    devv1connect.NewClockServiceClient(hc, in.srvURL),
	}
}

func (b *browser) refreshToken() string {
	u, _ := url.Parse(b.base + auth.RefreshCookiePath + "RefreshSession")
	for _, c := range b.jar.Cookies(u) {
		if c.Name == auth.RefreshCookie {
			return c.Value
		}
	}
	return ""
}

func (b *browser) signIn(t *testing.T, name string) *devv1.DevSignInResponse {
	t.Helper()
	res, err := b.dev.DevSignIn(context.Background(), connect.NewRequest(&devv1.DevSignInRequest{
		RequestId: uuid.NewString(), TestUser: name, Timezone: "America/Chicago",
	}))
	if err != nil {
		t.Fatalf("DevSignIn: %v", err)
	}
	return res.Msg
}

func (b *browser) me() (*identityv1.User, error) {
	res, err := b.identity.GetCurrentUser(context.Background(), connect.NewRequest(&identityv1.GetCurrentUserRequest{}))
	if err != nil {
		return nil, err
	}
	return res.Msg.User, nil
}

func (b *browser) refresh(token string) error {
	req := connect.NewRequest(&identityv1.RefreshSessionRequest{})
	if token != "" {
		req.Header().Set("Cookie", auth.RefreshCookie+"="+token)
	}
	_, err := b.identity.RefreshSession(context.Background(), req)
	return err
}

func wantCode(t *testing.T, err error, code connect.Code) {
	t.Helper()
	if err == nil || connect.CodeOf(err) != code {
		t.Fatalf("error = %v, want code %v", err, code)
	}
}

// waitEvent waits for an event of type T on the stream whose user_id is
// userID.
func waitEvent[T proto.Message](t *testing.T, js jetstream.JetStream, newT func() T, userID string) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	subject := events.Subject(newT())
	cons, err := js.OrderedConsumer(ctx, events.StreamName, jetstream.OrderedConsumerConfig{
		FilterSubjects: []string{subject}, DeliverPolicy: jetstream.DeliverAllPolicy,
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		msg, err := cons.Next(jetstream.FetchMaxWait(10 * time.Second))
		if err != nil {
			t.Fatalf("waiting for %s for user %s: %v", subject, userID, err)
		}
		ev := newT()
		if err := proto.Unmarshal(msg.Data(), ev); err != nil {
			t.Fatal(err)
		}
		fd := ev.ProtoReflect().Descriptor().Fields().ByName("user_id")
		if ev.ProtoReflect().Get(fd).String() == userID {
			if msg.Headers().Get(events.HeaderMsgID) == "" {
				t.Errorf("%s has no Nats-Msg-Id", subject)
			}
			return ev
		}
	}
}

func TestIdentity(t *testing.T) {
	in := startInfra(t)
	ctx := context.Background()

	t.Run("dev sign-in then GetCurrentUser via cookies", func(t *testing.T) {
		b := in.browser()
		if _, err := b.me(); connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Fatalf("before sign-in: %v", err)
		}
		m := b.signIn(t, "priya")
		if !m.IsNewUser {
			t.Error("first sign-in should be new")
		}
		u, err := b.me()
		if err != nil {
			t.Fatalf("GetCurrentUser: %v", err)
		}
		if u.Id != m.User.Id || u.Name != "Priya" || u.Timezone != "America/Chicago" {
			t.Errorf("user = %v, sign-in user = %v", u, m.User)
		}
		if again := in.browser().signIn(t, "priya"); again.IsNewUser || again.User.Id != m.User.Id {
			t.Errorf("second sign-in = %v", again)
		}
		ev := waitEvent(t, in.js, func() *identityv1.UserCreated { return &identityv1.UserCreated{} }, m.User.Id)
		if ev.Name != "Priya" || ev.Timezone != "America/Chicago" || !ev.OccurredAt.AsTime().Equal(in.clock.Now()) {
			t.Errorf("UserCreated = %v", ev)
		}
	})

	t.Run("a retried request_id signs in one user", func(t *testing.T) {
		rid := uuid.NewString()
		var wg sync.WaitGroup
		ids := make([]string, 4)
		errs := make([]error, 4)
		for i := range ids {
			wg.Go(func() {
				res, err := in.browser().dev.DevSignIn(ctx, connect.NewRequest(&devv1.DevSignInRequest{
					RequestId: rid, TestUser: "twin", Timezone: "UTC",
				}))
				if err == nil {
					ids[i] = res.Msg.User.Id
				}
				errs[i] = err
			})
		}
		wg.Wait()
		for i := range ids {
			if errs[i] != nil || ids[i] != ids[0] {
				t.Fatalf("sign-in %d: id %s err %v; first id %s", i, ids[i], errs[i], ids[0])
			}
		}
		var n int
		if err := in.pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE dev_name = 'twin'").Scan(&n); err != nil || n != 1 {
			t.Errorf("users named twin = %d, %v", n, err)
		}
		// The same request_id for a different user is refused.
		_, err := in.browser().dev.DevSignIn(ctx, connect.NewRequest(&devv1.DevSignInRequest{
			RequestId: rid, TestUser: "other", Timezone: "UTC",
		}))
		wantCode(t, err, connect.CodeInvalidArgument)
	})

	t.Run("access token expires after 15 minutes; refresh renews it", func(t *testing.T) {
		b := in.browser()
		b.signIn(t, "sam")
		in.clock.Advance(14 * time.Minute)
		if _, err := b.me(); err != nil {
			t.Fatalf("at 14 minutes: %v", err)
		}
		in.clock.Advance(time.Minute)
		_, err := b.me()
		wantCode(t, err, connect.CodeUnauthenticated)
		if err := b.refresh(""); err != nil {
			t.Fatalf("RefreshSession: %v", err)
		}
		if _, err := b.me(); err != nil {
			t.Fatalf("after refresh: %v", err)
		}
	})

	t.Run("refresh rotates, stores only hashes, and reuse revokes the family", func(t *testing.T) {
		b := in.browser()
		b.signIn(t, "kim")
		first := b.refreshToken()
		if err := b.refresh(""); err != nil {
			t.Fatal(err)
		}
		second := b.refreshToken()
		if second == "" || second == first {
			t.Fatal("refresh token was not rotated")
		}
		var raw int
		if err := in.pool.QueryRow(ctx, "SELECT count(*) FROM refresh_tokens WHERE token_hash = $1 OR token_hash = $2",
			[]byte(first), []byte(second)).Scan(&raw); err != nil || raw != 0 {
			t.Errorf("raw tokens stored: %d, %v", raw, err)
		}
		var hashed int
		if err := in.pool.QueryRow(ctx, "SELECT count(*) FROM refresh_tokens WHERE token_hash = ANY($1)",
			[][]byte{identity.HashRefreshToken(first), identity.HashRefreshToken(second)}).Scan(&hashed); err != nil || hashed != 2 {
			t.Errorf("hashed tokens stored: %d, %v", hashed, err)
		}

		// Moments later, the old token still works once more (two tabs).
		if err := b.refresh(first); err != nil {
			t.Fatalf("refresh within grace: %v", err)
		}
		in.clock.Advance(identity.DefaultRefreshGrace + time.Second)
		wantCode(t, b.refresh(first), connect.CodeUnauthenticated)
		// The whole family is revoked, including the newest token.
		wantCode(t, b.refresh(second), connect.CodeUnauthenticated)
		wantCode(t, b.refresh(b.refreshToken()), connect.CodeUnauthenticated)
	})

	t.Run("update profile publishes UserUpdated once per request_id", func(t *testing.T) {
		b := in.browser()
		m := b.signIn(t, "lee")
		rid := uuid.NewString()
		for range 2 {
			res, err := b.identity.UpdateProfile(ctx, connect.NewRequest(&identityv1.UpdateProfileRequest{
				RequestId: rid, Name: new("Lee Ann"), Timezone: new("Asia/Tokyo"),
			}))
			if err != nil {
				t.Fatal(err)
			}
			if res.Msg.User.Timezone != "Asia/Tokyo" || res.Msg.User.Name != "Lee Ann" {
				t.Errorf("user = %v", res.Msg.User)
			}
		}
		ev := waitEvent(t, in.js, func() *identityv1.UserUpdated { return &identityv1.UserUpdated{} }, m.User.Id)
		if ev.Timezone != "Asia/Tokyo" || ev.Name != "Lee Ann" {
			t.Errorf("UserUpdated = %v", ev)
		}
		var n int
		if err := in.pool.QueryRow(ctx, "SELECT count(*) FROM outbox WHERE subject = 'momentum.identity.v1.UserUpdated'").Scan(&n); err != nil || n != 1 {
			t.Errorf("UserUpdated outbox rows = %d, %v", n, err)
		}
		_, err := b.identity.UpdateProfile(ctx, connect.NewRequest(&identityv1.UpdateProfileRequest{
			RequestId: uuid.NewString(), Timezone: new("Nope/Nowhere"),
		}))
		wantCode(t, err, connect.CodeInvalidArgument)
	})

	t.Run("sign out revokes the refresh token", func(t *testing.T) {
		b := in.browser()
		b.signIn(t, "out")
		tok := b.refreshToken()
		if _, err := b.identity.SignOut(ctx, connect.NewRequest(&identityv1.SignOutRequest{})); err != nil {
			t.Fatal(err)
		}
		if _, err := b.me(); connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("after sign-out the access cookie should be gone: %v", err)
		}
		wantCode(t, b.refresh(tok), connect.CodeUnauthenticated)
	})

	t.Run("delete account publishes UserDeleted", func(t *testing.T) {
		b := in.browser()
		m := b.signIn(t, "gone")
		tok := b.refreshToken()
		if _, err := b.identity.DeleteAccount(ctx, connect.NewRequest(&identityv1.DeleteAccountRequest{RequestId: uuid.NewString()})); err != nil {
			t.Fatal(err)
		}
		ev := waitEvent(t, in.js, func() *identityv1.UserDeleted { return &identityv1.UserDeleted{} }, m.User.Id)
		if !ev.OccurredAt.AsTime().Equal(in.clock.Now()) {
			t.Errorf("UserDeleted occurred_at = %v, want %v", ev.OccurredAt.AsTime(), in.clock.Now())
		}
		wantCode(t, b.refresh(tok), connect.CodeUnauthenticated)
		var n int
		if err := in.pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE id = $1", m.User.Id).Scan(&n); err != nil || n != 0 {
			t.Errorf("user rows = %d, %v", n, err)
		}
		if again := in.browser().signIn(t, "gone"); !again.IsNewUser || again.User.Id == m.User.Id {
			t.Errorf("sign-in after delete = %v, want a new user", again)
		}
	})

	t.Run("dev clock moves forward only", func(t *testing.T) {
		b := in.browser()
		target := time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC)
		if _, err := b.clock.SetTime(ctx, connect.NewRequest(&devv1.SetTimeRequest{Now: timestamppb.New(target)})); err != nil {
			t.Fatal(err)
		}
		res, err := b.clock.AdvanceTime(ctx, connect.NewRequest(&devv1.AdvanceTimeRequest{By: durationpb.New(time.Hour)}))
		if err != nil {
			t.Fatal(err)
		}
		if !res.Msg.Now.AsTime().Equal(target.Add(time.Hour)) {
			t.Errorf("advanced to %v", res.Msg.Now.AsTime())
		}
		got, err := b.clock.GetTime(ctx, connect.NewRequest(&devv1.GetTimeRequest{}))
		if err != nil || !got.Msg.Now.AsTime().Equal(target.Add(time.Hour)) {
			t.Errorf("GetTime = %v, %v", got, err)
		}
		_, err = b.clock.SetTime(ctx, connect.NewRequest(&devv1.SetTimeRequest{Now: timestamppb.New(target)}))
		wantCode(t, err, connect.CodeFailedPrecondition)
	})

	t.Run("SignInWithGoogle is unimplemented", func(t *testing.T) {
		_, err := in.browser().identity.SignInWithGoogle(ctx, connect.NewRequest(&identityv1.SignInWithGoogleRequest{
			RequestId: uuid.NewString(), IdToken: "t", Timezone: "UTC",
		}))
		wantCode(t, err, connect.CodeUnimplemented)
	})

	t.Run("Run refuses prod with dev flags", func(t *testing.T) {
		setRunEnv(t, in, "127.0.0.1:0")
		t.Setenv("MOMENTUM_ENV", "prod")
		t.Setenv("MOMENTUM_DEV_AUTH", "1")
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err := Run(ctx, slog.Default())
		if err == nil || !strings.Contains(err.Error(), "MOMENTUM_DEV_AUTH") {
			t.Fatalf("Run = %v, want the devmode guard error", err)
		}
	})

	t.Run("Run starts and serves in dev", func(t *testing.T) {
		addr := freeAddr(t)
		setRunEnv(t, in, addr)
		t.Setenv("MOMENTUM_ENV", "dev")
		t.Setenv("MOMENTUM_DEV_AUTH", "1")
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- Run(runCtx, slog.Default()) }()
		defer func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Run: %v", err)
			}
		}()
		base := "http://" + addr
		deadline := time.Now().Add(20 * time.Second)
		for {
			res, err := http.Get(base + "/readyz")
			if err == nil {
				res.Body.Close()
				if res.StatusCode == http.StatusOK {
					break
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("not ready: %v", err)
			}
			time.Sleep(50 * time.Millisecond)
		}
		jar, _ := cookiejar.New(nil)
		hc := &http.Client{Jar: jar}
		if _, err := devv1connect.NewDevAuthServiceClient(hc, base).DevSignIn(ctx, connect.NewRequest(&devv1.DevSignInRequest{
			RequestId: uuid.NewString(), TestUser: "via-run", Timezone: "UTC",
		})); err != nil {
			t.Fatalf("DevSignIn: %v", err)
		}
		if _, err := identityv1connect.NewIdentityServiceClient(hc, base).GetCurrentUser(ctx,
			connect.NewRequest(&identityv1.GetCurrentUserRequest{})); err != nil {
			t.Fatalf("GetCurrentUser: %v", err)
		}
		// ClockService is not registered without MOMENTUM_DEV_CLOCK=1.
		_, err := devv1connect.NewClockServiceClient(hc, base).GetTime(ctx, connect.NewRequest(&devv1.GetTimeRequest{}))
		wantCode(t, err, connect.CodeUnimplemented)
	})
}

func setRunEnv(t *testing.T, in *infra, addr string) {
	t.Helper()
	privPEM, err := auth.MarshalPrivateKeyPEM(in.priv)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM, err := auth.MarshalPublicKeyPEM(in.pub)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", in.pgURL)
	t.Setenv("NATS_URL", in.natsURL)
	t.Setenv(auth.EnvPrivateKey, string(privPEM))
	t.Setenv(auth.EnvPublicKey, string(pubPEM))
	t.Setenv(auth.EnvCookieSecure, "false")
	t.Setenv("MOMENTUM_ADDR", addr)
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return fmt.Sprint(ln.Addr())
}
