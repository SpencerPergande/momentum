package step

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	stepv1 "github.com/SpencerPergande/momentum/gen/go/momentum/step/v1"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/momentumcalc"
)

// pageCursor is the sort key of the last step on a page: newest first, by
// taken_at and then ID.
type pageCursor struct {
	TakenAt time.Time
	ID      string
}

// firstPage sorts after every step.
var firstPage = pageCursor{TakenAt: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), ID: uuid.Max.String()}

func encodePageToken(c pageCursor) string {
	raw := fmt.Sprintf("v1:%d:%s", c.TakenAt.UnixMicro(), c.ID)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// decodePageToken reads a page_token; empty means the first page. A token
// that ListSteps did not make is INVALID_ARGUMENT.
func decodePageToken(tok string) (pageCursor, error) {
	if tok == "" {
		return firstPage, nil
	}
	bad := invalid("page_token: not a token from ListSteps")
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		return pageCursor{}, bad
	}
	parts := strings.Split(string(raw), ":")
	if len(parts) != 3 || parts[0] != "v1" {
		return pageCursor{}, bad
	}
	micros, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return pageCursor{}, bad
	}
	id, err := uuid.Parse(parts[2])
	if err != nil {
		return pageCursor{}, bad
	}
	return pageCursor{TakenAt: time.UnixMicro(micros).UTC(), ID: id.String()}, nil
}

// ListSteps implements StepService.ListSteps.
func (s *Service) ListSteps(ctx context.Context, req *connect.Request[stepv1.ListStepsRequest]) (*connect.Response[stepv1.ListStepsResponse], error) {
	u := auth.MustUser(ctx)
	m := req.Msg
	res, err := s.listSteps(ctx, u, m)
	if err != nil {
		return nil, s.fail("ListSteps", err)
	}
	return connect.NewResponse(res), nil
}

func (s *Service) listSteps(ctx context.Context, u auth.User, m *stepv1.ListStepsRequest) (*stepv1.ListStepsResponse, error) {
	after, err := decodePageToken(m.GetPageToken())
	if err != nil {
		return nil, err
	}
	size := int(m.GetPageSize())
	if size == 0 {
		size = defaultPageSize
	}
	target := m.GetUserId()
	if target == "" {
		target = u.ID
	}
	other := target != u.ID

	// The caller must be, or have been, in the rhythm. A personal rhythm is
	// its owner's alone; another person's steps need a shared rhythm both
	// are in. Anything else is PERMISSION_DENIED, whether or not the rhythm
	// exists.
	mine, err := loadRhythm(ctx, s.pool, m.GetRhythmId(), u.ID)
	if connect.CodeOf(err) == connect.CodeNotFound {
		return nil, denied("you are not in this rhythm")
	}
	if err != nil {
		return nil, err
	}
	if !mine.Member {
		return nil, denied("you are not in this rhythm")
	}
	theirs := mine
	if other {
		if !mine.Shared {
			return nil, denied("another person's steps are only shared in a shared rhythm")
		}
		if theirs, err = loadRhythm(ctx, s.pool, m.GetRhythmId(), target); err != nil {
			return nil, err
		}
		if !theirs.Member {
			return nil, denied("that person is not in this rhythm")
		}
	}
	loc, _, err := userLocation(ctx, s.pool, target, "")
	if err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `SELECT `+stepColumns+`
		FROM steps s JOIN step_counts c ON c.step_id = s.id AND c.rhythm_id = $2
		WHERE s.user_id = $1 AND s.local_date BETWEEN $3 AND $4 AND (s.taken_at, s.id) < ($5, $6::uuid)
		ORDER BY s.taken_at DESC, s.id DESC LIMIT $7`,
		target, m.GetRhythmId(), sqlDate(momentumcalc.FromProtoDate(m.GetStartDate())),
		sqlDate(momentumcalc.FromProtoDate(m.GetEndDate())), after.TakenAt, after.ID, size+1)
	if err != nil {
		return nil, fmt.Errorf("list steps: %w", err)
	}
	var list []*stepRow
	for rows.Next() {
		r, err := scanStep(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	res := &stepv1.ListStepsResponse{}
	if len(list) > size {
		list = list[:size]
		last := list[len(list)-1]
		res.NextPageToken = encodePageToken(pageCursor{TakenAt: last.TakenAt, ID: last.ID})
	}
	ids := make([]string, len(list))
	for i, r := range list {
		ids[i] = r.ID
	}
	counts, err := loadCounts(ctx, s.pool, ids)
	if err != nil {
		return nil, err
	}
	rec := newRecorder(s.pool, target, loc)
	for _, r := range list {
		r.Counts = counts[r.ID]
		if !other {
			cs, err := rec.counts(ctx, r, "")
			if err != nil {
				return nil, err
			}
			res.Steps = append(res.Steps, r.message(cs))
			continue
		}
		// Another member sees the shared rhythm and its count only, and
		// what that member's sharing choices allow. Start difficulty is
		// never shared, and voice text arrives with phase 4b.
		cs, err := rec.counts(ctx, r, m.GetRhythmId())
		if err != nil {
			return nil, err
		}
		msg := r.message(cs)
		msg.RhythmId = m.GetRhythmId()
		msg.Start = stepv1.StartDifficulty_START_DIFFICULTY_UNSPECIFIED
		msg.VoiceNote = nil
		if !theirs.SharePicks {
			msg.Picks = nil
		}
		res.Steps = append(res.Steps, msg)
	}
	return res, nil
}
