package momentumcalc

import (
	"math"
	"testing"
)

// The golden values come from the V0 spec's "Momentum and streak rules" and
// the implementation plan's "Formula golden values". They are checked to one
// decimal.

var steady = Steps{Count: 1, Largest: SizeSteady}

func days(n int, d Day) []Day {
	out := make([]Day, n)
	for i := range out {
		out[i] = d
	}
	return out
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }

func TestGoldenSevenSteadyDays(t *testing.T) {
	s := Replay(State{}, days(7, Day{Stepped, steady}))
	if got := round1(s.Momentum); got != 28.3 {
		t.Fatalf("day 7 of daily Steady steps: got %.4f, want 28.3", s.Momentum)
	}
	if s.Chain != 7 || s.Streak != 7 {
		t.Fatalf("chain %d streak %d, want 7 and 7", s.Chain, s.Streak)
	}
}

func TestGoldenThirtySteadyDays(t *testing.T) {
	s := Replay(State{}, days(30, Day{Stepped, steady}))
	if got := round1(s.Momentum); got != 93.5 {
		t.Fatalf("day 30: got %.4f, want 93.5", s.Momentum)
	}
	// "A full month of daily Steady steps reaches about 94."
	if math.Round(s.Momentum) < 93 || math.Round(s.Momentum) > 94 {
		t.Fatalf("a month of Steady: got %.2f, want about 94", s.Momentum)
	}
}

func TestGoldenThreeMissedDays(t *testing.T) {
	s := Replay(State{}, days(30, Day{Stepped, steady}))
	s = Replay(s, days(3, Day{Outcome: Missed}))
	if got := round1(s.Momentum); got != 68.2 {
		t.Fatalf("three missed days from 93.5: got %.4f, want 68.2", s.Momentum)
	}
	// 30 halved three times, rounded down each time: 15, 7, 3.
	if s.Chain != 3 {
		t.Fatalf("chain: got %d, want 3", s.Chain)
	}
	if s.Streak != 0 || s.DaysOff != 3 {
		t.Fatalf("streak %d days off %d, want 0 and 3", s.Streak, s.DaysOff)
	}
	// "The chain then starts again from where it was halved."
	s, g := s.Close(Stepped, steady)
	if s.Chain != 4 || g != Gain(4, 1) || s.Streak != 1 || s.DaysOff != 0 {
		t.Fatalf("recovery day: chain %d gain %.2f streak %d days off %d", s.Chain, g, s.Streak, s.DaysOff)
	}
}

func TestGoldenEveryOtherDay(t *testing.T) {
	var ds []Day
	for i := range 60 {
		if i%2 == 0 {
			ds = append(ds, Day{Stepped, steady})
		} else {
			ds = append(ds, Day{Outcome: Missed})
		}
	}
	s := Replay(State{}, ds)
	// "about 9 for every other day", "stays near 10".
	if s.Momentum < 9 || s.Momentum > 10.6 {
		t.Fatalf("every other day: got %.2f, want about 9 to 10", s.Momentum)
	}
}

func TestGoldenSevenTimesTheAmount(t *testing.T) {
	s, g := State{}.Close(Stepped, Steps{Count: 1, HasUnit: true, Amount: 7, Small: 1})
	if got := round1(s.Momentum); got != 2.6 {
		t.Fatalf("one day at 7x: got %.4f, want 2.6", s.Momentum)
	}
	if g != s.Momentum {
		t.Fatalf("gain %.4f, momentum %.4f", g, s.Momentum)
	}
}

func TestGoldenVolumeFactor(t *testing.T) {
	cases := []struct {
		ratio, want float64
	}{
		{0.5, 0.85},  // half the small step
		{1, 1},       // the small step
		{3, 1.24},    // "about 1.24x for three times it"
		{100, 1.3},   // never above 1.3
		{0.01, 0.85}, // never below 0.85
	}
	for _, c := range cases {
		if got := math.Round(VolumeFactor(c.ratio*2, 2)*100) / 100; got != c.want {
			t.Errorf("v(%.2f s): got %.4f, want %.2f", c.ratio, VolumeFactor(c.ratio*2, 2), c.want)
		}
	}
}

func TestGoldenChainMultiplier(t *testing.T) {
	want := map[int]float64{0: 1, 1: 1, 2: 1.5, 7: 4, 9: 5, 10: 5, 400: 5}
	for c, w := range want {
		if got := ChainMultiplier(c); got != w {
			t.Errorf("m(%d): got %v, want %v", c, got, w)
		}
	}
}

// "A Strong day helps, but never as much as one more day in the chain."
// The volume factor adds at most 30%, and day 2 of a chain adds 50%: the
// largest day-1 step is worth less than a Steady day 2.
func TestStrongNeverBeatsOneMoreDay(t *testing.T) {
	if MaxVolume-1 >= ChainMultiplier(2)-ChainMultiplier(1) {
		t.Fatal("the volume bonus is not smaller than one chain day")
	}
	if Gain(1, MaxVolume) >= Gain(2, 1) {
		t.Fatalf("a day-1 step at the largest volume (%.2f) beats a Steady day 2 (%.2f)", Gain(1, MaxVolume), Gain(2, 1))
	}
}

// "Daily Strong steps get to 100 about ten days sooner than daily Steady
// steps" and "A full month of daily Steady steps reaches about 94." Steady
// only comes closer and closer to 100, so the spec compares Strong reaching
// the ceiling with the month that gives Steady about 94.
func TestGoldenStrongReaches100Sooner(t *testing.T) {
	s := State{}
	day := 0
	for d := 1; d <= 60; d++ {
		s, _ = s.Close(Stepped, Steps{Count: 1, Largest: SizeStrong})
		if s.Momentum == Ceiling {
			day = d
			break
		}
	}
	if day == 0 {
		t.Fatal("60 daily Strong steps never reached the ceiling")
	}
	if sooner := 30 - day; sooner < 7 || sooner > 13 {
		t.Fatalf("Strong reaches 100 on day %d: %d days before the month, want about 10", day, sooner)
	}
}

// "Someone who runs four days a week with three scheduled rest days keeps a
// full multiplier." "A planned schedule with rest days in the tempo still
// climbs past 85."
func TestGoldenScheduledRestDays(t *testing.T) {
	var ds []Day
	for i := range 8 * 7 {
		if i%7 < 4 {
			ds = append(ds, Day{Stepped, steady})
		} else {
			ds = append(ds, Day{Outcome: Rest})
		}
	}
	s := Replay(State{}, ds)
	if s.Momentum <= 85 {
		t.Fatalf("8 weeks of 4 steps and 3 rest days: got %.2f, want past 85", s.Momentum)
	}
	if ChainMultiplier(s.Chain) != MaxMultiplier {
		t.Fatalf("chain %d does not give the full multiplier", s.Chain)
	}
}
