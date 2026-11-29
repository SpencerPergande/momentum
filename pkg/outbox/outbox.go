// Package outbox is a transactional outbox on Postgres. A service writes
// each event to its own outbox table with Add, in the same transaction as
// the change the event describes. A Publisher sends the rows to the
// JetStream stream MOMENTUM_EVENTS, so an event is published if and only if
// its change committed.
//
// Delivery is at least once: a crash after publishing and before marking a
// row sent publishes it again. JetStream drops the copy when it arrives
// within the stream's duplicate window (Nats-Msg-Id is the event ID), and
// consumers skip event IDs they have handled (events.Once).
package outbox

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	"github.com/SpencerPergande/momentum/pkg/db"
	"github.com/SpencerPergande/momentum/pkg/events"
)

// Channel is the Postgres LISTEN/NOTIFY channel that wakes the publisher.
const Channel = "momentum_outbox"

// SQL creates the outbox table, and a trigger that notifies Channel when
// rows are added (the notification is delivered when the transaction
// commits).
const SQL = `CREATE TABLE IF NOT EXISTS outbox (
	id         uuid PRIMARY KEY,
	subject    text NOT NULL,
	payload    bytea NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	sent_at    timestamptz
);

-- seq orders the rows. Within one transaction, seq follows the order of the
-- Add calls. created_at cannot do that, because now() is the transaction's
-- start time for every row of the transaction.
ALTER TABLE outbox ADD COLUMN IF NOT EXISTS seq bigint GENERATED ALWAYS AS IDENTITY;

DROP INDEX IF EXISTS outbox_unsent_idx;
CREATE INDEX IF NOT EXISTS outbox_unsent_seq_idx ON outbox (seq) WHERE sent_at IS NULL;

CREATE OR REPLACE FUNCTION outbox_notify() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	PERFORM pg_notify('` + Channel + `', '');
	RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS outbox_notify ON outbox;
CREATE TRIGGER outbox_notify AFTER INSERT ON outbox
	FOR EACH STATEMENT EXECUTE FUNCTION outbox_notify();
`

// Migration is SQL as a shared migration for db.Migrate. Every service that
// publishes events includes it.
//
// The name changed from 0001_outbox.sql when seq was added. SQL is safe to
// run twice, so a database that already applied 0001 runs it again and gets
// the seq column.
var Migration = db.Migration{Name: "pkg/outbox/0002_outbox_seq.sql", SQL: SQL}

// Add writes event to the outbox inside tx. When the event's event_id is
// empty, Add sets it to a new UUID (on the message itself), so the caller
// can read it afterwards. The subject is the message's full name,
// momentum.<service>.v1.<Event>. The caller sets occurred_at from its
// clock.
func Add(ctx context.Context, tx pgx.Tx, event proto.Message) error {
	if _, err := events.EnsureEventID(event); err != nil {
		return err
	}
	msg, err := events.NewMsg(event)
	if err != nil {
		return err
	}
	id := uuid.MustParse(msg.Header.Get(events.HeaderMsgID))
	if _, err := tx.Exec(ctx,
		"INSERT INTO outbox (id, subject, payload) VALUES ($1, $2, $3)",
		id, msg.Subject, msg.Data,
	); err != nil {
		return fmt.Errorf("outbox: add %s: %w", msg.Subject, err)
	}
	return nil
}
