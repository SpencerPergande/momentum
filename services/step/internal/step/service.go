// Package step implements momentum.step.v1.StepService: steps, rest days and
// their grading. Every change commits with its events in the outbox.
package step

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/step/v1/stepv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/pkg/momentumcalc"
	"github.com/SpencerPergande/momentum/pkg/outbox"
	"github.com/SpencerPergande/momentum/services/step/internal/validation"
)

// Request kinds recorded in the requests table.
const (
	rpcTake   = "TakeStep"
	rpcUpdate = "UpdateStep"
	rpcRemove = "RemoveStep"
	rpcRest   = "TakeRestDay"
	rpcCancel = "CancelRestDay"
)

// defaultPageSize is ListSteps' page size when the request asks for 0.
const defaultPageSize = 50

// Service implements stepv1connect.StepServiceHandler.
type Service struct {
	pool  *pgxpool.Pool
	clock clock.Clock
	log   *slog.Logger
}

var _ stepv1connect.StepServiceHandler = (*Service)(nil)

// New returns a Service on pool, reading "now" from c.
func New(pool *pgxpool.Pool, c clock.Clock, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, clock: c, log: log}
}

// now is the clock's time, rounded to Postgres's microsecond precision so
// timestamps in events match the rows.
func (s *Service) now() time.Time { return s.clock.Now().UTC().Truncate(time.Microsecond) }

func (s *Service) fail(rpc string, err error) error {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		s.log.Error("rpc failed", "rpc", rpc, "error", err)
	}
	return internalErr(err)
}

// caller is the person making the call: their zone and today.
type caller struct {
	auth.User
	loc   *time.Location
	now   time.Time
	today momentumcalc.Date
}

func (s *Service) caller(ctx context.Context, q querier, u auth.User) (caller, error) {
	loc, deleted, err := userLocation(ctx, q, u.ID, u.TimeZone)
	if err != nil {
		return caller{}, err
	}
	if deleted {
		return caller{}, denied("this account was deleted")
	}
	now := s.now()
	return caller{User: u, loc: loc, now: now, today: momentumcalc.DateOf(now, loc)}, nil
}

// takeSize and updateSize read the size oneof: an amount, or a chosen size.
func takeSize(m *stepv1.TakeStepRequest) (*float64, stepv1.StepSize) {
	switch v := m.GetSize().(type) {
	case *stepv1.TakeStepRequest_Amount:
		return &v.Amount, 0
	case *stepv1.TakeStepRequest_ChosenSize:
		return nil, v.ChosenSize
	}
	return nil, 0
}

func updateSize(m *stepv1.UpdateStepRequest) (*float64, stepv1.StepSize) {
	switch v := m.GetSize().(type) {
	case *stepv1.UpdateStepRequest_Amount:
		return &v.Amount, 0
	case *stepv1.UpdateStepRequest_ChosenSize:
		return nil, v.ChosenSize
	}
	return nil, 0
}

// TakeStep implements StepService.TakeStep.
func (s *Service) TakeStep(ctx context.Context, req *connect.Request[stepv1.TakeStepRequest]) (*connect.Response[stepv1.TakeStepResponse], error) {
	u := auth.MustUser(ctx)
	m := req.Msg
	var out *stepv1.Step
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		replay, err := claimRequest(ctx, tx, u.ID, m.GetRequestId(), rpcTake, m.GetRhythmId())
		if err != nil {
			return err
		}
		if replay {
			var id string
			if err := tx.QueryRow(ctx, "SELECT result_id::text FROM requests WHERE user_id = $1 AND request_id = $2",
				u.ID, m.GetRequestId()).Scan(&id); err != nil {
				return err
			}
			out, err = s.readOwn(ctx, tx, u, id)
			return err
		}
		if err := lockPerson(ctx, tx, u.ID, m.GetRhythmId()); err != nil {
			return err
		}
		c, err := s.caller(ctx, tx, u)
		if err != nil {
			return err
		}
		info, err := loadRhythm(ctx, tx, m.GetRhythmId(), u.ID)
		if err != nil {
			return err
		}
		if !info.Current {
			return notFound("rhythm")
		}
		if info.Ended {
			return failed("this rhythm has ended and takes no more steps")
		}
		if err := checkToday(m.GetLocalDate(), c.today); err != nil {
			return err
		}
		if err := checkNotBehind(ctx, tx, u.ID, info.ID, c.today); err != nil {
			return err
		}
		vs, err := loadVersions(ctx, tx, info.ID)
		if err != nil {
			return err
		}
		amount, chosen := takeSize(m)
		tempoMsg, tempo := vs.at(c.now)
		if err := checkSize(tempo, amount, chosen); err != nil {
			return err
		}
		if err := checkPicks(m.GetPicks(), tempoMsg); err != nil {
			return err
		}
		size, keeps := grade(tempo, info.Shared, amount, chosen)

		row := &stepRow{
			ID: uuid.NewString(), UserID: u.ID, RhythmID: info.ID, LocalDate: c.today, TakenAt: c.now,
			Amount: amount, Chosen: chosen, Start: m.GetStart(), Picks: m.GetPicks(), VoiceNoteID: m.GetVoiceNoteId(),
			// A linked step also counts in its linked shared rhythms (phase 4a).
			Counts: []countRow{{RhythmID: info.ID, Size: size, Keeps: keeps}},
		}
		if row.Picks == nil {
			row.Picks = []string{}
		}
		if err := insertStep(ctx, tx, row); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE requests SET result_id = $3 WHERE user_id = $1 AND request_id = $2",
			u.ID, m.GetRequestId(), row.ID); err != nil {
			return err
		}

		// A step on a rest day replaces the rest day.
		tag, err := tx.Exec(ctx, "DELETE FROM rest_days WHERE user_id = $1 AND rhythm_id = $2 AND local_date = $3",
			u.ID, info.ID, sqlDate(c.today))
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if err := outbox.Add(ctx, tx, &stepv1.RestDayCancelled{
				OccurredAt: timestamppb.New(c.now), UserId: u.ID, RhythmId: info.ID, LocalDate: protoDate(c.today),
			}); err != nil {
				return err
			}
		}

		counts, err := newRecorder(tx, u.ID, c.loc).counts(ctx, row, "")
		if err != nil {
			return err
		}
		if err := outbox.Add(ctx, tx, &stepv1.StepTaken{
			OccurredAt: timestamppb.New(c.now), StepId: row.ID, UserId: u.ID, RhythmId: info.ID,
			LocalDate: protoDate(c.today), Amount: amount, ChosenSize: chosenOf(row),
			Start: row.Start, VoiceNoteId: row.VoiceNoteID, Counts: counts,
		}); err != nil {
			return err
		}
		out = row.message(counts)
		return nil
	})
	if err != nil {
		return nil, s.fail(rpcTake, err)
	}
	return connect.NewResponse(&stepv1.TakeStepResponse{Step: out}), nil
}

// chosenOf is the chosen size an event carries: unspecified for a step with
// an amount.
func chosenOf(row *stepRow) stepv1.StepSize {
	if row.Amount != nil {
		return stepv1.StepSize_STEP_SIZE_UNSPECIFIED
	}
	return row.Chosen
}

func insertStep(ctx context.Context, tx pgx.Tx, row *stepRow) error {
	var voice *string
	if row.VoiceNoteID != "" {
		voice = &row.VoiceNoteID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO steps (id, user_id, rhythm_id, local_date, taken_at, amount, chosen_size, start, picks, voice_note_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		row.ID, row.UserID, row.RhythmID, sqlDate(row.LocalDate), row.TakenAt, row.Amount,
		int16(chosenOf(row)), int16(row.Start), row.Picks, voice); err != nil {
		return err
	}
	for _, c := range row.Counts {
		if _, err := tx.Exec(ctx, "INSERT INTO step_counts (step_id, rhythm_id, size, keeps) VALUES ($1, $2, $3, $4)",
			row.ID, c.RhythmID, int16(c.Size), c.Keeps); err != nil {
			return err
		}
	}
	return nil
}

// readOwn returns the caller's step with its counts. A step that is gone
// (removed after a retried request) is NOT_FOUND.
func (s *Service) readOwn(ctx context.Context, q querier, u auth.User, id string) (*stepv1.Step, error) {
	row, err := loadStep(ctx, q, id, false)
	if err != nil {
		return nil, err
	}
	if row.UserID != u.ID {
		return nil, notFound("step")
	}
	loc, _, err := userLocation(ctx, q, u.ID, u.TimeZone)
	if err != nil {
		return nil, err
	}
	counts, err := newRecorder(q, u.ID, loc).counts(ctx, row, "")
	if err != nil {
		return nil, err
	}
	return row.message(counts), nil
}

// ownStepForUpdate loads and locks the caller's step. Another person's step
// is NOT_FOUND, like a missing one.
func ownStepForUpdate(ctx context.Context, tx pgx.Tx, userID, id string) (*stepRow, error) {
	row, err := loadStep(ctx, tx, id, false)
	if err != nil {
		return nil, err
	}
	if row.UserID != userID {
		return nil, notFound("step")
	}
	if err := lockPerson(ctx, tx, userID, row.RhythmID); err != nil {
		return nil, err
	}
	return loadStep(ctx, tx, id, true)
}

// UpdateStep implements StepService.UpdateStep.
func (s *Service) UpdateStep(ctx context.Context, req *connect.Request[stepv1.UpdateStepRequest]) (*connect.Response[stepv1.UpdateStepResponse], error) {
	u := auth.MustUser(ctx)
	m := req.Msg
	var out *stepv1.Step
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		replay, err := claimRequest(ctx, tx, u.ID, m.GetRequestId(), rpcUpdate, m.GetStepId())
		if err != nil {
			return err
		}
		if replay {
			out, err = s.readOwn(ctx, tx, u, m.GetStepId())
			return err
		}
		row, err := ownStepForUpdate(ctx, tx, u.ID, m.GetStepId())
		if err != nil {
			return err
		}
		c, err := s.caller(ctx, tx, u)
		if err != nil {
			return err
		}
		if row.LocalDate != c.today {
			return failed("only today's steps can be changed")
		}
		if err := checkOpen(ctx, tx, u.ID, row.RhythmID, c.today); err != nil {
			return err
		}
		amount, chosen := updateSize(m)

		// Regrade under the tempo in force when the step was taken, in
		// each rhythm it counts in.
		var counts []countRow
		for _, old := range row.Counts {
			info, err := loadRhythm(ctx, tx, old.RhythmID, u.ID)
			if err != nil {
				return err
			}
			vs, err := loadVersions(ctx, tx, old.RhythmID)
			if err != nil {
				return err
			}
			atTaken, tempo := vs.at(row.TakenAt)
			if err := checkSize(tempo, amount, chosen); err != nil {
				return err
			}
			nowTempo, _ := vs.at(c.now)
			if err := checkPicks(m.GetPicks(), atTaken, nowTempo); err != nil {
				return err
			}
			size, keeps := grade(tempo, info.Shared, amount, chosen)
			counts = append(counts, countRow{RhythmID: old.RhythmID, Size: size, Keeps: keeps})
		}
		row.Amount, row.Chosen, row.Start = amount, chosen, m.GetStart()
		row.Picks, row.VoiceNoteID, row.Counts = m.GetPicks(), m.GetVoiceNoteId(), counts
		if row.Picks == nil {
			row.Picks = []string{}
		}
		var voice *string
		if row.VoiceNoteID != "" {
			voice = &row.VoiceNoteID
		}
		if _, err := tx.Exec(ctx, `UPDATE steps SET amount = $2, chosen_size = $3, start = $4, picks = $5, voice_note_id = $6 WHERE id = $1`,
			row.ID, row.Amount, int16(chosenOf(row)), int16(row.Start), row.Picks, voice); err != nil {
			return err
		}
		for _, cr := range counts {
			if _, err := tx.Exec(ctx, "UPDATE step_counts SET size = $3, keeps = $4 WHERE step_id = $1 AND rhythm_id = $2",
				row.ID, cr.RhythmID, int16(cr.Size), cr.Keeps); err != nil {
				return err
			}
		}
		msgCounts, err := newRecorder(tx, u.ID, c.loc).counts(ctx, row, "")
		if err != nil {
			return err
		}
		if err := outbox.Add(ctx, tx, &stepv1.StepUpdated{
			OccurredAt: timestamppb.New(c.now), StepId: row.ID, UserId: u.ID, RhythmId: row.RhythmID,
			LocalDate: protoDate(row.LocalDate), Amount: row.Amount, ChosenSize: chosenOf(row),
			Start: row.Start, VoiceNoteId: row.VoiceNoteID, Counts: msgCounts,
		}); err != nil {
			return err
		}
		out = row.message(msgCounts)
		return nil
	})
	if err != nil {
		return nil, s.fail(rpcUpdate, err)
	}
	return connect.NewResponse(&stepv1.UpdateStepResponse{Step: out}), nil
}

// RemoveStep implements StepService.RemoveStep.
func (s *Service) RemoveStep(ctx context.Context, req *connect.Request[stepv1.RemoveStepRequest]) (*connect.Response[stepv1.RemoveStepResponse], error) {
	u := auth.MustUser(ctx)
	m := req.Msg
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		replay, err := claimRequest(ctx, tx, u.ID, m.GetRequestId(), rpcRemove, m.GetStepId())
		if err != nil || replay {
			return err
		}
		row, err := ownStepForUpdate(ctx, tx, u.ID, m.GetStepId())
		if err != nil {
			return err
		}
		c, err := s.caller(ctx, tx, u)
		if err != nil {
			return err
		}
		if row.LocalDate != c.today {
			return failed("only today's steps can be removed")
		}
		if err := checkOpen(ctx, tx, u.ID, row.RhythmID, c.today); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM steps WHERE id = $1", row.ID); err != nil {
			return err
		}
		ids := make([]string, 0, len(row.Counts))
		for _, cr := range row.Counts {
			ids = append(ids, cr.RhythmID)
		}
		return outbox.Add(ctx, tx, &stepv1.StepRemoved{
			OccurredAt: timestamppb.New(c.now), StepId: row.ID, UserId: u.ID,
			LocalDate: protoDate(row.LocalDate), RhythmIds: ids,
		})
	})
	if err != nil {
		return nil, s.fail(rpcRemove, err)
	}
	return connect.NewResponse(&stepv1.RemoveStepResponse{}), nil
}

// TakeRestDay implements StepService.TakeRestDay.
func (s *Service) TakeRestDay(ctx context.Context, req *connect.Request[stepv1.TakeRestDayRequest]) (*connect.Response[stepv1.TakeRestDayResponse], error) {
	u := auth.MustUser(ctx)
	m := req.Msg
	var out *stepv1.TakeRestDayResponse
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		replay, err := claimRequest(ctx, tx, u.ID, m.GetRequestId(), rpcRest, m.GetRhythmId())
		if err != nil {
			return err
		}
		if err := lockPerson(ctx, tx, u.ID, m.GetRhythmId()); err != nil {
			return err
		}
		c, err := s.caller(ctx, tx, u)
		if err != nil {
			return err
		}
		info, err := loadRhythm(ctx, tx, m.GetRhythmId(), u.ID)
		if err != nil {
			return err
		}
		if !info.Current {
			return notFound("rhythm")
		}
		vs, err := loadVersions(ctx, tx, info.ID)
		if err != nil {
			return err
		}
		_, tempo := vs.at(c.now)
		if replay {
			// The same request again: answer with the rest day it made.
			var day, taken time.Time
			if err := tx.QueryRow(ctx, "SELECT local_date, created_at FROM requests WHERE user_id = $1 AND request_id = $2",
				u.ID, m.GetRequestId()).Scan(&day, &taken); err != nil {
				return err
			}
			week, err := tappedInWeek(ctx, tx, u.ID, info.ID, c.today)
			if err != nil {
				return err
			}
			out = &stepv1.TakeRestDayResponse{
				RestDay:              &stepv1.RestDay{UserId: u.ID, RhythmId: info.ID, LocalDate: protoDate(fromSQLDate(day)), TakenAt: timestamppb.New(taken)},
				RestDaysLeftThisWeek: int32(tempo.RestDaysLeft(week)),
			}
			return nil
		}
		if info.Ended {
			return failed("this rhythm has ended")
		}
		if err := checkToday(m.GetLocalDate(), c.today); err != nil {
			return err
		}
		if err := checkNotBehind(ctx, tx, u.ID, info.ID, c.today); err != nil {
			return err
		}
		var hasStep, already bool
		if err := tx.QueryRow(ctx, `SELECT
			EXISTS (SELECT 1 FROM steps s JOIN step_counts k ON k.step_id = s.id AND k.rhythm_id = $2
				WHERE s.user_id = $1 AND s.local_date = $3),
			EXISTS (SELECT 1 FROM rest_days WHERE user_id = $1 AND rhythm_id = $2 AND local_date = $3)`,
			u.ID, info.ID, sqlDate(c.today)).Scan(&hasStep, &already); err != nil {
			return err
		}
		tapped, err := tappedInWeek(ctx, tx, u.ID, info.ID, c.today)
		if err != nil {
			return err
		}
		if err := checkRestDay(tempo, hasStep, already, tapped); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO rest_days (user_id, rhythm_id, local_date, taken_at) VALUES ($1, $2, $3, $4)",
			u.ID, info.ID, sqlDate(c.today), c.now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE requests SET local_date = $3 WHERE user_id = $1 AND request_id = $2",
			u.ID, m.GetRequestId(), sqlDate(c.today)); err != nil {
			return err
		}
		if err := outbox.Add(ctx, tx, &stepv1.RestDayTaken{
			OccurredAt: timestamppb.New(c.now), UserId: u.ID, RhythmId: info.ID, LocalDate: protoDate(c.today),
		}); err != nil {
			return err
		}
		out = &stepv1.TakeRestDayResponse{
			RestDay:              &stepv1.RestDay{UserId: u.ID, RhythmId: info.ID, LocalDate: protoDate(c.today), TakenAt: timestamppb.New(c.now)},
			RestDaysLeftThisWeek: int32(tempo.RestDaysLeft(tapped + 1)),
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(rpcRest, err)
	}
	return connect.NewResponse(out), nil
}

// tappedInWeek counts the rest days taken with a tap in the ISO week of day.
func tappedInWeek(ctx context.Context, q querier, userID, rhythmID string, day momentumcalc.Date) (int, error) {
	from, to := weekRange(day)
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM rest_days WHERE user_id = $1 AND rhythm_id = $2
		AND local_date BETWEEN $3 AND $4`, userID, rhythmID, sqlDate(from), sqlDate(to)).Scan(&n)
	return n, err
}

// CancelRestDay implements StepService.CancelRestDay.
//
// Only today's rest day can be cancelled: a closed day never changes.
func (s *Service) CancelRestDay(ctx context.Context, req *connect.Request[stepv1.CancelRestDayRequest]) (*connect.Response[stepv1.CancelRestDayResponse], error) {
	u := auth.MustUser(ctx)
	m := req.Msg
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		replay, err := claimRequest(ctx, tx, u.ID, m.GetRequestId(), rpcCancel, m.GetRhythmId())
		if err != nil || replay {
			return err
		}
		if err := lockPerson(ctx, tx, u.ID, m.GetRhythmId()); err != nil {
			return err
		}
		c, err := s.caller(ctx, tx, u)
		if err != nil {
			return err
		}
		day := momentumcalc.FromProtoDate(m.GetLocalDate())
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM rest_days WHERE user_id = $1 AND rhythm_id = $2 AND local_date = $3)",
			u.ID, m.GetRhythmId(), sqlDate(day)).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return notFound("rest day")
		}
		if err := checkToday(m.GetLocalDate(), c.today); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM rest_days WHERE user_id = $1 AND rhythm_id = $2 AND local_date = $3",
			u.ID, m.GetRhythmId(), sqlDate(day)); err != nil {
			return err
		}
		return outbox.Add(ctx, tx, &stepv1.RestDayCancelled{
			OccurredAt: timestamppb.New(c.now), UserId: u.ID, RhythmId: m.GetRhythmId(), LocalDate: protoDate(day),
		})
	})
	if err != nil {
		return nil, s.fail(rpcCancel, err)
	}
	return connect.NewResponse(&stepv1.CancelRestDayResponse{}), nil
}

// AnyoneProcedures are the RPCs callable without a session: none.
var AnyoneProcedures []string

// NewHandler returns the StepService HTTP handler and its path, with the
// session check (auth) and request validation in front of every RPC.
func NewHandler(s *Service, v *auth.Verifier) (string, http.Handler, error) {
	validator, err := validation.New()
	if err != nil {
		return "", nil, err
	}
	path, h := stepv1connect.NewStepServiceHandler(s, connect.WithInterceptors(
		auth.NewInterceptor(v, AnyoneProcedures...),
		validator,
	))
	return path, h, nil
}

// checkOpen is what UpdateStep and RemoveStep check on the step's rhythm: the
// caller is still a current member, the rhythm has not ended, and today is
// not before a day already written.
func checkOpen(ctx context.Context, tx pgx.Tx, userID, rhythmID string, today momentumcalc.Date) error {
	info, err := loadRhythm(ctx, tx, rhythmID, userID)
	if err != nil {
		return err
	}
	if !info.Current {
		return notFound("rhythm")
	}
	if info.Ended {
		return failed("this rhythm has ended")
	}
	return checkNotBehind(ctx, tx, userID, rhythmID, today)
}

// checkNotBehind refuses a write dated before the newest day this person has
// a step or tapped rest day in the rhythm: momentum may have closed that day
// (for example after a move to a time zone further west).
func checkNotBehind(ctx context.Context, tx pgx.Tx, userID, rhythmID string, today momentumcalc.Date) error {
	var newest *time.Time
	err := tx.QueryRow(ctx, `SELECT max(d) FROM (
		SELECT s.local_date AS d FROM steps s JOIN step_counts c ON c.step_id = s.id AND c.rhythm_id = $2 WHERE s.user_id = $1
		UNION ALL SELECT local_date FROM rest_days WHERE user_id = $1 AND rhythm_id = $2) x`, userID, rhythmID).Scan(&newest)
	if err != nil {
		return err
	}
	if newest != nil && today.Before(fromSQLDate(*newest)) {
		return failed("a later day already has a step or rest day: this day is closed")
	}
	return nil
}
