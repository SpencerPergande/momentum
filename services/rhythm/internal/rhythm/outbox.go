package rhythm

import (
	"context"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	"github.com/SpencerPergande/momentum/pkg/outbox"
)

// addEvent writes event to the outbox in tx. pkg/outbox publishes the
// events of one transaction in the order of these calls, so RhythmCreated
// goes out before the starter's MemberJoined, and MemberLeft before
// RhythmEnded.
func addEvent(ctx context.Context, tx pgx.Tx, event proto.Message) error {
	return outbox.Add(ctx, tx, event)
}
