package rhythm

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	"github.com/SpencerPergande/momentum/pkg/events"
	"github.com/SpencerPergande/momentum/pkg/outbox"
)

// addEvent writes event to the outbox in tx, in the order of the calls.
//
// outbox rows default created_at to now(), the transaction's start time,
// and the publisher sends rows ordered by (created_at, id). Two events of
// one transaction would then go out in random (UUID) order, but consumers
// need RhythmCreated before the starter's MemberJoined, and MemberLeft
// before RhythmEnded. So each row's created_at is set to the statement's
// wall-clock time, which increases call by call.
func addEvent(ctx context.Context, tx pgx.Tx, event proto.Message) error {
	if err := outbox.Add(ctx, tx, event); err != nil {
		return err
	}
	id, err := events.EventID(event)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE outbox SET created_at = clock_timestamp() WHERE id = $1", id); err != nil {
		return fmt.Errorf("order outbox event: %w", err)
	}
	return nil
}
