package rhythm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
)

// querier is what both a pool and a transaction offer.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// rhythmRow is one row of the rhythms table.
type rhythmRow struct {
	ID             string
	Kind           rhythmv1.RhythmKind
	Name           string
	Icon           string
	CreatedBy      string
	CreatedAt      time.Time
	Tempo          *rhythmv1.Tempo
	State          rhythmv1.RhythmState
	EndedOn        *time.Time
	StarterUserID  *string
	OwnerState     *int16
	PreviousUserID *string
	OwnerChangedAt *time.Time
}

// rhythmColumns lists the columns scanRhythm reads, each prefixed with p
// (a table alias with its dot, or "").
func rhythmColumns(p string) string {
	return strings.NewReplacer("$.", p).Replace(`$.id::text, $.kind, $.name, $.icon, $.created_by::text, $.created_at,
	$.tempo, $.state, $.ended_on, $.starter_user_id::text, $.owner_state, $.previous_starter_user_id::text,
	$.owner_changed_at`)
}

func scanRhythm(row pgx.Row) (*rhythmRow, error) {
	var r rhythmRow
	var kind, state int16
	var tempo []byte
	err := row.Scan(&r.ID, &kind, &r.Name, &r.Icon, &r.CreatedBy, &r.CreatedAt, &tempo, &state, &r.EndedOn,
		&r.StarterUserID, &r.OwnerState, &r.PreviousUserID, &r.OwnerChangedAt)
	if err != nil {
		return nil, err
	}
	r.Kind = rhythmv1.RhythmKind(kind)
	r.State = rhythmv1.RhythmState(state)
	r.Tempo = &rhythmv1.Tempo{}
	if err := proto.Unmarshal(tempo, r.Tempo); err != nil {
		return nil, fmt.Errorf("decode tempo of %s: %w", r.ID, err)
	}
	return &r, nil
}

// loadRhythm reads one rhythm, locking it when forUpdate is set. A missing
// rhythm is NOT_FOUND.
func loadRhythm(ctx context.Context, q querier, id string, forUpdate bool) (*rhythmRow, error) {
	sql := "SELECT " + rhythmColumns("") + " FROM rhythms WHERE id = $1"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	r, err := scanRhythm(q.QueryRow(ctx, sql, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound()
	}
	if err != nil {
		return nil, fmt.Errorf("load rhythm: %w", err)
	}
	return r, nil
}

// accessFor reads the caller's membership of r.
func accessFor(ctx context.Context, q querier, r *rhythmRow, userID string) (access, error) {
	a := access{kind: r.Kind, state: r.State}
	if r.OwnerState != nil {
		a.ownerState = rhythmv1.TempoOwnerState(*r.OwnerState)
	}
	a.starter = r.StarterUserID != nil && *r.StarterUserID == userID
	var leftAt *time.Time
	err := q.QueryRow(ctx, "SELECT left_at FROM members WHERE rhythm_id = $1 AND user_id = $2", r.ID, userID).Scan(&leftAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return a, nil
	case err != nil:
		return a, fmt.Errorf("load membership: %w", err)
	}
	a.member = true
	a.current = leftAt == nil
	return a, nil
}

// userLocation returns the caller's time zone: the one stored from
// identity's events, else the session's tz claim, else UTC.
func userLocation(ctx context.Context, q querier, userID, tokenTZ string) (*time.Location, error) {
	var tz string
	err := q.QueryRow(ctx, "SELECT timezone FROM users WHERE id = $1", userID).Scan(&tz)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("load time zone: %w", err)
	}
	if tz == "" {
		tz = tokenTZ
	}
	return location(tz), nil
}

// claimRequest records a write RPC's request_id for the caller. It returns
// replay=true when the same request was already done, in which case the
// caller must not do the work again. A request_id used before for another
// RPC or rhythm is INVALID_ARGUMENT.
func claimRequest(ctx context.Context, tx pgx.Tx, userID, requestID, rpc, rhythmID string) (replay bool, err error) {
	tag, err := tx.Exec(ctx, `INSERT INTO requests (user_id, request_id, rpc, rhythm_id) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, userID, requestID, rpc, rhythmID)
	if err != nil {
		return false, fmt.Errorf("record request: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return false, nil
	}
	var gotRPC, gotRhythm string
	if err := tx.QueryRow(ctx, "SELECT rpc, rhythm_id::text FROM requests WHERE user_id = $1 AND request_id = $2",
		userID, requestID).Scan(&gotRPC, &gotRhythm); err != nil {
		return false, fmt.Errorf("read request: %w", err)
	}
	if gotRPC != rpc || (rpc != rpcCreate && gotRhythm != rhythmID) {
		return false, invalid("request_id: already used for a different request")
	}
	return true, nil
}

// requestRhythm returns the rhythm ID a recorded CreateRhythm request made.
func requestRhythm(ctx context.Context, q querier, userID, requestID string) (string, error) {
	var id string
	err := q.QueryRow(ctx, "SELECT rhythm_id::text FROM requests WHERE user_id = $1 AND request_id = $2", userID, requestID).Scan(&id)
	return id, err
}

// countActive counts the rhythms the user is a current member of that
// still take steps.
func countActive(ctx context.Context, q querier, userID string) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM members m JOIN rhythms r ON r.id = m.rhythm_id
		WHERE m.user_id = $1 AND m.left_at IS NULL AND r.state = $2`,
		userID, int16(rhythmv1.RhythmState_RHYTHM_STATE_ACTIVE)).Scan(&n)
	return n, err
}

func marshalTempo(t *rhythmv1.Tempo) ([]byte, error) {
	return proto.MarshalOptions{Deterministic: true}.Marshal(t)
}

// buildRhythm turns a row into the API message for the caller. Former
// members of a shared rhythm do not see others' sharing choices.
func buildRhythm(ctx context.Context, q querier, r *rhythmRow, callerID string, a access) (*rhythmv1.Rhythm, error) {
	out := &rhythmv1.Rhythm{
		Id:        r.ID,
		Name:      r.Name,
		Icon:      r.Icon,
		Kind:      r.Kind,
		CreatedBy: r.CreatedBy,
		CreatedAt: timestamppb.New(r.CreatedAt),
		Tempo:     r.Tempo,
		State:     r.State,
	}
	if r.EndedOn != nil {
		out.EndedOn = localDate(*r.EndedOn, time.UTC)
	}
	if r.Kind == rhythmv1.RhythmKind_RHYTHM_KIND_SHARED && r.OwnerState != nil {
		o := &rhythmv1.TempoOwner{State: rhythmv1.TempoOwnerState(*r.OwnerState)}
		if r.StarterUserID != nil {
			o.StarterUserId = *r.StarterUserID
		}
		if r.PreviousUserID != nil {
			o.PreviousStarterUserId = *r.PreviousUserID
		}
		if r.OwnerChangedAt != nil {
			o.ChangedAt = timestamppb.New(*r.OwnerChangedAt)
		}
		out.TempoOwner = o
	}

	rows, err := q.Query(ctx, `SELECT m.user_id::text, coalesce(u.name, ''), coalesce(u.avatar_url, ''), m.role,
			m.joined_at, m.left_at, m.share_picks, m.share_voice, coalesce(u.deleted, false)
		FROM members m LEFT JOIN users u ON u.id = m.user_id
		WHERE m.rhythm_id = $1
		ORDER BY (m.role = $2) DESC, m.joined_at, m.user_id`, r.ID, int16(rhythmv1.MemberRole_MEMBER_ROLE_STARTER))
	if err != nil {
		return nil, fmt.Errorf("load members: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var m rhythmv1.Member
		var role int16
		var joined time.Time
		var left *time.Time
		var picks, voice bool
		if err := rows.Scan(&m.UserId, &m.Name, &m.AvatarUrl, &role, &joined, &left, &picks, &voice, &m.AccountDeleted); err != nil {
			return nil, fmt.Errorf("load members: %w", err)
		}
		m.Role = rhythmv1.MemberRole(role)
		m.JoinedAt = timestamppb.New(joined)
		if left != nil {
			m.LeftAt = timestamppb.New(*left)
		}
		if r.Kind == rhythmv1.RhythmKind_RHYTHM_KIND_SHARED && (a.current || m.UserId == callerID) {
			m.Sharing = &rhythmv1.Sharing{SharePicks: picks, ShareVoice: voice}
		}
		out.Members = append(out.Members, &m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load members: %w", err)
	}

	col := "personal_rhythm_id"
	other := "shared_rhythm_id"
	if r.Kind == rhythmv1.RhythmKind_RHYTHM_KIND_SHARED {
		col, other = other, col
	}
	links, err := q.Query(ctx, "SELECT "+other+"::text FROM links WHERE "+col+" = $1 AND user_id = $2 ORDER BY created_at, "+other,
		r.ID, callerID)
	if err != nil {
		return nil, fmt.Errorf("load links: %w", err)
	}
	ids, err := pgx.CollectRows(links, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("load links: %w", err)
	}
	out.LinkedRhythmIds = ids
	return out, nil
}

// readRhythm loads a rhythm, checks that the caller may read it, and builds
// the API message.
func readRhythm(ctx context.Context, q querier, id, callerID string) (*rhythmv1.Rhythm, error) {
	r, err := loadRhythm(ctx, q, id, false)
	if err != nil {
		return nil, err
	}
	a, err := accessFor(ctx, q, r, callerID)
	if err != nil {
		return nil, err
	}
	if err := canRead(a); err != nil {
		return nil, err
	}
	return buildRhythm(ctx, q, r, callerID, a)
}

// internalErr hides database details from clients.
func internalErr(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	return connect.NewError(connect.CodeInternal, errors.New("internal error"))
}
