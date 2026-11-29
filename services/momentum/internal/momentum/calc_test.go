package momentum

import (
	"math"
	"testing"
	"time"

	momentumv1 "github.com/SpencerPergande/momentum/gen/go/momentum/momentum/v1"
	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
	"github.com/SpencerPergande/momentum/pkg/clock"
	calc "github.com/SpencerPergande/momentum/pkg/momentumcalc"
)

var newYork = mustLoc("America/New_York")

func mustLoc(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.05 {
		t.Fatalf("%s = %.3f, want %.1f", name, got, want)
	}
}

// steadyRec is a rhythm without a unit, no rest days, that starts on first
// with a Steady step on each day of stepDays (days after first).
func steadyRec(loc *time.Location, first calc.Date, stepDays ...int) calc.Record {
	rec := calc.Record{
		Loc:        loc,
		First:      first,
		History:    calc.History{{From: first.Start(loc), Tempo: calc.Tempo{RestMode: calc.RestNone}}},
		Steps:      map[calc.Date]calc.Steps{},
		TappedRest: map[calc.Date]bool{},
	}
	for _, n := range stepDays {
		rec.Steps[first.AddDays(n)] = calc.Steps{Count: 1, Largest: calc.SizeSteady}
	}
	return rec
}

func seq(from, to int) []int {
	var out []int
	for i := from; i < to; i++ {
		out = append(out, i)
	}
	return out
}

// closeWith drives the close the way the service does: it advances the
// clock and closes every day the clock allows, one catch-up at a time.
type closer struct {
	clk    *clock.Fake
	rec    calc.Record
	state  calc.State
	next   calc.Date
	closed []closedDay
}

func (c *closer) run() {
	through := lastClosable(c.clk.Now(), c.rec.Loc)
	days := planClose(c.rec, c.state, c.next, through)
	for _, d := range days {
		c.state, c.next = d.State, d.Date.AddDays(1)
	}
	c.closed = append(c.closed, days...)
}

func TestDayCloseWithFakeClock(t *testing.T) {
	first := calc.Date{Year: 2026, Month: 3, Day: 1}
	rec := steadyRec(newYork, first, seq(0, 30)...)
	c := &closer{clk: clock.NewFake(first.Start(newYork).Add(12 * time.Hour)), rec: rec, next: first}

	checkpoints := map[int]float64{6: 28.3, 29: 93.5} // index of the day just closed
	for i := 0; i < 33; i++ {
		d := first.AddDays(i)
		c.clk.Set(d.End(newYork).Add(CloseGrace))
		c.run()
		if len(c.closed) != i+1 {
			t.Fatalf("after day %d: %d days closed", i, len(c.closed))
		}
		if want, ok := checkpoints[i]; ok {
			near(t, d.String(), c.state.Momentum, want)
		}
	}
	// Days 30, 31 and 32 had no step: 93.5 faded three times is 68.2.
	near(t, "after 3 missed days", c.state.Momentum, 68.2)
	for _, d := range c.closed[30:] {
		if d.Outcome != calc.Missed || d.Gain != 0 {
			t.Fatalf("%s: %+v", d.Date, d)
		}
	}
	if c.state.Chain != 15/2/2 || c.state.DaysOff != 3 || c.state.Streak != 0 {
		t.Fatalf("state = %+v", c.state)
	}
	if got := rec.Through(first.AddDays(32)); got != c.state {
		t.Fatalf("Through = %+v, closed state = %+v", got, c.state)
	}
}

func TestClosedDaysMatchThrough(t *testing.T) {
	first := calc.Date{Year: 2026, Month: 3, Day: 1}
	rec := steadyRec(newYork, first, 0, 1, 2, 5, 6, 9)
	rec.Steps[first.AddDays(1)] = calc.Steps{Count: 3, Largest: calc.SizeStrong, HasUnit: true, Amount: 9, Small: 3}
	rec.TappedRest[first.AddDays(3)] = true
	rec.TappedRest[first.AddDays(7)] = true
	days := planClose(rec, calc.State{}, first, first.AddDays(12))
	if len(days) != 13 {
		t.Fatalf("%d days", len(days))
	}
	for i, d := range days {
		if want := rec.Through(first.AddDays(i)); d.State != want {
			t.Fatalf("%s: closed %+v, Through %+v", d.Date, d.State, want)
		}
	}
	if days[1].DayAmount != 9 || days[0].DayAmount != 0 {
		t.Fatalf("day amounts %v %v", days[0].DayAmount, days[1].DayAmount)
	}
	if days[3].Outcome != calc.Rest || days[4].Outcome != calc.Missed {
		t.Fatalf("outcomes %v %v", days[3].Outcome, days[4].Outcome)
	}
}

func TestScheduledSundayRestNeedsNoTap(t *testing.T) {
	// 2026-03-02 is a Monday.
	first := calc.Date{Year: 2026, Month: 3, Day: 2}
	rec := steadyRec(newYork, first, 0, 1, 2, 3, 4, 5, 7)
	rec.History = calc.History{{From: first.Start(newYork), Tempo: calc.Tempo{
		RestMode: calc.RestScheduled, Weekdays: []time.Weekday{time.Sunday},
	}}}
	days := planClose(rec, calc.State{}, first, first.AddDays(7))
	sunday := days[6]
	if sunday.Date.Weekday() != time.Sunday || sunday.Outcome != calc.Rest || sunday.Gain != 0 {
		t.Fatalf("sunday = %+v", sunday)
	}
	if sunday.State != days[5].State {
		t.Fatalf("a rest day must hold everything: %+v vs %+v", sunday.State, days[5].State)
	}
	if days[7].State.Chain != 7 || days[7].State.Streak != 7 {
		t.Fatalf("rest day must not break the chain: %+v", days[7].State)
	}
}

func TestLastClosableAndDaylightSaving(t *testing.T) {
	// US spring forward: 2026-03-08 has 23 hours in New York. It ends at
	// 04:00 UTC (midnight EDT).
	end := time.Date(2026, 3, 9, 4, 0, 0, 0, time.UTC)
	d := calc.Date{Year: 2026, Month: 3, Day: 8}
	if !d.End(newYork).Equal(end) {
		t.Fatalf("End = %v", d.End(newYork))
	}
	for _, c := range []struct {
		now  time.Time
		want calc.Date
	}{
		{end.Add(-time.Second), d.AddDays(-1)},
		{end, d.AddDays(-1)},
		{end.Add(CloseGrace - time.Second), d.AddDays(-1)},
		{end.Add(CloseGrace), d},
		{end.Add(time.Hour), d},
	} {
		if got := lastClosable(c.now, newYork); got != c.want {
			t.Errorf("lastClosable(%v) = %v, want %v", c.now, got, c.want)
		}
	}

	// Fall back: 2026-11-01 has 25 hours; it ends at 05:00 UTC.
	fall := calc.Date{Year: 2026, Month: 11, Day: 1}
	end = time.Date(2026, 11, 2, 5, 0, 0, 0, time.UTC)
	if !fall.End(newYork).Equal(end) {
		t.Fatalf("End = %v", fall.End(newYork))
	}
	if got := lastClosable(end.Add(CloseGrace-time.Second), newYork); got != fall.AddDays(-1) {
		t.Errorf("fall back: closed early: %v", got)
	}
	if got := lastClosable(end.Add(CloseGrace), newYork); got != fall {
		t.Errorf("fall back: %v", got)
	}

	// The same instant closes different days in different zones.
	now := time.Date(2026, 6, 10, 12, 30, 0, 0, time.UTC)
	if got := lastClosable(now, newYork); got != (calc.Date{Year: 2026, Month: 6, Day: 9}) {
		t.Errorf("New York: %v", got)
	}
	if got := lastClosable(now, mustLoc("Pacific/Auckland")); got != (calc.Date{Year: 2026, Month: 6, Day: 10}) {
		t.Errorf("Auckland: %v", got)
	}
}

func TestDaylightSavingDayClosesOnce(t *testing.T) {
	first := calc.Date{Year: 2026, Month: 3, Day: 6}
	rec := steadyRec(newYork, first, 0, 1, 2, 3, 4)
	c := &closer{clk: clock.NewFake(first.Start(newYork)), rec: rec, next: first}
	// Just before the end of the 23-hour day of Mar 8, then just after.
	c.clk.Set(time.Date(2026, 3, 9, 4, 1, 0, 0, time.UTC))
	c.run()
	if len(c.closed) != 2 || c.next != (calc.Date{Year: 2026, Month: 3, Day: 8}) {
		t.Fatalf("closed %d days, next %v", len(c.closed), c.next)
	}
	c.clk.Set(time.Date(2026, 3, 9, 4, 2, 0, 0, time.UTC))
	c.run()
	c.run()
	if len(c.closed) != 3 || c.closed[2].Date != (calc.Date{Year: 2026, Month: 3, Day: 8}) {
		t.Fatalf("closed = %+v", c.closed)
	}
}

func TestCatchUpAfterLongGap(t *testing.T) {
	first := calc.Date{Year: 2025, Month: 1, Day: 10}
	rec := steadyRec(newYork, first, seq(0, 10)...)
	clk := clock.NewFake(first.AddDays(10).Start(newYork))
	c := &closer{clk: clk, rec: rec, next: first}
	c.run() // days 0 to 8
	if len(c.closed) != 9 {
		t.Fatalf("%d closed", len(c.closed))
	}
	// Down for more than a year, then the clock jumps.
	clk.Set(first.AddDays(500).Start(newYork).Add(time.Hour))
	c.run()
	if len(c.closed) != 500 || c.closed[499].Date != first.AddDays(499) {
		t.Fatalf("%d closed, last %v", len(c.closed), c.closed[len(c.closed)-1].Date)
	}
	for i, d := range c.closed {
		if want := first.AddDays(i); d.Date != want {
			t.Fatalf("day %d is %v, want %v (no gaps, no repeats)", i, d.Date, want)
		}
	}
	if got := rec.Through(first.AddDays(499)); got != c.state {
		t.Fatalf("Through = %+v, closed state = %+v", got, c.state)
	}
	if c.state.Momentum >= 1 || c.state.DaysOff != 490 {
		t.Fatalf("state = %+v", c.state)
	}
	c.run()
	if len(c.closed) != 500 {
		t.Fatal("closing again must close nothing")
	}
}

func scoreAt(rec calc.Record, now time.Time) score {
	return computeScore(scoreInput{RhythmID: "r", Rec: rec, Now: now, Next: rec.First})
}

func kinds(sc *momentumv1.RhythmScore) []momentumv1.SquareKind {
	var out []momentumv1.SquareKind
	for _, s := range sc.Squares {
		out = append(out, s.Kind)
	}
	return out
}

func TestSquares(t *testing.T) {
	first := calc.Date{Year: 2026, Month: 3, Day: 1}
	today := first.AddDays(6)
	rec := steadyRec(newYork, first)
	rec.Steps[first] = calc.Steps{Count: 2, Largest: calc.SizeStrong}
	rec.Steps[first.AddDays(1)] = calc.Steps{Count: 1, Largest: calc.SizeLight}
	rec.Steps[first.AddDays(2)] = calc.Steps{Count: 1, Largest: calc.SizeSteady}
	rec.TappedRest[first.AddDays(3)] = true
	// first+4 and first+5 are missed; today has no step yet.
	sc := scoreAt(rec, today.Start(newYork).Add(9*time.Hour)).Score

	if len(sc.Squares) != 35 {
		t.Fatalf("%d squares", len(sc.Squares))
	}
	last := sc.Squares[34]
	if calc.FromProtoDate(last.LocalDate) != today || calc.FromProtoDate(sc.Squares[0].LocalDate) != today.AddDays(-34) {
		t.Fatalf("squares run %v to %v", sc.Squares[0].LocalDate, last.LocalDate)
	}
	k := kinds(sc)
	want := []momentumv1.SquareKind{
		momentumv1.SquareKind_SQUARE_KIND_STRONG, // the largest size of the day
		momentumv1.SquareKind_SQUARE_KIND_LIGHT,
		momentumv1.SquareKind_SQUARE_KIND_STEADY,
		momentumv1.SquareKind_SQUARE_KIND_REST,
		momentumv1.SquareKind_SQUARE_KIND_EMPTY,
		momentumv1.SquareKind_SQUARE_KIND_EMPTY,
		momentumv1.SquareKind_SQUARE_KIND_EMPTY, // today, outlined by the client
	}
	if got := k[28:]; len(got) != 7 {
		t.Fatalf("tail %v", got)
	} else {
		for i, w := range want {
			if got[i] != w {
				t.Errorf("square %d = %v, want %v", i, got[i], w)
			}
		}
	}
	for i, kind := range k[:28] {
		if kind != momentumv1.SquareKind_SQUARE_KIND_EMPTY {
			t.Errorf("square %d before the first day = %v", i, kind)
		}
	}

	// A step today fills today's square, and a rest day shows as rest.
	rec.Steps[today] = calc.Steps{Count: 1, Largest: calc.SizeStrong}
	if got := kinds(scoreAt(rec, today.Start(newYork).Add(time.Hour)).Score)[34]; got != momentumv1.SquareKind_SQUARE_KIND_STRONG {
		t.Errorf("today with a step = %v", got)
	}
	delete(rec.Steps, today)
	rec.TappedRest[today] = true
	if got := kinds(scoreAt(rec, today.Start(newYork).Add(time.Hour)).Score)[34]; got != momentumv1.SquareKind_SQUARE_KIND_REST {
		t.Errorf("today with a rest day = %v", got)
	}
}

func TestSquaresPreferStoredClosedDays(t *testing.T) {
	first := calc.Date{Year: 2026, Month: 3, Day: 1}
	rec := steadyRec(newYork, first)
	in := scoreInput{RhythmID: "r", Rec: rec, Now: first.AddDays(1).Start(newYork).Add(time.Hour), Next: first.AddDays(1),
		Base:   calc.State{Momentum: 10, Chain: 3, Streak: 3},
		Closed: map[calc.Date]squareInfo{first: {Outcome: calc.Stepped, Largest: calc.SizeStrong}}}
	k := kinds(computeScore(in).Score)
	if k[33] != momentumv1.SquareKind_SQUARE_KIND_STRONG {
		t.Fatalf("stored day = %v", k[33])
	}
}

func TestStatusInputs(t *testing.T) {
	first := calc.Date{Year: 2026, Month: 3, Day: 2} // a Monday
	// Steps on days 0, 1, 2, then 3 days off (3, 4, 5); today is day 6.
	rec := steadyRec(newYork, first, 0, 1, 2)
	rec.History = calc.History{{From: first.Start(newYork), Tempo: calc.Tempo{RestMode: calc.RestUpToPerWeek, PerWeek: 2}}}
	today := first.AddDays(6)
	now := today.Start(newYork).Add(8 * time.Hour)

	sc := scoreAt(rec, now).Score
	if sc.Streak != 0 || sc.DaysOff != 3 || sc.StepsToday != 0 || sc.RestDayToday || sc.RestDaysLeftThisWeek != 2 {
		t.Fatalf("no step today: %+v", sc)
	}
	// Chain 3 halved three times is 0 (3/2=1, 1/2=0).
	if sc.Chain != 0 {
		t.Fatalf("chain = %d", sc.Chain)
	}
	closedMomentum := rec.Through(today.AddDays(-1)).Momentum
	near(t, "momentum before the first step today", sc.Momentum, calc.Fade*closedMomentum)
	if sc.TodayGain != 0 {
		t.Fatalf("today gain = %v", sc.TodayGain)
	}

	// Two steps today: back on track, day 1, and days off stay for the tile.
	rec.Steps[today] = calc.Steps{Count: 2, Largest: calc.SizeSteady}
	sc = scoreAt(rec, now).Score
	if sc.Streak != 1 || sc.DaysOff != 3 || sc.StepsToday != 2 || sc.Chain != 1 ||
		sc.LargestSizeToday != stepv1.StepSize_STEP_SIZE_STEADY || sc.TodayGain <= 0 {
		t.Fatalf("two steps today: %+v", sc)
	}
	if want := calc.Fade*closedMomentum + sc.TodayGain; math.Abs(sc.Momentum-want) > 1e-9 {
		t.Fatalf("momentum %v, want %v", sc.Momentum, want)
	}

	// Rest days used this ISO week lower the allowance; today's tap counts.
	delete(rec.Steps, today)
	rec.TappedRest[first.AddDays(4)] = true
	rec.TappedRest[today] = true
	sc = scoreAt(rec, now).Score
	if !sc.RestDayToday || sc.RestDaysLeftThisWeek != 0 || sc.Momentum != closedState(rec, today).Momentum {
		t.Fatalf("rest day today: %+v", sc)
	}
	// Last week's taps do not count: Sunday (day 6) is in the week of day 0.
	rec2 := steadyRec(newYork, first)
	rec2.History = rec.History
	rec2.TappedRest[first.AddDays(1)] = true
	next := first.AddDays(7).Start(newYork).Add(time.Hour)
	if got := scoreAt(rec2, next).Score.RestDaysLeftThisWeek; got != 2 {
		t.Fatalf("left in a new week = %d", got)
	}
	if got := scoreAt(rec2, first.AddDays(2).Start(newYork).Add(time.Hour)).Score.RestDaysLeftThisWeek; got != 1 {
		t.Fatalf("left this week = %d", got)
	}
}

func closedState(rec calc.Record, today calc.Date) calc.State { return rec.Through(today.AddDays(-1)) }

func TestScheduledRestToday(t *testing.T) {
	first := calc.Date{Year: 2026, Month: 3, Day: 2}
	rec := steadyRec(newYork, first, 0, 1, 2, 3, 4, 5)
	rec.History = calc.History{{From: first.Start(newYork), Tempo: calc.Tempo{RestMode: calc.RestScheduled, Weekdays: []time.Weekday{time.Sunday}}}}
	sunday := first.AddDays(6)
	sc := scoreAt(rec, sunday.Start(newYork).Add(time.Hour)).Score
	if !sc.RestDayToday || sc.RestDaysLeftThisWeek != 0 || sc.Squares[34].Kind != momentumv1.SquareKind_SQUARE_KIND_REST {
		t.Fatalf("scheduled rest today: %+v", sc)
	}
	if want := rec.Through(sunday.AddDays(-1)).Momentum; sc.Momentum != want {
		t.Fatalf("rest day must hold momentum: %v vs %v", sc.Momentum, want)
	}
}

func TestScoreBeforeFirstDayAndNoHistory(t *testing.T) {
	first := calc.Date{Year: 2026, Month: 3, Day: 10}
	rec := steadyRec(newYork, first)
	sc := scoreAt(rec, first.AddDays(-2).Start(newYork).Add(time.Hour)).Score
	if sc.Momentum != 0 || sc.Streak != 0 {
		t.Fatalf("%+v", sc)
	}
	for _, k := range kinds(sc) {
		if k != momentumv1.SquareKind_SQUARE_KIND_EMPTY {
			t.Fatalf("squares before the first day must be empty: %v", kinds(sc))
		}
	}
}

func TestScoreReplaysDaysNotClosedYet(t *testing.T) {
	// The close lags: only day 0 is stored, yet today's score must be what
	// closing everything would give.
	first := calc.Date{Year: 2026, Month: 3, Day: 2}
	rec := steadyRec(newYork, first, 0, 1, 2, 3)
	stored := planClose(rec, calc.State{}, first, first)
	now := first.AddDays(4).Start(newYork).Add(time.Hour)
	lagging := computeScore(scoreInput{RhythmID: "r", Rec: rec, Now: now, Base: stored[0].State, Next: first.AddDays(1),
		Closed: map[calc.Date]squareInfo{first: {Outcome: stored[0].Outcome, Largest: stored[0].Largest}}})
	full := scoreAt(rec, now)
	if lagging.Score.Momentum != full.Score.Momentum || lagging.Score.Chain != full.Score.Chain {
		t.Fatalf("lagging %+v, full %+v", lagging.Score, full.Score)
	}
}

func TestPreviewGains(t *testing.T) {
	first := calc.Date{Year: 2026, Month: 3, Day: 2}
	rec := steadyRec(newYork, first, 0, 1)
	rec.History = calc.History{{From: first.Start(newYork), Tempo: calc.Tempo{
		HasUnit: true, Light: 1, Steady: 2, Strong: 4, RestMode: calc.RestNone}}}
	now := first.AddDays(2).Start(newYork).Add(time.Hour)
	pv := scoreAt(rec, now).Preview
	prev := rec.Through(first.AddDays(1))
	want := calc.PreviewGains(prev, calc.Steps{}, rec.History[0].Tempo)
	if pv.MomentumBase != want.Base || pv.ChainWithToday != 3 ||
		pv.LightGain != want.LightGain || pv.SteadyGain != want.SteadyGain || pv.StrongGain != want.StrongGain {
		t.Fatalf("preview %+v, want %+v", pv, want)
	}
	if !(pv.LightGain < pv.SteadyGain && pv.SteadyGain < pv.StrongGain) {
		t.Fatalf("gains must rise with size: %+v", pv)
	}
}

func TestBuildStepsUsesTempoOfLatestStep(t *testing.T) {
	d := calc.Date{Year: 2026, Month: 3, Day: 2}
	t0 := d.Start(newYork).Add(8 * time.Hour)
	h := calc.History{
		{From: t0.Add(-24 * time.Hour), Tempo: calc.Tempo{HasUnit: true, Steady: 2}},
		{From: t0.Add(time.Hour), Tempo: calc.Tempo{HasUnit: true, Steady: 4}},
	}
	got := buildSteps([]stepRow{
		{Date: d, TakenAt: t0, Amount: 2, Size: calc.SizeSteady},
		{Date: d, TakenAt: t0.Add(2 * time.Hour), Amount: 5, Size: calc.SizeStrong},
	}, h)[d]
	if got.Count != 2 || got.Amount != 7 || got.Small != 4 || !got.HasUnit || got.Largest != calc.SizeStrong {
		t.Fatalf("%+v", got)
	}
}
