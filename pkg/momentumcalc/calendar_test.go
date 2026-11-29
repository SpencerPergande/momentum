package momentumcalc

import (
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/type/dayofweek"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestDateArithmetic(t *testing.T) {
	d := Date{2026, time.February, 28}
	if got := d.AddDays(1); got != (Date{2026, time.March, 1}) {
		t.Errorf("Feb 28 + 1: %v", got)
	}
	if got := (Date{2028, time.February, 28}).AddDays(1); got != (Date{2028, time.February, 29}) {
		t.Errorf("leap year: %v", got)
	}
	if got := (Date{2027, time.January, 1}).DaysSince(Date{2026, time.December, 25}); got != 7 {
		t.Errorf("DaysSince: %d", got)
	}
	if !(Date{2026, 11, 28}).Before(Date{2026, 11, 29}) {
		t.Error("Before")
	}
	if s := (Date{2026, 3, 8}).String(); s != "2026-03-08" {
		t.Errorf("String: %s", s)
	}
}

func TestWeekStartsOnMonday(t *testing.T) {
	cases := map[Date]Date{
		{2026, 11, 29}: {2026, 11, 23}, // Sunday
		{2026, 11, 23}: {2026, 11, 23}, // Monday
		{2026, 11, 25}: {2026, 11, 23}, // Wednesday
		{2027, 1, 1}:   {2026, 12, 28}, // across a year
	}
	for d, want := range cases {
		if got := d.WeekStart(); got != want {
			t.Errorf("WeekStart(%v) = %v, want %v", d, got, want)
		}
	}
}

func TestLocalMidnightAndDaylightSaving(t *testing.T) {
	ny := mustLoc(t, "America/New_York")
	// 2026-03-08 has 23 hours in New York, 2026-11-01 has 25.
	for _, c := range []struct {
		d     Date
		hours float64
	}{{Date{2026, 3, 8}, 23}, {Date{2026, 11, 1}, 25}, {Date{2026, 6, 1}, 24}} {
		if got := c.d.End(ny).Sub(c.d.Start(ny)).Hours(); got != c.hours {
			t.Errorf("%v is %v hours, want %v", c.d, got, c.hours)
		}
	}
	// 23:30 local is still the same day; 00:00 local is the next.
	late := time.Date(2026, 11, 28, 23, 30, 0, 0, ny)
	if got := DateOf(late, ny); got != (Date{2026, 11, 28}) {
		t.Errorf("23:30: %v", got)
	}
	if got := DateOf(late.Add(30*time.Minute), ny); got != (Date{2026, 11, 29}) {
		t.Errorf("midnight: %v", got)
	}
	// The same instant is a different local day in another zone.
	tokyo := mustLoc(t, "Asia/Tokyo")
	if DateOf(late, tokyo) == DateOf(late, ny) {
		t.Error("New York and Tokyo agree at 23:30 New York time")
	}
}

func TestMissingMidnight(t *testing.T) {
	// Santiago skips 00:00 to 01:00 on 2026-09-06.
	scl := mustLoc(t, "America/Santiago")
	d := Date{2026, 9, 6}
	start := d.Start(scl)
	if DateOf(start, scl) != d {
		t.Fatalf("start %v is not on %v", start, d)
	}
	if DateOf(start.Add(-time.Nanosecond), scl) != d.AddDays(-1) {
		t.Fatalf("the instant before %v is not the day before", start)
	}
}

func TestRestRules(t *testing.T) {
	sunday := Date{2026, 11, 29}
	sched := Tempo{RestMode: RestScheduled, Weekdays: []time.Weekday{time.Sunday}}
	if !sched.ScheduledRest(sunday) || sched.ScheduledRest(sunday.AddDays(1)) {
		t.Error("scheduled Sunday")
	}
	if sched.RestDaysLeft(0) != 0 {
		t.Error("scheduled mode offers no tapped rest days")
	}
	upTo := Tempo{RestMode: RestUpToPerWeek, PerWeek: 2}
	if upTo.RestDaysLeft(0) != 2 || upTo.RestDaysLeft(2) != 0 || upTo.RestDaysLeft(3) != 0 {
		t.Error("RestDaysLeft")
	}
	if (Tempo{RestMode: RestNone}).RestDaysLeft(0) != 0 {
		t.Error("no rest days")
	}
	cases := []struct {
		hasStep, tapped, closed bool
		d                       Date
		want                    Outcome
	}{
		{true, true, true, sunday, Stepped}, // a step replaces the rest day
		{false, false, true, sunday, Rest},  // scheduled, no tap
		{false, true, true, sunday.AddDays(1), Rest},
		{false, false, true, sunday.AddDays(1), Missed},
		{false, false, false, sunday.AddDays(1), Open},
	}
	for i, c := range cases {
		if got := Classify(sched, c.d, c.hasStep, c.tapped, c.closed); got != c.want {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
}

func TestHistory(t *testing.T) {
	ny := mustLoc(t, "America/New_York")
	t0 := time.Date(2026, 11, 1, 9, 0, 0, 0, ny)
	a := Tempo{RestMode: RestNone}
	b := Tempo{RestMode: RestScheduled, Weekdays: []time.Weekday{time.Sunday}}
	var h History
	if _, ok := h.At(t0); ok {
		t.Fatal("empty history")
	}
	h = h.Add(Version{From: t0.Add(48 * time.Hour), Tempo: b})
	h = h.Add(Version{From: t0, Tempo: a})
	if got, _ := h.At(t0.Add(-time.Hour)); got.RestMode != RestNone {
		t.Error("before the first version")
	}
	if got, _ := h.At(t0.Add(47 * time.Hour)); got.RestMode != RestNone {
		t.Error("between versions")
	}
	// A change during Nov 3 decides Nov 3, because the day closes under it.
	if got, _ := h.On(Date{2026, 11, 3}, ny); got.RestMode != RestScheduled {
		t.Error("a change during the day")
	}
	if got, _ := h.On(Date{2026, 11, 2}, ny); got.RestMode != RestNone {
		t.Error("the day before the change")
	}
}

func TestGradeAndKeep(t *testing.T) {
	tempo := Tempo{HasUnit: true, Light: 0.5, Steady: 1, Strong: 3}
	for _, c := range []struct {
		a    float64
		want Size
	}{{0.1, SizeLight}, {0.99, SizeLight}, {1, SizeSteady}, {2.99, SizeSteady}, {3, SizeStrong}, {50, SizeStrong}} {
		if got := tempo.Grade(c.a, SizeUnspecified); got != c.want {
			t.Errorf("Grade(%v) = %v, want %v", c.a, got, c.want)
		}
	}
	if (Tempo{}).Grade(0, SizeStrong) != SizeStrong {
		t.Error("no unit uses the chosen size")
	}
	if !Keeps(SizeLight, false) || Keeps(SizeLight, true) || !Keeps(SizeSteady, true) {
		t.Error("Keeps")
	}
}

func TestDisplayGain(t *testing.T) {
	for g, want := range map[float64]int{0: 1, 0.4: 1, 1.49: 1, 1.5: 2, 7.6: 8, 10: 10} {
		if got := DisplayGain(g); got != want {
			t.Errorf("DisplayGain(%v) = %d, want %d", g, got, want)
		}
	}
}

func TestPreviewWithoutUnit(t *testing.T) {
	prev := State{Momentum: 50, Chain: 2}
	p := PreviewGains(prev, Steps{}, Tempo{})
	if p.Base != 45 || p.ChainWithToday != 3 {
		t.Fatalf("base %v chain %d", p.Base, p.ChainWithToday)
	}
	if p.LightGain != Gain(3, 0.85) || p.SteadyGain != Gain(3, 1) || p.StrongGain != Gain(3, 1.2) {
		t.Fatalf("gains %+v", p)
	}
	// After a Strong step, another Light step cannot lower the day's size.
	p = PreviewGains(prev, Steps{Count: 1, Largest: SizeStrong}, Tempo{})
	if p.LightGain != Gain(3, 1.2) {
		t.Fatalf("light after strong: %v", p.LightGain)
	}
}

func TestProvisionalStates(t *testing.T) {
	prev := State{Momentum: 40, Chain: 4, Streak: 4}
	if got := Provisional(prev, Open, Steps{}); got.Momentum != 36 || got.Streak != 4 || got.Gain != 0 {
		t.Errorf("open: %+v", got)
	}
	if got := Provisional(prev, Rest, Steps{}); got.Momentum != 40 || got.Chain != 4 {
		t.Errorf("rest: %+v", got)
	}
	if got := Provisional(prev, Stepped, steady); got.Chain != 5 || got.Streak != 5 || got.Gain != Gain(5, 1) {
		t.Errorf("stepped: %+v", got)
	}
}

func TestFromTempo(t *testing.T) {
	got := FromTempo(&rhythmv1.Tempo{
		Unit: "miles", LightAmount: 0.5, SteadyAmount: 1, StrongAmount: 3,
		RestDays: &rhythmv1.RestDays{
			Mode:     rhythmv1.RestDayMode_REST_DAY_MODE_SCHEDULED,
			Weekdays: []dayofweek.DayOfWeek{dayofweek.DayOfWeek_SUNDAY, dayofweek.DayOfWeek_MONDAY},
		},
		KeepRule: rhythmv1.KeepRule_KEEP_RULE_STEADY_OR_MORE,
	})
	if !got.HasUnit || got.Steady != 1 || got.RestMode != RestScheduled || !got.KeepSteadyOrMore {
		t.Fatalf("%+v", got)
	}
	if len(got.Weekdays) != 2 || got.Weekdays[0] != time.Sunday || got.Weekdays[1] != time.Monday {
		t.Fatalf("weekdays %v", got.Weekdays)
	}
	if FromTempo(nil).HasUnit {
		t.Fatal("nil tempo")
	}
	d := Date{2026, 11, 29}
	if FromProtoDate(d.Proto()) != d {
		t.Fatal("date round trip")
	}
}

func TestRecord(t *testing.T) {
	ny := mustLoc(t, "America/New_York")
	first := Date{2026, 11, 2} // a Monday
	created := first.Start(ny).Add(9 * time.Hour)
	r := Record{
		Loc:        ny,
		First:      first,
		History:    History{}.Add(Version{From: created, Tempo: Tempo{RestMode: RestScheduled, Weekdays: []time.Weekday{time.Sunday}}}),
		Steps:      map[Date]Steps{},
		TappedRest: map[Date]bool{},
	}
	// Monday to Saturday stepped, Sunday scheduled rest, Monday missed.
	for i := range 6 {
		r.Steps[first.AddDays(i)] = steady
	}
	s := r.Through(first.AddDays(7))
	want := Replay(State{}, append(append(days(6, Day{Stepped, steady}), Day{Outcome: Rest}), Day{Outcome: Missed}))
	if s != want {
		t.Fatalf("Through: %+v, want %+v", s, want)
	}
	if s.Chain != 3 || s.DaysOff != 1 {
		t.Fatalf("chain %d days off %d", s.Chain, s.DaysOff)
	}
	// Today (Tuesday) with a step: chain 4, and the gain matches Close.
	today := first.AddDays(8)
	r.Steps[today] = steady
	got, prev := r.Today(today)
	if prev != s || got.Chain != 4 || got.Gain != Gain(4, 1) {
		t.Fatalf("today %+v prev %+v", got, prev)
	}
	// Before the first day nothing counts.
	if got := r.Through(first.AddDays(-1)); got != (State{}) {
		t.Fatalf("before first: %+v", got)
	}
	if got, _ := r.Today(first.AddDays(-1)); got != (Today{}) {
		t.Fatalf("today before first: %+v", got)
	}
	// A tapped rest day today is Rest; a step replaces it.
	delete(r.Steps, today)
	r.TappedRest[today] = true
	if got, _ := r.Today(today); got.Momentum != s.Momentum {
		t.Fatalf("rest today: %+v", got)
	}
}
