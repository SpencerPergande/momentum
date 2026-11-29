package events

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"

	"github.com/SpencerPergande/momentum/pkg/db"
)

// ProcessedEventsSQL creates the processed_events table, which records the
// IDs of events a consumer has handled.
const ProcessedEventsSQL = `CREATE TABLE IF NOT EXISTS processed_events (
	event_id     uuid PRIMARY KEY,
	processed_at timestamptz NOT NULL DEFAULT now()
);
`

// ProcessedEventsMigration is ProcessedEventsSQL as a shared migration for
// db.Migrate. Every service that consumes events includes it.
var ProcessedEventsMigration = db.Migration{Name: "pkg/events/0001_processed_events.sql", SQL: ProcessedEventsSQL}

// Once records eventID in processed_events inside tx. It returns true the
// first time an ID is seen and false when it was already processed, in
// which case the handler should do nothing. Because the record is part of
// tx, a rolled-back handler leaves the event unprocessed.
func Once(ctx context.Context, tx pgx.Tx, eventID string) (bool, error) {
	id, err := uuid.Parse(eventID)
	if err != nil {
		return false, fmt.Errorf("events: event ID %q is not a UUID", eventID)
	}
	tag, err := tx.Exec(ctx, "INSERT INTO processed_events (event_id) VALUES ($1) ON CONFLICT DO NOTHING", id)
	if err != nil {
		return false, fmt.Errorf("events: record processed event: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// OnceTx runs fn in a transaction at most once per event: it begins a
// transaction, calls Once with the event's ID, and runs fn only the first
// time. It commits when fn returns nil. Typical use in a Subscribe
// handler:
//
//	func(ctx context.Context, e *identityv1.UserCreated) error {
//	    return events.OnceTx(ctx, pool, e, func(tx pgx.Tx) error { ... })
//	}
func OnceTx(ctx context.Context, pool *pgxpool.Pool, event proto.Message, fn func(pgx.Tx) error) error {
	id, err := EventID(event)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		first, err := Once(ctx, tx, id)
		if err != nil || !first {
			return err
		}
		return fn(tx)
	})
}
