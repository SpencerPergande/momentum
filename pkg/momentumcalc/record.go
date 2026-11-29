package momentumcalc

import "time"

// Record is what a service knows about one person in one rhythm. step and
// momentum both build a Record from their own data and replay it with
// Through, so they always agree on the chain, the streak and momentum.
type Record struct {
	// Loc is the person's current time zone.
	Loc *time.Location
	// First is the person's first local day in the rhythm: the local date
	// of RhythmCreated.occurred_at (or MemberJoined.occurred_at) in the
	// person's time zone. Days before it do not count.
	First Date
	// History is the rhythm's tempo versions.
	History History
	// Steps holds the days that have at least one step, with what they add
	// up to (see Steps for which tempo sets the volume).
	Steps map[Date]Steps
	// TappedRest holds the days with a rest day taken by a tap.
	TappedRest map[Date]bool
}

// Outcome classifies day d. closed is true for a day before today.
func (r Record) Outcome(d Date, closed bool) Outcome {
	tempo, _ := r.History.On(d, r.locOrUTC())
	return Classify(tempo, d, r.Steps[d].Count > 0, r.TappedRest[d], closed)
}

// Through replays every closed day from First through last, inclusive, and
// returns the state after last. A last before First gives the zero State.
func (r Record) Through(last Date) State {
	var s State
	for d := r.First; !last.Before(d); d = d.AddDays(1) {
		s, _ = s.Close(r.Outcome(d, true), r.Steps[d])
	}
	return s
}

// Today is the provisional score on local day today, and the closed state
// after yesterday that it starts from.
func (r Record) Today(today Date) (Today, State) {
	prev := r.Through(today.AddDays(-1))
	if today.Before(r.First) {
		return Today{}, prev
	}
	return Provisional(prev, r.Outcome(today, false), r.Steps[today]), prev
}

func (r Record) locOrUTC() *time.Location {
	if r.Loc == nil {
		return time.UTC
	}
	return r.Loc
}
