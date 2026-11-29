package step

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/genproto/googleapis/type/date"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
	"github.com/SpencerPergande/momentum/pkg/momentumcalc"
)

// This file holds the rules and the grading that need no database, so unit
// tests cover them directly. Every momentum number comes from
// pkg/momentumcalc; nothing here writes the formula.

func notFound(what string) error {
	return connect.NewError(connect.CodeNotFound, fmt.Errorf("%s not found", what))
}

func invalid(msg string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
}

func failed(msg string) error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New(msg))
}

func denied(msg string) error {
	return connect.NewError(connect.CodePermissionDenied, errors.New(msg))
}

func internalErr(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	return connect.NewError(connect.CodeInternal, errors.New("internal error"))
}

// location loads an IANA zone, falling back to UTC for an empty or unknown
// name.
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

// sqlDate is d as a time for a Postgres date column.
func sqlDate(d momentumcalc.Date) time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC)
}

// fromSQLDate reads a Postgres date column.
func fromSQLDate(t time.Time) momentumcalc.Date {
	return momentumcalc.DateOf(t, time.UTC)
}

func protoDate(d momentumcalc.Date) *date.Date { return d.Proto() }

// checkToday is strict midnight: the request's local_date must be today in
// the person's zone, with no grace period.
func checkToday(local *date.Date, today momentumcalc.Date) error {
	if got := momentumcalc.FromProtoDate(local); got != today {
		return failed(fmt.Sprintf("local_date %s is not today (%s) in your time zone: only today counts", got, today))
	}
	return nil
}

// checkSize checks that the answer matches the tempo: an amount for a
// rhythm with a unit, a chosen size for one without.
func checkSize(t momentumcalc.Tempo, amount *float64, chosen stepv1.StepSize) error {
	switch {
	case t.HasUnit && amount == nil:
		return invalid("amount: this rhythm has a unit, so the step needs an amount")
	case t.HasUnit && chosen != stepv1.StepSize_STEP_SIZE_UNSPECIFIED:
		return invalid("chosen_size: this rhythm has a unit, so the step takes an amount")
	case !t.HasUnit && amount != nil:
		return invalid("amount: this rhythm has no unit, so the step takes a chosen size")
	case !t.HasUnit && chosen == stepv1.StepSize_STEP_SIZE_UNSPECIFIED:
		return invalid("chosen_size: this rhythm has no unit, so the step needs a chosen size")
	}
	return nil
}

// checkPicks checks that every pick is one of the allowed tempo picks.
func checkPicks(picks []string, allowed ...*rhythmv1.Tempo) error {
	for _, p := range picks {
		if strings.TrimSpace(p) == "" {
			return invalid("picks: a pick must not be blank")
		}
		ok := false
		for _, t := range allowed {
			if slices.Contains(t.GetPicks(), p) {
				ok = true
			}
		}
		if !ok {
			return invalid(fmt.Sprintf("picks: %q is not one of the rhythm's picks", p))
		}
	}
	return nil
}

// grade is a step's size and keep result under the tempo at the moment it
// was taken. A personal rhythm always keeps; a shared rhythm applies its
// keep rule.
func grade(t momentumcalc.Tempo, shared bool, amount *float64, chosen stepv1.StepSize) (momentumcalc.Size, bool) {
	a := 0.0
	if amount != nil {
		a = *amount
	}
	size := t.Grade(a, momentumcalc.FromStepSize(chosen))
	return size, momentumcalc.Keeps(size, shared && t.KeepSteadyOrMore)
}

// checkRestDay applies the rest-day rules to a tap on today. tapped is the
// number of rest days already taken in today's ISO week, today's included.
func checkRestDay(t momentumcalc.Tempo, hasStep, alreadyRest bool, tapped int) error {
	switch {
	case hasStep:
		return failed("today already has a step: a rest day is only for a day with no steps")
	case alreadyRest:
		return failed("today is already a rest day")
	case t.RestMode != momentumcalc.RestUpToPerWeek:
		return failed("this rhythm's tempo has no rest days to take")
	case t.RestDaysLeft(tapped) <= 0:
		return failed("this week's rest days are used up")
	}
	return nil
}

// graded is one step as it counts in one rhythm.
type graded struct {
	Date    momentumcalc.Date
	TakenAt time.Time
	Amount  float64
	Size    momentumcalc.Size
}

// buildRecord fills a momentumcalc.Record from a person's steps and rest
// days in one rhythm. A day's volume uses the tempo of its latest step.
func buildRecord(loc *time.Location, first momentumcalc.Date, hist momentumcalc.History, steps []graded, rest []momentumcalc.Date) momentumcalc.Record {
	rec := momentumcalc.Record{
		Loc:        loc,
		First:      first,
		History:    hist,
		Steps:      map[momentumcalc.Date]momentumcalc.Steps{},
		TappedRest: map[momentumcalc.Date]bool{},
	}
	latest := map[momentumcalc.Date]time.Time{}
	for _, s := range steps {
		d := rec.Steps[s.Date]
		d.Count++
		d.Amount += s.Amount
		d.Largest = max(d.Largest, s.Size)
		rec.Steps[s.Date] = d
		if s.TakenAt.After(latest[s.Date]) || d.Count == 1 {
			latest[s.Date] = s.TakenAt
		}
	}
	for day, d := range rec.Steps {
		t, _ := hist.At(latest[day])
		d.HasUnit, d.Small = t.HasUnit, t.Steady
		rec.Steps[day] = d
	}
	for _, d := range rest {
		rec.TappedRest[d] = true
	}
	return rec
}

// dayTotals is the day's gain so far and the day's total amount in the
// rhythm's unit (0 without a unit), both from momentumcalc.
func dayTotals(rec momentumcalc.Record, day momentumcalc.Date) (gain, amount float64) {
	if day.Before(rec.First) {
		rec.First = day
	}
	today, _ := rec.Today(day)
	s := rec.Steps[day]
	if s.Count > 0 && s.HasUnit {
		amount = s.Amount
	}
	return today.Gain, amount
}

// weekDays are the seven local days of the ISO week of d.
func weekRange(d momentumcalc.Date) (start, end momentumcalc.Date) {
	start = d.WeekStart()
	return start, start.AddDays(6)
}
