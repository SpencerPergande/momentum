package identity

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/types/known/timestamppb"

	devv1 "github.com/SpencerPergande/momentum/gen/go/momentum/dev/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/dev/v1/devv1connect"
	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/pkg/devmode"
	"github.com/SpencerPergande/momentum/services/identity/internal/store"
)

// DevEmailDomain is the email domain of dev test users.
const DevEmailDomain = "dev.momentum.test"

// DevAuth implements the dev-only DevAuthService. Register it only when
// MOMENTUM_DEV_AUTH=1.
type DevAuth struct {
	Service *Service
}

var _ devv1connect.DevAuthServiceHandler = DevAuth{}

// DevSignIn finds or creates the test user named req.test_user and sets
// the same cookies as SignInWithGoogle. The user's name is the test name
// with its first letter capitalized; its email is <test_user>@DevEmailDomain.
func (d DevAuth) DevSignIn(ctx context.Context, req *connect.Request[devv1.DevSignInRequest]) (*connect.Response[devv1.DevSignInResponse], error) {
	m := req.Msg
	if m.TestUser == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("test_user is required"))
	}
	res := connect.NewResponse(&devv1.DevSignInResponse{InviteCode: m.InviteCode})
	r, err := d.Service.signIn(ctx, res.Header(), m.RequestId, store.Login{
		Provider: store.ProviderDev,
		Subject:  m.TestUser,
		Email:    m.TestUser + "@" + DevEmailDomain,
		Name:     strings.ToUpper(m.TestUser[:1]) + m.TestUser[1:],
	}, m.Timezone)
	if err != nil {
		return nil, err
	}
	res.Msg.User, res.Msg.IsNewUser = ToProto(r.User), r.IsNew
	return res, nil
}

// Clock implements the dev-only ClockService on the NATS KV bucket
// dev-clock. Register it only when MOMENTUM_DEV_CLOCK=1. identity runs one
// replica, so a mutex is enough to make read-check-write atomic.
type Clock struct {
	KV jetstream.KeyValue
	// Real is the time used while the key is unset. Defaults to the wall
	// clock.
	Real clock.Clock

	mu sync.Mutex
}

var _ devv1connect.ClockServiceHandler = (*Clock)(nil)

func (c *Clock) current(ctx context.Context) (time.Time, error) {
	t, ok, err := devmode.ReadClock(ctx, c.KV)
	if err != nil {
		return time.Time{}, err
	}
	if !ok {
		rc := c.Real
		if rc == nil {
			rc = clock.Real{}
		}
		return rc.Now().UTC(), nil
	}
	return t, nil
}

func clockInternal(err error) error {
	return connect.NewError(connect.CodeUnavailable, err)
}

// GetTime implements ClockService.
func (c *Clock) GetTime(ctx context.Context, _ *connect.Request[devv1.GetTimeRequest]) (*connect.Response[devv1.GetTimeResponse], error) {
	t, err := c.current(ctx)
	if err != nil {
		return nil, clockInternal(err)
	}
	return connect.NewResponse(&devv1.GetTimeResponse{Now: timestamppb.New(t)}), nil
}

// move sets the dev time to next(current), refusing to go backwards.
func (c *Clock) move(ctx context.Context, next func(time.Time) time.Time) (time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cur, err := c.current(ctx)
	if err != nil {
		return time.Time{}, clockInternal(err)
	}
	t := next(cur).UTC()
	if t.Before(cur) {
		return time.Time{}, connect.NewError(connect.CodeFailedPrecondition,
			errors.New("the dev clock cannot move backwards: "+t.Format(time.RFC3339Nano)+" is before "+cur.Format(time.RFC3339Nano)))
	}
	if err := devmode.WriteClock(ctx, c.KV, t); err != nil {
		return time.Time{}, clockInternal(err)
	}
	return t, nil
}

// SetTime implements ClockService.
func (c *Clock) SetTime(ctx context.Context, req *connect.Request[devv1.SetTimeRequest]) (*connect.Response[devv1.SetTimeResponse], error) {
	want := req.Msg.GetNow().AsTime()
	t, err := c.move(ctx, func(time.Time) time.Time { return want })
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&devv1.SetTimeResponse{Now: timestamppb.New(t)}), nil
}

// ResetTime implements ClockService. It deletes the key, so every service
// falls back to the real clock.
func (c *Clock) ResetTime(ctx context.Context, _ *connect.Request[devv1.ResetTimeRequest]) (*connect.Response[devv1.ResetTimeResponse], error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.KV.Delete(ctx, devmode.ClockKey); err != nil && !errors.Is(err, jetstream.ErrKeyNotFound) {
		return nil, clockInternal(err)
	}
	t, err := c.current(ctx)
	if err != nil {
		return nil, clockInternal(err)
	}
	return connect.NewResponse(&devv1.ResetTimeResponse{Now: timestamppb.New(t)}), nil
}

// AdvanceTime implements ClockService.
func (c *Clock) AdvanceTime(ctx context.Context, req *connect.Request[devv1.AdvanceTimeRequest]) (*connect.Response[devv1.AdvanceTimeResponse], error) {
	by := req.Msg.GetBy().AsDuration()
	if by <= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("by must be positive"))
	}
	t, err := c.move(ctx, func(cur time.Time) time.Time { return cur.Add(by) })
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&devv1.AdvanceTimeResponse{Now: timestamppb.New(t)}), nil
}
