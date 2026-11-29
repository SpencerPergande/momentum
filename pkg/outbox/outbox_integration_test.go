//go:build integration

package outbox_test

import (
	"context"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	"github.com/SpencerPergande/momentum/pkg/db"
	"github.com/SpencerPergande/momentum/pkg/events"
	"github.com/SpencerPergande/momentum/pkg/internal/testinfra"
	"github.com/SpencerPergande/momentum/pkg/outbox"
)

func TestOutboxIntegration(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool := testinfra.Pool(t)
	_, js := testinfra.NATS(t)

	if err := db.Migrate(ctx, pool, fstest.MapFS{"m/0001.sql": {Data: []byte("CREATE TABLE users (id text PRIMARY KEY);")}}, "m", outbox.Migration); err != nil {
		t.Fatal(err)
	}
	stream, err := events.EnsureStream(ctx, js)
	if err != nil {
		t.Fatal(err)
	}

	// A committed change and its event.
	committed := &identityv1.UserCreated{UserId: "u1", Name: "Ada"}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO users VALUES ('u1')"); err != nil {
			return err
		}
		return outbox.Add(ctx, tx, committed)
	})
	if err != nil {
		t.Fatal(err)
	}
	if committed.GetEventId() == "" {
		t.Fatal("Add must fill event_id")
	}

	// A rolled-back change: its event must never be published.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := outbox.Add(ctx, tx, &identityv1.UserCreated{UserId: "ghost"}); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback(ctx)

	// A long poll interval proves the NOTIFY wakes the publisher.
	pub := outbox.NewPublisher(pool, js, outbox.PublisherOptions{PollInterval: time.Hour})
	done := make(chan error, 1)
	go func() { done <- pub.Run(ctx) }()

	cons, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{AckPolicy: jetstream.AckNonePolicy})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := cons.Next(jetstream.FetchMaxWait(10 * time.Second))
	if err != nil {
		t.Fatalf("first event: %v", err)
	}
	if msg.Subject() != "momentum.identity.v1.UserCreated" || msg.Headers().Get("Nats-Msg-Id") != committed.GetEventId() {
		t.Fatalf("subject %q, msg id %q", msg.Subject(), msg.Headers().Get("Nats-Msg-Id"))
	}
	var got identityv1.UserCreated
	if err := proto.Unmarshal(msg.Data(), &got); err != nil || !proto.Equal(&got, committed) {
		t.Fatalf("payload = %v, %v", &got, err)
	}

	// Committed after the publisher started: NOTIFY wakes it.
	second := &identityv1.UserDeleted{UserId: "u1"}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return outbox.Add(ctx, tx, second) })
	if err != nil {
		t.Fatal(err)
	}
	msg, err = cons.Next(jetstream.FetchMaxWait(10 * time.Second))
	if err != nil {
		t.Fatalf("second event (NOTIFY wake-up): %v", err)
	}
	if msg.Subject() != "momentum.identity.v1.UserDeleted" {
		t.Fatalf("subject %q", msg.Subject())
	}
	testinfra.Eventually(t, 5*time.Second, "rows marked sent", func() bool {
		var unsent int
		_ = pool.QueryRow(ctx, "SELECT count(*) FROM outbox WHERE sent_at IS NULL").Scan(&unsent)
		return unsent == 0
	})

	// Re-sending a row (crash between publish and mark-sent) is dropped by
	// JetStream's duplicate window.
	if _, err := pool.Exec(ctx, "UPDATE outbox SET sent_at = NULL"); err != nil {
		t.Fatal(err)
	}
	if n, err := pub.PublishBatch(ctx); err != nil || n != 2 {
		t.Fatalf("PublishBatch = %d, %v", n, err)
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.State.Msgs != 2 {
		t.Fatalf("stream has %d messages, want 2 (duplicates dropped, rollback never sent)", info.State.Msgs)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
