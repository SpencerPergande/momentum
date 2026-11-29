package momentumcalc

import (
	"testing"

	"pgregory.net/rapid"
)

func genSteps(t *rapid.T) Steps {
	if rapid.Bool().Draw(t, "hasUnit") {
		return Steps{
			Count:   rapid.IntRange(1, 5).Draw(t, "count"),
			HasUnit: true,
			Amount:  rapid.Float64Range(0.01, 100000).Draw(t, "amount"),
			Small:   rapid.Float64Range(0.01, 1000).Draw(t, "small"),
		}
	}
	return Steps{
		Count:   rapid.IntRange(1, 5).Draw(t, "count"),
		Largest: Size(rapid.IntRange(1, 3).Draw(t, "size")),
	}
}

func genState(t *rapid.T) State {
	var ds []Day
	for i := range rapid.IntRange(0, 120).Draw(t, "days") {
		_ = i
		o := Outcome(rapid.IntRange(1, 3).Draw(t, "outcome"))
		ds = append(ds, Day{o, genSteps(t)})
	}
	return Replay(State{}, ds)
}

func TestPropertyMomentumStaysInRange(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := genState(t)
		if s.Momentum < 0 || s.Momentum > Ceiling {
			t.Fatalf("momentum %v out of range", s.Momentum)
		}
		if s.Chain < 0 || s.Streak < 0 || s.DaysOff < 0 {
			t.Fatalf("negative count: %+v", s)
		}
		if s.Streak > 0 && s.DaysOff != 0 {
			t.Fatalf("a running streak with days off: %+v", s)
		}
	})
}

func TestPropertyRestDayChangesNothing(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := genState(t)
		after, g := s.Close(Rest, genSteps(t))
		if after != s || g != 0 {
			t.Fatalf("rest day changed %+v to %+v (gain %v)", s, after, g)
		}
	})
}

func TestPropertySteppedBeatsMissed(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := genState(t)
		stepped, g := s.Close(Stepped, genSteps(t))
		missed, _ := s.Close(Missed, Steps{})
		if g <= 0 {
			t.Fatalf("a stepped day gained %v", g)
		}
		// At the ceiling both can be 100 only if s was already at it; a
		// missed day always fades below.
		if stepped.Momentum <= missed.Momentum && missed.Momentum > 0 {
			t.Fatalf("stepped %v is not above missed %v", stepped.Momentum, missed.Momentum)
		}
		if stepped.Chain <= missed.Chain && s.Chain > 0 {
			t.Fatalf("stepped chain %d is not above missed chain %d", stepped.Chain, missed.Chain)
		}
	})
}

func TestPropertyMissedHalvesChainAndFades(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := genState(t)
		m, _ := s.Close(Missed, Steps{})
		if m.Chain != s.Chain/2 || m.Momentum != Fade*s.Momentum || m.Streak != 0 || m.DaysOff != s.DaysOff+1 {
			t.Fatalf("missed day: %+v to %+v", s, m)
		}
	})
}

// "Extra steps add volume only": more amount on the same day never lowers
// the gain and never changes the chain or streak.
func TestPropertyMoreAmountNeverLowersGain(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := genState(t)
		small := rapid.Float64Range(0.01, 1000).Draw(t, "small")
		a := rapid.Float64Range(0.01, 10000).Draw(t, "a")
		extra := rapid.Float64Range(0, 10000).Draw(t, "extra")
		one, g1 := s.Close(Stepped, Steps{Count: 1, HasUnit: true, Amount: a, Small: small})
		two, g2 := s.Close(Stepped, Steps{Count: 2, HasUnit: true, Amount: a + extra, Small: small})
		if g2 < g1 || one.Chain != two.Chain || one.Streak != two.Streak {
			t.Fatalf("extra amount: gain %v to %v, chain %d to %d", g1, g2, one.Chain, two.Chain)
		}
	})
}

// The gain shown on the step sheet equals the gain the day closes with.
func TestPropertyProvisionalMatchesClose(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := genState(t)
		steps := genSteps(t)
		today := Provisional(s, Stepped, steps)
		closed, g := s.Close(Stepped, steps)
		if today.Gain != g || today.Momentum != closed.Momentum || today.Chain != closed.Chain || today.Streak != closed.Streak {
			t.Fatalf("provisional %+v, closed %+v gain %v", today, closed, g)
		}
		open := Provisional(s, Open, Steps{})
		if open.Momentum > today.Momentum {
			t.Fatalf("a step lowered the momentum shown: %v to %v", open.Momentum, today.Momentum)
		}
	})
}

func TestPropertyPreviewMatchesStep(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := genState(t)
		light := rapid.Float64Range(0.01, 100).Draw(t, "light")
		steadyAmt := light + rapid.Float64Range(0.01, 100).Draw(t, "steadyGap")
		strong := steadyAmt + rapid.Float64Range(0.01, 100).Draw(t, "strongGap")
		tempo := Tempo{HasUnit: true, Light: light, Steady: steadyAmt, Strong: strong}
		p := PreviewGains(s, Steps{}, tempo)
		_, g := s.Close(Stepped, Steps{Count: 1, HasUnit: true, Amount: steadyAmt, Small: steadyAmt})
		if p.SteadyGain != g {
			t.Fatalf("preview %v, step %v", p.SteadyGain, g)
		}
		if p.LightGain > p.SteadyGain || p.SteadyGain > p.StrongGain {
			t.Fatalf("preview gains out of order: %+v", p)
		}
	})
}
