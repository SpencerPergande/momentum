package momentumcalc

import (
	"fmt"
	"slices"
	"sort"
	"time"
)

// Date is a local calendar day, with no time zone.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// DateOf is t's calendar date in loc.
func DateOf(t time.Time, loc *time.Location) Date {
	y, m, d := t.In(loc).Date()
	return Date{y, m, d}
}

// noon is the date at 12:00 UTC, which is safe for day arithmetic.
func (d Date) noon() time.Time {
	return time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, time.UTC)
}

// AddDays returns the date n days later (or earlier for negative n).
func (d Date) AddDays(n int) Date {
	return DateOf(d.noon().AddDate(0, 0, n), time.UTC)
}

// DaysSince is the number of days from e to d (negative when d is before
// e).
func (d Date) DaysSince(e Date) int {
	return int(d.noon().Sub(e.noon()).Hours() / 24)
}

// Before reports whether d is before e.
func (d Date) Before(e Date) bool { return d.DaysSince(e) < 0 }

// Weekday is the date's day of the week.
func (d Date) Weekday() time.Weekday { return d.noon().Weekday() }

// WeekStart is the Monday of d's ISO week. Weeks run Monday to Sunday.
func (d Date) WeekStart() Date {
	off := (int(d.Weekday()) + 6) % 7 // Monday 0 ... Sunday 6
	return d.AddDays(-off)
}

// Start is the instant the day starts in loc. On a day whose midnight is
// skipped by a daylight-saving change, it is the first instant of the day.
func (d Date) Start(loc *time.Location) time.Time {
	t := time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc)
	if DateOf(t, loc) != d {
		// time.Date normalized a missing midnight back into the day
		// before; step forward to the day's first hour.
		t = time.Date(d.Year, d.Month, d.Day, 1, 0, 0, 0, loc)
	}
	return t
}

// End is the instant the next day starts in loc: when d closes.
func (d Date) End(loc *time.Location) time.Time { return d.AddDays(1).Start(loc) }

// String formats the date as YYYY-MM-DD.
func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day) }

// RestMode is the kind of rest-day rule. The values match
// momentum.rhythm.v1.RestDayMode.
type RestMode int32

// Rest-day modes.
const (
	RestUnspecified RestMode = 0
	RestNone        RestMode = 1
	RestUpToPerWeek RestMode = 2
	RestScheduled   RestMode = 3
)

// Tempo is what the formula needs from a rhythm's tempo.
type Tempo struct {
	HasUnit bool
	// Typical Light amount, the small step, and the Strong threshold, in
	// the unit. All 0 without a unit.
	Light, Steady, Strong float64
	RestMode              RestMode
	// PerWeek is the weekly allowance for RestUpToPerWeek.
	PerWeek int
	// Weekdays are the scheduled rest days for RestScheduled.
	Weekdays []time.Weekday
	// KeepSteadyOrMore is true for KEEP_RULE_STEADY_OR_MORE.
	KeepSteadyOrMore bool
}

// Grade sizes an amount under t. Without a unit, chosen is the size.
func (t Tempo) Grade(amount float64, chosen Size) Size {
	if !t.HasUnit {
		return chosen
	}
	return Grade(amount, t.Steady, t.Strong)
}

// ScheduledRest reports whether d is a scheduled rest day under t.
func (t Tempo) ScheduledRest(d Date) bool {
	return t.RestMode == RestScheduled && slices.Contains(t.Weekdays, d.Weekday())
}

// RestDaysLeft is the number of rest days still allowed in the ISO week,
// given the rest days already tapped in it. Only RestUpToPerWeek allows
// tapped rest days; the other modes give 0.
func (t Tempo) RestDaysLeft(tappedThisWeek int) int {
	if t.RestMode != RestUpToPerWeek {
		return 0
	}
	return max(0, t.PerWeek-tappedThisWeek)
}

// Classify decides a day's outcome. hasStep wins over any rest day ("take a
// step instead"). A tapped rest day or a scheduled weekday is Rest. Today
// with neither is Open, and a closed day with neither is Missed.
func Classify(t Tempo, d Date, hasStep, tappedRest, closed bool) Outcome {
	switch {
	case hasStep:
		return Stepped
	case tappedRest || t.ScheduledRest(d):
		return Rest
	case closed:
		return Missed
	}
	return Open
}

// Version is a tempo and the instant it took effect.
type Version struct {
	From  time.Time
	Tempo Tempo
}

// History is a rhythm's tempo versions. Both services keep one from
// RhythmCreated and TempoChanged, so they classify past days the same way.
type History []Version

// Add records a version, keeping the history sorted by From.
func (h History) Add(v Version) History {
	h = append(h, v)
	sort.SliceStable(h, func(i, j int) bool { return h[i].From.Before(h[j].From) })
	return h
}

// At is the tempo in force at instant t: the latest version from t or
// before. Before the first version it is the first version. ok is false for
// an empty history.
func (h History) At(t time.Time) (tempo Tempo, ok bool) {
	if len(h) == 0 {
		return Tempo{}, false
	}
	tempo = h[0].Tempo
	for _, v := range h {
		if v.From.After(t) {
			break
		}
		tempo = v.Tempo
	}
	return tempo, true
}

// On is the tempo that decides day d's rest rule: the one in force just
// before d closes in loc. A change during the day applies to the whole day,
// because the day closes under it.
func (h History) On(d Date, loc *time.Location) (Tempo, bool) {
	return h.At(d.End(loc).Add(-time.Nanosecond))
}
