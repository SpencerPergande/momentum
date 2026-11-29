//go:build integration

package step_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"math"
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
	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/step/v1/stepv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/pkg/db"
	"github.com/SpencerPergande/momentum/pkg/events"
	"github.com/SpencerPergande/momentum/pkg/momentumcalc"
	"github.com/SpencerPergande/momentum/pkg/outbox"
	"github.com/SpencerPergande/momentum/services/step/internal/step"
	"github.com/SpencerPergande/momentum/services/step/migrations"
)

// env is one step service on throwaway Postgres and NATS containers.
type env struct {
	pool   *pgxpool.Pool
	js     jetstream.JetStream
	clock  *clock.Fake
	signer *auth.Signer
	client stepv1connect.StepServiceClient
}

// start is 04:00 on Saturday 28 November 2026 in New York.
var start = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

func startEnv(t *testing.T) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	pg, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("step"), tcpostgres.WithUsername("step"), tcpostgres.WithPassword("step"),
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
	svc := step.New(pool, clk, nil)
	if err := svc.Subscribe(ctx, js); err != nil {
		t.Fatal(err)
	}
	path, h, err := step.NewHandler(svc, auth.NewVerifier(pub, clk))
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
		clock:  clk,
		signer: auth.NewSigner(priv, clk),
		client: stepv1connect.NewStepServiceClient(srv.Client(), srv.URL),
	}
}

// as returns a request signed in as userID.
func as[T any](t *testing.T, e *env, userID string, msg *T) *connect.Request[T] {
	t.Helper()
	tok, _, err := e.signer.Issue(auth.User{ID: userID, TimeZone: "America/New_York"})
	if err != nil {
		t.Fatal(err)
	}
	req := connect.NewRequest(msg)
	req.Header().Set("Cookie", auth.AccessCookie+"="+tok)
	return req
}

// watcher reads step's events published from now on.
type watcher struct {
	t    *testing.T
	cons jetstream.Consumer
}

func watch(t *testing.T, e *env) *watcher {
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
		FilterSubjects: []string{"momentum.step.>"},
		DeliverPolicy:  jetstream.DeliverByStartSequencePolicy,
		OptStartSeq:    info.State.LastSeq + 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &watcher{t: t, cons: cons}
}

// next decodes the next event into want's type and returns it.
func next[T proto.Message](w *watcher, want T) T {
	w.t.Helper()
	msg, err := w.cons.Next(jetstream.FetchMaxWait(10 * time.Second))
	if err != nil {
		w.t.Fatalf("waiting for %s: %v", events.Subject(want), err)
	}
	if msg.Subject() != events.Subject(want) {
		w.t.Fatalf("event subject = %s, want %s", msg.Subject(), events.Subject(want))
	}
	if err := proto.Unmarshal(msg.Data(), want); err != nil {
		w.t.Fatal(err)
	}
	if id, _ := events.EventID(want); id == "" || msg.Headers().Get(events.HeaderMsgID) != id {
		w.t.Fatalf("event ID %q, Nats-Msg-Id %q", id, msg.Headers().Get(events.HeaderMsgID))
	}
	return want
}

// none checks that no further event arrives soon.
func (w *watcher) none() {
	w.t.Helper()
	if msg, err := w.cons.Next(jetstream.FetchMaxWait(500 * time.Millisecond)); err == nil {
		w.t.Fatalf("unexpected event %s", msg.Subject())
	}
}

func eventually(t *testing.T, msg string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", msg)
}

func milesTempo() *rhythmv1.Tempo {
	return &rhythmv1.Tempo{
		Unit:          "miles",
		SmallStepText: "One mile",
		LightAmount:   0.5,
		SteadyAmount:  1,
		StrongAmount:  3,
		RestDays:      &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_UP_TO_PER_WEEK, PerWeek: 1},
		Picks:         []string{"Hills", "Track"},
	}
}

func pagesTempo() *rhythmv1.Tempo {
	return &rhythmv1.Tempo{
		SmallStepText: "One page",
		RestDays:      &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_NONE},
	}
}

func publish(t *testing.T, e *env, ev proto.Message) {
	t.Helper()
	if err := events.Publish(context.Background(), e.js, ev); err != nil {
		t.Fatal(err)
	}
}

// newUser publishes UserCreated and waits until step has stored it.
func newUser(t *testing.T, e *env, tz string) string {
	t.Helper()
	id := uuid.NewString()
	publish(t, e, &identityv1.UserCreated{OccurredAt: timestamppb.New(e.clock.Now()), UserId: id, Name: "Ada", Timezone: tz})
	eventually(t, "user stored", func() bool {
		var got string
		_ = e.pool.QueryRow(context.Background(), "SELECT timezone FROM users WHERE id = $1", id).Scan(&got)
		return got == tz
	})
	return id
}

// newRhythm publishes RhythmCreated for a personal rhythm and waits until
// the owner is a member.
func newRhythm(t *testing.T, e *env, owner string, tempo *rhythmv1.Tempo) string {
	t.Helper()
	id := uuid.NewString()
	publish(t, e, &rhythmv1.RhythmCreated{
		OccurredAt: timestamppb.New(e.clock.Now()), RhythmId: id, Name: "Running", Icon: "running",
		Kind: rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL, CreatedBy: owner, Tempo: tempo,
	})
	eventually(t, "rhythm stored", func() bool {
		var n int
		_ = e.pool.QueryRow(context.Background(), "SELECT count(*) FROM members WHERE rhythm_id = $1 AND user_id = $2", id, owner).Scan(&n)
		return n == 1
	})
	return id
}

func today(e *env) *date.Date {
	y, m, d := e.clock.Now().In(mustZone("America/New_York")).Date()
	return &date.Date{Year: int32(y), Month: int32(m), Day: int32(d)}
}

func mustZone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func takeAmount(e *env, rhythm string, amount float64) *stepv1.TakeStepRequest {
	return &stepv1.TakeStepRequest{
		RequestId: uuid.NewString(), RhythmId: rhythm, LocalDate: today(e),
		Size: &stepv1.TakeStepRequest_Amount{Amount: amount},
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func countRows(t *testing.T, e *env, table, where string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table+" WHERE "+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestStepService(t *testing.T) {
	e := startEnv(t)
	ctx := context.Background()

	t.Run("take, update, remove and list steps", func(t *testing.T) {
		w := watch(t, e)
		ada := newUser(t, e, "America/New_York")
		r := newRhythm(t, e, ada, milesTempo())

		// Take a Steady step.
		req := takeAmount(e, r, 1)
		req.Start = stepv1.StartDifficulty_START_DIFFICULTY_HARD
		req.Picks = []string{"Hills"}
		res, err := e.client.TakeStep(ctx, as(t, e, ada, req))
		if err != nil {
			t.Fatal(err)
		}
		first := res.Msg.GetStep()
		count := first.GetCounts()[0]
		wantGain := momentumcalc.Gain(1, momentumcalc.VolumeFactor(1, 1))
		if first.GetUserId() != ada || first.GetRhythmId() != r || first.GetAmount() != 1 ||
			first.GetChosenSize() != stepv1.StepSize_STEP_SIZE_UNSPECIFIED ||
			first.GetStart() != stepv1.StartDifficulty_START_DIFFICULTY_HARD || len(first.GetPicks()) != 1 ||
			!first.GetTakenAt().AsTime().Equal(e.clock.Now()) || len(first.GetCounts()) != 1 ||
			count.GetRhythmId() != r || count.GetSize() != stepv1.StepSize_STEP_SIZE_STEADY || !count.GetKeepsRhythm() ||
			!near(count.GetMomentumGain(), wantGain) || count.GetDayAmount() != 1 {
			t.Fatalf("step = %v", first)
		}
		taken := next(w, &stepv1.StepTaken{})
		if taken.GetStepId() != first.GetId() || taken.GetUserId() != ada || taken.GetRhythmId() != r ||
			taken.GetAmount() != 1 || taken.GetStart() != stepv1.StartDifficulty_START_DIFFICULTY_HARD ||
			!proto.Equal(taken.GetLocalDate(), today(e)) || !proto.Equal(taken.GetCounts()[0], count) ||
			!taken.GetOccurredAt().AsTime().Equal(e.clock.Now()) {
			t.Fatalf("StepTaken = %v", taken)
		}

		// A retry with the same request_id makes no second step and no event.
		again, err := e.client.TakeStep(ctx, as(t, e, ada, req))
		if err != nil || again.Msg.GetStep().GetId() != first.GetId() {
			t.Fatalf("retry = %v, %v", again, err)
		}
		if n := countRows(t, e, "steps", "user_id = $1", ada); n != 1 {
			t.Fatalf("%d steps after a retry, want 1", n)
		}
		w.none()

		// The same request_id with other answers is still a retry: it
		// answers with the first step. Used for another RPC it is refused.
		reuse := takeAmount(e, r, 2)
		reuse.RequestId = req.RequestId
		if got, err := e.client.TakeStep(ctx, as(t, e, ada, reuse)); err != nil || got.Msg.GetStep().GetId() != first.GetId() {
			t.Fatalf("same request_id: %v, %v", got, err)
		}
		wrong := &stepv1.RemoveStepRequest{RequestId: req.RequestId, StepId: first.GetId()}
		if _, err := e.client.RemoveStep(ctx, as(t, e, ada, wrong)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("request_id of another RPC: %v", err)
		}

		// A second step adds volume only: the day's gain is for 1.4 miles.
		e.clock.Advance(time.Hour)
		res, err = e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 0.4)))
		if err != nil {
			t.Fatal(err)
		}
		second := res.Msg.GetStep()
		c2 := second.GetCounts()[0]
		if c2.GetSize() != stepv1.StepSize_STEP_SIZE_LIGHT || !near(c2.GetDayAmount(), 1.4) ||
			!near(c2.GetMomentumGain(), momentumcalc.Gain(1, momentumcalc.VolumeFactor(1.4, 1))) {
			t.Fatalf("second count = %v", c2)
		}
		next(w, &stepv1.StepTaken{})

		// Update the first step to 3 miles: Strong, and the day is 3.4.
		upd := &stepv1.UpdateStepRequest{
			RequestId: uuid.NewString(), StepId: first.GetId(),
			Size: &stepv1.UpdateStepRequest_Amount{Amount: 3}, Picks: []string{"Track"},
		}
		ures, err := e.client.UpdateStep(ctx, as(t, e, ada, upd))
		if err != nil {
			t.Fatal(err)
		}
		u1 := ures.Msg.GetStep()
		if u1.GetAmount() != 3 || u1.GetStart() != stepv1.StartDifficulty_START_DIFFICULTY_UNSPECIFIED ||
			u1.GetPicks()[0] != "Track" || u1.GetCounts()[0].GetSize() != stepv1.StepSize_STEP_SIZE_STRONG ||
			!near(u1.GetCounts()[0].GetDayAmount(), 3.4) || !u1.GetTakenAt().AsTime().Equal(first.GetTakenAt().AsTime()) {
			t.Fatalf("updated step = %v", u1)
		}
		updated := next(w, &stepv1.StepUpdated{})
		if updated.GetStepId() != first.GetId() || updated.GetAmount() != 3 || !proto.Equal(updated.GetCounts()[0], u1.GetCounts()[0]) {
			t.Fatalf("StepUpdated = %v", updated)
		}
		if _, err := e.client.UpdateStep(ctx, as(t, e, ada, upd)); err != nil {
			t.Fatalf("retried update: %v", err)
		}
		w.none()

		// A pick that is not in the tempo, and an amount for the wrong
		// kind of rhythm, are refused.
		bad := &stepv1.UpdateStepRequest{RequestId: uuid.NewString(), StepId: first.GetId(), Size: &stepv1.UpdateStepRequest_Amount{Amount: 1}, Picks: []string{"Swim"}}
		if _, err := e.client.UpdateStep(ctx, as(t, e, ada, bad)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("unknown pick: %v", err)
		}
		bad = &stepv1.UpdateStepRequest{RequestId: uuid.NewString(), StepId: first.GetId(), Size: &stepv1.UpdateStepRequest_ChosenSize{ChosenSize: stepv1.StepSize_STEP_SIZE_LIGHT}}
		if _, err := e.client.UpdateStep(ctx, as(t, e, ada, bad)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("chosen size on a rhythm with a unit: %v", err)
		}

		// List: newest first, paged.
		list, err := e.client.ListSteps(ctx, as(t, e, ada, &stepv1.ListStepsRequest{
			RhythmId: r, StartDate: today(e), EndDate: today(e), PageSize: 1}))
		if err != nil || len(list.Msg.GetSteps()) != 1 || list.Msg.GetSteps()[0].GetId() != second.GetId() || list.Msg.GetNextPageToken() == "" {
			t.Fatalf("page 1 = %v, %v", list, err)
		}
		list2, err := e.client.ListSteps(ctx, as(t, e, ada, &stepv1.ListStepsRequest{
			RhythmId: r, StartDate: today(e), EndDate: today(e), PageSize: 1, PageToken: list.Msg.GetNextPageToken()}))
		if err != nil || len(list2.Msg.GetSteps()) != 1 || list2.Msg.GetSteps()[0].GetId() != first.GetId() || list2.Msg.GetNextPageToken() != "" {
			t.Fatalf("page 2 = %v, %v", list2, err)
		}
		if got := list2.Msg.GetSteps()[0]; got.GetStart() != stepv1.StartDifficulty_START_DIFFICULTY_UNSPECIFIED || !near(got.GetCounts()[0].GetDayAmount(), 3.4) {
			t.Fatalf("listed step = %v", got)
		}

		// Remove both. The day is empty again.
		rm := &stepv1.RemoveStepRequest{RequestId: uuid.NewString(), StepId: second.GetId()}
		if _, err := e.client.RemoveStep(ctx, as(t, e, ada, rm)); err != nil {
			t.Fatal(err)
		}
		removed := next(w, &stepv1.StepRemoved{})
		if removed.GetStepId() != second.GetId() || removed.GetUserId() != ada || len(removed.GetRhythmIds()) != 1 || removed.GetRhythmIds()[0] != r ||
			!proto.Equal(removed.GetLocalDate(), today(e)) {
			t.Fatalf("StepRemoved = %v", removed)
		}
		if _, err := e.client.RemoveStep(ctx, as(t, e, ada, rm)); err != nil {
			t.Fatalf("retried remove: %v", err)
		}
		w.none()
		if _, err := e.client.RemoveStep(ctx, as(t, e, ada, &stepv1.RemoveStepRequest{RequestId: uuid.NewString(), StepId: first.GetId()})); err != nil {
			t.Fatal(err)
		}
		next(w, &stepv1.StepRemoved{})
		if n := countRows(t, e, "steps", "user_id = $1", ada) + countRows(t, e, "step_counts", "rhythm_id = $1", r); n != 0 {
			t.Fatalf("%d rows left after removing every step", n)
		}
	})

	t.Run("strict midnight", func(t *testing.T) {
		w := watch(t, e)
		ada := newUser(t, e, "America/New_York")
		r := newRhythm(t, e, ada, milesTempo())

		// Not today: yesterday, tomorrow, and the date in UTC for a zone
		// where it is still the day before.
		for name, d := range map[string]*date.Date{
			"yesterday": {Year: 2026, Month: 11, Day: 27},
			"tomorrow":  {Year: 2026, Month: 11, Day: 29},
		} {
			req := takeAmount(e, r, 1)
			req.LocalDate = d
			if _, err := e.client.TakeStep(ctx, as(t, e, ada, req)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Errorf("TakeStep for %s: %v, want FailedPrecondition", name, err)
			}
			if _, err := e.client.TakeRestDay(ctx, as(t, e, ada, &stepv1.TakeRestDayRequest{RequestId: uuid.NewString(), RhythmId: r, LocalDate: d})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Errorf("TakeRestDay for %s: %v, want FailedPrecondition", name, err)
			}
		}
		// At 23:30 in New York the UTC date is already tomorrow.
		e.clock.Set(time.Date(2026, 11, 29, 4, 30, 0, 0, time.UTC))
		req := takeAmount(e, r, 1)
		req.LocalDate = &date.Date{Year: 2026, Month: 11, Day: 29}
		if _, err := e.client.TakeStep(ctx, as(t, e, ada, req)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("TakeStep with the UTC date: %v", err)
		}
		res, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 1)))
		if err != nil {
			t.Fatal(err)
		}
		next(w, &stepv1.StepTaken{})
		stepID := res.Msg.GetStep().GetId()

		// After local midnight the step is yesterday's: it cannot change.
		e.clock.Set(time.Date(2026, 11, 29, 5, 0, 1, 0, time.UTC))
		upd := &stepv1.UpdateStepRequest{RequestId: uuid.NewString(), StepId: stepID, Size: &stepv1.UpdateStepRequest_Amount{Amount: 2}}
		if _, err := e.client.UpdateStep(ctx, as(t, e, ada, upd)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("UpdateStep of yesterday's step: %v", err)
		}
		rm := &stepv1.RemoveStepRequest{RequestId: uuid.NewString(), StepId: stepID}
		if _, err := e.client.RemoveStep(ctx, as(t, e, ada, rm)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("RemoveStep of yesterday's step: %v", err)
		}
		// A failed call leaves the request_id free to use again.
		if n := countRows(t, e, "requests", "request_id = $1", rm.RequestId); n != 0 {
			t.Errorf("a failed call kept its request_id")
		}
		w.none()
		e.clock.Set(start)
	})

	t.Run("a tempo change never regrades a step", func(t *testing.T) {
		w := watch(t, e)
		ada := newUser(t, e, "America/New_York")
		r := newRhythm(t, e, ada, milesTempo())
		res, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 1.5)))
		if err != nil {
			t.Fatal(err)
		}
		next(w, &stepv1.StepTaken{})
		stepID := res.Msg.GetStep().GetId()
		if res.Msg.GetStep().GetCounts()[0].GetSize() != stepv1.StepSize_STEP_SIZE_STEADY {
			t.Fatalf("1.5 miles graded %v", res.Msg.GetStep().GetCounts()[0].GetSize())
		}

		// The starter makes the small step 2 miles an hour later.
		e.clock.Advance(time.Hour)
		bigger := milesTempo()
		bigger.SteadyAmount, bigger.StrongAmount = 2, 4
		publish(t, e, &rhythmv1.TempoChanged{OccurredAt: timestamppb.New(e.clock.Now()), RhythmId: r, ChangedBy: ada, Name: "Running", Icon: "running", Tempo: bigger})
		eventually(t, "tempo stored", func() bool { return countRows(t, e, "rhythm_tempos", "rhythm_id = $1", r) == 2 })

		// Editing the step regrades it under the tempo at the moment it was
		// taken, so 1.5 is still Steady; a new step of 1.5 is now Light.
		ures, err := e.client.UpdateStep(ctx, as(t, e, ada, &stepv1.UpdateStepRequest{
			RequestId: uuid.NewString(), StepId: stepID, Size: &stepv1.UpdateStepRequest_Amount{Amount: 1.8}}))
		if err != nil {
			t.Fatal(err)
		}
		if got := ures.Msg.GetStep().GetCounts()[0].GetSize(); got != stepv1.StepSize_STEP_SIZE_STEADY {
			t.Errorf("edited step graded %v under the new tempo", got)
		}
		next(w, &stepv1.StepUpdated{})
		res, err = e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 1.5)))
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Msg.GetStep().GetCounts()[0].GetSize(); got != stepv1.StepSize_STEP_SIZE_LIGHT {
			t.Errorf("new step graded %v under the new tempo", got)
		}
		next(w, &stepv1.StepTaken{})
		e.clock.Set(start)
	})

	t.Run("a rhythm without a unit takes a chosen size", func(t *testing.T) {
		w := watch(t, e)
		ada := newUser(t, e, "America/New_York")
		r := newRhythm(t, e, ada, pagesTempo())
		bad := takeAmount(e, r, 1)
		if _, err := e.client.TakeStep(ctx, as(t, e, ada, bad)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("an amount without a unit: %v", err)
		}
		res, err := e.client.TakeStep(ctx, as(t, e, ada, &stepv1.TakeStepRequest{
			RequestId: uuid.NewString(), RhythmId: r, LocalDate: today(e),
			Size: &stepv1.TakeStepRequest_ChosenSize{ChosenSize: stepv1.StepSize_STEP_SIZE_STRONG}}))
		if err != nil {
			t.Fatal(err)
		}
		s := res.Msg.GetStep()
		c := s.GetCounts()[0]
		if s.Amount != nil || s.GetChosenSize() != stepv1.StepSize_STEP_SIZE_STRONG || c.GetSize() != stepv1.StepSize_STEP_SIZE_STRONG ||
			c.GetDayAmount() != 0 || !near(c.GetMomentumGain(), momentumcalc.Gain(1, momentumcalc.SizeFactor(momentumcalc.SizeStrong))) {
			t.Fatalf("step = %v", s)
		}
		ev := next(w, &stepv1.StepTaken{})
		if ev.Amount != nil || ev.GetChosenSize() != stepv1.StepSize_STEP_SIZE_STRONG {
			t.Fatalf("StepTaken = %v", ev)
		}
	})

	t.Run("rest days", func(t *testing.T) {
		w := watch(t, e)
		ada := newUser(t, e, "America/New_York")
		r := newRhythm(t, e, ada, milesTempo())
		restReq := func() *stepv1.TakeRestDayRequest {
			return &stepv1.TakeRestDayRequest{RequestId: uuid.NewString(), RhythmId: r, LocalDate: today(e)}
		}

		req := restReq()
		res, err := e.client.TakeRestDay(ctx, as(t, e, ada, req))
		if err != nil {
			t.Fatal(err)
		}
		if res.Msg.GetRestDaysLeftThisWeek() != 0 || res.Msg.GetRestDay().GetRhythmId() != r ||
			!proto.Equal(res.Msg.GetRestDay().GetLocalDate(), today(e)) || !res.Msg.GetRestDay().GetTakenAt().AsTime().Equal(e.clock.Now()) {
			t.Fatalf("rest day = %v", res.Msg)
		}
		taken := next(w, &stepv1.RestDayTaken{})
		if taken.GetUserId() != ada || taken.GetRhythmId() != r || !proto.Equal(taken.GetLocalDate(), today(e)) {
			t.Fatalf("RestDayTaken = %v", taken)
		}
		// A retry answers again and makes nothing new.
		if _, err := e.client.TakeRestDay(ctx, as(t, e, ada, req)); err != nil {
			t.Fatalf("retry: %v", err)
		}
		if n := countRows(t, e, "rest_days", "user_id = $1", ada); n != 1 {
			t.Fatalf("%d rest days after a retry", n)
		}
		w.none()

		// Another tap is refused: the day is already a rest day.
		if _, err := e.client.TakeRestDay(ctx, as(t, e, ada, restReq())); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("a second rest day today: %v", err)
		}

		// Undo, then take it again.
		cancel := &stepv1.CancelRestDayRequest{RequestId: uuid.NewString(), RhythmId: r, LocalDate: today(e)}
		if _, err := e.client.CancelRestDay(ctx, as(t, e, ada, cancel)); err != nil {
			t.Fatal(err)
		}
		cancelled := next(w, &stepv1.RestDayCancelled{})
		if cancelled.GetUserId() != ada || cancelled.GetRhythmId() != r || !proto.Equal(cancelled.GetLocalDate(), today(e)) {
			t.Fatalf("RestDayCancelled = %v", cancelled)
		}
		if _, err := e.client.CancelRestDay(ctx, as(t, e, ada, cancel)); err != nil {
			t.Fatalf("retried cancel: %v", err)
		}
		if _, err := e.client.CancelRestDay(ctx, as(t, e, ada, &stepv1.CancelRestDayRequest{RequestId: uuid.NewString(), RhythmId: r, LocalDate: today(e)})); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("cancelling a day with no rest day: %v", err)
		}
		w.none()
		if _, err := e.client.TakeRestDay(ctx, as(t, e, ada, restReq())); err != nil {
			t.Fatal(err)
		}
		next(w, &stepv1.RestDayTaken{})

		// A step on a rest day replaces it: RestDayCancelled, then StepTaken.
		res2, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 1)))
		if err != nil {
			t.Fatal(err)
		}
		next(w, &stepv1.RestDayCancelled{})
		next(w, &stepv1.StepTaken{})
		if n := countRows(t, e, "rest_days", "user_id = $1", ada); n != 0 {
			t.Fatalf("%d rest days after a step", n)
		}

		// A day with a step takes no rest day.
		if _, err := e.client.TakeRestDay(ctx, as(t, e, ada, restReq())); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("a rest day on a day with a step: %v", err)
		}
		w.none()

		// Remove the step: the day is free again, and the week's allowance
		// (1 a week) is whole, since the first rest day was replaced.
		if _, err := e.client.RemoveStep(ctx, as(t, e, ada, &stepv1.RemoveStepRequest{RequestId: uuid.NewString(), StepId: res2.Msg.GetStep().GetId()})); err != nil {
			t.Fatal(err)
		}
		next(w, &stepv1.StepRemoved{})

		// The week's allowance: a rest day on Saturday uses it, so Sunday's
		// is refused, and Monday (a new ISO week) is allowed.
		if _, err := e.client.TakeRestDay(ctx, as(t, e, ada, restReq())); err != nil {
			t.Fatal(err)
		}
		next(w, &stepv1.RestDayTaken{})
		e.clock.Set(time.Date(2026, 11, 29, 15, 0, 0, 0, time.UTC)) // Sunday
		if _, err := e.client.TakeRestDay(ctx, as(t, e, ada, restReq())); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("a second rest day in the ISO week: %v", err)
		}
		e.clock.Set(time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)) // Monday
		res, err = e.client.TakeRestDay(ctx, as(t, e, ada, restReq()))
		if err != nil || res.Msg.GetRestDaysLeftThisWeek() != 0 {
			t.Fatalf("Monday's rest day = %v, %v", res, err)
		}
		next(w, &stepv1.RestDayTaken{})
		// A rest day from an earlier day cannot be cancelled: closed days never change.
		old := &stepv1.CancelRestDayRequest{RequestId: uuid.NewString(), RhythmId: r, LocalDate: &date.Date{Year: 2026, Month: 11, Day: 28}}
		if _, err := e.client.CancelRestDay(ctx, as(t, e, ada, old)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("cancelling Saturday's rest day on Monday: %v", err)
		}
		w.none()
		e.clock.Set(start)

		// A tempo without tapped rest days refuses them.
		none := newRhythm(t, e, ada, pagesTempo())
		if _, err := e.client.TakeRestDay(ctx, as(t, e, ada, &stepv1.TakeRestDayRequest{RequestId: uuid.NewString(), RhythmId: none, LocalDate: today(e)})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("a rest day in a tempo with none: %v", err)
		}
		w.none()
	})

	t.Run("another user cannot read or change a step", func(t *testing.T) {
		w := watch(t, e)
		ada, bo := newUser(t, e, "America/New_York"), newUser(t, e, "America/New_York")
		r := newRhythm(t, e, ada, milesTempo())
		res, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 1)))
		if err != nil {
			t.Fatal(err)
		}
		next(w, &stepv1.StepTaken{})
		id := res.Msg.GetStep().GetId()

		list := &stepv1.ListStepsRequest{RhythmId: r, StartDate: today(e), EndDate: today(e)}
		if _, err := e.client.ListSteps(ctx, as(t, e, bo, list)); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("Bo lists a rhythm he is not in: %v", err)
		}
		asAda := &stepv1.ListStepsRequest{RhythmId: r, UserId: ada, StartDate: today(e), EndDate: today(e)}
		if _, err := e.client.ListSteps(ctx, as(t, e, bo, asAda)); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("Bo lists Ada's steps by user_id: %v", err)
		}
		// Even Ada cannot list another person's steps in her personal rhythm.
		withBo := &stepv1.ListStepsRequest{RhythmId: r, UserId: bo, StartDate: today(e), EndDate: today(e)}
		if _, err := e.client.ListSteps(ctx, as(t, e, ada, withBo)); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("Ada lists Bo in her personal rhythm: %v", err)
		}
		upd := &stepv1.UpdateStepRequest{RequestId: uuid.NewString(), StepId: id, Size: &stepv1.UpdateStepRequest_Amount{Amount: 5}}
		if _, err := e.client.UpdateStep(ctx, as(t, e, bo, upd)); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("Bo updates Ada's step: %v", err)
		}
		rm := &stepv1.RemoveStepRequest{RequestId: uuid.NewString(), StepId: id}
		if _, err := e.client.RemoveStep(ctx, as(t, e, bo, rm)); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("Bo removes Ada's step: %v", err)
		}
		if _, err := e.client.TakeStep(ctx, as(t, e, bo, takeAmount(e, r, 1))); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("Bo takes a step in Ada's rhythm: %v", err)
		}
		if _, err := e.client.TakeRestDay(ctx, as(t, e, bo, &stepv1.TakeRestDayRequest{RequestId: uuid.NewString(), RhythmId: r, LocalDate: today(e)})); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("Bo takes a rest day in Ada's rhythm: %v", err)
		}
		// Nothing changed, and nothing was published.
		got, err := e.client.ListSteps(ctx, as(t, e, ada, list))
		if err != nil || len(got.Msg.GetSteps()) != 1 || got.Msg.GetSteps()[0].GetAmount() != 1 {
			t.Fatalf("Ada's steps = %v, %v", got, err)
		}
		w.none()
		// Ada can still use the request IDs Bo tried.
		if _, err := e.client.RemoveStep(ctx, as(t, e, ada, rm)); err != nil {
			t.Fatalf("Ada removes her step: %v", err)
		}
		next(w, &stepv1.StepRemoved{})
	})

	t.Run("an ended rhythm refuses steps", func(t *testing.T) {
		ada := newUser(t, e, "America/New_York")
		r := newRhythm(t, e, ada, milesTempo())
		publish(t, e, &rhythmv1.RhythmEnded{OccurredAt: timestamppb.New(e.clock.Now()), RhythmId: r, EndedOn: today(e)})
		eventually(t, "rhythm ended", func() bool { return countRows(t, e, "rhythms", "id = $1 AND ended", r) == 1 })
		if _, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 1))); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("a step in an ended rhythm: %v", err)
		}
	})

	t.Run("RhythmRemoved and UserDeleted delete steps", func(t *testing.T) {
		w := watch(t, e)
		ada := newUser(t, e, "America/New_York")
		r1 := newRhythm(t, e, ada, milesTempo())
		r2 := newRhythm(t, e, ada, milesTempo())
		for _, r := range []string{r1, r2} {
			if _, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 1))); err != nil {
				t.Fatal(err)
			}
			next(w, &stepv1.StepTaken{})
		}
		if _, err := e.client.TakeRestDay(ctx, as(t, e, ada, &stepv1.TakeRestDayRequest{RequestId: uuid.NewString(), RhythmId: newRhythm(t, e, ada, milesTempo()), LocalDate: today(e)})); err != nil {
			t.Fatal(err)
		}
		next(w, &stepv1.RestDayTaken{})

		publish(t, e, &rhythmv1.RhythmRemoved{OccurredAt: timestamppb.New(e.clock.Now()), RhythmId: r1, UserId: ada})
		eventually(t, "steps of the removed rhythm gone", func() bool { return countRows(t, e, "steps", "rhythm_id = $1", r1) == 0 })
		if n := countRows(t, e, "steps", "rhythm_id = $1", r2); n != 1 {
			t.Fatalf("the other rhythm's step was deleted (%d left)", n)
		}
		if _, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r1, 1))); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("a step in a removed rhythm: %v", err)
		}

		publish(t, e, &identityv1.UserDeleted{OccurredAt: timestamppb.New(e.clock.Now()), UserId: ada})
		eventually(t, "user data gone", func() bool {
			return countRows(t, e, "steps", "user_id = $1", ada)+countRows(t, e, "rest_days", "user_id = $1", ada) == 0
		})
		if _, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r2, 1))); connect.CodeOf(err) == 0 {
			t.Errorf("a deleted user took a step")
		}
	})

	t.Run("tempo versions with the same instant keep event order", func(t *testing.T) {
		ada := newUser(t, e, "America/New_York")
		r := uuid.NewString()
		at := timestamppb.New(e.clock.Now())
		bigger := milesTempo()
		bigger.SteadyAmount, bigger.StrongAmount = 2, 4
		// Two events with one instant: the later one is the tempo.
		publish(t, e, &rhythmv1.RhythmCreated{OccurredAt: at, RhythmId: r, Name: "R", Icon: "x",
			Kind: rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL, CreatedBy: ada, Tempo: milesTempo()})
		eventually(t, "created", func() bool { return countRows(t, e, "members", "rhythm_id = $1", r) == 1 })
		publish(t, e, &rhythmv1.TempoChanged{OccurredAt: at, RhythmId: r, Name: "R", Icon: "x", Tempo: bigger})
		eventually(t, "two versions", func() bool { return countRows(t, e, "rhythm_tempos", "rhythm_id = $1", r) == 2 })
		res, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 1.5)))
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Msg.GetStep().GetCounts()[0].GetSize(); got != stepv1.StepSize_STEP_SIZE_LIGHT {
			t.Errorf("graded %v, want Light under the later tempo", got)
		}
	})

	t.Run("update and remove need a current, open rhythm", func(t *testing.T) {
		ada := newUser(t, e, "America/New_York")
		r := newRhythm(t, e, ada, milesTempo())
		res, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 1)))
		if err != nil {
			t.Fatal(err)
		}
		id := res.Msg.GetStep().GetId()
		publish(t, e, &rhythmv1.RhythmEnded{OccurredAt: timestamppb.New(e.clock.Now()), RhythmId: r, EndedOn: today(e)})
		eventually(t, "ended", func() bool { return countRows(t, e, "rhythms", "id = $1 AND ended", r) == 1 })
		upd := &stepv1.UpdateStepRequest{RequestId: uuid.NewString(), StepId: id, Size: &stepv1.UpdateStepRequest_Amount{Amount: 2}}
		if _, err := e.client.UpdateStep(ctx, as(t, e, ada, upd)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("update in an ended rhythm: %v", err)
		}
		if _, err := e.client.RemoveStep(ctx, as(t, e, ada, &stepv1.RemoveStepRequest{RequestId: uuid.NewString(), StepId: id})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("remove in an ended rhythm: %v", err)
		}
		if _, err := e.pool.Exec(ctx, "UPDATE rhythms SET ended = false WHERE id = $1", r); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, "UPDATE members SET left_at = now() WHERE rhythm_id = $1", r); err != nil {
			t.Fatal(err)
		}
		if _, err := e.client.RemoveStep(ctx, as(t, e, ada, &stepv1.RemoveStepRequest{RequestId: uuid.NewString(), StepId: id})); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("remove after leaving: %v", err)
		}
	})

	t.Run("a write behind the newest day is refused", func(t *testing.T) {
		ada := newUser(t, e, "America/New_York")
		r := newRhythm(t, e, ada, milesTempo())
		stepToday, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 1)))
		if err != nil {
			t.Fatal(err)
		}
		// Move west and back the clock: the local day is now before the step's day.
		publish(t, e, &identityv1.UserUpdated{OccurredAt: timestamppb.New(e.clock.Now().Add(time.Second)), UserId: ada, Name: "Ada", Timezone: "Pacific/Honolulu"})
		eventually(t, "zone", func() bool {
			var tz string
			_ = e.pool.QueryRow(ctx, "SELECT timezone FROM users WHERE id = $1", ada).Scan(&tz)
			return tz == "Pacific/Honolulu"
		})
		hnl := mustZone("Pacific/Honolulu")
		y, m, d := e.clock.Now().In(hnl).Date()
		day := &date.Date{Year: int32(y), Month: int32(m), Day: int32(d)}
		if proto.Equal(day, today(e)) {
			t.Fatal("test setup: zones share the day")
		}
		req := takeAmount(e, r, 1)
		req.LocalDate = day
		if _, err := e.client.TakeStep(ctx, as(t, e, ada, req)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("TakeStep behind: %v", err)
		}
		if _, err := e.client.TakeRestDay(ctx, as(t, e, ada, &stepv1.TakeRestDayRequest{RequestId: uuid.NewString(), RhythmId: r, LocalDate: day})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("TakeRestDay behind: %v", err)
		}
		if _, err := e.client.RemoveStep(ctx, as(t, e, ada, &stepv1.RemoveStepRequest{RequestId: uuid.NewString(), StepId: stepToday.Msg.GetStep().GetId()})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("RemoveStep behind: %v", err)
		}
	})

	t.Run("events arrive in any order", func(t *testing.T) {
		// RhythmCreated before UserCreated, TempoChanged before RhythmCreated:
		// each handler fails until its data arrives, then JetStream redelivers.
		ada := uuid.NewString()
		r := uuid.NewString()
		publish(t, e, &rhythmv1.TempoChanged{OccurredAt: timestamppb.New(e.clock.Now().Add(time.Minute)), RhythmId: r, Name: "Running", Icon: "running", Tempo: milesTempo()})
		publish(t, e, &rhythmv1.RhythmCreated{
			OccurredAt: timestamppb.New(e.clock.Now()), RhythmId: r, Name: "Running", Icon: "running",
			Kind: rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL, CreatedBy: ada, Tempo: milesTempo(),
		})
		time.Sleep(500 * time.Millisecond)
		if n := countRows(t, e, "members", "rhythm_id = $1", r); n != 0 {
			t.Fatalf("membership before the user arrived")
		}
		publish(t, e, &identityv1.UserCreated{OccurredAt: timestamppb.New(e.clock.Now()), UserId: ada, Name: "Ada", Timezone: "America/New_York"})
		eventually(t, "membership and both tempos", func() bool {
			return countRows(t, e, "members", "rhythm_id = $1", r) == 1 && countRows(t, e, "rhythm_tempos", "rhythm_id = $1", r) == 2
		})
		var first time.Time
		if err := e.pool.QueryRow(ctx, "SELECT first_day FROM members WHERE rhythm_id = $1", r).Scan(&first); err != nil || first.Day() != 28 || first.Month() != 11 {
			t.Fatalf("first day = %v, %v", first, err)
		}
		if _, err := e.client.TakeStep(ctx, as(t, e, ada, takeAmount(e, r, 1))); err != nil {
			t.Fatal(err)
		}
	})
}
