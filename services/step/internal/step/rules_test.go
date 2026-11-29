package step

import (
	"math"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/genproto/googleapis/type/date"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
	"github.com/SpencerPergande/momentum/pkg/momentumcalc"
)

func runningTempo() *rhythmv1.Tempo {
	return &rhythmv1.Tempo{
		Unit:          "miles",
		SmallStepText: "One mile",
		LightAmount:   0.5,
		SteadyAmount:  1,
		StrongAmount:  3,
		RestDays:      &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_UP_TO_PER_WEEK, PerWeek: 1},
		Picks:         []string{"Hills", "Track"},
	}
}

func codeOf(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

func ptr(f float64) *float64 { return &f }

func TestCheckToday(t *testing.T) {
	today := momentumcalc.Date{Year: 2026, Month: 11, Day: 28}
	if err := checkToday(&date.Date{Year: 2026, Month: 11, Day: 28}, today); err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]*date.Date{
		"yesterday": {Year: 2026, Month: 11, Day: 27},
		"tomorrow":  {Year: 2026, Month: 11, Day: 29},
		"last year": {Year: 2025, Month: 11, Day: 28},
	} {
		if got := codeOf(checkToday(d, today)); got != connect.CodeFailedPrecondition {
			t.Errorf("%s: code = %v, want FailedPrecondition", name, got)
		}
	}
}

// Strict midnight uses the person's zone: the same instant is two different
// local days in two zones.
func TestTodayFollowsTheZone(t *testing.T) {
	at := time.Date(2026, 11, 28, 23, 30, 0, 0, time.UTC)
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	la, _ := time.LoadLocation("America/Los_Angeles")
	if got := momentumcalc.DateOf(at, tokyo); got != (momentumcalc.Date{Year: 2026, Month: 11, Day: 29}) {
		t.Errorf("Tokyo today = %v", got)
	}
	if got := momentumcalc.DateOf(at, la); got != (momentumcalc.Date{Year: 2026, Month: 11, Day: 28}) {
		t.Errorf("Los Angeles today = %v", got)
	}
}

func TestCheckSize(t *testing.T) {
	withUnit := momentumcalc.FromTempo(runningTempo())
	noUnit := momentumcalc.FromTempo(&rhythmv1.Tempo{SmallStepText: "A page"})
	steady := stepv1.StepSize_STEP_SIZE_STEADY
	for name, err := range map[string]error{
		"unit, no amount":          checkSize(withUnit, nil, 0),
		"unit, chosen size":        checkSize(withUnit, ptr(1), steady),
		"no unit, amount":          checkSize(noUnit, ptr(1), 0),
		"no unit, no chosen size":  checkSize(noUnit, nil, 0),
		"no unit, amount and size": checkSize(noUnit, ptr(1), steady),
	} {
		if codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want InvalidArgument", name, err)
		}
	}
	if err := checkSize(withUnit, ptr(2), 0); err != nil {
		t.Errorf("unit with amount: %v", err)
	}
	if err := checkSize(noUnit, nil, steady); err != nil {
		t.Errorf("no unit with size: %v", err)
	}
}

func TestCheckPicks(t *testing.T) {
	tempo := runningTempo()
	if err := checkPicks([]string{"Hills", "Track"}, tempo); err != nil {
		t.Fatal(err)
	}
	for name, picks := range map[string][]string{"not in tempo": {"Swim"}, "blank": {" "}} {
		if codeOf(checkPicks(picks, tempo)) != connect.CodeInvalidArgument {
			t.Errorf("%s: want InvalidArgument", name)
		}
	}
	older := &rhythmv1.Tempo{Picks: []string{"Swim"}}
	if err := checkPicks([]string{"Swim", "Hills"}, tempo, older); err != nil {
		t.Errorf("a pick from either tempo: %v", err)
	}
}

func TestGrade(t *testing.T) {
	tempo := momentumcalc.FromTempo(runningTempo()) // steady 1, strong 3
	cases := []struct {
		amount float64
		want   momentumcalc.Size
	}{
		{0.4, momentumcalc.SizeLight},
		{0.99, momentumcalc.SizeLight},
		{1, momentumcalc.SizeSteady},
		{2.9, momentumcalc.SizeSteady},
		{3, momentumcalc.SizeStrong},
		{10, momentumcalc.SizeStrong},
	}
	for _, c := range cases {
		got, keeps := grade(tempo, false, ptr(c.amount), 0)
		if got != c.want || !keeps {
			t.Errorf("amount %v: size %v keeps %v, want %v true", c.amount, got, keeps, c.want)
		}
	}

	// Without a unit the person's choice is the size.
	noUnit := momentumcalc.FromTempo(&rhythmv1.Tempo{SmallStepText: "A page"})
	if got, _ := grade(noUnit, false, nil, stepv1.StepSize_STEP_SIZE_STRONG); got != momentumcalc.SizeStrong {
		t.Errorf("chosen Strong graded %v", got)
	}

	// A shared rhythm's keep rule applies; a personal rhythm always keeps.
	steadyRule := runningTempo()
	steadyRule.KeepRule = rhythmv1.KeepRule_KEEP_RULE_STEADY_OR_MORE
	st := momentumcalc.FromTempo(steadyRule)
	if _, keeps := grade(st, true, ptr(0.5), 0); keeps {
		t.Error("a Light step keeps a Steady-or-more shared rhythm")
	}
	if _, keeps := grade(st, true, ptr(1), 0); !keeps {
		t.Error("a Steady step does not keep a Steady-or-more shared rhythm")
	}
	if _, keeps := grade(st, false, ptr(0.5), 0); !keeps {
		t.Error("a personal rhythm must always keep")
	}
}

func TestCheckRestDay(t *testing.T) {
	upTo := momentumcalc.FromTempo(runningTempo()) // 1 a week
	none := momentumcalc.FromTempo(&rhythmv1.Tempo{RestDays: &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_NONE}})
	sched := momentumcalc.FromTempo(&rhythmv1.Tempo{RestDays: &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_SCHEDULED}})
	cases := map[string]error{
		"a day with a step":          checkRestDay(upTo, true, false, 0),
		"a day that is already rest": checkRestDay(upTo, false, true, 1),
		"a tempo with none":          checkRestDay(none, false, false, 0),
		"a scheduled tempo":          checkRestDay(sched, false, false, 0),
		"the week used up":           checkRestDay(upTo, false, false, 1),
	}
	for name, err := range cases {
		if codeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("%s: err = %v, want FailedPrecondition", name, err)
		}
	}
	if err := checkRestDay(upTo, false, false, 0); err != nil {
		t.Errorf("a free rest day: %v", err)
	}
}

func TestWeekRangeIsISO(t *testing.T) {
	sun := momentumcalc.Date{Year: 2026, Month: 11, Day: 29} // a Sunday
	from, to := weekRange(sun)
	if from != (momentumcalc.Date{Year: 2026, Month: 11, Day: 23}) || to != sun {
		t.Errorf("week of Sunday 29 Nov = %v to %v", from, to)
	}
	mon := momentumcalc.Date{Year: 2026, Month: 11, Day: 30}
	if from, _ := weekRange(mon); from != mon {
		t.Errorf("a Monday starts its own week, got %v", from)
	}
}

func steadyHistory() momentumcalc.History {
	return momentumcalc.History{}.Add(momentumcalc.Version{
		From: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Tempo: momentumcalc.FromTempo(runningTempo()),
	})
}

// The gain after the seventh Steady day must be the gain momentumcalc gives
// for a chain of 7 and a Steady day, and the day close must agree.
func TestGainAfterSevenSteadyDaysMatchesMomentumcalc(t *testing.T) {
	first := momentumcalc.Date{Year: 2026, Month: 11, Day: 1}
	var steps []graded
	for i := 0; i < 7; i++ {
		d := first.AddDays(i)
		steps = append(steps, graded{Date: d, TakenAt: time.Date(2026, 11, 1+i, 9, 0, 0, 0, time.UTC), Amount: 1, Size: momentumcalc.SizeSteady})
	}
	rec := buildRecord(time.UTC, first, steadyHistory(), steps, nil)
	day7 := first.AddDays(6)
	gain, amount := dayTotals(rec, day7)

	want := momentumcalc.Gain(7, momentumcalc.VolumeFactor(1, 1))
	if math.Abs(gain-want) > 1e-12 {
		t.Fatalf("gain = %v, want %v", gain, want)
	}
	if amount != 1 {
		t.Errorf("day amount = %v, want 1", amount)
	}
	// What the day closes with: the state after day 7 minus the faded day 6.
	closed := rec.Through(day7)
	before := rec.Through(day7.AddDays(-1))
	if got := closed.Momentum - momentumcalc.Fade*before.Momentum; math.Abs(got-gain) > 1e-9 {
		t.Errorf("day close adds %v, step showed %v", got, gain)
	}
}

func TestExtraStepsAddVolumeOnly(t *testing.T) {
	first := momentumcalc.Date{Year: 2026, Month: 11, Day: 1}
	at := func(h int) time.Time { return time.Date(2026, 11, 1, h, 0, 0, 0, time.UTC) }
	one := buildRecord(time.UTC, first, steadyHistory(), []graded{{Date: first, TakenAt: at(9), Amount: 1, Size: momentumcalc.SizeSteady}}, nil)
	two := buildRecord(time.UTC, first, steadyHistory(), []graded{
		{Date: first, TakenAt: at(9), Amount: 1, Size: momentumcalc.SizeSteady},
		{Date: first, TakenAt: at(18), Amount: 2, Size: momentumcalc.SizeSteady},
	}, nil)
	g1, a1 := dayTotals(one, first)
	g2, a2 := dayTotals(two, first)
	if a1 != 1 || a2 != 3 {
		t.Fatalf("day amounts = %v and %v, want 1 and 3", a1, a2)
	}
	if want := momentumcalc.Gain(1, momentumcalc.VolumeFactor(3, 1)); math.Abs(g2-want) > 1e-12 || g2 <= g1 {
		t.Errorf("gain with 3 miles = %v (want %v), with 1 mile = %v", g2, want, g1)
	}
}

// Without a unit the day's largest size sets the volume, and the day amount
// is 0.
func TestNoUnitDayUsesLargestSize(t *testing.T) {
	first := momentumcalc.Date{Year: 2026, Month: 11, Day: 1}
	h := momentumcalc.History{}.Add(momentumcalc.Version{
		From: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Tempo: momentumcalc.FromTempo(&rhythmv1.Tempo{SmallStepText: "A page"}),
	})
	rec := buildRecord(time.UTC, first, h, []graded{
		{Date: first, TakenAt: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC), Size: momentumcalc.SizeLight},
		{Date: first, TakenAt: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC), Size: momentumcalc.SizeStrong},
	}, nil)
	gain, amount := dayTotals(rec, first)
	if want := momentumcalc.Gain(1, momentumcalc.SizeFactor(momentumcalc.SizeStrong)); math.Abs(gain-want) > 1e-12 || amount != 0 {
		t.Errorf("gain %v (want %v), amount %v (want 0)", gain, want, amount)
	}
}

// A tapped rest day freezes the chain, and a step on that day replaces it:
// a Record with the rest day removed counts the day as stepped.
func TestRestDayHoldsTheChain(t *testing.T) {
	first := momentumcalc.Date{Year: 2026, Month: 11, Day: 1}
	var steps []graded
	for i := 0; i < 2; i++ {
		steps = append(steps, graded{Date: first.AddDays(i), TakenAt: time.Date(2026, 11, 1+i, 9, 0, 0, 0, time.UTC), Amount: 1, Size: momentumcalc.SizeSteady})
	}
	rest := []momentumcalc.Date{first.AddDays(2)}
	rec := buildRecord(time.UTC, first, steadyHistory(), steps, rest)
	if got := rec.Through(first.AddDays(2)); got.Chain != 2 {
		t.Errorf("chain after a rest day = %d, want 2", got.Chain)
	}
	steps = append(steps, graded{Date: first.AddDays(3), TakenAt: time.Date(2026, 11, 4, 9, 0, 0, 0, time.UTC), Amount: 1, Size: momentumcalc.SizeSteady})
	rec = buildRecord(time.UTC, first, steadyHistory(), steps, rest)
	gain, _ := dayTotals(rec, first.AddDays(3))
	if want := momentumcalc.Gain(3, momentumcalc.VolumeFactor(1, 1)); math.Abs(gain-want) > 1e-12 {
		t.Errorf("gain after a rest day = %v, want chain 3: %v", gain, want)
	}
}

// A tempo change never regrades a day: the volume uses the tempo of the
// day's latest step.
func TestDayUsesTheLatestStepsTempo(t *testing.T) {
	first := momentumcalc.Date{Year: 2026, Month: 11, Day: 1}
	bigger := runningTempo()
	bigger.SteadyAmount, bigger.StrongAmount = 2, 4
	h := steadyHistory().Add(momentumcalc.Version{
		From: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC), Tempo: momentumcalc.FromTempo(bigger),
	})
	rec := buildRecord(time.UTC, first, h, []graded{
		{Date: first, TakenAt: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC), Amount: 1, Size: momentumcalc.SizeSteady},
		{Date: first, TakenAt: time.Date(2026, 11, 1, 15, 0, 0, 0, time.UTC), Amount: 1, Size: momentumcalc.SizeLight},
	}, nil)
	gain, amount := dayTotals(rec, first)
	if want := momentumcalc.Gain(1, momentumcalc.VolumeFactor(2, 2)); math.Abs(gain-want) > 1e-12 || amount != 2 {
		t.Errorf("gain %v (want %v), amount %v", gain, want, amount)
	}
}

func TestPageTokenRoundTrip(t *testing.T) {
	c := pageCursor{TakenAt: time.Date(2026, 11, 28, 9, 0, 0, 123000, time.UTC), ID: "7a2b3c4d-5e6f-4a7b-9c8d-1e2f3a4b5c6d"}
	got, err := decodePageToken(encodePageToken(c))
	if err != nil || !got.TakenAt.Equal(c.TakenAt) || got.ID != c.ID {
		t.Fatalf("round trip = %v, %v", got, err)
	}
	for _, bad := range []string{"nope", "djE6eDp5", encodePageToken(c) + "!"} {
		if _, err := decodePageToken(bad); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("token %q: %v", bad, err)
		}
	}
}
