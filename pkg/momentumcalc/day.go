package momentumcalc

import "math"

// Outcome is how a local day counts.
type Outcome int

// Day outcomes. The values of the closed outcomes match
// momentum.momentum.v1.DayOutcome.
const (
	// Open is today before its first step: not closed, nothing decided.
	Open Outcome = 0
	// Stepped is a day with at least one step.
	Stepped Outcome = 1
	// Missed is a closed day with no step and no rest day.
	Missed Outcome = 2
	// Rest is a rest day, tapped or scheduled, with no step.
	Rest Outcome = 3
)

// Steps is what a day's steps add up to in one rhythm. The volume uses the
// tempo in force when the day's latest step was taken, so the gain stored on
// that step equals the gain the day closes with.
type Steps struct {
	// Count is the number of steps. 0 means no step.
	Count int
	// HasUnit is true when that tempo has a unit.
	HasUnit bool
	// Amount is the day's total amount in the unit. Ignored without a unit.
	Amount float64
	// Small is that tempo's small step (steady_amount). Ignored without a
	// unit.
	Small float64
	// Largest is the day's largest size. It sets the volume without a unit.
	Largest Size
}

// Volume is the day's volume factor v.
func (s Steps) Volume() float64 {
	if s.HasUnit {
		return VolumeFactor(s.Amount, s.Small)
	}
	return SizeFactor(s.Largest)
}

// State is a rhythm's standing after a closed day. The zero State is a
// rhythm before its first day.
type State struct {
	// Momentum, 0 to 100.
	Momentum float64
	// Chain is the multiplier's day count: days in a row with a step,
	// halved (rounded down) by each missed day.
	Chain int
	// Streak is the count shown on tiles: days in a row with a step, rest
	// days skipped. A missed day sets it to 0.
	Streak int
	// DaysOff is the number of closed days in a row with no step and no
	// rest day. A rest day leaves it as it is.
	DaysOff int
}

// Close applies one closed day to s. It returns the new state and the day's
// gain (0 unless stepped). An Open outcome closes as Missed.
func (s State) Close(outcome Outcome, steps Steps) (State, float64) {
	switch outcome {
	case Stepped:
		c := s.Chain + 1
		g := Gain(c, steps.Volume())
		return State{
			Momentum: math.Min(Ceiling, Fade*s.Momentum+g),
			Chain:    c,
			Streak:   s.Streak + 1,
			DaysOff:  0,
		}, g
	case Rest:
		return s, 0
	default:
		return State{
			Momentum: Fade * s.Momentum,
			Chain:    s.Chain / 2,
			Streak:   0,
			DaysOff:  s.DaysOff + 1,
		}, 0
	}
}

// Day is one closed day for Replay.
type Day struct {
	Outcome Outcome
	Steps   Steps
}

// Replay closes the days in order, starting from start.
func Replay(start State, days []Day) State {
	s := start
	for _, d := range days {
		s, _ = s.Close(d.Outcome, d.Steps)
	}
	return s
}

// Today is the provisional score for the current local day, given the state
// after yesterday closed.
type Today struct {
	// Momentum including today's gain so far. Before the first step it is
	// 0.9 * yesterday's momentum, so a step never lowers the number shown.
	// On a rest day it is yesterday's momentum.
	Momentum float64
	// Gain is today's gain so far, unrounded. 0 with no step.
	Gain float64
	// Chain counts today once it has a step.
	Chain int
	// Streak counts today once it has a step.
	Streak int
	// DaysOff is the run of missed days before today. With a step today and
	// DaysOff of 2 or more, the tile reads "Back on track · day 1".
	DaysOff int
}

// Provisional computes today's score from yesterday's closed state. outcome
// is Stepped, Rest or Open.
func Provisional(prev State, outcome Outcome, steps Steps) Today {
	t := Today{Chain: prev.Chain, Streak: prev.Streak, DaysOff: prev.DaysOff}
	switch outcome {
	case Stepped:
		closed, g := prev.Close(Stepped, steps)
		t.Momentum, t.Gain, t.Chain, t.Streak = closed.Momentum, g, closed.Chain, closed.Streak
	case Rest:
		t.Momentum = prev.Momentum
	default:
		t.Momentum = Fade * prev.Momentum
	}
	return t
}

// Preview is what the step sheet shows on each size before a step is
// taken.
type Preview struct {
	// Base is what today's momentum starts from: 0.9 * yesterday's.
	Base float64
	// ChainWithToday is c for a step today.
	ChainWithToday int
	// DayAmountSoFar is today's amount so far (0 without a unit).
	DayAmountSoFar float64
	// Gains are today's total gain if a step of each size were added.
	LightGain, SteadyGain, StrongGain float64
}

// PreviewGains computes the sheet's gains. today is today's steps so far
// (Count 0 for none) and t is the current tempo. With a unit, each size adds
// its typical amount (light, steady or strong) to today's amount.
func PreviewGains(prev State, today Steps, t Tempo) Preview {
	c := prev.Chain + 1
	p := Preview{Base: Fade * prev.Momentum, ChainWithToday: c}
	if t.HasUnit {
		sofar := 0.0
		if today.Count > 0 && today.HasUnit {
			sofar = today.Amount
		}
		p.DayAmountSoFar = sofar
		p.LightGain = Gain(c, VolumeFactor(sofar+t.Light, t.Steady))
		p.SteadyGain = Gain(c, VolumeFactor(sofar+t.Steady, t.Steady))
		p.StrongGain = Gain(c, VolumeFactor(sofar+t.Strong, t.Steady))
		return p
	}
	largest := SizeUnspecified
	if today.Count > 0 {
		largest = today.Largest
	}
	p.LightGain = Gain(c, SizeFactor(max(largest, SizeLight)))
	p.SteadyGain = Gain(c, SizeFactor(max(largest, SizeSteady)))
	p.StrongGain = Gain(c, SizeFactor(SizeStrong))
	return p
}
