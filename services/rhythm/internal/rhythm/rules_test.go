package rhythm

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/genproto/googleapis/type/date"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
)

const (
	personal = rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL
	shared   = rhythmv1.RhythmKind_RHYTHM_KIND_SHARED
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

func codeOf(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

func TestCheckText(t *testing.T) {
	ok := runningTempo()
	if err := checkText("Running", "running", ok); err != nil {
		t.Fatal(err)
	}
	blankStep := runningTempo()
	blankStep.SmallStepText = "   "
	blankPick := runningTempo()
	blankPick.Picks = []string{"Hills", " "}
	for name, err := range map[string]error{
		"blank name":       checkText("  ", "running", ok),
		"blank icon":       checkText("Running", "\t", ok),
		"blank small step": checkText("Running", "running", blankStep),
		"blank pick":       checkText("Running", "running", blankPick),
	} {
		if codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want InvalidArgument", name, err)
		}
	}
}

func TestCheckTempo(t *testing.T) {
	today := &date.Date{Year: 2026, Month: 11, Day: 28}
	withEnd := func(kind rhythmv1.KeepRule, end *date.Date) *rhythmv1.Tempo {
		tp := runningTempo()
		tp.KeepRule = kind
		tp.EndsOn = end
		return tp
	}
	tests := []struct {
		name  string
		kind  rhythmv1.RhythmKind
		tempo *rhythmv1.Tempo
		want  connect.Code
	}{
		{"personal", personal, runningTempo(), 0},
		{"personal ignores keep rule", personal, withEnd(rhythmv1.KeepRule_KEEP_RULE_ANY_STEP, nil), 0},
		{"personal with end date", personal, withEnd(0, today), connect.CodeInvalidArgument},
		{"shared keep going", shared, withEnd(rhythmv1.KeepRule_KEEP_RULE_ANY_STEP, nil), 0},
		{"shared without keep rule", shared, withEnd(0, nil), connect.CodeInvalidArgument},
		{"shared ends today", shared, withEnd(rhythmv1.KeepRule_KEEP_RULE_STEADY_OR_MORE, today), 0},
		{"shared ends next year", shared, withEnd(rhythmv1.KeepRule_KEEP_RULE_ANY_STEP, &date.Date{Year: 2027, Month: 1, Day: 1}), 0},
		{"shared ended yesterday", shared, withEnd(rhythmv1.KeepRule_KEEP_RULE_ANY_STEP, &date.Date{Year: 2026, Month: 11, Day: 27}), connect.CodeInvalidArgument},
		{"unspecified kind", rhythmv1.RhythmKind_RHYTHM_KIND_UNSPECIFIED, runningTempo(), connect.CodeInvalidArgument},
	}
	for _, tc := range tests {
		if got := codeOf(checkTempo(tc.kind, tc.tempo, today)); got != tc.want {
			t.Errorf("%s: code = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLocalDate(t *testing.T) {
	// 2026-11-28 23:30 in New York is already the 29th in UTC.
	now := time.Date(2026, 11, 29, 4, 30, 0, 0, time.UTC)
	if d := localDate(now, location("America/New_York")); d.GetDay() != 28 {
		t.Fatalf("New York day = %d, want 28", d.GetDay())
	}
	if d := localDate(now, location("Asia/Tokyo")); d.GetDay() != 29 {
		t.Fatalf("Tokyo day = %d, want 29", d.GetDay())
	}
	if location("Not/AZone") != time.UTC || location("") != time.UTC {
		t.Fatal("unknown or empty zones fall back to UTC")
	}
}

func TestAuthorization(t *testing.T) {
	active := rhythmv1.RhythmState_RHYTHM_STATE_ACTIVE
	set := rhythmv1.TempoOwnerState_TEMPO_OWNER_STATE_SET
	open := rhythmv1.TempoOwnerState_TEMPO_OWNER_STATE_OPEN
	var (
		owner      = access{kind: personal, state: active, member: true, current: true}
		stranger   = access{kind: personal, state: active}
		starter    = access{kind: shared, state: active, member: true, current: true, starter: true, ownerState: set}
		member     = access{kind: shared, state: active, member: true, current: true, ownerState: set}
		former     = access{kind: shared, state: active, member: true, ownerState: set}
		outsider   = access{kind: shared, state: active, ownerState: set}
		openMember = access{kind: shared, state: active, member: true, current: true, ownerState: open}
		ended      = access{kind: shared, state: rhythmv1.RhythmState_RHYTHM_STATE_ENDED, member: true, current: true, starter: true, ownerState: set}
	)
	nf, pd, fp := connect.CodeNotFound, connect.CodePermissionDenied, connect.CodeFailedPrecondition
	tests := []struct {
		name                 string
		a                    access
		read, update, remove connect.Code
	}{
		{"owner of personal", owner, 0, 0, 0},
		{"someone else's personal", stranger, nf, nf, nf},
		{"starter of shared", starter, 0, 0, fp},
		{"member of shared", member, 0, pd, fp},
		{"former member of shared", former, 0, pd, fp},
		{"not a member of shared", outsider, nf, nf, nf},
		{"member while tempo is open", openMember, 0, fp, fp},
		{"starter of ended shared", ended, 0, fp, fp},
	}
	for _, tc := range tests {
		if got := codeOf(canRead(tc.a)); got != tc.read {
			t.Errorf("%s: read = %v, want %v", tc.name, got, tc.read)
		}
		if got := codeOf(canUpdateTempo(tc.a)); got != tc.update {
			t.Errorf("%s: update = %v, want %v", tc.name, got, tc.update)
		}
		if got := codeOf(canRemove(tc.a)); got != tc.remove {
			t.Errorf("%s: remove = %v, want %v", tc.name, got, tc.remove)
		}
	}

	// Links on CreateRhythm.
	if err := canLink(owner, "miles", "miles"); err != nil {
		t.Errorf("own personal rhythm, same unit: %v", err)
	}
	if got := codeOf(canLink(owner, "miles", "minutes")); got != connect.CodeInvalidArgument {
		t.Errorf("different unit: %v", got)
	}
	if got := codeOf(canLink(stranger, "miles", "miles")); got != nf {
		t.Errorf("someone else's rhythm: %v", got)
	}
	if got := codeOf(canLink(member, "miles", "miles")); got != connect.CodeInvalidArgument {
		t.Errorf("a shared rhythm: %v", got)
	}
}

func TestPageToken(t *testing.T) {
	c := pageCursor{Rank: 1, CreatedAt: time.Date(2026, 11, 28, 9, 0, 0, 123456000, time.UTC), ID: "6f1c2d3e-4b5a-4c6d-8e7f-0a1b2c3d4e5f"}
	got, err := decodePageToken(encodePageToken(c))
	if err != nil || got != c {
		t.Fatalf("round trip = %+v, %v; want %+v", got, err, c)
	}
	if got, err := decodePageToken(""); err != nil || got != firstPage {
		t.Fatalf("empty token = %+v, %v", got, err)
	}
	for _, bad := range []string{"!!", "djE6MTox", encodePageToken(pageCursor{Rank: 7, ID: c.ID}), "djI6MToxOng"} {
		if _, err := decodePageToken(bad); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("token %q: err = %v, want InvalidArgument", bad, err)
		}
	}
}
