// Package rhythm implements momentum.rhythm.v1.RhythmService: rhythms,
// tempos, memberships and links. Every change commits with its events in
// the outbox.
package rhythm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1/rhythmv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/services/rhythm/internal/validation"
)

// Request kinds recorded in the requests table.
const (
	rpcCreate = "CreateRhythm"
	rpcUpdate = "UpdateTempo"
	rpcRemove = "RemoveRhythm"
)

// AnyoneProcedures are the RPCs callable without a session
// (docs/contracts.md, Authorization).
var AnyoneProcedures = []string{rhythmv1connect.RhythmServiceResolveInviteProcedure}

// Service implements rhythmv1connect.RhythmServiceHandler.
type Service struct {
	pool  *pgxpool.Pool
	clock clock.Clock
	log   *slog.Logger
}

var _ rhythmv1connect.RhythmServiceHandler = (*Service)(nil)

// New returns a Service on pool, reading "now" from c.
func New(pool *pgxpool.Pool, c clock.Clock, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, clock: c, log: log}
}

// now is the clock's time, rounded to Postgres's microsecond precision so
// timestamps in events match the rows.
func (s *Service) now() time.Time { return s.clock.Now().UTC().Truncate(time.Microsecond) }

func (s *Service) fail(rpc string, err error) error {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		s.log.Error("rpc failed", "rpc", rpc, "error", err)
	}
	return internalErr(err)
}

// CreateRhythm implements RhythmService.CreateRhythm.
func (s *Service) CreateRhythm(ctx context.Context, req *connect.Request[rhythmv1.CreateRhythmRequest]) (*connect.Response[rhythmv1.CreateRhythmResponse], error) {
	u := auth.MustUser(ctx)
	m := req.Msg
	if err := checkText(m.GetName(), m.GetIcon(), m.GetTempo()); err != nil {
		return nil, err
	}
	shared := m.GetKind() == rhythmv1.RhythmKind_RHYTHM_KIND_SHARED

	var out *rhythmv1.Rhythm
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// One create at a time per person, so the 50-rhythm limit holds.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "rhythm-user:"+u.ID); err != nil {
			return err
		}
		id := uuid.NewString()
		replay, err := claimRequest(ctx, tx, u.ID, m.GetRequestId(), rpcCreate, id)
		if err != nil {
			return err
		}
		if replay {
			existing, err := requestRhythm(ctx, tx, u.ID, m.GetRequestId())
			if err != nil {
				return err
			}
			out, err = readRhythm(ctx, tx, existing, u.ID)
			return err
		}

		loc, err := userLocation(ctx, tx, u.ID, u.TimeZone)
		if err != nil {
			return err
		}
		now := s.now()
		if err := checkTempo(m.GetKind(), m.GetTempo(), localDate(now, loc)); err != nil {
			return err
		}
		n, err := countActive(ctx, tx, u.ID)
		if err != nil {
			return err
		}
		if n >= MaxActiveRhythms {
			return connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("a person can be in at most %d active rhythms", MaxActiveRhythms))
		}

		link := m.GetLinkPersonalRhythmId()
		if link != "" {
			lr, err := loadRhythm(ctx, tx, link, true)
			if connect.CodeOf(err) == connect.CodeNotFound {
				return connect.NewError(connect.CodeNotFound, errors.New("link_personal_rhythm_id: rhythm not found"))
			}
			if err != nil {
				return err
			}
			la, err := accessFor(ctx, tx, lr, u.ID)
			if err != nil {
				return err
			}
			if err := canLink(la, lr.Tempo.GetUnit(), m.GetTempo().GetUnit()); err != nil {
				return err
			}
		}

		tempo, err := marshalTempo(m.GetTempo())
		if err != nil {
			return err
		}
		var sharing *rhythmv1.Sharing
		if shared {
			sharing = m.GetSharing()
			if sharing == nil {
				sharing = &rhythmv1.Sharing{SharePicks: m.GetTempo().GetSharePicksDefault()}
			}
			_, err = tx.Exec(ctx, `INSERT INTO rhythms (id, kind, name, icon, created_by, created_at, tempo, state,
					starter_user_id, owner_state, owner_changed_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $5, $9, $6)`,
				id, int16(m.GetKind()), m.GetName(), m.GetIcon(), u.ID, now, tempo,
				int16(rhythmv1.RhythmState_RHYTHM_STATE_ACTIVE), int16(rhythmv1.TempoOwnerState_TEMPO_OWNER_STATE_SET))
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO rhythms (id, kind, name, icon, created_by, created_at, tempo, state)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
				id, int16(m.GetKind()), m.GetName(), m.GetIcon(), u.ID, now, tempo,
				int16(rhythmv1.RhythmState_RHYTHM_STATE_ACTIVE))
		}
		if err != nil {
			return fmt.Errorf("insert rhythm: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO members (rhythm_id, user_id, role, joined_at, share_picks, share_voice)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, u.ID, int16(rhythmv1.MemberRole_MEMBER_ROLE_STARTER), now,
			sharing.GetSharePicks(), sharing.GetShareVoice()); err != nil {
			return fmt.Errorf("insert member: %w", err)
		}
		if link != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO links (personal_rhythm_id, shared_rhythm_id, user_id, created_at)
				VALUES ($1, $2, $3, $4)`, link, id, u.ID, now); err != nil {
				return fmt.Errorf("insert link: %w", err)
			}
		}

		created := &rhythmv1.RhythmCreated{
			OccurredAt:             timestamppb.New(now),
			RhythmId:               id,
			Name:                   m.GetName(),
			Icon:                   m.GetIcon(),
			Kind:                   m.GetKind(),
			CreatedBy:              u.ID,
			Tempo:                  proto.Clone(m.GetTempo()).(*rhythmv1.Tempo),
			LinkedPersonalRhythmId: link,
		}
		if shared {
			created.Sharing = sharing
		}
		if err := addEvent(ctx, tx, created); err != nil {
			return err
		}
		if shared {
			if err := addEvent(ctx, tx, &rhythmv1.MemberJoined{
				OccurredAt:             timestamppb.New(now),
				RhythmId:               id,
				UserId:                 u.ID,
				Role:                   rhythmv1.MemberRole_MEMBER_ROLE_STARTER,
				Sharing:                sharing,
				LinkedPersonalRhythmId: link,
			}); err != nil {
				return err
			}
		}
		out, err = readRhythm(ctx, tx, id, u.ID)
		return err
	})
	if err != nil {
		return nil, s.fail(rpcCreate, err)
	}
	return connect.NewResponse(&rhythmv1.CreateRhythmResponse{Rhythm: out}), nil
}

// GetRhythm implements RhythmService.GetRhythm.
func (s *Service) GetRhythm(ctx context.Context, req *connect.Request[rhythmv1.GetRhythmRequest]) (*connect.Response[rhythmv1.GetRhythmResponse], error) {
	u := auth.MustUser(ctx)
	r, err := readRhythm(ctx, s.pool, req.Msg.GetRhythmId(), u.ID)
	if err != nil {
		return nil, s.fail("GetRhythm", err)
	}
	// Invites arrive in phase 4a; until then no rhythm has one.
	return connect.NewResponse(&rhythmv1.GetRhythmResponse{Rhythm: r}), nil
}

// ListRhythms implements RhythmService.ListRhythms.
func (s *Service) ListRhythms(ctx context.Context, req *connect.Request[rhythmv1.ListRhythmsRequest]) (*connect.Response[rhythmv1.ListRhythmsResponse], error) {
	u := auth.MustUser(ctx)
	size := int(req.Msg.GetPageSize())
	if size == 0 {
		size = defaultPageSize
	}
	after, err := decodePageToken(req.Msg.GetPageToken())
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+rhythmColumns("r.")+`
		FROM rhythms r JOIN members m ON m.rhythm_id = r.id AND m.user_id = $1 AND m.left_at IS NULL
		WHERE (CASE WHEN r.kind = 2 THEN 0 ELSE 1 END, r.created_at, r.id) > ($2, $3, $4::uuid)
		ORDER BY CASE WHEN r.kind = 2 THEN 0 ELSE 1 END, r.created_at, r.id
		LIMIT $5`, u.ID, after.Rank, after.CreatedAt, after.ID, size+1)
	if err != nil {
		return nil, s.fail("ListRhythms", err)
	}
	var list []*rhythmRow
	for rows.Next() {
		r, err := scanRhythm(rows)
		if err != nil {
			rows.Close()
			return nil, s.fail("ListRhythms", err)
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, s.fail("ListRhythms", err)
	}

	res := &rhythmv1.ListRhythmsResponse{}
	if len(list) > size {
		list = list[:size]
		res.NextPageToken = encodePageToken(pageCursorOf(list[len(list)-1]))
	}
	for _, r := range list {
		a, err := accessFor(ctx, s.pool, r, u.ID)
		if err != nil {
			return nil, s.fail("ListRhythms", err)
		}
		msg, err := buildRhythm(ctx, s.pool, r, u.ID, a)
		if err != nil {
			return nil, s.fail("ListRhythms", err)
		}
		res.Rhythms = append(res.Rhythms, msg)
	}
	return connect.NewResponse(res), nil
}

// UpdateTempo implements RhythmService.UpdateTempo.
func (s *Service) UpdateTempo(ctx context.Context, req *connect.Request[rhythmv1.UpdateTempoRequest]) (*connect.Response[rhythmv1.UpdateTempoResponse], error) {
	u := auth.MustUser(ctx)
	m := req.Msg
	if err := checkText(m.GetName(), m.GetIcon(), m.GetTempo()); err != nil {
		return nil, err
	}
	var out *rhythmv1.Rhythm
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		r, err := loadRhythm(ctx, tx, m.GetRhythmId(), true)
		if err != nil {
			return err
		}
		a, err := accessFor(ctx, tx, r, u.ID)
		if err != nil {
			return err
		}
		// Check reading first, so a stranger's request_id never touches the
		// requests table for someone else's rhythm.
		if err := canRead(a); err != nil {
			return err
		}
		replay, err := claimRequest(ctx, tx, u.ID, m.GetRequestId(), rpcUpdate, r.ID)
		if err != nil {
			return err
		}
		if replay {
			out, err = buildRhythm(ctx, tx, r, u.ID, a)
			return err
		}
		if err := canUpdateTempo(a); err != nil {
			return err
		}
		loc, err := userLocation(ctx, tx, u.ID, u.TimeZone)
		if err != nil {
			return err
		}
		now := s.now()
		if err := checkTempo(r.Kind, m.GetTempo(), localDate(now, loc)); err != nil {
			return err
		}
		tempo, err := marshalTempo(m.GetTempo())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE rhythms SET name = $2, icon = $3, tempo = $4 WHERE id = $1",
			r.ID, m.GetName(), m.GetIcon(), tempo); err != nil {
			return fmt.Errorf("update tempo: %w", err)
		}
		if err := addEvent(ctx, tx, &rhythmv1.TempoChanged{
			OccurredAt: timestamppb.New(now),
			RhythmId:   r.ID,
			ChangedBy:  u.ID,
			Name:       m.GetName(),
			Icon:       m.GetIcon(),
			Tempo:      proto.Clone(m.GetTempo()).(*rhythmv1.Tempo),
		}); err != nil {
			return err
		}
		r.Name, r.Icon, r.Tempo = m.GetName(), m.GetIcon(), m.GetTempo()
		out, err = buildRhythm(ctx, tx, r, u.ID, a)
		return err
	})
	if err != nil {
		return nil, s.fail(rpcUpdate, err)
	}
	return connect.NewResponse(&rhythmv1.UpdateTempoResponse{Rhythm: out}), nil
}

// RemoveRhythm implements RhythmService.RemoveRhythm.
func (s *Service) RemoveRhythm(ctx context.Context, req *connect.Request[rhythmv1.RemoveRhythmRequest]) (*connect.Response[rhythmv1.RemoveRhythmResponse], error) {
	u := auth.MustUser(ctx)
	m := req.Msg
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Claim first: a retry after the rhythm is gone still succeeds, and a
		// failed check below rolls the claim back.
		replay, err := claimRequest(ctx, tx, u.ID, m.GetRequestId(), rpcRemove, m.GetRhythmId())
		if err != nil || replay {
			return err
		}
		r, err := loadRhythm(ctx, tx, m.GetRhythmId(), true)
		if err != nil {
			return err
		}
		a, err := accessFor(ctx, tx, r, u.ID)
		if err != nil {
			return err
		}
		if err := canRemove(a); err != nil {
			return err
		}
		return s.removePersonal(ctx, tx, r.ID, u.ID)
	})
	if err != nil {
		return nil, s.fail(rpcRemove, err)
	}
	return connect.NewResponse(&rhythmv1.RemoveRhythmResponse{}), nil
}

// removePersonal deletes a personal rhythm with its membership and links,
// and publishes RhythmRemoved. The rhythm must be locked by tx.
func (s *Service) removePersonal(ctx context.Context, tx pgx.Tx, rhythmID, ownerID string) error {
	rows, err := tx.Query(ctx, "SELECT shared_rhythm_id::text FROM links WHERE personal_rhythm_id = $1 ORDER BY created_at, shared_rhythm_id", rhythmID)
	if err != nil {
		return err
	}
	unlinked, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	// members and links go with the rhythm (ON DELETE CASCADE).
	if _, err := tx.Exec(ctx, "DELETE FROM rhythms WHERE id = $1", rhythmID); err != nil {
		return fmt.Errorf("delete rhythm: %w", err)
	}
	return addEvent(ctx, tx, &rhythmv1.RhythmRemoved{
		OccurredAt:        timestamppb.New(s.now()),
		RhythmId:          rhythmID,
		UserId:            ownerID,
		UnlinkedRhythmIds: unlinked,
	})
}

// Sharing RPCs arrive in phase 4a.

func unimplemented(rpc string) error {
	return connect.NewError(connect.CodeUnimplemented, fmt.Errorf("%s is not available yet", rpc))
}

// CreateInvite is not implemented yet (phase 4a).
func (s *Service) CreateInvite(context.Context, *connect.Request[rhythmv1.CreateInviteRequest]) (*connect.Response[rhythmv1.CreateInviteResponse], error) {
	return nil, unimplemented("CreateInvite")
}

// ResolveInvite is not implemented yet (phase 4a).
func (s *Service) ResolveInvite(context.Context, *connect.Request[rhythmv1.ResolveInviteRequest]) (*connect.Response[rhythmv1.ResolveInviteResponse], error) {
	return nil, unimplemented("ResolveInvite")
}

// DisableInvite is not implemented yet (phase 4a).
func (s *Service) DisableInvite(context.Context, *connect.Request[rhythmv1.DisableInviteRequest]) (*connect.Response[rhythmv1.DisableInviteResponse], error) {
	return nil, unimplemented("DisableInvite")
}

// JoinRhythm is not implemented yet (phase 4a).
func (s *Service) JoinRhythm(context.Context, *connect.Request[rhythmv1.JoinRhythmRequest]) (*connect.Response[rhythmv1.JoinRhythmResponse], error) {
	return nil, unimplemented("JoinRhythm")
}

// LeaveRhythm is not implemented yet (phase 4a).
func (s *Service) LeaveRhythm(context.Context, *connect.Request[rhythmv1.LeaveRhythmRequest]) (*connect.Response[rhythmv1.LeaveRhythmResponse], error) {
	return nil, unimplemented("LeaveRhythm")
}

// TakeOverTempo is not implemented yet (phase 4a).
func (s *Service) TakeOverTempo(context.Context, *connect.Request[rhythmv1.TakeOverTempoRequest]) (*connect.Response[rhythmv1.TakeOverTempoResponse], error) {
	return nil, unimplemented("TakeOverTempo")
}

// EndRhythm is not implemented yet (phase 4a).
func (s *Service) EndRhythm(context.Context, *connect.Request[rhythmv1.EndRhythmRequest]) (*connect.Response[rhythmv1.EndRhythmResponse], error) {
	return nil, unimplemented("EndRhythm")
}

// NewHandler returns the RhythmService HTTP handler and its path, with the
// session check (auth) and request validation in front of every RPC.
func NewHandler(s *Service, v *auth.Verifier) (string, http.Handler, error) {
	validator, err := validation.New()
	if err != nil {
		return "", nil, err
	}
	path, h := rhythmv1connect.NewRhythmServiceHandler(s, connect.WithInterceptors(
		auth.NewInterceptor(v, AnyoneProcedures...),
		validator,
	))
	return path, h, nil
}
