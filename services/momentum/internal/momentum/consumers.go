package momentum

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
	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
	"github.com/SpencerPergande/momentum/pkg/events"
	calc "github.com/SpencerPergande/momentum/pkg/momentumcalc"
)

// ServiceName names momentum's durable consumers (momentum-<Event>).
const ServiceName = "momentum"

// stepEvents are the events that feed a day's steps and rest days. The day
// close waits until their consumers have no pending messages.
var stepEvents = []proto.Message{
	&stepv1.StepTaken{}, &stepv1.StepUpdated{}, &stepv1.StepRemoved{},
	&stepv1.RestDayTaken{}, &stepv1.RestDayCancelled{},
}

// allEvents are the events momentum consumes, one durable consumer each.
var allEvents = append([]proto.Message{
	&identityv1.UserCreated{}, &identityv1.UserUpdated{}, &identityv1.UserDeleted{},
	&rhythmv1.RhythmCreated{}, &rhythmv1.TempoChanged{}, &rhythmv1.MemberJoined{}, &rhythmv1.MemberLeft{},
	&rhythmv1.RhythmRemoved{}, &rhythmv1.RhythmEnded{},
}, stepEvents...)

// Subscribe starts momentum's consumers. They stop when ctx is cancelled.
func (s *Service) Subscribe(ctx context.Context, js jetstream.JetStream) error {
	s.js = js
	opts := events.SubscribeOptions{Logger: s.log}
	subs := []func() error{
		sub(ctx, js, opts, &identityv1.UserCreated{}, s.HandleUserCreated),
		sub(ctx, js, opts, &identityv1.UserUpdated{}, s.HandleUserUpdated),
		sub(ctx, js, opts, &identityv1.UserDeleted{}, s.HandleUserDeleted),
		sub(ctx, js, opts, &rhythmv1.RhythmCreated{}, s.HandleRhythmCreated),
		sub(ctx, js, opts, &rhythmv1.TempoChanged{}, s.HandleTempoChanged),
		sub(ctx, js, opts, &rhythmv1.MemberJoined{}, s.HandleMemberJoined),
		sub(ctx, js, opts, &rhythmv1.MemberLeft{}, s.HandleMemberLeft),
		sub(ctx, js, opts, &rhythmv1.RhythmRemoved{}, s.HandleRhythmRemoved),
		sub(ctx, js, opts, &rhythmv1.RhythmEnded{}, s.HandleRhythmEnded),
		sub(ctx, js, opts, &stepv1.StepTaken{}, s.HandleStepTaken),
		sub(ctx, js, opts, &stepv1.StepUpdated{}, s.HandleStepUpdated),
		sub(ctx, js, opts, &stepv1.StepRemoved{}, s.HandleStepRemoved),
		sub(ctx, js, opts, &stepv1.RestDayTaken{}, s.HandleRestDayTaken),
		sub(ctx, js, opts, &stepv1.RestDayCancelled{}, s.HandleRestDayCancelled),
	}
	for _, f := range subs {
		if err := f(); err != nil {
			return err
		}
	}
	return nil
}

func sub[T proto.Message](ctx context.Context, js jetstream.JetStream, opts events.SubscribeOptions, zero T, h events.Handler[T]) func() error {
	return func() error {
		_, err := events.Subscribe(ctx, js, events.ConsumerName(ServiceName, zero), h, opts)
		return err
	}
}

// busyConsumers lists the consumers that still have messages waiting or out
// for delivery, with their counts ("momentum-StepTaken: 2 pending, 0 in
// flight"). A late event of any type can change a close, so the day close
// waits for all of them. Without NATS (unit tests) nothing is busy.
func (s *Service) busyConsumers(ctx context.Context) ([]string, error) {
	if s.js == nil {
		return nil, nil
	}
	var busy []string
	for _, e := range allEvents {
		name := events.ConsumerName(ServiceName, e)
		cons, err := s.js.Consumer(ctx, events.StreamName, name)
		if err != nil {
			return nil, fmt.Errorf("look up consumer: %w", err)
		}
		info, err := cons.Info(ctx)
		if err != nil {
			return nil, fmt.Errorf("consumer info: %w", err)
		}
		if info.NumPending > 0 || info.NumAckPending > 0 {
			busy = append(busy, fmt.Sprintf("%s: %d pending, %d in flight", name, info.NumPending, info.NumAckPending))
		}
	}
	return busy, nil
}

func occurred(ts *timestamppb.Timestamp) time.Time {
	if ts == nil {
		return time.Unix(0, 0).UTC()
	}
	return ts.AsTime().Truncate(time.Microsecond)
}

func userDeleted(ctx context.Context, tx pgx.Tx, userID string) (bool, error) {
	var deleted bool
	err := tx.QueryRow(ctx, "SELECT deleted FROM users WHERE id = $1", userID).Scan(&deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return deleted, err
}

// --- identity ---

// upsertUser stores a user's time zone, unless the account is deleted or a
// newer event was already applied (the events are on separate consumers).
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

// HandleUserDeleted deletes everything held for the user. The user row stays
// as a tombstone, so events that arrive later do not bring data back.
func (s *Service) HandleUserDeleted(ctx context.Context, e *identityv1.UserDeleted) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		uid := e.GetUserId()
		if _, err := tx.Exec(ctx, `INSERT INTO users (id, deleted, updated_at) VALUES ($1, true, $2)
			ON CONFLICT (id) DO UPDATE SET timezone = '', deleted = true,
				updated_at = greatest(users.updated_at, EXCLUDED.updated_at)`, uid, occurred(e.GetOccurredAt())); err != nil {
			return fmt.Errorf("mark user deleted: %w", err)
		}
		for _, q := range []string{
			"DELETE FROM steps WHERE user_id = $1", // step_counts follow
			"DELETE FROM step_counts WHERE user_id = $1",
			"DELETE FROM rest_days WHERE user_id = $1",
			"DELETE FROM closed_days WHERE user_id = $1",
			"DELETE FROM members WHERE user_id = $1",
		} {
			if _, err := tx.Exec(ctx, q, uid); err != nil {
				return fmt.Errorf("delete user data: %w", err)
			}
		}
		return nil
	})
}

// --- rhythm ---

func addTempo(ctx context.Context, tx pgx.Tx, eventID, rhythmID string, at time.Time, t *rhythmv1.Tempo) error {
	seq := int64(events.Seq(ctx))
	raw, err := proto.Marshal(t)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO tempo_versions (event_id, rhythm_id, from_at, tempo, seq) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT DO NOTHING`, eventID, rhythmID, at, raw, seq)
	if err != nil {
		return fmt.Errorf("add tempo version: %w", err)
	}
	return nil
}

func addMember(ctx context.Context, tx pgx.Tx, rhythmID, userID string, at time.Time) error {
	var tz string
	var deleted bool
	err := tx.QueryRow(ctx, "SELECT timezone, deleted FROM users WHERE id = $1", userID).Scan(&tz, &deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("user %s has not arrived yet", userID)
	}
	if err != nil {
		return err
	}
	if deleted {
		return nil
	}
	// The first day is fixed here, in the zone the user has now.
	first := calc.DateOf(at, location(tz))
	_, err = tx.Exec(ctx, `INSERT INTO members (rhythm_id, user_id, joined_at, first_day) VALUES ($1, $2, $3, $4)
		ON CONFLICT (rhythm_id, user_id) DO UPDATE SET joined_at = EXCLUDED.joined_at,
			first_day = EXCLUDED.first_day, left_at = NULL
		WHERE members.left_at IS NOT NULL`, rhythmID, userID, at, sqlDate(first))
	if err != nil {
		return fmt.Errorf("add member: %w", err)
	}
	return nil
}

// HandleRhythmCreated stores the rhythm, its first tempo and, for a personal
// rhythm, its owner.
func (s *Service) HandleRhythmCreated(ctx context.Context, e *rhythmv1.RhythmCreated) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		at := occurred(e.GetOccurredAt())
		if _, err := tx.Exec(ctx, `INSERT INTO rhythms (id, kind, created_by, created_at) VALUES ($1, $2, $3, $4)
			ON CONFLICT (id) DO UPDATE SET kind = EXCLUDED.kind, created_by = EXCLUDED.created_by,
				created_at = EXCLUDED.created_at`,
			e.GetRhythmId(), int16(e.GetKind()), e.GetCreatedBy(), at); err != nil {
			return fmt.Errorf("add rhythm: %w", err)
		}
		if err := addTempo(ctx, tx, e.GetEventId(), e.GetRhythmId(), at, e.GetTempo()); err != nil {
			return err
		}
		if e.GetKind() == rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL {
			return addMember(ctx, tx, e.GetRhythmId(), e.GetCreatedBy(), at)
		}
		return nil
	})
}

// HandleTempoChanged adds a tempo version from the event's time.
func (s *Service) HandleTempoChanged(ctx context.Context, e *rhythmv1.TempoChanged) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		return addTempo(ctx, tx, e.GetEventId(), e.GetRhythmId(), occurred(e.GetOccurredAt()), e.GetTempo())
	})
}

// HandleMemberJoined adds a member. It fails until RhythmCreated has
// arrived, so the delivery is retried.
func (s *Service) HandleMemberJoined(ctx context.Context, e *rhythmv1.MemberJoined) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		var kind int16
		err := tx.QueryRow(ctx, "SELECT kind FROM rhythms WHERE id = $1", e.GetRhythmId()).Scan(&kind)
		if errors.Is(err, pgx.ErrNoRows) || kind == 0 {
			return fmt.Errorf("rhythm %s is not known yet", e.GetRhythmId())
		}
		if err != nil {
			return err
		}
		return addMember(ctx, tx, e.GetRhythmId(), e.GetUserId(), occurred(e.GetOccurredAt()))
	})
}

// HandleMemberLeft ends a membership. It fails until the member's
// MemberJoined has arrived, unless the account is deleted.
func (s *Service) HandleMemberLeft(ctx context.Context, e *rhythmv1.MemberLeft) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		if gone, err := userDeleted(ctx, tx, e.GetUserId()); err != nil || gone {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE members SET left_at = $3
			WHERE rhythm_id = $1 AND user_id = $2 AND left_at IS NULL`, e.GetRhythmId(), e.GetUserId(), occurred(e.GetOccurredAt()))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var n int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM members WHERE rhythm_id = $1 AND user_id = $2", e.GetRhythmId(), e.GetUserId()).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("member %s of %s is not known yet", e.GetUserId(), e.GetRhythmId())
			}
		}
		return nil
	})
}

// HandleRhythmRemoved drops the rhythm's tile and its closed days. The
// rhythm row stays as a tombstone.
func (s *Service) HandleRhythmRemoved(ctx context.Context, e *rhythmv1.RhythmRemoved) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		id := e.GetRhythmId()
		if _, err := tx.Exec(ctx, `INSERT INTO rhythms (id, removed) VALUES ($1, true)
			ON CONFLICT (id) DO UPDATE SET removed = true`, id); err != nil {
			return fmt.Errorf("remove rhythm: %w", err)
		}
		for _, q := range []string{
			"DELETE FROM closed_days WHERE rhythm_id = $1",
			"DELETE FROM step_counts WHERE rhythm_id = $1",
			"DELETE FROM rest_days WHERE rhythm_id = $1",
		} {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				return fmt.Errorf("remove rhythm data: %w", err)
			}
		}
		return nil
	})
}

// HandleRhythmEnded records the rhythm's last day. Days after it never
// close.
func (s *Service) HandleRhythmEnded(ctx context.Context, e *rhythmv1.RhythmEnded) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO rhythms (id, ended_on) VALUES ($1, $2)
			ON CONFLICT (id) DO UPDATE SET ended_on = EXCLUDED.ended_on`,
			e.GetRhythmId(), sqlDate(calc.FromProtoDate(e.GetEndedOn())))
		return err
	})
}

// --- step ---

// stepState is the state a StepTaken or StepUpdated carries.
type stepState struct {
	id, userID, rhythmID string
	at                   time.Time
	taken                bool
	date                 calc.Date
	amount               *float64
	chosen               stepv1.StepSize
	counts               []*stepv1.StepCount
}

// applyStep stores a step, unless it was removed or a newer state is already
// stored (the step events are on separate consumers).
func (s *Service) applyStep(ctx context.Context, tx pgx.Tx, st stepState) error {
	if gone, err := userDeleted(ctx, tx, st.userID); err != nil || gone {
		return err
	}
	seq := int64(events.Seq(ctx))
	if _, err := tx.Exec(ctx, `INSERT INTO steps (step_id, user_id, updated_at) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, st.id, st.userID, st.at); err != nil {
		return fmt.Errorf("add step: %w", err)
	}
	if st.taken {
		if _, err := tx.Exec(ctx, "UPDATE steps SET taken_at = $2 WHERE step_id = $1 AND NOT removed", st.id, st.at); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, "UPDATE steps SET updated_at = $2, seq = $3 WHERE step_id = $1 AND NOT removed AND seq < $3", st.id, st.at, seq)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, "DELETE FROM step_counts WHERE step_id = $1", st.id); err != nil {
		return err
	}
	counts := st.counts
	if len(counts) == 0 {
		counts = []*stepv1.StepCount{{RhythmId: st.rhythmID, Size: st.chosen}}
	}
	for _, c := range counts {
		size := c.GetSize()
		if size == stepv1.StepSize_STEP_SIZE_UNSPECIFIED {
			size = st.chosen
		}
		if _, err := tx.Exec(ctx, `INSERT INTO step_counts (step_id, rhythm_id, user_id, local_date, amount, size)
			VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`,
			st.id, c.GetRhythmId(), st.userID, sqlDate(st.date), st.amount, int16(size)); err != nil {
			return fmt.Errorf("add step count: %w", err)
		}
		if err := s.warnIfClosed(ctx, tx, st.userID, c.GetRhythmId(), st.date); err != nil {
			return err
		}
	}
	return nil
}

// HandleStepTaken stores a new step.
func (s *Service) HandleStepTaken(ctx context.Context, e *stepv1.StepTaken) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		return s.applyStep(ctx, tx, stepState{
			id: e.GetStepId(), userID: e.GetUserId(), rhythmID: e.GetRhythmId(), at: occurred(e.GetOccurredAt()), taken: true,
			date: calc.FromProtoDate(e.GetLocalDate()), amount: e.Amount, chosen: e.GetChosenSize(), counts: e.GetCounts(),
		})
	})
}

// HandleStepUpdated replaces a step's state.
func (s *Service) HandleStepUpdated(ctx context.Context, e *stepv1.StepUpdated) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		return s.applyStep(ctx, tx, stepState{
			id: e.GetStepId(), userID: e.GetUserId(), rhythmID: e.GetRhythmId(), at: occurred(e.GetOccurredAt()),
			date: calc.FromProtoDate(e.GetLocalDate()), amount: e.Amount, chosen: e.GetChosenSize(), counts: e.GetCounts(),
		})
	})
}

// HandleStepRemoved deletes a step and keeps a tombstone.
func (s *Service) HandleStepRemoved(ctx context.Context, e *stepv1.StepRemoved) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		if gone, err := userDeleted(ctx, tx, e.GetUserId()); err != nil || gone {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO steps (step_id, user_id, removed, updated_at) VALUES ($1, $2, true, $3)
			ON CONFLICT (step_id) DO UPDATE SET removed = true`, e.GetStepId(), e.GetUserId(), occurred(e.GetOccurredAt())); err != nil {
			return fmt.Errorf("remove step: %w", err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM step_counts WHERE step_id = $1", e.GetStepId()); err != nil {
			return err
		}
		for _, r := range e.GetRhythmIds() {
			if err := s.warnIfClosed(ctx, tx, e.GetUserId(), r, calc.FromProtoDate(e.GetLocalDate())); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) setRest(ctx context.Context, tx pgx.Tx, userID, rhythmID string, date calc.Date, active bool, at time.Time) error {
	if gone, err := userDeleted(ctx, tx, userID); err != nil || gone {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO rest_days (user_id, rhythm_id, local_date, active, updated_at, seq) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id, rhythm_id, local_date) DO UPDATE SET active = EXCLUDED.active,
			updated_at = EXCLUDED.updated_at, seq = EXCLUDED.seq
		WHERE rest_days.seq < EXCLUDED.seq`, userID, rhythmID, sqlDate(date), active, at, int64(events.Seq(ctx)))
	if err != nil {
		return fmt.Errorf("set rest day: %w", err)
	}
	return s.warnIfClosed(ctx, tx, userID, rhythmID, date)
}

// warnIfClosed logs a step or rest-day event for a day that has already
// closed. The closed day does not change.
func (s *Service) warnIfClosed(ctx context.Context, tx pgx.Tx, userID, rhythmID string, date calc.Date) error {
	var one int
	err := tx.QueryRow(ctx, `SELECT 1 FROM closed_days WHERE user_id = $1 AND rhythm_id = $2 AND local_date = $3`,
		userID, rhythmID, sqlDate(date)).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	s.log.Warn("event for a day that is already closed; the closed day is unchanged",
		"user_id", userID, "rhythm_id", rhythmID, "local_date", date.String())
	return nil
}

// HandleRestDayTaken freezes a day.
func (s *Service) HandleRestDayTaken(ctx context.Context, e *stepv1.RestDayTaken) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		return s.setRest(ctx, tx, e.GetUserId(), e.GetRhythmId(), calc.FromProtoDate(e.GetLocalDate()), true, occurred(e.GetOccurredAt()))
	})
}

// HandleRestDayCancelled unfreezes a day.
func (s *Service) HandleRestDayCancelled(ctx context.Context, e *stepv1.RestDayCancelled) error {
	return events.OnceTx(ctx, s.pool, e, func(tx pgx.Tx) error {
		return s.setRest(ctx, tx, e.GetUserId(), e.GetRhythmId(), calc.FromProtoDate(e.GetLocalDate()), false, occurred(e.GetOccurredAt()))
	})
}
