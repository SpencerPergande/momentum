package momentum

import (
	"time"

	momentumv1 "github.com/SpencerPergande/momentum/gen/go/momentum/momentum/v1"
	calc "github.com/SpencerPergande/momentum/pkg/momentumcalc"
)

// CloseGrace is how long after the end of a local day momentum waits before
// it closes the day (docs/services.md, "Momentum days").
const CloseGrace = 2 * time.Minute

// squareDays is the number of squares on a tile.
const squareDays = 35

// stepRow is one step's count in one rhythm.
type stepRow struct {
	Date    calc.Date
	TakenAt time.Time
	Amount  float64
	Size    calc.Size
}

// buildSteps adds up each day's steps. The volume of a day uses the tempo in
// force when the day's latest step was taken (docs/services.md).
func buildSteps(rows []stepRow, h calc.History) map[calc.Date]calc.Steps {
	latest := map[calc.Date]time.Time{}
	out := map[calc.Date]calc.Steps{}
	for _, r := range rows {
		s := out[r.Date]
		s.Count++
		s.Amount += r.Amount
		s.Largest = max(s.Largest, r.Size)
		out[r.Date] = s
		if t, ok := latest[r.Date]; !ok || r.TakenAt.After(t) {
			latest[r.Date] = r.TakenAt
		}
	}
	for d, s := range out {
		t, _ := h.At(latest[d])
		s.HasUnit = t.HasUnit
		s.Small = t.Steady
		out[d] = s
	}
	return out
}

// lastClosable is the latest local day that may close at now: the day whose
// end is at least CloseGrace in the past.
func lastClosable(now time.Time, loc *time.Location) calc.Date {
	return calc.DateOf(now.Add(-CloseGrace), loc).AddDays(-1)
}

// closedDay is one day's final state.
type closedDay struct {
	Date      calc.Date
	Outcome   calc.Outcome
	State     calc.State
	Gain      float64
	DayAmount float64
	Largest   calc.Size
}

// planClose closes the days from through through, starting from prev, the
// state after the day before from. It uses only momentumcalc.
func planClose(rec calc.Record, prev calc.State, from, through calc.Date) []closedDay {
	var out []closedDay
	s := prev
	for d := from; !through.Before(d); d = d.AddDays(1) {
		st := rec.Steps[d]
		outcome := rec.Outcome(d, true)
		var gain float64
		s, gain = s.Close(outcome, st)
		cd := closedDay{Date: d, Outcome: outcome, State: s, Gain: gain, Largest: st.Largest}
		if st.HasUnit {
			cd.DayAmount = st.Amount
		}
		out = append(out, cd)
	}
	return out
}

// squareInfo is what a stored closed day says about its square.
type squareInfo struct {
	Outcome calc.Outcome
	Largest calc.Size
}

// scoreInput is everything the score of one rhythm needs.
type scoreInput struct {
	RhythmID string
	// Rec has the person's zone, first day, tempo history, steps and tapped
	// rest days, at least from Next on and from the start of this week.
	Rec calc.Record
	Now time.Time
	// Base is the stored state after the last closed day, and Next the day
	// after it. With no closed day, Base is zero and Next is Rec.First.
	Base calc.State
	Next calc.Date
	// Closed holds the stored closed days among the squares.
	Closed map[calc.Date]squareInfo
}

// score is the RhythmScore and StepPreview of one rhythm today.
type score struct {
	Score   *momentumv1.RhythmScore
	Preview *momentumv1.StepPreview
}

// computeScore builds a score from the closed days plus today's provisional
// score. Closed days not stored yet (the close lags) are replayed.
func computeScore(in scoreInput) score {
	rec := in.Rec
	loc := rec.Loc
	if loc == nil {
		loc = time.UTC
	}
	today := calc.DateOf(in.Now, loc)
	yesterday := today.AddDays(-1)

	prev := in.Base
	for d := in.Next; !yesterday.Before(d); d = d.AddDays(1) {
		prev, _ = prev.Close(rec.Outcome(d, true), rec.Steps[d])
	}

	tempo, _ := rec.History.At(in.Now)
	steps := rec.Steps[today]
	var t calc.Today
	outcome := calc.Open
	if !today.Before(rec.First) {
		outcome = rec.Outcome(today, false)
		t = calc.Provisional(prev, outcome, steps)
	}

	tapped := 0
	for d := today.WeekStart(); !today.Before(d); d = d.AddDays(1) {
		if rec.TappedRest[d] {
			tapped++
		}
	}

	sc := &momentumv1.RhythmScore{
		RhythmId:             in.RhythmID,
		Momentum:             t.Momentum,
		TodayGain:            t.Gain,
		Chain:                int32(t.Chain),
		Streak:               int32(t.Streak),
		DaysOff:              int32(t.DaysOff),
		StepsToday:           int32(steps.Count),
		LargestSizeToday:     steps.Largest.StepSize(),
		RestDayToday:         outcome == calc.Rest,
		RestDaysLeftThisWeek: int32(tempo.RestDaysLeft(tapped)),
	}
	for d := today.AddDays(-(squareDays - 1)); !today.Before(d); d = d.AddDays(1) {
		sc.Squares = append(sc.Squares, &momentumv1.Square{LocalDate: d.Proto(), Kind: in.squareKind(d, today)})
	}

	pv := calc.PreviewGains(prev, steps, tempo)
	return score{Score: sc, Preview: &momentumv1.StepPreview{
		MomentumBase:   pv.Base,
		ChainWithToday: int32(pv.ChainWithToday),
		DayAmountSoFar: pv.DayAmountSoFar,
		LightGain:      pv.LightGain,
		SteadyGain:     pv.SteadyGain,
		StrongGain:     pv.StrongGain,
	}}
}

func (in scoreInput) squareKind(d, today calc.Date) momentumv1.SquareKind {
	rec := in.Rec
	if d.Before(rec.First) {
		return momentumv1.SquareKind_SQUARE_KIND_EMPTY
	}
	var outcome calc.Outcome
	var largest calc.Size
	switch c, stored := in.Closed[d]; {
	case d == today:
		outcome, largest = rec.Outcome(d, false), rec.Steps[d].Largest
	case stored:
		outcome, largest = c.Outcome, c.Largest
	default:
		outcome, largest = rec.Outcome(d, true), rec.Steps[d].Largest
	}
	return squareKind(outcome, largest)
}

func squareKind(o calc.Outcome, largest calc.Size) momentumv1.SquareKind {
	switch o {
	case calc.Rest:
		return momentumv1.SquareKind_SQUARE_KIND_REST
	case calc.Stepped:
		switch largest {
		case calc.SizeStrong:
			return momentumv1.SquareKind_SQUARE_KIND_STRONG
		case calc.SizeSteady:
			return momentumv1.SquareKind_SQUARE_KIND_STEADY
		}
		return momentumv1.SquareKind_SQUARE_KIND_LIGHT
	}
	return momentumv1.SquareKind_SQUARE_KIND_EMPTY
}

// outcomeProto converts a closed outcome to the contract enum.
func outcomeProto(o calc.Outcome) momentumv1.DayOutcome { return momentumv1.DayOutcome(o) }
