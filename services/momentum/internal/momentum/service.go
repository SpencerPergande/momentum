// Package momentum implements momentum.momentum.v1.MomentumService: day
// scores, chains, streaks and squares, built from events, and the day close
// that publishes DayClosed. Phase 3 covers personal rhythms.
package momentum

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	momentumv1 "github.com/SpencerPergande/momentum/gen/go/momentum/momentum/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/momentum/v1/momentumv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/services/momentum/internal/validation"
)

// Service implements momentumv1connect.MomentumServiceHandler.
type Service struct {
	pool  *pgxpool.Pool
	clock clock.Clock
	log   *slog.Logger
	// js is set by Subscribe. The day close asks it whether the step
	// consumers have caught up.
	js jetstream.JetStream

	blockMu       sync.Mutex
	blockedSince  time.Time
	blockedLogged bool
}

var _ momentumv1connect.MomentumServiceHandler = (*Service)(nil)

// New returns a Service on pool, reading "now" from c.
func New(pool *pgxpool.Pool, c clock.Clock, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, clock: c, log: log}
}

// now is the clock's time, rounded to Postgres's microsecond precision.
func (s *Service) now() time.Time { return s.clock.Now().UTC().Truncate(time.Microsecond) }

func (s *Service) fail(rpc string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	s.log.Error("rpc failed", "rpc", rpc, "error", err)
	return connect.NewError(connect.CodeInternal, errors.New("internal error"))
}

// GetMomentumMap implements MomentumService.GetMomentumMap: one tile per
// active rhythm the caller is in.
func (s *Service) GetMomentumMap(ctx context.Context, _ *connect.Request[momentumv1.GetMomentumMapRequest]) (*connect.Response[momentumv1.GetMomentumMapResponse], error) {
	u := auth.MustUser(ctx)
	loc, err := userLocation(ctx, s.pool, u.ID, u.TimeZone)
	if err != nil {
		return nil, s.fail("GetMomentumMap", err)
	}
	rows, err := s.pool.Query(ctx, `SELECT m.rhythm_id::text, m.first_day
		FROM members m JOIN rhythms r ON r.id = m.rhythm_id
		WHERE m.user_id = $1 AND m.left_at IS NULL AND NOT r.removed AND r.ended_on IS NULL AND r.kind <> 0
		ORDER BY r.created_at, r.id`, u.ID)
	if err != nil {
		return nil, s.fail("GetMomentumMap", err)
	}
	type item struct {
		id string
		at time.Time // first day, as a date
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.at); err != nil {
			rows.Close()
			return nil, s.fail("GetMomentumMap", err)
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, s.fail("GetMomentumMap", err)
	}

	now := s.now()
	resp := &momentumv1.GetMomentumMapResponse{}
	var sum float64
	for _, it := range items {
		sc, err := loadScore(ctx, s.pool, u.ID, it.id, fromSQLDate(it.at), loc, now)
		if err != nil {
			return nil, s.fail("GetMomentumMap", err)
		}
		resp.Tiles = append(resp.Tiles, &momentumv1.MapTile{Score: sc.Score})
		sum += sc.Score.Momentum
	}
	if len(items) > 0 {
		resp.OverallMomentum = sum / float64(len(items))
	}
	return connect.NewResponse(resp), nil
}

// GetRhythmDetail implements MomentumService.GetRhythmDetail.
func (s *Service) GetRhythmDetail(ctx context.Context, req *connect.Request[momentumv1.GetRhythmDetailRequest]) (*connect.Response[momentumv1.GetRhythmDetailResponse], error) {
	u := auth.MustUser(ctx)
	m, err := loadMembership(ctx, s.pool, u.ID, req.Msg.GetRhythmId())
	if err != nil {
		return nil, s.fail("GetRhythmDetail", err)
	}
	loc, err := userLocation(ctx, s.pool, u.ID, u.TimeZone)
	if err != nil {
		return nil, s.fail("GetRhythmDetail", err)
	}
	sc, err := loadScore(ctx, s.pool, u.ID, m.RhythmID, m.FirstDay, loc, s.now())
	if err != nil {
		return nil, s.fail("GetRhythmDetail", err)
	}
	return connect.NewResponse(&momentumv1.GetRhythmDetailResponse{Score: sc.Score, Preview: sc.Preview}), nil
}

// GetGroupToday is not built yet: shared rhythms come in phase 4a.
func (s *Service) GetGroupToday(context.Context, *connect.Request[momentumv1.GetGroupTodayRequest]) (*connect.Response[momentumv1.GetGroupTodayResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("GetGroupToday is not built yet"))
}

// GetRecap is not built yet: recaps come in phase 4a.
func (s *Service) GetRecap(context.Context, *connect.Request[momentumv1.GetRecapRequest]) (*connect.Response[momentumv1.GetRecapResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("GetRecap is not built yet"))
}

// NewHandler returns the Connect handler and its path, with session and
// request validation. Every RPC needs a session.
func NewHandler(s *Service, v *auth.Verifier) (string, http.Handler, error) {
	validator, err := validation.New()
	if err != nil {
		return "", nil, err
	}
	path, h := momentumv1connect.NewMomentumServiceHandler(s, connect.WithInterceptors(
		auth.NewInterceptor(v),
		validator,
	))
	return path, h, nil
}
