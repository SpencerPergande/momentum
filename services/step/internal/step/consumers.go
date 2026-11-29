package step

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	"github.com/SpencerPergande/momentum/pkg/events"
	"github.com/SpencerPergande/momentum/pkg/momentumcalc"
)

// ServiceName names step's durable consumers (step-<Event>).
const ServiceName = "step"

// Subscribe starts step's consumers of identity's and rhythm's events. They
// stop when ctx is cancelled. Each event type has its own consumer, so the
// events arrive in any order: a handler that needs data that has not
// arrived returns an error and gets the event again later.
func (s *Service) Subscribe(ctx context.Context, js jetstream.JetStream) error {
	opts := events.SubscribeOptions{Logger: s.log}
	subs := []func() error{
		func() error {
			_, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, &identityv1.UserCreated{}), s.HandleUserCreated, opts)
			return err
		},
		func() error {
			_, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, &identityv1.UserUpdated{}), s.HandleUserUpdated, opts)
			return err
		},
		func() error {
			_, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, &identityv1.UserDeleted{}), s.HandleUserDeleted, opts)
			return err
		},
		func() error {
			_, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, &rhythmv1.RhythmCreated{}), s.HandleRhythmCreated, opts)
			return err
		},
		func() error {
			_, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, &rhythmv1.TempoChanged{}), s.HandleTempoChanged, opts)
			return err
		},
		func() error {
			_, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, &rhythmv1.MemberJoined{}), s.HandleMemberJoined, opts)
			return err
		},
		func() error {
			_, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, &rhythmv1.RhythmRemoved{}), s.HandleRhythmRemoved, opts)
			return err
		},
		func() error {
			_, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, &rhythmv1.RhythmEnded{}), s.HandleRhythmEnded, opts)
			return err
		},
	}
	for _, sub := range subs {
		if err := sub(); err != nil {
			return err
		}
	}
	return nil
}

func occurred(ts *timestamppb.Timestamp) time.Time {
	if ts == nil {
		return time.Unix(0, 0).UTC()
	}
	return ts.AsTime().Truncate(time.Microsecond)
}

// upsertUser stores a user's time zone, unless the account is deleted or a
// newer event was already applied (the events arrive on separate
// consumers, so their order is not fixed).
func upsertUser(ctx context.Context, tx pgx.Tx, id, tz string, at time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO users (id, timezone, updated_at) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET timezone = EXCLUDED.timezone, updated_at = EXCLUDED.updated_at
		WHERE NOT users.deleted AND users.updated_at <= EXCLUDED.updated_at`, id, tz, at)
	if err != nil {
		return fmt.Errorf("upsert user: %w", err)
	}
	return nil
}

// HandleUserCreated stores a new user's time zone.
func (s *Service) HandleUserCreated(ctx context.Context, e *identityv1.UserCreated) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		return upsertUser(ctx, tx, e.GetUserId(), e.GetTimezone(), occurred(e.GetOccurredAt()))
	})
}

// HandleUserUpdated stores a user's new time zone.
func (s *Service) HandleUserUpdated(ctx context.Context, e *identityv1.UserUpdated) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		return upsertUser(ctx, tx, e.GetUserId(), e.GetTimezone(), occurred(e.GetOccurredAt()))
	})
}

// HandleUserDeleted deletes the user's steps and rest days. The user row
// stays as a tombstone, so a later UserUpdated or a late RhythmCreated does
// not bring the user back.
func (s *Service) HandleUserDeleted(ctx context.Context, e *identityv1.UserDeleted) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		uid := e.GetUserId()
		if _, err := tx.Exec(ctx, `INSERT INTO users (id, deleted, updated_at) VALUES ($1, true, $2)
			ON CONFLICT (id) DO UPDATE SET deleted = true, updated_at = greatest(users.updated_at, EXCLUDED.updated_at)`,
			uid, occurred(e.GetOccurredAt())); err != nil {
			return fmt.Errorf("mark user deleted: %w", err)
		}
		for _, q := range []string{
			"DELETE FROM steps WHERE user_id = $1", // step_counts go with them
			"DELETE FROM rest_days WHERE user_id = $1",
			"DELETE FROM members WHERE user_id = $1",
			"DELETE FROM links WHERE user_id = $1",
			"DELETE FROM requests WHERE user_id = $1",
		} {
			if _, err := tx.Exec(ctx, q, uid); err != nil {
				return fmt.Errorf("delete user data: %w", err)
			}
		}
		return nil
	})
}

// userZone reads a user's stored time zone. It returns an error when the
// user's events have not arrived yet, so the caller's event is redelivered.
// deleted is true for a deleted account.
func userZone(ctx context.Context, tx pgx.Tx, id string) (loc *time.Location, deleted bool, err error) {
	var tz string
	err = tx.QueryRow(ctx, "SELECT timezone, deleted FROM users WHERE id = $1", id).Scan(&tz, &deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, fmt.Errorf("user %s has not arrived yet", id)
	}
	if err != nil {
		return nil, false, err
	}
	return location(tz), deleted, nil
}

func addTempo(ctx context.Context, tx pgx.Tx, rhythmID string, at time.Time, seq uint64, tempo *rhythmv1.Tempo) error {
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(tempo)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO rhythm_tempos (rhythm_id, from_at, seq, tempo) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, rhythmID, at, int64(seq), b)
	if err != nil {
		return fmt.Errorf("store tempo: %w", err)
	}
	return nil
}

// HandleRhythmCreated stores the rhythm, its first tempo and, for a
// personal rhythm, the owner's membership with their first day. A shared
// rhythm's starter gets a membership from MemberJoined.
func (s *Service) HandleRhythmCreated(ctx context.Context, e *rhythmv1.RhythmCreated) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		at := occurred(e.GetOccurredAt())
		personal := e.GetKind() == rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL
		var loc *time.Location
		var deleted bool
		if personal {
			var err error
			if loc, deleted, err = userZone(ctx, tx, e.GetCreatedBy()); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO rhythms (id, kind, created_by, created_at) VALUES ($1, $2, $3, $4)
			ON CONFLICT (id) DO NOTHING`, e.GetRhythmId(), int16(e.GetKind()), e.GetCreatedBy(), at); err != nil {
			return fmt.Errorf("store rhythm: %w", err)
		}
		if err := addTempo(ctx, tx, e.GetRhythmId(), at, events.Seq(ctx), e.GetTempo()); err != nil {
			return err
		}
		if personal && !deleted {
			return addMember(ctx, tx, e.GetRhythmId(), e.GetCreatedBy(), at, loc, nil)
		}
		return nil
	})
}

// addMember stores a membership whose first day is the local date of at in
// loc.
func addMember(ctx context.Context, tx pgx.Tx, rhythmID, userID string, at time.Time, loc *time.Location, sharing *rhythmv1.Sharing) error {
	first := momentumcalc.DateOf(at, loc)
	_, err := tx.Exec(ctx, `INSERT INTO members (rhythm_id, user_id, first_day, joined_at, share_picks, share_voice)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (rhythm_id, user_id) DO UPDATE SET left_at = NULL, share_picks = EXCLUDED.share_picks,
			share_voice = EXCLUDED.share_voice`,
		rhythmID, userID, sqlDate(first), at, sharing.GetSharePicks(), sharing.GetShareVoice())
	if err != nil {
		return fmt.Errorf("store member: %w", err)
	}
	return nil
}

// rhythmExists returns an error until RhythmCreated has been handled.
func rhythmExists(ctx context.Context, tx pgx.Tx, id string) error {
	var one int
	err := tx.QueryRow(ctx, "SELECT 1 FROM rhythms WHERE id = $1", id).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("rhythm %s has not arrived yet", id)
	}
	return err
}

// HandleTempoChanged adds a version to the rhythm's tempo history.
func (s *Service) HandleTempoChanged(ctx context.Context, e *rhythmv1.TempoChanged) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		if err := rhythmExists(ctx, tx, e.GetRhythmId()); err != nil {
			return err
		}
		return addTempo(ctx, tx, e.GetRhythmId(), occurred(e.GetOccurredAt()), events.Seq(ctx), e.GetTempo())
	})
}

// HandleMemberJoined stores a membership with the person's first day, and
// the link to their personal rhythm if there is one.
func (s *Service) HandleMemberJoined(ctx context.Context, e *rhythmv1.MemberJoined) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		if err := rhythmExists(ctx, tx, e.GetRhythmId()); err != nil {
			return err
		}
		loc, deleted, err := userZone(ctx, tx, e.GetUserId())
		if err != nil || deleted {
			return err
		}
		if err := addMember(ctx, tx, e.GetRhythmId(), e.GetUserId(), occurred(e.GetOccurredAt()), loc, e.GetSharing()); err != nil {
			return err
		}
		if link := e.GetLinkedPersonalRhythmId(); link != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO links (personal_rhythm_id, shared_rhythm_id, user_id) VALUES ($1, $2, $3)
				ON CONFLICT DO NOTHING`, link, e.GetRhythmId(), e.GetUserId()); err != nil {
				return fmt.Errorf("store link: %w", err)
			}
		}
		return nil
	})
}

// HandleRhythmRemoved refuses further steps in the rhythm and deletes the
// steps and rest days left with no rhythm. A step that also counts in a
// shared rhythm stays, and its rhythm becomes that shared rhythm.
func (s *Service) HandleRhythmRemoved(ctx context.Context, e *rhythmv1.RhythmRemoved) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		id := e.GetRhythmId()
		if err := rhythmExists(ctx, tx, id); err != nil {
			return err
		}
		stmts := []string{
			"UPDATE rhythms SET removed = true WHERE id = $1",
			"DELETE FROM step_counts WHERE rhythm_id = $1",
			"DELETE FROM links WHERE personal_rhythm_id = $1",
			"DELETE FROM rest_days WHERE rhythm_id = $1",
			"DELETE FROM members WHERE rhythm_id = $1",
		}
		for _, q := range stmts {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				return fmt.Errorf("remove rhythm data: %w", err)
			}
		}
		// Steps that counted only here are gone; the others move to a
		// rhythm they still count in.
		if _, err := tx.Exec(ctx, `UPDATE steps s SET rhythm_id = (
				SELECT c.rhythm_id FROM step_counts c WHERE c.step_id = s.id ORDER BY c.rhythm_id LIMIT 1)
			WHERE s.rhythm_id = $1 AND EXISTS (SELECT 1 FROM step_counts c WHERE c.step_id = s.id)`, id); err != nil {
			return fmt.Errorf("move steps: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM steps s WHERE s.rhythm_id = $1
			AND NOT EXISTS (SELECT 1 FROM step_counts c WHERE c.step_id = s.id)`, id); err != nil {
			return fmt.Errorf("delete steps: %w", err)
		}
		return nil
	})
}

// HandleRhythmEnded makes the rhythm refuse new steps.
func (s *Service) HandleRhythmEnded(ctx context.Context, e *rhythmv1.RhythmEnded) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		if err := rhythmExists(ctx, tx, e.GetRhythmId()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE rhythms SET ended = true WHERE id = $1", e.GetRhythmId())
		return err
	})
}
