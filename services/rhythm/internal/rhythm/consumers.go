package rhythm

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	"github.com/SpencerPergande/momentum/pkg/events"
)

// ServiceName names rhythm's durable consumers (rhythm-<Event>).
const ServiceName = "rhythm"

// Subscribe starts rhythm's consumers of identity's events. They stop when
// ctx is cancelled.
func (s *Service) Subscribe(ctx context.Context, js jetstream.JetStream) error {
	opts := events.SubscribeOptions{Logger: s.log}
	if _, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, &identityv1.UserCreated{}), s.HandleUserCreated, opts); err != nil {
		return err
	}
	if _, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, &identityv1.UserUpdated{}), s.HandleUserUpdated, opts); err != nil {
		return err
	}
	if _, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, &identityv1.UserDeleted{}), s.HandleUserDeleted, opts); err != nil {
		return err
	}
	return nil
}

func occurred(ts *timestamppb.Timestamp) time.Time {
	if ts == nil {
		return time.Unix(0, 0).UTC()
	}
	return ts.AsTime()
}

// upsertUser stores a user's name, photo and time zone, unless the account
// is deleted or a newer event was already applied (the three events arrive
// on separate consumers, so their order is not fixed).
func upsertUser(ctx context.Context, tx pgx.Tx, id, name, avatar, tz string, at time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO users (id, name, avatar_url, timezone, updated_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, avatar_url = EXCLUDED.avatar_url,
			timezone = EXCLUDED.timezone, updated_at = EXCLUDED.updated_at
		WHERE NOT users.deleted AND users.updated_at <= EXCLUDED.updated_at`, id, name, avatar, tz, at)
	if err != nil {
		return fmt.Errorf("upsert user: %w", err)
	}
	return nil
}

// HandleUserCreated stores a new user.
func (s *Service) HandleUserCreated(ctx context.Context, e *identityv1.UserCreated) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		return upsertUser(ctx, tx, e.GetUserId(), e.GetName(), e.GetAvatarUrl(), e.GetTimezone(), occurred(e.GetOccurredAt()))
	})
}

// HandleUserUpdated stores a user's new name, photo or time zone.
func (s *Service) HandleUserUpdated(ctx context.Context, e *identityv1.UserUpdated) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		return upsertUser(ctx, tx, e.GetUserId(), e.GetName(), e.GetAvatarUrl(), e.GetTimezone(), occurred(e.GetOccurredAt()))
	})
}

// HandleUserDeleted forgets the user's name and photo, runs the leave logic
// for every shared rhythm they are in, and removes their personal rhythms.
func (s *Service) HandleUserDeleted(ctx context.Context, e *identityv1.UserDeleted) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		uid := e.GetUserId()
		// The time zone is kept: the leave logic needs the member's local day.
		var loc *time.Location
		var tz string
		err := tx.QueryRow(ctx, "SELECT timezone FROM users WHERE id = $1", uid).Scan(&tz)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		loc = location(tz)
		if _, err := tx.Exec(ctx, `INSERT INTO users (id, deleted, updated_at) VALUES ($1, true, $2)
			ON CONFLICT (id) DO UPDATE SET name = '', avatar_url = '', deleted = true,
				updated_at = greatest(users.updated_at, EXCLUDED.updated_at)`, uid, occurred(e.GetOccurredAt())); err != nil {
			return fmt.Errorf("mark user deleted: %w", err)
		}

		// Lock in ID order so concurrent handlers cannot deadlock.
		rows, err := tx.Query(ctx, `SELECT r.id::text, r.kind FROM rhythms r
			JOIN members m ON m.rhythm_id = r.id AND m.user_id = $1 AND m.left_at IS NULL
			ORDER BY r.id`, uid)
		if err != nil {
			return err
		}
		type item struct {
			ID   string
			Kind int16
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
		if err != nil {
			return err
		}
		// Shared rhythms first, so their links are dropped by MemberLeft
		// before the personal rhythms go.
		for _, it := range items {
			if rhythmv1.RhythmKind(it.Kind) == rhythmv1.RhythmKind_RHYTHM_KIND_SHARED {
				if err := s.leaveShared(ctx, tx, it.ID, uid, loc); err != nil {
					return err
				}
			}
		}
		for _, it := range items {
			if rhythmv1.RhythmKind(it.Kind) == rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL {
				if _, err := tx.Exec(ctx, "SELECT 1 FROM rhythms WHERE id = $1 FOR UPDATE", it.ID); err != nil {
					return err
				}
				if err := s.removePersonal(ctx, tx, it.ID, uid); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM requests WHERE user_id = $1", uid); err != nil {
			return err
		}
		return nil
	})
}

// leaveShared is the LeaveRhythm logic: the membership ends, the member's
// link is dropped, the tempo opens if they were the starter, and the
// rhythm ends if they were the last current member. It publishes
// MemberLeft, then RhythmEnded when the rhythm ends. loc is the member's
// time zone, for the rhythm's last local day.
func (s *Service) leaveShared(ctx context.Context, tx pgx.Tx, rhythmID, userID string, loc *time.Location) error {
	r, err := loadRhythm(ctx, tx, rhythmID, true)
	if err != nil {
		return err
	}
	now := s.now()
	tag, err := tx.Exec(ctx, "UPDATE members SET left_at = $3 WHERE rhythm_id = $1 AND user_id = $2 AND left_at IS NULL", rhythmID, userID, now)
	if err != nil {
		return fmt.Errorf("end membership: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	var unlinked string
	err = tx.QueryRow(ctx, `DELETE FROM links WHERE shared_rhythm_id = $1 AND user_id = $2
		RETURNING personal_rhythm_id::text`, rhythmID, userID).Scan(&unlinked)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("drop link: %w", err)
	}
	wasStarter := r.StarterUserID != nil && *r.StarterUserID == userID
	if wasStarter {
		if _, err := tx.Exec(ctx, `UPDATE rhythms SET starter_user_id = NULL, owner_state = $2,
			previous_starter_user_id = $3, owner_changed_at = $4 WHERE id = $1`,
			rhythmID, int16(rhythmv1.TempoOwnerState_TEMPO_OWNER_STATE_OPEN), userID, now); err != nil {
			return fmt.Errorf("open tempo: %w", err)
		}
	}
	if err := addEvent(ctx, tx, &rhythmv1.MemberLeft{
		OccurredAt:               timestamppb.New(now),
		RhythmId:                 rhythmID,
		UserId:                   userID,
		WasStarter:               wasStarter,
		UnlinkedPersonalRhythmId: unlinked,
	}); err != nil {
		return err
	}

	if r.State != rhythmv1.RhythmState_RHYTHM_STATE_ACTIVE {
		return nil
	}
	var current int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM members WHERE rhythm_id = $1 AND left_at IS NULL", rhythmID).Scan(&current); err != nil {
		return err
	}
	if current > 0 {
		return nil
	}
	endedOn := localDate(now, loc)
	if _, err := tx.Exec(ctx, "UPDATE rhythms SET state = $2, ended_on = $3 WHERE id = $1", rhythmID,
		int16(rhythmv1.RhythmState_RHYTHM_STATE_ENDED),
		time.Date(int(endedOn.Year), time.Month(endedOn.Month), int(endedOn.Day), 0, 0, 0, 0, time.UTC)); err != nil {
		return fmt.Errorf("end rhythm: %w", err)
	}
	rows, err := tx.Query(ctx, "SELECT user_id::text FROM members WHERE rhythm_id = $1 ORDER BY joined_at, user_id", rhythmID)
	if err != nil {
		return err
	}
	everyone, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	return addEvent(ctx, tx, &rhythmv1.RhythmEnded{
		OccurredAt:    timestamppb.New(now),
		RhythmId:      rhythmID,
		EndedOn:       endedOn,
		Reason:        rhythmv1.RhythmEndReason_RHYTHM_END_REASON_LAST_MEMBER_LEFT,
		MemberUserIds: everyone,
	})
}
