package contracts

import (
	"testing"

	"buf.build/go/protovalidate"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/genproto/googleapis/type/dayofweek"
	"google.golang.org/protobuf/proto"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
)

const (
	uuidA = "6f1c2d3e-4b5a-4c6d-8e7f-0a1b2c3d4e5f"
	uuidB = "7a2b3c4d-5e6f-4a7b-9c8d-1e2f3a4b5c6d"
)

func runningTempo() *rhythmv1.Tempo {
	return &rhythmv1.Tempo{
		Unit:          "miles",
		SmallStepText: "One mile",
		LightAmount:   0.5,
		SteadyAmount:  1,
		StrongAmount:  3,
		RestDays:      &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_UP_TO_PER_WEEK, PerWeek: 1},
		Picks:         []string{"Hills", "Track", "Treadmill", "Trail", "With friends"},
	}
}

func today() *date.Date { return &date.Date{Year: 2026, Month: 11, Day: 28} }

func TestValidation(t *testing.T) {
	v, err := protovalidate.New()
	if err != nil {
		t.Fatalf("protovalidate.New: %v", err)
	}

	tests := []struct {
		name  string
		msg   proto.Message
		valid bool
	}{
		{"suggested running tempo", runningTempo(), true},
		{"sizes must increase", func() proto.Message {
			tp := runningTempo()
			tp.StrongAmount = 1
			return tp
		}(), false},
		{"no unit, no amounts", &rhythmv1.Tempo{
			SmallStepText: "One sentence",
			RestDays:      &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_NONE},
		}, true},
		{"no unit with amounts", &rhythmv1.Tempo{
			SmallStepText: "One sentence",
			SteadyAmount:  1,
			RestDays:      &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_NONE},
		}, false},
		{"six picks", func() proto.Message {
			tp := runningTempo()
			tp.Picks = append(tp.Picks, "Sixth")
			return tp
		}(), false},
		{"three rest days a week", &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_UP_TO_PER_WEEK, PerWeek: 3}, false},
		{"scheduled Sundays", &rhythmv1.RestDays{
			Mode:     rhythmv1.RestDayMode_REST_DAY_MODE_SCHEDULED,
			Weekdays: []dayofweek.DayOfWeek{dayofweek.DayOfWeek_SUNDAY},
		}, true},
		{"scheduled without weekdays", &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_SCHEDULED}, false},
		{"personal rhythm cannot link", &rhythmv1.CreateRhythmRequest{
			RequestId:            uuidA,
			Name:                 "Running",
			Icon:                 "running",
			Kind:                 rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL,
			Tempo:                runningTempo(),
			LinkPersonalRhythmId: uuidB,
		}, false},
		{"shared rhythm from a personal one", &rhythmv1.CreateRhythmRequest{
			RequestId:            uuidA,
			Name:                 "Miles to New Year",
			Icon:                 "running",
			Kind:                 rhythmv1.RhythmKind_RHYTHM_KIND_SHARED,
			Tempo:                runningTempo(),
			LinkPersonalRhythmId: uuidB,
		}, true},
		{"two-tap step", &stepv1.TakeStepRequest{
			RequestId: uuidA,
			RhythmId:  uuidB,
			LocalDate: today(),
			Size:      &stepv1.TakeStepRequest_ChosenSize{ChosenSize: stepv1.StepSize_STEP_SIZE_STEADY},
		}, true},
		{"step with no size", &stepv1.TakeStepRequest{
			RequestId: uuidA,
			RhythmId:  uuidB,
			LocalDate: today(),
		}, false},
		{"step without request_id", &stepv1.TakeStepRequest{
			RhythmId:  uuidB,
			LocalDate: today(),
			Size:      &stepv1.TakeStepRequest_Amount{Amount: 3.1},
		}, false},
		{"step with a bad voice note id", &stepv1.TakeStepRequest{
			RequestId:   uuidA,
			RhythmId:    uuidB,
			LocalDate:   today(),
			Size:        &stepv1.TakeStepRequest_Amount{Amount: 3.1},
			VoiceNoteId: "not-a-uuid",
		}, false},
		{"list steps backwards", &stepv1.ListStepsRequest{
			RhythmId:  uuidB,
			StartDate: today(),
			EndDate:   &date.Date{Year: 2026, Month: 11, Day: 27},
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := v.Validate(tt.msg)
			if tt.valid && err != nil {
				t.Errorf("want valid, got %v", err)
			}
			if !tt.valid && err == nil {
				t.Errorf("want a validation error, got none")
			}
		})
	}
}
