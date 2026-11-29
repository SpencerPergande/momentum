package momentum

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/proto"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	calc "github.com/SpencerPergande/momentum/pkg/momentumcalc"
)

// querier is what pgxpool.Pool and pgx.Tx share.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// sqlDate converts a local date for a Postgres date column.
func sqlDate(d calc.Date) time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC)
}

// fromSQLDate converts a Postgres date.
func fromSQLDate(t time.Time) calc.Date { return calc.DateOf(t, time.UTC) }

// location returns the zone for an IANA name, or UTC for an empty or
// unknown one.
func location(name string) *time.Location {
	if name == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// userLocation is the user's saved time zone, or the token's when no
// UserCreated has arrived yet.
func userLocation(ctx context.Context, q querier, userID, tokenTZ string) (*time.Location, error) {
	var tz string
	err := q.QueryRow(ctx, "SELECT timezone FROM users WHERE id = $1", userID).Scan(&tz)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("load time zone: %w", err)
	}
	if tz == "" {
		tz = tokenTZ
	}
	return location(tz), nil
}

// loadHistory is the tempo history of a rhythm.
func loadHistory(ctx context.Context, q querier, rhythmID string) (calc.History, error) {
	rows, err := q.Query(ctx, "SELECT from_at, tempo FROM tempo_versions WHERE rhythm_id = $1 ORDER BY from_at, seq", rhythmID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var h calc.History
	for rows.Next() {
		var at time.Time
		var raw []byte
		if err := rows.Scan(&at, &raw); err != nil {
			return nil, err
		}
		var t rhythmv1.Tempo
		if err := proto.Unmarshal(raw, &t); err != nil {
			return nil, fmt.Errorf("decode tempo: %w", err)
		}
		h = h.Add(calc.Version{From: at, Tempo: calc.FromTempo(&t)})
	}
	return h, rows.Err()
}

// loadSteps reads a person's step counts in a rhythm from a local day on.
func loadSteps(ctx context.Context, q querier, userID, rhythmID string, from calc.Date) ([]stepRow, error) {
	rows, err := q.Query(ctx, `SELECT c.local_date, coalesce(s.taken_at, s.updated_at), coalesce(c.amount, 0), c.size
		FROM step_counts c JOIN steps s ON s.step_id = c.step_id AND NOT s.removed
		WHERE c.user_id = $1 AND c.rhythm_id = $2 AND c.local_date >= $3`, userID, rhythmID, sqlDate(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []stepRow
	for rows.Next() {
		var d, taken time.Time
		var amount float64
		var size int16
		if err := rows.Scan(&d, &taken, &amount, &size); err != nil {
			return nil, err
		}
		out = append(out, stepRow{Date: fromSQLDate(d), TakenAt: taken, Amount: amount, Size: calc.Size(size)})
	}
	return out, rows.Err()
}

// loadRest reads the tapped rest days of a person in a rhythm from a day on.
func loadRest(ctx context.Context, q querier, userID, rhythmID string, from calc.Date) (map[calc.Date]bool, error) {
	rows, err := q.Query(ctx, `SELECT local_date FROM rest_days
		WHERE user_id = $1 AND rhythm_id = $2 AND active AND local_date >= $3`, userID, rhythmID, sqlDate(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[calc.Date]bool{}
	for rows.Next() {
		var d time.Time
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out[fromSQLDate(d)] = true
	}
	return out, rows.Err()
}

// lastClosed is the stored state after the last closed day of a person in a
// rhythm.
func lastClosed(ctx context.Context, q querier, userID, rhythmID string) (calc.State, calc.Date, bool, error) {
	var d time.Time
	var s calc.State
	err := q.QueryRow(ctx, `SELECT local_date, momentum, chain, streak, days_off FROM closed_days
		WHERE user_id = $1 AND rhythm_id = $2 ORDER BY local_date DESC LIMIT 1`, userID, rhythmID).
		Scan(&d, &s.Momentum, &s.Chain, &s.Streak, &s.DaysOff)
	if errors.Is(err, pgx.ErrNoRows) {
		return calc.State{}, calc.Date{}, false, nil
	}
	if err != nil {
		return calc.State{}, calc.Date{}, false, err
	}
	return s, fromSQLDate(d), true, nil
}

// loadClosedSquares reads the stored closed days from a day on.
func loadClosedSquares(ctx context.Context, q querier, userID, rhythmID string, from calc.Date) (map[calc.Date]squareInfo, error) {
	rows, err := q.Query(ctx, `SELECT local_date, outcome, largest_size FROM closed_days
		WHERE user_id = $1 AND rhythm_id = $2 AND local_date >= $3`, userID, rhythmID, sqlDate(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[calc.Date]squareInfo{}
	for rows.Next() {
		var d time.Time
		var outcome, size int16
		if err := rows.Scan(&d, &outcome, &size); err != nil {
			return nil, err
		}
		out[fromSQLDate(d)] = squareInfo{Outcome: calc.Outcome(outcome), Largest: calc.Size(size)}
	}
	return out, rows.Err()
}

// membership is a person's place in a rhythm.
type membership struct {
	RhythmID string
	FirstDay calc.Date
	EndedOn  *calc.Date
}

// loadMembership returns the caller's membership in an active rhythm, or a
// NotFound error. A rhythm the caller is not in looks the same as one that
// does not exist.
func loadMembership(ctx context.Context, q querier, userID, rhythmID string) (membership, error) {
	m := membership{RhythmID: rhythmID}
	var fd time.Time
	var ended *time.Time
	err := q.QueryRow(ctx, `SELECT m.first_day, r.ended_on
		FROM members m JOIN rhythms r ON r.id = m.rhythm_id
		WHERE m.rhythm_id = $1 AND m.user_id = $2 AND m.left_at IS NULL AND NOT r.removed`, rhythmID, userID).
		Scan(&fd, &ended)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, connect.NewError(connect.CodeNotFound, errors.New("rhythm not found"))
	}
	if err != nil {
		return m, err
	}
	m.FirstDay = fromSQLDate(fd)
	if ended != nil {
		d := fromSQLDate(*ended)
		m.EndedOn = &d
	}
	return m, nil
}

// loadScore builds the score of the caller in one rhythm at now.
func loadScore(ctx context.Context, q querier, userID, rhythmID string, first calc.Date, loc *time.Location, now time.Time) (score, error) {
	hist, err := loadHistory(ctx, q, rhythmID)
	if err != nil {
		return score{}, err
	}
	today := calc.DateOf(now, loc)

	base, through, ok, err := lastClosed(ctx, q, userID, rhythmID)
	if err != nil {
		return score{}, err
	}
	next := first
	if ok {
		next = through.AddDays(1)
	} else {
		base = calc.State{}
	}
	from := next
	if w := today.WeekStart(); w.Before(from) {
		from = w
	}
	rows, err := loadSteps(ctx, q, userID, rhythmID, from)
	if err != nil {
		return score{}, err
	}
	rest, err := loadRest(ctx, q, userID, rhythmID, from)
	if err != nil {
		return score{}, err
	}
	closed, err := loadClosedSquares(ctx, q, userID, rhythmID, today.AddDays(-(squareDays - 1)))
	if err != nil {
		return score{}, err
	}
	return computeScore(scoreInput{
		RhythmID: rhythmID,
		Rec:      calc.Record{Loc: loc, First: first, History: hist, Steps: buildSteps(rows, hist), TappedRest: rest},
		Now:      now,
		Base:     base,
		Next:     next,
		Closed:   closed,
	}), nil
}
