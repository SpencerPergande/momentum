//go:build integration

package momentum_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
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
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	momentumv1 "github.com/SpencerPergande/momentum/gen/go/momentum/momentum/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/momentum/v1/momentumv1connect"
	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/pkg/db"
	"github.com/SpencerPergande/momentum/pkg/events"
	calc "github.com/SpencerPergande/momentum/pkg/momentumcalc"
	"github.com/SpencerPergande/momentum/pkg/outbox"
	"github.com/SpencerPergande/momentum/services/momentum/internal/momentum"
	"github.com/SpencerPergande/momentum/services/momentum/migrations"
)

// env is one momentum service on throwaway Postgres and NATS containers.
type env struct {
	pool   *pgxpool.Pool
	js     jetstream.JetStream
	svc    *momentum.Service
	clock  *clock.Fake
	signer *auth.Signer
	client momentumv1connect.MomentumServiceClient
}

func startEnv(t *testing.T, start time.Time) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	pg, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("momentum"), tcpostgres.WithUsername("momentum"), tcpostgres.WithPassword("momentum"),
		tcpostgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, pg)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	pgURL, err := pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.Connect(ctx, pgURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	nc, err := tcnats.Run(ctx, "nats:2.11-alpine")
	testcontainers.CleanupContainer(t, nc)
	if err != nil {
		t.Fatalf("start nats: %v", err)
	}
	natsURL, err := nc.ConnectionString(ctx)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := nats.Connect(natsURL, nats.Timeout(10*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	js, err := jetstream.New(conn)
	if err != nil {
		t.Fatal(err)
	}

	// The same startup order as main.
	clk := clock.NewFake(start)
	if err := db.Migrate(ctx, pool, migrations.FS, ".", outbox.Migration, events.ProcessedEventsMigration); err != nil {
		t.Fatal(err)
	}
	if _, err := events.EnsureStream(ctx, js); err != nil {
		t.Fatal(err)
	}
	pubDone := make(chan struct{})
	go func() {
		defer close(pubDone)
		_ = outbox.NewPublisher(pool, js, outbox.PublisherOptions{PollInterval: 100 * time.Millisecond}).Run(ctx)
	}()
	// Cleanups run last-in first-out: stop the publisher (which holds a
	// pooled connection) before the pool closes, or Close waits forever.
	t.Cleanup(func() {
		cancel()
		<-pubDone
	})
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	svc := momentum.New(pool, clk, nil)
	if err := svc.Subscribe(ctx, js); err != nil {
		t.Fatal(err)
	}
	path, h, err := momentum.NewHandler(svc, auth.NewVerifier(pub, clk))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return &env{
		pool:   pool,
		js:     js,
		svc:    svc,
		clock:  clk,
		signer: auth.NewSigner(priv, clk),
		client: momentumv1connect.NewMomentumServiceClient(srv.Client(), srv.URL),
	}
}

const tz = "America/New_York"

func as[T any](t *testing.T, e *env, userID string, msg *T) *connect.Request[T] {
	t.Helper()
	tok, _, err := e.signer.Issue(auth.User{ID: userID, TimeZone: tz})
	if err != nil {
		t.Fatal(err)
	}
	req := connect.NewRequest(msg)
	req.Header().Set("Cookie", auth.AccessCookie+"="+tok)
	return req
}

func (e *env) publish(t *testing.T, ev proto.Message) {
	t.Helper()
	if err := events.Publish(context.Background(), e.js, ev); err != nil {
		t.Fatal(err)
	}
}

func (e *env) closeAll(t *testing.T) {
	t.Helper()
	// The step consumers may still be acking: try until the close runs.
	testEventually(t, 10*time.Second, "step consumers idle", func() bool {
		busy, err := e.svc.CloseDue(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return !busy
	})
}

func testEventually(t *testing.T, timeout time.Duration, msg string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v: %s", timeout, msg)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func pbDate(d calc.Date) *date.Date { return d.Proto() }

func noRest() *rhythmv1.Tempo {
	return &rhythmv1.Tempo{RestDays: &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_NONE}}
}

func (e *env) tile(t *testing.T, user string) *momentumv1.MapTile {
	t.Helper()
	res, err := e.client.GetMomentumMap(context.Background(), as(t, e, user, &momentumv1.GetMomentumMapRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Msg.GetTiles()) != 1 {
		return nil
	}
	return res.Msg.GetTiles()[0]
}

func TestMomentumService(t *testing.T) {
	// 10:00 in New York on Saturday 2026-11-28.
	start := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)
	e := startEnv(t, start)
	ctx := context.Background()
	today := calc.Date{Year: 2026, Month: 11, Day: 28}
	ada, bo := uuid.NewString(), uuid.NewString()
	rid, stepID := uuid.NewString(), uuid.NewString()
	ts := timestamppb.New

	// The step arrives first, then the rhythm, then the user: types can
	// come in any order.
	e.publish(t, &stepv1.StepTaken{
		OccurredAt: ts(start), StepId: stepID, UserId: ada, RhythmId: rid, LocalDate: pbDate(today),
		ChosenSize: stepv1.StepSize_STEP_SIZE_STEADY,
		Counts:     []*stepv1.StepCount{{RhythmId: rid, Size: stepv1.StepSize_STEP_SIZE_STEADY, KeepsRhythm: true}},
	})
	e.publish(t, &rhythmv1.RhythmCreated{
		OccurredAt: ts(start.Add(-time.Hour)), RhythmId: rid, Name: "Writing", Icon: "pen",
		Kind: rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL, CreatedBy: ada, Tempo: noRest(),
	})
	e.publish(t, &identityv1.UserCreated{OccurredAt: ts(start.Add(-2 * time.Hour)), UserId: ada, Name: "Ada", Timezone: tz})

	var tile *momentumv1.MapTile
	testEventually(t, 15*time.Second, "tile with a step", func() bool {
		tile = e.tile(t, ada)
		return tile != nil && tile.GetScore().GetStepsToday() == 1
	})
	sc := tile.GetScore()
	if sc.GetRhythmId() != rid || sc.GetMomentum() != 2 || sc.GetTodayGain() != 2 || sc.GetChain() != 1 || sc.GetStreak() != 1 ||
		sc.GetLargestSizeToday() != stepv1.StepSize_STEP_SIZE_STEADY || sc.GetRestDayToday() || tile.GetGroup() != nil {
		t.Fatalf("score = %v", sc)
	}
	if len(sc.GetSquares()) != 35 || sc.GetSquares()[34].GetKind() != momentumv1.SquareKind_SQUARE_KIND_STEADY ||
		sc.GetSquares()[33].GetKind() != momentumv1.SquareKind_SQUARE_KIND_EMPTY {
		t.Fatalf("squares = %v", sc.GetSquares())
	}
	m, err := e.client.GetMomentumMap(ctx, as(t, e, ada, &momentumv1.GetMomentumMapRequest{}))
	if err != nil || m.Msg.GetOverallMomentum() != 2 {
		t.Fatalf("overall = %v, %v", m.Msg.GetOverallMomentum(), err)
	}

	d, err := e.client.GetRhythmDetail(ctx, as(t, e, ada, &momentumv1.GetRhythmDetailRequest{RhythmId: rid}))
	if err != nil {
		t.Fatal(err)
	}
	if d.Msg.GetScore().GetStepsToday() != 1 || d.Msg.GetPreview().GetChainWithToday() != 1 || d.Msg.GetPreview().GetStrongGain() <= d.Msg.GetPreview().GetLightGain() {
		t.Fatalf("detail = %v", d.Msg)
	}

	// A second user sees nothing of Ada's rhythm.
	if m, err := e.client.GetMomentumMap(ctx, as(t, e, bo, &momentumv1.GetMomentumMapRequest{})); err != nil || len(m.Msg.GetTiles()) != 0 || m.Msg.GetOverallMomentum() != 0 {
		t.Fatalf("bo's map = %v, %v", m, err)
	}
	if _, err := e.client.GetRhythmDetail(ctx, as(t, e, bo, &momentumv1.GetRhythmDetailRequest{RhythmId: rid})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("bo's detail: %v", err)
	}
	if _, err := e.client.GetGroupToday(ctx, as(t, e, ada, &momentumv1.GetGroupTodayRequest{RhythmId: rid})); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("GetGroupToday: %v", err)
	}

	// Remove the step, take it again with two bigger ones: the day recalculates.
	e.publish(t, &stepv1.StepRemoved{OccurredAt: ts(start.Add(time.Minute)), StepId: stepID, UserId: ada, LocalDate: pbDate(today), RhythmIds: []string{rid}})
	testEventually(t, 15*time.Second, "step removed", func() bool {
		return e.tile(t, ada).GetScore().GetStepsToday() == 0
	})
	// A StepTaken redelivered late must not bring a removed step back.
	e.publish(t, &stepv1.StepTaken{
		OccurredAt: ts(start), StepId: stepID, UserId: ada, RhythmId: rid, LocalDate: pbDate(today),
		Counts: []*stepv1.StepCount{{RhythmId: rid, Size: stepv1.StepSize_STEP_SIZE_STEADY}},
	})
	for _, size := range []stepv1.StepSize{stepv1.StepSize_STEP_SIZE_LIGHT, stepv1.StepSize_STEP_SIZE_STRONG} {
		e.publish(t, &stepv1.StepTaken{
			OccurredAt: ts(start.Add(2 * time.Minute)), StepId: uuid.NewString(), UserId: ada, RhythmId: rid, LocalDate: pbDate(today),
			ChosenSize: size, Counts: []*stepv1.StepCount{{RhythmId: rid, Size: size}},
		})
	}
	testEventually(t, 15*time.Second, "two steps", func() bool {
		return e.tile(t, ada).GetScore().GetStepsToday() == 2
	})
	sc = e.tile(t, ada).GetScore()
	if sc.GetLargestSizeToday() != stepv1.StepSize_STEP_SIZE_STRONG || sc.GetSquares()[34].GetKind() != momentumv1.SquareKind_SQUARE_KIND_STRONG {
		t.Fatalf("score = %v", sc)
	}
	// What the day will close with, from momentumcalc.
	want := 2 * calc.ChainMultiplier(1) * calc.SizeFactor(calc.SizeStrong)
	if sc.GetTodayGain() != want || sc.GetMomentum() != want {
		t.Fatalf("today gain = %v, want %v", sc.GetTodayGain(), want)
	}

	// Day close: not before 2 minutes past midnight, then exactly once.
	w := watchClosed(t, e)
	e.clock.Set(time.Date(2026, 11, 29, 5, 1, 0, 0, time.UTC))
	e.closeAll(t)
	w.none()
	e.clock.Set(time.Date(2026, 11, 29, 5, 2, 0, 0, time.UTC))
	e.closeAll(t)
	closed := w.next()
	if closed.GetUserId() != ada || closed.GetRhythmId() != rid || calc.FromProtoDate(closed.GetLocalDate()) != today ||
		closed.GetOutcome() != momentumv1.DayOutcome_DAY_OUTCOME_STEPPED || closed.GetMomentum() != want ||
		closed.GetGain() != want || closed.GetChain() != 1 || closed.GetStreak() != 1 {
		t.Fatalf("DayClosed = %v", closed)
	}
	e.closeAll(t)
	e.closeAll(t)
	w.none()
	var n int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM closed_days").Scan(&n); err != nil || n != 1 {
		t.Fatalf("closed days = %d, %v", n, err)
	}

	// The new day starts from 0.9 of yesterday, and its first square is empty.
	sc = e.tile(t, ada).GetScore()
	if sc.GetMomentum() != calc.Fade*want || sc.GetStepsToday() != 0 || sc.GetStreak() != 1 ||
		sc.GetSquares()[33].GetKind() != momentumv1.SquareKind_SQUARE_KIND_STRONG ||
		sc.GetSquares()[34].GetKind() != momentumv1.SquareKind_SQUARE_KIND_EMPTY {
		t.Fatalf("next day = %v", sc)
	}

	// A big clock jump closes every missed day, in order, each once.
	e.clock.Set(time.Date(2026, 12, 3, 5, 2, 0, 0, time.UTC))
	e.closeAll(t)
	state := calc.State{Momentum: want, Chain: 1, Streak: 1}
	for i := 1; i <= 4; i++ {
		c := w.next()
		state, _ = state.Close(calc.Missed, calc.Steps{})
		if calc.FromProtoDate(c.GetLocalDate()) != today.AddDays(i) || c.GetOutcome() != momentumv1.DayOutcome_DAY_OUTCOME_MISSED ||
			c.GetMomentum() != state.Momentum || c.GetChain() != int32(state.Chain) || c.GetStreak() != 0 {
			t.Fatalf("catch-up day %d: %v, want state %+v", i, c, state)
		}
	}
	e.closeAll(t)
	w.none()
}

// closedWatcher reads DayClosed events published from now on.
type closedWatcher struct {
	t    *testing.T
	cons jetstream.Consumer
}

func watchClosed(t *testing.T, e *env) *closedWatcher {
	t.Helper()
	stream, err := e.js.Stream(context.Background(), events.StreamName)
	if err != nil {
		t.Fatal(err)
	}
	info, err := stream.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cons, err := e.js.OrderedConsumer(context.Background(), events.StreamName, jetstream.OrderedConsumerConfig{
		FilterSubjects: []string{"momentum.momentum.v1.DayClosed"},
		DeliverPolicy:  jetstream.DeliverByStartSequencePolicy,
		OptStartSeq:    info.State.LastSeq + 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &closedWatcher{t: t, cons: cons}
}

func (w *closedWatcher) next() *momentumv1.DayClosed {
	w.t.Helper()
	msg, err := w.cons.Next(jetstream.FetchMaxWait(10 * time.Second))
	if err != nil {
		w.t.Fatalf("waiting for DayClosed: %v", err)
	}
	var out momentumv1.DayClosed
	if err := proto.Unmarshal(msg.Data(), &out); err != nil {
		w.t.Fatal(err)
	}
	if id, _ := events.EventID(&out); id == "" || msg.Headers().Get(events.HeaderMsgID) != id {
		w.t.Fatalf("event ID %q, Nats-Msg-Id %q", id, msg.Headers().Get(events.HeaderMsgID))
	}
	return &out
}

func (w *closedWatcher) none() {
	w.t.Helper()
	if msg, err := w.cons.Next(jetstream.FetchMaxWait(700 * time.Millisecond)); err == nil {
		w.t.Fatalf("unexpected event %s", msg.Subject())
	}
}
