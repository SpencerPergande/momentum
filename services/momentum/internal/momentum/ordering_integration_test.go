//go:build integration

package momentum_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	momentumv1 "github.com/SpencerPergande/momentum/gen/go/momentum/momentum/v1"
	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
	"github.com/SpencerPergande/momentum/pkg/events"
	calc "github.com/SpencerPergande/momentum/pkg/momentumcalc"
)

func TestEqualTimeEventsOrderBySequence(t *testing.T) {
	start := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)
	e := startEnv(t, start)
	ctx := context.Background()
	today := calc.Date{Year: 2026, Month: 11, Day: 28}
	ada, rid, sid := uuid.NewString(), uuid.NewString(), uuid.NewString()
	at := timestamppb.New(start)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.svc.HandleUserCreated(ctx, &identityv1.UserCreated{EventId: uuid.NewString(), OccurredAt: at, UserId: ada, Timezone: tz}))
	// The later tempo (seq 5) is handled first; the older one (seq 2) must not win.
	sched := &rhythmv1.Tempo{RestDays: &rhythmv1.RestDays{Mode: rhythmv1.RestDayMode_REST_DAY_MODE_UP_TO_PER_WEEK, PerWeek: 2}}
	must(e.svc.HandleTempoChanged(events.WithSeq(ctx, 5), &rhythmv1.TempoChanged{EventId: uuid.NewString(), OccurredAt: at, RhythmId: rid, Tempo: sched}))
	must(e.svc.HandleRhythmCreated(events.WithSeq(ctx, 2), &rhythmv1.RhythmCreated{
		EventId: uuid.NewString(), OccurredAt: at, RhythmId: rid, Kind: rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL, CreatedBy: ada, Tempo: noRest()}))
	if got := e.tile(t, ada).GetScore().GetRestDaysLeftThisWeek(); got != 2 {
		t.Fatalf("tempo tie: rest days left = %d", got)
	}

	// RestDayCancelled (seq 20) arrives before the older RestDayTaken (seq 10).
	d := today.Proto()
	must(e.svc.HandleRestDayCancelled(events.WithSeq(ctx, 20), &stepv1.RestDayCancelled{EventId: uuid.NewString(), OccurredAt: at, UserId: ada, RhythmId: rid, LocalDate: d}))
	must(e.svc.HandleRestDayTaken(events.WithSeq(ctx, 10), &stepv1.RestDayTaken{EventId: uuid.NewString(), OccurredAt: at, UserId: ada, RhythmId: rid, LocalDate: d}))
	if e.tile(t, ada).GetScore().GetRestDayToday() {
		t.Fatal("a late RestDayTaken won over a later RestDayCancelled")
	}

	// StepUpdated (seq 40, Strong) arrives before StepTaken (seq 30, Light).
	counts := func(s stepv1.StepSize) []*stepv1.StepCount { return []*stepv1.StepCount{{RhythmId: rid, Size: s}} }
	must(e.svc.HandleStepUpdated(events.WithSeq(ctx, 40), &stepv1.StepUpdated{EventId: uuid.NewString(), OccurredAt: at, StepId: sid, UserId: ada, RhythmId: rid, LocalDate: d, ChosenSize: stepv1.StepSize_STEP_SIZE_STRONG, Counts: counts(stepv1.StepSize_STEP_SIZE_STRONG)}))
	must(e.svc.HandleStepTaken(events.WithSeq(ctx, 30), &stepv1.StepTaken{EventId: uuid.NewString(), OccurredAt: at, StepId: sid, UserId: ada, RhythmId: rid, LocalDate: d, ChosenSize: stepv1.StepSize_STEP_SIZE_LIGHT, Counts: counts(stepv1.StepSize_STEP_SIZE_LIGHT)}))
	if got := e.tile(t, ada).GetScore().GetLargestSizeToday(); got != stepv1.StepSize_STEP_SIZE_STRONG {
		t.Fatalf("a late StepTaken won over a StepUpdated: %v", got)
	}
	if got := e.tile(t, ada).GetScore().GetSquares()[34].GetKind(); got != momentumv1.SquareKind_SQUARE_KIND_STRONG {
		t.Fatalf("square = %v", got)
	}

	// The first day is stored once, in the zone at join time.
	var first time.Time
	if err := e.pool.QueryRow(ctx, "SELECT first_day FROM members WHERE rhythm_id = $1", rid).Scan(&first); err != nil || first.Day() != 28 {
		t.Fatalf("first_day = %v, %v", first, err)
	}
	must(e.svc.HandleUserUpdated(ctx, &identityv1.UserUpdated{EventId: uuid.NewString(), OccurredAt: timestamppb.New(start.Add(time.Hour)), UserId: ada, Timezone: "Pacific/Auckland"}))
	if err := e.pool.QueryRow(ctx, "SELECT first_day FROM members WHERE rhythm_id = $1", rid).Scan(&first); err != nil || first.Day() != 28 {
		t.Fatalf("first_day after a zone change = %v, %v", first, err)
	}
}
