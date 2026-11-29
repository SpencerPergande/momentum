package momentum

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	momentumv1 "github.com/SpencerPergande/momentum/gen/go/momentum/momentum/v1"
	"github.com/SpencerPergande/momentum/pkg/devmode"
	calc "github.com/SpencerPergande/momentum/pkg/momentumcalc"
	"github.com/SpencerPergande/momentum/pkg/outbox"
)

// CloseInterval is how often the day close runs. It also runs on each dev
// clock change.
const CloseInterval = time.Minute

// retryDelay is how soon the close tries again when the step consumers were
// still busy.
const retryDelay = time.Second

// RunCloser runs the day close until ctx is cancelled: at once, then every
// minute, and on each dev clock change.
func (s *Service) RunCloser(ctx context.Context) {
	kick := make(chan struct{}, 1)
	devmode.OnChange(s.clock, func(time.Time) {
		select {
		case kick <- struct{}{}:
		default:
		}
	})
	tick := time.NewTicker(CloseInterval)
	defer tick.Stop()
	retry := time.NewTimer(0)
	defer retry.Stop()
	// The first run happens when the zero-length timer fires.
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-kick:
		case <-retry.C:
		}
		busy, err := s.CloseDue(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Error("day close failed", "error", err)
		}
		if busy || err != nil {
			retry.Reset(retryDelay)
		}
	}
}

// CloseDue closes every day that is due. busy is true when it did nothing
// because the step consumers still have messages to handle: the caller tries
// again soon. A closed day never changes, so running it twice is safe.
func (s *Service) CloseDue(ctx context.Context) (busy bool, err error) {
	busyList, err := s.busyConsumers(ctx)
	if err != nil {
		return false, err
	}
	if len(busyList) > 0 {
		s.noteBlocked(busyList)
		return true, nil
	}
	s.blockMu.Lock()
	s.blockedSince, s.blockedLogged = time.Time{}, false
	s.blockMu.Unlock()
	rows, err := s.pool.Query(ctx, `SELECT m.user_id::text, m.rhythm_id::text, u.timezone
		FROM members m
		JOIN rhythms r ON r.id = m.rhythm_id AND NOT r.removed AND r.kind <> 0
		JOIN users u ON u.id = m.user_id AND NOT u.deleted
		WHERE m.left_at IS NULL
		ORDER BY m.user_id, m.rhythm_id`)
	if err != nil {
		return false, err
	}
	type pair struct{ user, rhythm, tz string }
	var pairs []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.user, &p.rhythm, &p.tz); err != nil {
			rows.Close()
			return false, err
		}
		pairs = append(pairs, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	var firstErr error
	for _, p := range pairs {
		if err := s.closePair(ctx, p.user, p.rhythm, location(p.tz)); err != nil {
			s.log.Error("close days", "user_id", p.user, "rhythm_id", p.rhythm, "error", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return false, firstErr
}

// BlockedAlertAfter is how long closes may stay blocked before momentum logs
// an error naming the consumers that hold them up.
const BlockedAlertAfter = 5 * time.Minute

// noteBlocked records that the close is blocked, and logs one ERROR per
// blocked period once it has lasted BlockedAlertAfter.
func (s *Service) noteBlocked(busy []string) {
	s.blockMu.Lock()
	defer s.blockMu.Unlock()
	now := s.clock.Now()
	if s.blockedSince.IsZero() {
		s.blockedSince = now
	}
	if !s.blockedLogged && now.Sub(s.blockedSince) > BlockedAlertAfter {
		s.blockedLogged = true
		s.log.Error("day close has been blocked for more than 5 minutes; a consumer is not catching up",
			"blocked_since", s.blockedSince, "consumers", busy)
	}
}

// closePair closes the due days of one person in one rhythm, in one
// transaction, and writes a DayClosed event for each to the outbox.
func (s *Service) closePair(ctx context.Context, userID, rhythmID string, loc *time.Location) error {
	now := s.now()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The member row is the lock, so two replicas never close the same
		// days twice.
		var firstDay time.Time
		var ended *time.Time
		err := tx.QueryRow(ctx, `SELECT m.first_day, r.ended_on FROM members m
			JOIN rhythms r ON r.id = m.rhythm_id
			WHERE m.rhythm_id = $1 AND m.user_id = $2 AND m.left_at IS NULL AND NOT r.removed
			FOR UPDATE OF m`, rhythmID, userID).Scan(&firstDay, &ended)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		through := lastClosable(now, loc)
		if ended != nil {
			if last := fromSQLDate(*ended); last.Before(through) {
				through = last
			}
		}
		base, last, ok, err := lastClosed(ctx, tx, userID, rhythmID)
		if err != nil {
			return err
		}
		first := fromSQLDate(firstDay)
		next := first
		if ok {
			next = last.AddDays(1)
		} else {
			base = calc.State{}
		}
		if through.Before(next) {
			return nil
		}

		hist, err := loadHistory(ctx, tx, rhythmID)
		if err != nil {
			return err
		}
		steps, err := loadSteps(ctx, tx, userID, rhythmID, next)
		if err != nil {
			return err
		}
		rest, err := loadRest(ctx, tx, userID, rhythmID, next)
		if err != nil {
			return err
		}
		rec := calc.Record{Loc: loc, First: first, History: hist, Steps: buildSteps(steps, hist), TappedRest: rest}
		for _, d := range planClose(rec, base, next, through) {
			tag, err := tx.Exec(ctx, `INSERT INTO closed_days (user_id, rhythm_id, local_date, outcome, momentum, gain,
					chain, streak, days_off, day_amount, largest_size, closed_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) ON CONFLICT DO NOTHING`,
				userID, rhythmID, sqlDate(d.Date), int16(d.Outcome), d.State.Momentum, d.Gain,
				d.State.Chain, d.State.Streak, d.State.DaysOff, d.DayAmount, int16(d.Largest), now)
			if err != nil {
				return fmt.Errorf("store closed day %s: %w", d.Date, err)
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			if err := outbox.Add(ctx, tx, &momentumv1.DayClosed{
				OccurredAt: timestamppb.New(now),
				UserId:     userID,
				RhythmId:   rhythmID,
				LocalDate:  d.Date.Proto(),
				Outcome:    outcomeProto(d.Outcome),
				Momentum:   d.State.Momentum,
				Gain:       d.Gain,
				Chain:      int32(d.State.Chain),
				Streak:     int32(d.State.Streak),
				DayAmount:  d.DayAmount,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}
