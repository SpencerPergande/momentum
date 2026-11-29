//go:build integration

package outbox_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go/jetstream"

	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	"github.com/SpencerPergande/momentum/pkg/db"
	"github.com/SpencerPergande/momentum/pkg/events"
	"github.com/SpencerPergande/momentum/pkg/internal/testinfra"
	"github.com/SpencerPergande/momentum/pkg/outbox"
)

// The events of one transaction go out in the order of the Add calls, also
// on a database that applied the first version of the outbox migration.
func TestOutboxOrderWithinTransaction(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool := testinfra.Pool(t)
	_, js := testinfra.NATS(t)

	// The first version of the migration, without seq, as dev databases have it.
	old := strings.Replace(outbox.SQL,
		"ALTER TABLE outbox ADD COLUMN IF NOT EXISTS seq bigint GENERATED ALWAYS AS IDENTITY;", "", 1)
	old = strings.Replace(old,
		"CREATE INDEX IF NOT EXISTS outbox_unsent_seq_idx ON outbox (seq) WHERE sent_at IS NULL;",
		"CREATE INDEX IF NOT EXISTS outbox_unsent_idx ON outbox (created_at) WHERE sent_at IS NULL;", 1)
	if err := db.Apply(ctx, pool, []db.Migration{{Name: "pkg/outbox/0001_outbox.sql", SQL: old}}); err != nil {
		t.Fatal(err)
	}
	if err := db.Apply(ctx, pool, []db.Migration{outbox.Migration}); err != nil {
		t.Fatalf("migration on an old outbox table: %v", err)
	}

	stream, err := events.EnsureStream(ctx, js)
	if err != nil {
		t.Fatal(err)
	}

	const n = 20
	var want []string
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for i := range n {
			ev := &identityv1.UserCreated{UserId: fmt.Sprintf("u%02d", i)}
			if err := outbox.Add(ctx, tx, ev); err != nil {
				return err
			}
			want = append(want, ev.GetEventId())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	pub := outbox.NewPublisher(pool, js, outbox.PublisherOptions{PollInterval: 50 * time.Millisecond})
	go func() { _ = pub.Run(ctx) }()

	cons, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{AckPolicy: jetstream.AckNonePolicy})
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range want {
		msg, err := cons.Next(jetstream.FetchMaxWait(10 * time.Second))
		if err != nil {
			t.Fatalf("event %d: %v", i, err)
		}
		if got := msg.Headers().Get("Nats-Msg-Id"); got != id {
			t.Fatalf("event %d: got id %s, want %s (events out of order)", i, got, id)
		}
	}
}
