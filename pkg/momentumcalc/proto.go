package momentumcalc

import (
	"time"

	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/genproto/googleapis/type/dayofweek"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
)

// FromTempo converts a rhythm's tempo. A nil tempo gives the zero Tempo.
func FromTempo(t *rhythmv1.Tempo) Tempo {
	out := Tempo{
		HasUnit:          t.GetUnit() != "",
		Light:            t.GetLightAmount(),
		Steady:           t.GetSteadyAmount(),
		Strong:           t.GetStrongAmount(),
		RestMode:         RestMode(t.GetRestDays().GetMode()),
		PerWeek:          int(t.GetRestDays().GetPerWeek()),
		KeepSteadyOrMore: t.GetKeepRule() == rhythmv1.KeepRule_KEEP_RULE_STEADY_OR_MORE,
	}
	for _, w := range t.GetRestDays().GetWeekdays() {
		out.Weekdays = append(out.Weekdays, Weekday(w))
	}
	return out
}

// Weekday converts google.type.DayOfWeek (Monday 1 ... Sunday 7) to
// time.Weekday (Sunday 0).
func Weekday(w dayofweek.DayOfWeek) time.Weekday {
	return time.Weekday(int(w) % 7)
}

// FromStepSize converts a step size.
func FromStepSize(s stepv1.StepSize) Size { return Size(s) }

// StepSize converts a size to the contract enum.
func (s Size) StepSize() stepv1.StepSize { return stepv1.StepSize(s) }

// FromProtoDate converts a google.type.Date. A nil date gives the zero Date.
func FromProtoDate(d *date.Date) Date {
	return Date{int(d.GetYear()), time.Month(d.GetMonth()), int(d.GetDay())}
}

// Proto converts d to a google.type.Date.
func (d Date) Proto() *date.Date {
	return &date.Date{Year: int32(d.Year), Month: int32(d.Month), Day: int32(d.Day)}
}
