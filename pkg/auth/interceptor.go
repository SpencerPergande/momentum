package auth

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
)

type userKey struct{}

// WithUser returns a context that carries u. The interceptor calls it;
// handler tests can too.
func WithUser(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, userKey{}, u)
}

// UserFrom returns the signed-in user, if the request had a valid session.
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userKey{}).(User)
	return u, ok
}

// MustUser returns the signed-in user. It panics when there is none, which
// is a bug: the interceptor rejects unauthenticated calls to every RPC not
// in the "Anyone" list, so only use it in those RPCs.
func MustUser(ctx context.Context) User {
	u, ok := UserFrom(ctx)
	if !ok {
		panic("auth: MustUser called without a signed-in user; is the RPC in the anyone list?")
	}
	return u
}

// errUnauthenticated is the error sent to clients. It never says why the
// token failed.
var errUnauthenticated = errors.New("sign-in required")

// Interceptor is the Connect interceptor that checks the access cookie.
type Interceptor struct {
	verifier *Verifier
	exact    map[string]bool
	prefixes []string
}

// NewInterceptor returns an interceptor that verifies the momentum_access
// cookie on every RPC and puts its User in the context.
//
// anyone lists the RPCs docs/contracts.md marks "Anyone": full procedure
// names such as identityv1connect.IdentityServiceSignInWithGoogleProcedure
// ("/momentum.identity.v1.IdentityService/SignInWithGoogle"). An entry that
// ends in "/" matches every RPC of that service, for example
// "/momentum.dev.v1.ClockService/". Those RPCs run without a session; when
// the request still carries a valid token, its user is in the context.
//
// Any other RPC with a missing, invalid or expired token fails with
// connect.CodeUnauthenticated before the handler runs.
func NewInterceptor(v *Verifier, anyone ...string) *Interceptor {
	i := &Interceptor{verifier: v, exact: map[string]bool{}}
	for _, p := range anyone {
		if strings.HasSuffix(p, "/") {
			i.prefixes = append(i.prefixes, p)
		} else {
			i.exact[p] = true
		}
	}
	return i
}

func (i *Interceptor) isAnyone(procedure string) bool {
	if i.exact[procedure] {
		return true
	}
	for _, p := range i.prefixes {
		if strings.HasPrefix(procedure, p) {
			return true
		}
	}
	return false
}

func (i *Interceptor) authenticate(ctx context.Context, procedure string, token string) (context.Context, error) {
	u, err := i.verifier.Verify(token)
	if err == nil {
		return WithUser(ctx, u), nil
	}
	if i.isAnyone(procedure) {
		return ctx, nil
	}
	return ctx, connect.NewError(connect.CodeUnauthenticated, errUnauthenticated)
}

// WrapUnary implements connect.Interceptor.
func (i *Interceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if req.Spec().IsClient {
			return next(ctx, req)
		}
		ctx, err := i.authenticate(ctx, req.Spec().Procedure, AccessToken(req.Header()))
		if err != nil {
			return nil, err
		}
		return next(ctx, req)
	}
}

// WrapStreamingClient implements connect.Interceptor. Clients pass through.
func (i *Interceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler implements connect.Interceptor.
func (i *Interceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		ctx, err := i.authenticate(ctx, conn.Spec().Procedure, AccessToken(conn.RequestHeader()))
		if err != nil {
			return err
		}
		return next(ctx, conn)
	}
}
