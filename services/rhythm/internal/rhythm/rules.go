package rhythm

import (
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/genproto/googleapis/type/date"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
)

// This file holds the rules that need server state (today's date, the
// rhythm's kind, the caller's membership). protovalidate checks everything
// else before a handler runs. The functions here are pure, so unit tests
// cover them directly.

// MaxActiveRhythms is the most active rhythms a person can be in.
const MaxActiveRhythms = 50

func notFound() error {
	return connect.NewError(connect.CodeNotFound, errors.New("rhythm not found"))
}

func invalid(msg string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
}

// checkText rejects names and texts that are only spaces: protovalidate's
// min_len counts them as characters.
func checkText(name, icon string, tempo *rhythmv1.Tempo) error {
	if strings.TrimSpace(name) == "" {
		return invalid("name: must not be blank")
	}
	if strings.TrimSpace(icon) == "" {
		return invalid("icon: must not be blank")
	}
	if strings.TrimSpace(tempo.GetSmallStepText()) == "" {
		return invalid("tempo.small_step_text: must not be blank")
	}
	for _, p := range tempo.GetPicks() {
		if strings.TrimSpace(p) == "" {
			return invalid("tempo.picks: a pick must not be blank")
		}
	}
	return nil
}

// checkTempo applies the tempo rules that depend on the rhythm's kind and on
// the caller's local date today.
func checkTempo(kind rhythmv1.RhythmKind, tempo *rhythmv1.Tempo, today *date.Date) error {
	switch kind {
	case rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL:
		if tempo.GetEndsOn() != nil {
			return invalid("tempo.ends_on: personal rhythms do not end")
		}
	case rhythmv1.RhythmKind_RHYTHM_KIND_SHARED:
		if tempo.GetKeepRule() == rhythmv1.KeepRule_KEEP_RULE_UNSPECIFIED {
			return invalid("tempo.keep_rule: a shared rhythm needs a keep rule")
		}
		if e := tempo.GetEndsOn(); e != nil && compareDates(e, today) < 0 {
			return invalid("tempo.ends_on: must be today or later")
		}
	default:
		return invalid("kind: must be personal or shared")
	}
	return nil
}

// compareDates returns -1, 0 or 1 as a is before, equal to or after b.
func compareDates(a, b *date.Date) int {
	ak := int64(a.GetYear())*10000 + int64(a.GetMonth())*100 + int64(a.GetDay())
	bk := int64(b.GetYear())*10000 + int64(b.GetMonth())*100 + int64(b.GetDay())
	switch {
	case ak < bk:
		return -1
	case ak > bk:
		return 1
	}
	return 0
}

// localDate is t's calendar date in loc.
func localDate(t time.Time, loc *time.Location) *date.Date {
	y, m, d := t.In(loc).Date()
	return &date.Date{Year: int32(y), Month: int32(m), Day: int32(d)}
}

// location loads an IANA zone, falling back to UTC for an empty or unknown
// name.
func location(name string) *time.Location {
	if name == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// access is what the authorization rules need to know about the caller and
// one rhythm.
type access struct {
	kind  rhythmv1.RhythmKind
	state rhythmv1.RhythmState
	// member is true when the caller has a membership row, current or
	// former. For a personal rhythm that means the caller owns it.
	member bool
	// current is true when that membership has not ended (left_at unset).
	current bool
	// starter is true when the caller holds a shared rhythm's tempo.
	starter    bool
	ownerState rhythmv1.TempoOwnerState
}

func (a access) owner() bool {
	return a.kind == rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL && a.member && a.current
}

// canRead: owner of a personal rhythm; member or former member of a shared
// one. Anyone else gets NOT_FOUND, so rhythm IDs reveal nothing.
func canRead(a access) error {
	switch a.kind {
	case rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL:
		if a.owner() {
			return nil
		}
	case rhythmv1.RhythmKind_RHYTHM_KIND_SHARED:
		if a.member {
			return nil
		}
	}
	return notFound()
}

// canUpdateTempo: owner of a personal rhythm; starter of an active shared
// rhythm whose tempo is not open.
func canUpdateTempo(a access) error {
	if err := canRead(a); err != nil {
		return err
	}
	if a.kind == rhythmv1.RhythmKind_RHYTHM_KIND_PERSONAL {
		return nil
	}
	if !a.current {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only the starter can change the tempo"))
	}
	if a.state == rhythmv1.RhythmState_RHYTHM_STATE_ENDED {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("the rhythm has ended"))
	}
	if a.ownerState == rhythmv1.TempoOwnerState_TEMPO_OWNER_STATE_OPEN {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("the tempo is open; a member must take it over first"))
	}
	if !a.starter {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only the starter can change the tempo"))
	}
	return nil
}

// canRemove: owner of a personal rhythm. A member of a shared rhythm is told
// to leave it instead.
func canRemove(a access) error {
	if a.kind == rhythmv1.RhythmKind_RHYTHM_KIND_SHARED && a.member {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("a shared rhythm cannot be removed; leave it instead"))
	}
	if a.owner() {
		return nil
	}
	return notFound()
}

// canLink checks link_personal_rhythm_id on CreateRhythm: the caller's own
// active personal rhythm, with the same unit as the new shared rhythm.
func canLink(a access, linkedUnit, unit string) error {
	if !a.owner() {
		if a.kind == rhythmv1.RhythmKind_RHYTHM_KIND_SHARED && a.member {
			return invalid("link_personal_rhythm_id: must be a personal rhythm")
		}
		return connect.NewError(connect.CodeNotFound, errors.New("link_personal_rhythm_id: rhythm not found"))
	}
	if linkedUnit != unit {
		return invalid("link_personal_rhythm_id: the personal rhythm must have the same unit")
	}
	return nil
}
