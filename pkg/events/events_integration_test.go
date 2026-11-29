//go:build integration

package events_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	"github.com/SpencerPergande/momentum/pkg/db"
	"github.com/SpencerPergande/momentum/pkg/events"
	"github.com/SpencerPergande/momentum/pkg/internal/testinfra"
)

func TestSubscribeIntegration(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, js := testinfra.NATS(t)

	if _, err := events.EnsureStream(ctx, js); err != nil {
		t.Fatal(err)
	}
	// Idempotent.
	if _, err := events.EnsureStream(ctx, js); err != nil {
		t.Fatal(err)
	}

	// Published before the consumer exists: a new durable consumer starts
	// from the beginning of the stream.
	early := &identityv1.UserCreated{UserId: "early"}
	if err := events.Publish(ctx, js, early); err != nil {
		t.Fatal(err)
	}
	// A different event type must not reach this consumer.
	if err := events.Publish(ctx, js, &identityv1.UserDeleted{UserId: "x"}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var seen []string
	var seqs []uint64
	var failures atomic.Int32
	handler := func(ctx context.Context, e *identityv1.UserCreated) error {
		if e.GetUserId() == "flaky" && failures.Add(1) <= 2 {
			return errors.New("try again")
		}
		mu.Lock()
		seen = append(seen, e.GetUserId())
		seqs = append(seqs, events.Seq(ctx))
		mu.Unlock()
		return nil
	}
	cc, err := events.Subscribe(ctx, js, events.ConsumerName("test", &identityv1.UserCreated{}), handler,
		events.SubscribeOptions{MinBackoff: 50 * time.Millisecond, MaxBackoff: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := events.Publish(ctx, js, &identityv1.UserCreated{UserId: "flaky"}); err != nil {
		t.Fatal(err)
	}

	testinfra.Eventually(t, 10*time.Second, "both events handled", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seen) == 2
	})
	mu.Lock()
	if seen[0] != "early" || seen[1] != "flaky" {
		t.Fatalf("seen = %v", seen)
	}
	// early is stream event 1, the UserDeleted is 2, flaky is 3.
	if seqs[0] != 1 || seqs[1] != 3 {
		t.Fatalf("stream sequences = %v, want [1 3]", seqs)
	}
	if events.Seq(context.Background()) != 0 || events.Seq(events.WithSeq(context.Background(), 7)) != 7 {
		t.Fatal("Seq outside a handler")
	}
	mu.Unlock()
	if failures.Load() != 3 {
		t.Fatalf("flaky handler ran %d times, want 3", failures.Load())
	}

	cons, err := js.Consumer(ctx, events.StreamName, "test-UserCreated")
	if err != nil {
		t.Fatal(err)
	}
	testinfra.Eventually(t, 5*time.Second, "all acked", func() bool {
		info, err := cons.Info(ctx)
		return err == nil && info.NumAckPending == 0 && info.NumPending == 0
	})
	cc.Stop()
}

func TestOnceIntegration(t *testing.T) {
	ctx := context.Background()
	pool := testinfra.Pool(t)
	if err := db.Apply(ctx, pool, []db.Migration{events.ProcessedEventsMigration}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "CREATE TABLE counter (n int); INSERT INTO counter VALUES (0);"); err != nil {
		t.Fatal(err)
	}
	e := &identityv1.UserCreated{}
	if _, err := events.EnsureEventID(e); err != nil {
		t.Fatal(err)
	}
	bump := func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE counter SET n = n + 1")
		return err
	}

	// A failed handler rolls back its Once record, so the retry runs.
	if err := events.OnceTx(ctx, pool, e, func(pgx.Tx) error { return errors.New("boom") }); err == nil {
		t.Fatal("want error")
	}
	for range 3 {
		if err := events.OnceTx(ctx, pool, e, bump); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT n FROM counter").Scan(&n); err != nil || n != 1 {
		t.Fatalf("counter = %d, %v; want 1", n, err)
	}
}
