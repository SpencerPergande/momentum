// Package momentumcalc is the one momentum formula. The step service uses it
// for today's gain in TakeStep, and the momentum service uses it for scores
// and day close. No other code computes momentum.
//
// At the end of each local day, a rhythm's momentum updates once:
//
//	M = min(100, 0.9 * M_prev + 2 * m(c) * v(a))
//	m(c) = min(5, 1 + 0.5 * (c - 1))      c = chain, counting today
//	v(a) = clamp(1 + 0.15 * log2(a / s), 0.85, 1.3)
//
// a is the day's total amount and s is the small step (tempo.steady_amount).
// A rhythm without a unit uses the day's largest size instead: Light 0.85,
// Steady 1, Strong 1.2. A missed day adds nothing, fades momentum by 10% and
// halves the chain, rounded down. A rest day freezes everything.
package momentumcalc

import "math"

// Formula constants from the spec's "Momentum and streak rules".
const (
	// Fade is the share of yesterday's momentum that a day keeps.
	Fade = 0.9
	// BaseGain is the gain of a first day from nothing.
	BaseGain = 2.0
	// Ceiling is the highest momentum.
	Ceiling = 100.0
	// MaxMultiplier is the chain multiplier from day 9 on.
	MaxMultiplier = 5.0
	// MinVolume and MaxVolume bound the volume factor.
	MinVolume = 0.85
	MaxVolume = 1.3
)

// Size is how far a step went under a tempo. The values match
// momentum.step.v1.StepSize.
type Size int32

// Step sizes.
const (
	SizeUnspecified Size = 0
	SizeLight       Size = 1
	SizeSteady      Size = 2
	SizeStrong      Size = 3
)

// String returns the size's name.
func (s Size) String() string {
	switch s {
	case SizeLight:
		return "Light"
	case SizeSteady:
		return "Steady"
	case SizeStrong:
		return "Strong"
	}
	return "Unspecified"
}

// ChainMultiplier is m(c): 1 on day 1, plus 0.5 a day, at most 5 from day 9.
// c below 1 gives 1.
func ChainMultiplier(c int) float64 {
	if c < 1 {
		return 1
	}
	return math.Min(MaxMultiplier, 1+0.5*float64(c-1))
}

// VolumeFactor is v(a) for a rhythm with a unit: a is the day's total amount
// and small is the small step (tempo.steady_amount). A non-positive small
// step or amount gives the lowest factor.
func VolumeFactor(amount, small float64) float64 {
	if small <= 0 || amount <= 0 || math.IsNaN(amount) || math.IsNaN(small) {
		return MinVolume
	}
	return clamp(1+0.15*math.Log2(amount/small), MinVolume, MaxVolume)
}

// SizeFactor is v for a rhythm without a unit: the day's largest size stands
// in for the amount. An unspecified size gives the Light factor.
func SizeFactor(largest Size) float64 {
	switch largest {
	case SizeSteady:
		return 1
	case SizeStrong:
		return 1.2
	}
	return MinVolume
}

// Gain is a stepped day's gain, 2 * m(c) * v, unrounded.
func Gain(chain int, volume float64) float64 {
	return BaseGain * ChainMultiplier(chain) * volume
}

// DisplayGain is the gain as the app shows it ("+8 momentum"): rounded to a
// whole number and never below 1.
func DisplayGain(gain float64) int {
	g := int(math.Round(gain))
	if g < 1 {
		return 1
	}
	return g
}

// Grade sizes an amount under a tempo with a unit: below steady is Light,
// from steady up to below strong is Steady, from strong up is Strong.
func Grade(amount, steady, strong float64) Size {
	switch {
	case amount >= strong:
		return SizeStrong
	case amount >= steady:
		return SizeSteady
	}
	return SizeLight
}

// Keeps reports whether a step of this size meets a shared rhythm's keep
// rule. steadyOrMore is true for KEEP_RULE_STEADY_OR_MORE. A personal
// rhythm always passes steadyOrMore = false.
func Keeps(size Size, steadyOrMore bool) bool {
	if !steadyOrMore {
		return true
	}
	return size >= SizeSteady
}

func clamp(x, lo, hi float64) float64 {
	return math.Max(lo, math.Min(hi, x))
}
