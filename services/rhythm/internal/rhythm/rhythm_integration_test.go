//go:build integration

package rhythm_test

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
	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1/rhythmv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/pkg/db"
	"github.com/SpencerPergande/momentum/pkg/events"
	"github.com/SpencerPergande/momentum/pkg/outbox"
	"github.com/SpencerPergande/momentum/services/rhythm/internal/rhythm"
	"github.com/SpencerPergande/momentum/services/rhythm/migrations"
)

// env is one rhythm service on throwaway Postgres and NATS containers.
type env struct {
	pool   *pgxpool.Pool
	js     jetstream.JetStream
	clock  *clock.Fake
	signer *auth.Signer
	client rhythmv1connect.RhythmServiceClient
}

func startEnv(t *testing.T) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	pg, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("rhythm"), tcpostgres.WithUsername("rhythm"), tcpostgres.WithPassword("rhythm"),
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
	clk := clock.NewFake(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC))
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
	svc := rhythm.New(pool, clk, nil)
	if err := svc.Subscribe(ctx, js); err != nil {
		t.Fatal(err)
	}
	path, h, err := rhythm.NewHandler(svc, auth.NewVerifier(pub, clk))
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
		client: rhythmv1connect.NewRhythmServiceClient(srv.Client(), srv.URL),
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

// watcher reads rhythm's events published from now on.
type watcher struct {
	t    *testing.T
	cons jetstream.Consumer
}

func watch(t *testing.T, e *env) *watcher {
	t.Helper()
	// An ordered consumer is created on its first Next, not here. With
	// DeliverNewPolicy, an event published before that first Next was lost,
	// which made the test flaky under load. Start after the stream's
	// current last message instead.
	stream, err := e.js.Stream(context.Background(), events.StreamName)
	if err != nil {
		t.Fatal(err)
	}
	info, err := stream.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cons, err := e.js.OrderedConsumer(context.Background(), events.StreamName, jetstream.OrderedConsumerConfig{
		FilterSubjects: []string{"momentum.rhythm.>"},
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

func tempo() *rhythmv1.Tempo {
	return &rhythmv1.Tempo{
		Unit:          "miles",
		SmallStepText: "One mile",
		LightAmount:   0.5,
		SteadyAmount:  1,
		StrongAmount:  3,
		RestDays:      &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_UP_TO_PER_WEEK, PerWeek: 1},
		Picks:         []string{"Hills", "Track", "Treadmill", "Trail", "With friends"},
	}
}

func createReq(name string) *rhythmv1.CreateRhythmRequest {
	return &rhythmv1.CreateRhythmRequest{
		RequestId: uuid.NewString(),
		Name:      name,
		Icon:      "running",
		Kind:      rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL,
		Tempo:     tempo(),
	}
}

func TestRhythmService(t *testing.T) {
	e := startEnv(t)
	ctx := context.Background()

	t.Run("create, list, update tempo, remove", func(t *testing.T) {
		w := watch(t, e)
		ada := uuid.NewString()

		req := createReq("Running")
		res, err := e.client.CreateRhythm(ctx, as(t, e, ada, req))
		if err != nil {
			t.Fatal(err)
		}
		r := res.Msg.GetRhythm()
		if r.GetName() != "Running" || r.GetKind() != rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL ||
			r.GetState() != rhythmv1.RhythmState_RHYTHM_STATE_ACTIVE || r.GetCreatedBy() != ada ||
			!proto.Equal(r.GetTempo(), tempo()) || r.GetTempoOwner() != nil {
			t.Fatalf("created rhythm = %v", r)
		}
		if len(r.GetMembers()) != 1 || r.GetMembers()[0].GetUserId() != ada {
			t.Fatalf("members = %v", r.GetMembers())
		}
		created := next(w, &rhythmv1.RhythmCreated{})
		if created.GetRhythmId() != r.GetId() || created.GetCreatedBy() != ada || created.GetName() != "Running" ||
			!proto.Equal(created.GetTempo(), tempo()) || !created.GetOccurredAt().AsTime().Equal(e.clock.Now()) {
			t.Fatalf("RhythmCreated = %v", created)
		}

		// A retry with the same request_id makes no second rhythm.
		again, err := e.client.CreateRhythm(ctx, as(t, e, ada, req))
		if err != nil || again.Msg.GetRhythm().GetId() != r.GetId() {
			t.Fatalf("retry = %v, %v", again, err)
		}

		// Two more, a minute apart, to check order and paging.
		e.clock.Advance(time.Minute)
		r2, err := e.client.CreateRhythm(ctx, as(t, e, ada, createReq("Reading")))
		if err != nil {
			t.Fatal(err)
		}
		next(w, &rhythmv1.RhythmCreated{})
		e.clock.Advance(time.Minute)
		r3, err := e.client.CreateRhythm(ctx, as(t, e, ada, createReq("Journal")))
		if err != nil {
			t.Fatal(err)
		}
		next(w, &rhythmv1.RhythmCreated{})

		page1, err := e.client.ListRhythms(ctx, as(t, e, ada, &rhythmv1.ListRhythmsRequest{PageSize: 2}))
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(page1.Msg.GetRhythms()); len(got) != 2 || got[0] != r.GetId() || got[1] != r2.Msg.GetRhythm().GetId() || page1.Msg.GetNextPageToken() == "" {
			t.Fatalf("page 1 = %v, token %q", got, page1.Msg.GetNextPageToken())
		}
		page2, err := e.client.ListRhythms(ctx, as(t, e, ada, &rhythmv1.ListRhythmsRequest{PageSize: 2, PageToken: page1.Msg.GetNextPageToken()}))
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(page2.Msg.GetRhythms()); len(got) != 1 || got[0] != r3.Msg.GetRhythm().GetId() || page2.Msg.GetNextPageToken() != "" {
			t.Fatalf("page 2 = %v, token %q", got, page2.Msg.GetNextPageToken())
		}

		// Update the tempo.
		e.clock.Advance(time.Hour)
		nt := tempo()
		nt.SteadyAmount, nt.StrongAmount = 2, 4
		nt.RestDays = &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_NONE}
		upd := &rhythmv1.UpdateTempoRequest{RequestId: uuid.NewString(), RhythmId: r.GetId(), Name: "Morning run", Icon: "running", Tempo: nt}
		ures, err := e.client.UpdateTempo(ctx, as(t, e, ada, upd))
		if err != nil {
			t.Fatal(err)
		}
		if ures.Msg.GetRhythm().GetName() != "Morning run" || !proto.Equal(ures.Msg.GetRhythm().GetTempo(), nt) {
			t.Fatalf("updated = %v", ures.Msg.GetRhythm())
		}
		changed := next(w, &rhythmv1.TempoChanged{})
		if changed.GetRhythmId() != r.GetId() || changed.GetChangedBy() != ada || changed.GetName() != "Morning run" ||
			!proto.Equal(changed.GetTempo(), nt) || !changed.GetOccurredAt().AsTime().Equal(e.clock.Now()) {
			t.Fatalf("TempoChanged = %v", changed)
		}
		if _, err := e.client.UpdateTempo(ctx, as(t, e, ada, upd)); err != nil {
			t.Fatalf("retried update: %v", err)
		}
		got, err := e.client.GetRhythm(ctx, as(t, e, ada, &rhythmv1.GetRhythmRequest{RhythmId: r.GetId()}))
		if err != nil || got.Msg.GetRhythm().GetName() != "Morning run" {
			t.Fatalf("GetRhythm after update = %v, %v", got, err)
		}

		// A personal rhythm takes no end date.
		bad := proto.Clone(upd).(*rhythmv1.UpdateTempoRequest)
		bad.RequestId = uuid.NewString()
		bad.Tempo.KeepRule = rhythmv1.KeepRule_KEEP_RULE_ANY_STEP
		bad.Tempo.EndsOn = localDay(e.clock.Now())
		if _, err := e.client.UpdateTempo(ctx, as(t, e, ada, bad)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("end date on a personal rhythm: %v", err)
		}

		// Remove it.
		rm := &rhythmv1.RemoveRhythmRequest{RequestId: uuid.NewString(), RhythmId: r.GetId()}
		if _, err := e.client.RemoveRhythm(ctx, as(t, e, ada, rm)); err != nil {
			t.Fatal(err)
		}
		removed := next(w, &rhythmv1.RhythmRemoved{})
		if removed.GetRhythmId() != r.GetId() || removed.GetUserId() != ada || len(removed.GetUnlinkedRhythmIds()) != 0 {
			t.Fatalf("RhythmRemoved = %v", removed)
		}
		if _, err := e.client.RemoveRhythm(ctx, as(t, e, ada, rm)); err != nil {
			t.Fatalf("retried remove: %v", err)
		}
		if _, err := e.client.GetRhythm(ctx, as(t, e, ada, &rhythmv1.GetRhythmRequest{RhythmId: r.GetId()})); connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("GetRhythm after remove: %v", err)
		}
		list, err := e.client.ListRhythms(ctx, as(t, e, ada, &rhythmv1.ListRhythmsRequest{}))
		if err != nil || len(list.Msg.GetRhythms()) != 2 {
			t.Fatalf("list after remove = %v, %v", list, err)
		}
		w.none()
	})

	t.Run("another user cannot read or change a rhythm", func(t *testing.T) {
		w := watch(t, e)
		ada, bo := uuid.NewString(), uuid.NewString()
		res, err := e.client.CreateRhythm(ctx, as(t, e, ada, createReq("Prayer")))
		if err != nil {
			t.Fatal(err)
		}
		next(w, &rhythmv1.RhythmCreated{})
		id := res.Msg.GetRhythm().GetId()

		if _, err := e.client.GetRhythm(ctx, as(t, e, bo, &rhythmv1.GetRhythmRequest{RhythmId: id})); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("GetRhythm by another user: %v", err)
		}
		upd := &rhythmv1.UpdateTempoRequest{RequestId: uuid.NewString(), RhythmId: id, Name: "Mine now", Icon: "x", Tempo: tempo()}
		if _, err := e.client.UpdateTempo(ctx, as(t, e, bo, upd)); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("UpdateTempo by another user: %v", err)
		}
		rm := &rhythmv1.RemoveRhythmRequest{RequestId: uuid.NewString(), RhythmId: id}
		if _, err := e.client.RemoveRhythm(ctx, as(t, e, bo, rm)); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("RemoveRhythm by another user: %v", err)
		}
		list, err := e.client.ListRhythms(ctx, as(t, e, bo, &rhythmv1.ListRhythmsRequest{}))
		if err != nil || len(list.Msg.GetRhythms()) != 0 {
			t.Errorf("another user's list = %v, %v", list, err)
		}
		// The owner's rhythm is untouched, and the failed calls published nothing.
		got, err := e.client.GetRhythm(ctx, as(t, e, ada, &rhythmv1.GetRhythmRequest{RhythmId: id}))
		if err != nil || got.Msg.GetRhythm().GetName() != "Prayer" {
			t.Fatalf("owner's rhythm = %v, %v", got, err)
		}
		// The owner can still use the request IDs the stranger tried.
		if _, err := e.client.RemoveRhythm(ctx, as(t, e, ada, rm)); err != nil {
			t.Fatalf("owner remove: %v", err)
		}
		next(w, &rhythmv1.RhythmRemoved{})
		w.none()
	})

	t.Run("UserDeleted removes the user's rhythms", func(t *testing.T) {
		w := watch(t, e)
		ada, bo := uuid.NewString(), uuid.NewString()

		// identity's events give rhythm the name and time zone.
		if err := events.Publish(ctx, e.js, &identityv1.UserCreated{
			OccurredAt: timestamppb.New(e.clock.Now()), UserId: ada, Name: "Ada", Timezone: "Asia/Tokyo",
		}); err != nil {
			t.Fatal(err)
		}
		eventually(t, "user stored", func() bool {
			var tz string
			_ = e.pool.QueryRow(ctx, "SELECT timezone FROM users WHERE id = $1", ada).Scan(&tz)
			return tz == "Asia/Tokyo"
		})

		personal, err := e.client.CreateRhythm(ctx, as(t, e, ada, createReq("Running")))
		if err != nil {
			t.Fatal(err)
		}
		next(w, &rhythmv1.RhythmCreated{})
		if m := personal.Msg.GetRhythm().GetMembers(); len(m) != 1 || m[0].GetName() != "Ada" {
			t.Fatalf("members = %v", m)
		}

		// A shared rhythm linked to the personal one: the starter's
		// MemberJoined follows RhythmCreated.
		sreq := createReq("Miles to New Year")
		sreq.Kind = rhythmv1.RhythmKind_RHYTHM_KIND_SHARED
		sreq.Tempo.KeepRule = rhythmv1.KeepRule_KEEP_RULE_ANY_STEP
		sreq.LinkPersonalRhythmId = personal.Msg.GetRhythm().GetId()
		sres, err := e.client.CreateRhythm(ctx, as(t, e, ada, sreq))
		if err != nil {
			t.Fatal(err)
		}
		sharedID := sres.Msg.GetRhythm().GetId()
		if o := sres.Msg.GetRhythm().GetTempoOwner(); o.GetStarterUserId() != ada || o.GetState() != rhythmv1.TempoOwnerState_TEMPO_OWNER_STATE_SET {
			t.Fatalf("tempo owner = %v", o)
		}
		if got := sres.Msg.GetRhythm().GetLinkedRhythmIds(); len(got) != 1 || got[0] != sreq.LinkPersonalRhythmId {
			t.Fatalf("links = %v", got)
		}
		if c := next(w, &rhythmv1.RhythmCreated{}); c.GetRhythmId() != sharedID || c.GetLinkedPersonalRhythmId() != sreq.LinkPersonalRhythmId {
			t.Fatalf("shared RhythmCreated = %v", c)
		}
		if j := next(w, &rhythmv1.MemberJoined{}); j.GetRhythmId() != sharedID || j.GetUserId() != ada ||
			j.GetRole() != rhythmv1.MemberRole_MEMBER_ROLE_STARTER || j.GetLinkedPersonalRhythmId() != sreq.LinkPersonalRhythmId {
			t.Fatalf("MemberJoined = %v", j)
		}
		list, err := e.client.ListRhythms(ctx, as(t, e, ada, &rhythmv1.ListRhythmsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(list.Msg.GetRhythms()); len(got) != 2 || got[0] != sharedID {
			t.Fatalf("shared first: %v", got)
		}

		// Bo's rhythm must survive Ada's deletion.
		boRes, err := e.client.CreateRhythm(ctx, as(t, e, bo, createReq("Chores")))
		if err != nil {
			t.Fatal(err)
		}
		next(w, &rhythmv1.RhythmCreated{})

		// 23:30 in Tokyo on the 28th is 14:30 UTC.
		e.clock.Set(time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC))
		deleted := &identityv1.UserDeleted{OccurredAt: timestamppb.New(e.clock.Now()), UserId: ada}
		if err := events.Publish(ctx, e.js, deleted); err != nil {
			t.Fatal(err)
		}
		left := next(w, &rhythmv1.MemberLeft{})
		if left.GetRhythmId() != sharedID || left.GetUserId() != ada || !left.GetWasStarter() || left.GetUnlinkedPersonalRhythmId() != sreq.LinkPersonalRhythmId {
			t.Fatalf("MemberLeft = %v", left)
		}
		ended := next(w, &rhythmv1.RhythmEnded{})
		if ended.GetRhythmId() != sharedID || ended.GetReason() != rhythmv1.RhythmEndReason_RHYTHM_END_REASON_LAST_MEMBER_LEFT ||
			ended.GetEndedOn().GetDay() != 28 || len(ended.GetMemberUserIds()) != 1 {
			t.Fatalf("RhythmEnded = %v", ended)
		}
		removed := next(w, &rhythmv1.RhythmRemoved{})
		if removed.GetRhythmId() != personal.Msg.GetRhythm().GetId() || removed.GetUserId() != ada {
			t.Fatalf("RhythmRemoved = %v", removed)
		}

		if _, err := e.client.GetRhythm(ctx, as(t, e, ada, &rhythmv1.GetRhythmRequest{RhythmId: personal.Msg.GetRhythm().GetId()})); connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("GetRhythm of a deleted user's rhythm: %v", err)
		}
		list, err = e.client.ListRhythms(ctx, as(t, e, ada, &rhythmv1.ListRhythmsRequest{}))
		if err != nil || len(list.Msg.GetRhythms()) != 0 {
			t.Fatalf("deleted user's list = %v, %v", list, err)
		}
		if _, err := e.client.GetRhythm(ctx, as(t, e, bo, &rhythmv1.GetRhythmRequest{RhythmId: boRes.Msg.GetRhythm().GetId()})); err != nil {
			t.Fatalf("other user's rhythm: %v", err)
		}

		// A redelivered UserDeleted does nothing more, and a late
		// UserUpdated does not bring the name back.
		if err := events.Publish(ctx, e.js, &identityv1.UserUpdated{
			OccurredAt: timestamppb.New(e.clock.Now().Add(time.Minute)), UserId: ada, Name: "Ada again", Timezone: "UTC",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.js.PublishMsg(ctx, mustMsg(t, deleted)); err != nil {
			t.Fatal(err)
		}
		w.none()
		var name string
		var gone bool
		if err := e.pool.QueryRow(ctx, "SELECT name, deleted FROM users WHERE id = $1", ada).Scan(&name, &gone); err != nil || name != "" || !gone {
			t.Fatalf("deleted user row = %q, %v, %v", name, gone, err)
		}
	})
}

func ids(rs []*rhythmv1.Rhythm) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.GetId()
	}
	return out
}

func mustMsg(t *testing.T, ev proto.Message) *nats.Msg {
	t.Helper()
	m, err := events.NewMsg(ev)
	if err != nil {
		t.Fatal(err)
	}
	// A fresh Nats-Msg-Id gets past JetStream's duplicate window, as a
	// redelivery after it would; the event_id stays the same.
	m.Header.Set(events.HeaderMsgID, uuid.NewString())
	return m
}

func eventually(t *testing.T, msg string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", msg)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func localDay(t time.Time) *date.Date {
	y, m, d := t.Date()
	return &date.Date{Year: int32(y), Month: int32(m), Day: int32(d)}
}
