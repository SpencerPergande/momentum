package step

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
	"github.com/SpencerPergande/momentum/pkg/momentumcalc"
)

// querier is what both a pool and a transaction offer.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// rhythmInfo is one rhythm and the caller's membership of it.
type rhythmInfo struct {
	ID      string
	Shared  bool
	Ended   bool
	Removed bool
	// Member is true when the person has a membership row, current or
	// former. Current is true while it has not ended.
	Member, Current bool
	FirstDay        momentumcalc.Date
	SharePicks      bool
	ShareVoice      bool
}

// loadRhythm reads a rhythm and userID's membership. A rhythm that does not
// exist (yet) or was removed is NOT_FOUND.
func loadRhythm(ctx context.Context, q querier, id, userID string) (*rhythmInfo, error) {
	var r rhythmInfo
	var kind int16
	err := q.QueryRow(ctx, "SELECT id::text, kind, ended, removed FROM rhythms WHERE id = $1", id).
		Scan(&r.ID, &kind, &r.Ended, &r.Removed)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && r.Removed) {
		return nil, notFound("rhythm")
	}
	if err != nil {
		return nil, fmt.Errorf("load rhythm: %w", err)
	}
	r.Shared = rhythmv1.RhythmKind(kind) == rhythmv1.RhythmKind_RHYTHM_KIND_SHARED
	var first time.Time
	var left *time.Time
	err = q.QueryRow(ctx, "SELECT first_day, left_at, share_picks, share_voice FROM members WHERE rhythm_id = $1 AND user_id = $2",
		id, userID).Scan(&first, &left, &r.SharePicks, &r.ShareVoice)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return &r, nil
	case err != nil:
		return nil, fmt.Errorf("load membership: %w", err)
	}
	r.Member, r.Current, r.FirstDay = true, left == nil, fromSQLDate(first)
	return &r, nil
}

// version is one tempo of a rhythm and the instant it took effect.
type version struct {
	From  time.Time
	Tempo *rhythmv1.Tempo
}

type versions []version

func loadVersions(ctx context.Context, q querier, rhythmID string) (versions, error) {
	rows, err := q.Query(ctx, "SELECT from_at, tempo FROM rhythm_tempos WHERE rhythm_id = $1 ORDER BY from_at, seq", rhythmID)
	if err != nil {
		return nil, fmt.Errorf("load tempos: %w", err)
	}
	defer rows.Close()
	var out versions
	for rows.Next() {
		var v version
		var b []byte
		if err := rows.Scan(&v.From, &b); err != nil {
			return nil, err
		}
		v.Tempo = &rhythmv1.Tempo{}
		if err := proto.Unmarshal(b, v.Tempo); err != nil {
			return nil, fmt.Errorf("decode tempo: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("rhythm %s has no tempo", rhythmID)
	}
	return out, nil
}

// history is the versions as a momentumcalc.History.
func (vs versions) history() momentumcalc.History {
	var h momentumcalc.History
	for _, v := range vs {
		h = h.Add(momentumcalc.Version{From: v.From, Tempo: momentumcalc.FromTempo(v.Tempo)})
	}
	return h
}

// at is the tempo in force at t, as the message and as momentumcalc's.
func (vs versions) at(t time.Time) (*rhythmv1.Tempo, momentumcalc.Tempo) {
	cur := vs[0].Tempo
	for _, v := range vs {
		if v.From.After(t) {
			break
		}
		cur = v.Tempo
	}
	return cur, momentumcalc.FromTempo(cur)
}

// stepRow is one row of steps.
type stepRow struct {
	ID          string
	UserID      string
	RhythmID    string
	LocalDate   momentumcalc.Date
	TakenAt     time.Time
	Amount      *float64
	Chosen      stepv1.StepSize
	Start       stepv1.StartDifficulty
	Picks       []string
	VoiceNoteID string
	Counts      []countRow
}

// countRow is a step's grading in one rhythm.
type countRow struct {
	RhythmID string
	Size     momentumcalc.Size
	Keeps    bool
}

const stepColumns = `s.id::text, s.user_id::text, s.rhythm_id::text, s.local_date, s.taken_at, s.amount,
	s.chosen_size, s.start, s.picks, coalesce(s.voice_note_id::text, '')`

func scanStep(row pgx.Row) (*stepRow, error) {
	var r stepRow
	var day time.Time
	var chosen, start int16
	if err := row.Scan(&r.ID, &r.UserID, &r.RhythmID, &day, &r.TakenAt, &r.Amount, &chosen, &start, &r.Picks, &r.VoiceNoteID); err != nil {
		return nil, err
	}
	r.LocalDate = fromSQLDate(day)
	r.Chosen = stepv1.StepSize(chosen)
	r.Start = stepv1.StartDifficulty(start)
	return &r, nil
}

// loadStep reads one step with its counts, locking it when forUpdate is
// set. A missing step is NOT_FOUND.
func loadStep(ctx context.Context, q querier, id string, forUpdate bool) (*stepRow, error) {
	sql := "SELECT " + stepColumns + " FROM steps s WHERE s.id = $1"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	r, err := scanStep(q.QueryRow(ctx, sql, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("step")
	}
	if err != nil {
		return nil, fmt.Errorf("load step: %w", err)
	}
	counts, err := loadCounts(ctx, q, []string{id})
	if err != nil {
		return nil, err
	}
	r.Counts = counts[id]
	return r, nil
}

// loadCounts reads the counts of the steps, by step ID.
func loadCounts(ctx context.Context, q querier, ids []string) (map[string][]countRow, error) {
	rows, err := q.Query(ctx, `SELECT step_id::text, rhythm_id::text, size, keeps FROM step_counts
		WHERE step_id = ANY($1::uuid[]) ORDER BY rhythm_id`, ids)
	if err != nil {
		return nil, fmt.Errorf("load counts: %w", err)
	}
	defer rows.Close()
	out := map[string][]countRow{}
	for rows.Next() {
		var id string
		var c countRow
		var size int16
		if err := rows.Scan(&id, &c.RhythmID, &size, &c.Keeps); err != nil {
			return nil, err
		}
		c.Size = momentumcalc.Size(size)
		out[id] = append(out[id], c)
	}
	return out, rows.Err()
}

// loadGraded reads the person's steps that count in the rhythm, from the
// first day on.
func loadGraded(ctx context.Context, q querier, userID, rhythmID string, from momentumcalc.Date) ([]graded, error) {
	rows, err := q.Query(ctx, `SELECT s.local_date, s.taken_at, coalesce(s.amount, 0), c.size
		FROM steps s JOIN step_counts c ON c.step_id = s.id AND c.rhythm_id = $2
		WHERE s.user_id = $1 AND s.local_date >= $3 ORDER BY s.taken_at, s.id`, userID, rhythmID, sqlDate(from))
	if err != nil {
		return nil, fmt.Errorf("load steps: %w", err)
	}
	defer rows.Close()
	var out []graded
	for rows.Next() {
		var g graded
		var day time.Time
		var size int16
		if err := rows.Scan(&day, &g.TakenAt, &g.Amount, &size); err != nil {
			return nil, err
		}
		g.Date, g.Size = fromSQLDate(day), momentumcalc.Size(size)
		out = append(out, g)
	}
	return out, rows.Err()
}

// loadRestDays reads the person's tapped rest days in the rhythm.
func loadRestDays(ctx context.Context, q querier, userID, rhythmID string) ([]momentumcalc.Date, error) {
	rows, err := q.Query(ctx, "SELECT local_date FROM rest_days WHERE user_id = $1 AND rhythm_id = $2", userID, rhythmID)
	if err != nil {
		return nil, fmt.Errorf("load rest days: %w", err)
	}
	defer rows.Close()
	var out []momentumcalc.Date
	for rows.Next() {
		var d time.Time
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, fromSQLDate(d))
	}
	return out, rows.Err()
}

// recordFor builds the person's momentumcalc.Record in the rhythm from the
// database.
func recordFor(ctx context.Context, q querier, loc *time.Location, userID string, info *rhythmInfo, vs versions) (momentumcalc.Record, error) {
	steps, err := loadGraded(ctx, q, userID, info.ID, info.FirstDay)
	if err != nil {
		return momentumcalc.Record{}, err
	}
	rest, err := loadRestDays(ctx, q, userID, info.ID)
	if err != nil {
		return momentumcalc.Record{}, err
	}
	return buildRecord(loc, info.FirstDay, vs.history(), steps, rest), nil
}

// recorder builds the step's counts for one person, caching each rhythm's
// record so a page of steps loads each rhythm once.
type recorder struct {
	q      querier
	userID string
	loc    *time.Location
	cache  map[string]momentumcalc.Record
}

func newRecorder(q querier, userID string, loc *time.Location) *recorder {
	return &recorder{q: q, userID: userID, loc: loc, cache: map[string]momentumcalc.Record{}}
}

// counts is how the step grades in each rhythm it counts in. The gain and
// day amount come from momentumcalc, on the person's own steps and rest
// days, so they are what the day closes with.
func (r *recorder) counts(ctx context.Context, row *stepRow, only string) ([]*stepv1.StepCount, error) {
	var out []*stepv1.StepCount
	for _, c := range row.Counts {
		if only != "" && c.RhythmID != only {
			continue
		}
		rec, ok := r.cache[c.RhythmID]
		if !ok {
			info, err := loadRhythm(ctx, r.q, c.RhythmID, r.userID)
			if err != nil {
				return nil, err
			}
			vs, err := loadVersions(ctx, r.q, c.RhythmID)
			if err != nil {
				return nil, err
			}
			if rec, err = recordFor(ctx, r.q, r.loc, r.userID, info, vs); err != nil {
				return nil, err
			}
			r.cache[c.RhythmID] = rec
		}
		gain, amount := dayTotals(rec, row.LocalDate)
		out = append(out, &stepv1.StepCount{
			RhythmId:     c.RhythmID,
			Size:         c.Size.StepSize(),
			KeepsRhythm:  c.Keeps,
			MomentumGain: gain,
			DayAmount:    amount,
		})
	}
	return out, nil
}

// message turns a row into the API message for its owner.
func (row *stepRow) message(counts []*stepv1.StepCount) *stepv1.Step {
	out := &stepv1.Step{
		Id:        row.ID,
		UserId:    row.UserID,
		RhythmId:  row.RhythmID,
		LocalDate: protoDate(row.LocalDate),
		TakenAt:   timestamppb.New(row.TakenAt),
		Amount:    row.Amount,
		Start:     row.Start,
		Picks:     append([]string(nil), row.Picks...),
		Counts:    counts,
	}
	if row.Amount == nil {
		out.ChosenSize = row.Chosen
	}
	if row.VoiceNoteID != "" {
		out.VoiceNote = &stepv1.StepVoiceNote{VoiceNoteId: row.VoiceNoteID}
	}
	return out
}

// userLocation returns the caller's time zone: the one stored from
// identity's events, else the session's tz claim, else UTC. deleted is true
// for a deleted account.
func userLocation(ctx context.Context, q querier, userID, tokenTZ string) (loc *time.Location, deleted bool, err error) {
	var tz string
	err = q.QueryRow(ctx, "SELECT timezone, deleted FROM users WHERE id = $1", userID).Scan(&tz, &deleted)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, fmt.Errorf("load time zone: %w", err)
	}
	if tz == "" {
		tz = tokenTZ
	}
	return location(tz), deleted, nil
}

// claimRequest records a write RPC's request_id for the caller. It returns
// replay=true when the same request was already done, in which case the
// caller must not do the work again. A request_id used before for another
// RPC or target is INVALID_ARGUMENT.
func claimRequest(ctx context.Context, tx pgx.Tx, userID, requestID, rpc, targetID string) (replay bool, err error) {
	tag, err := tx.Exec(ctx, `INSERT INTO requests (user_id, request_id, rpc, target_id) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, userID, requestID, rpc, targetID)
	if err != nil {
		return false, fmt.Errorf("record request: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return false, nil
	}
	var gotRPC, gotTarget string
	if err := tx.QueryRow(ctx, "SELECT rpc, target_id::text FROM requests WHERE user_id = $1 AND request_id = $2",
		userID, requestID).Scan(&gotRPC, &gotTarget); err != nil {
		return false, fmt.Errorf("read request: %w", err)
	}
	if gotRPC != rpc || gotTarget != targetID {
		return false, invalid("request_id: already used for a different request")
	}
	return true, nil
}

// lockPerson serializes the writes of one person in one rhythm, so a rest
// day and a step cannot both win the same day.
func lockPerson(ctx context.Context, tx pgx.Tx, userID, rhythmID string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "step:"+userID+":"+rhythmID)
	return err
}
