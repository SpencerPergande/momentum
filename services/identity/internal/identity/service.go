// Package identity implements momentum.identity.v1.IdentityService and the
// dev-only momentum.dev.v1 services (DevAuthService, ClockService).
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1/identityv1connect"
	"github.com/SpencerPergande/momentum/pkg/auth"
	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/services/identity/internal/store"
)

// DefaultRefreshGrace is how long after a refresh token is rotated it may
// still be traded once more without counting as reuse. Two tabs that
// refresh at the same moment both present the same token; the grace keeps
// that from signing the person out.
const DefaultRefreshGrace = 10 * time.Second

// Store is the storage Service needs; *store.Postgres implements it.
type Store interface {
	SignIn(ctx context.Context, p store.SignInParams) (store.SignInResult, error)
	GetUser(ctx context.Context, id uuid.UUID) (store.User, error)
	UpdateProfile(ctx context.Context, c store.ProfileChange) (store.User, error)
	DeleteUser(ctx context.Context, requestID, userID uuid.UUID, now time.Time) (bool, error)
	Refresh(ctx context.Context, oldHash []byte, next store.NewRefresh, now time.Time, grace time.Duration) (store.User, error)
	RevokeFamily(ctx context.Context, hash []byte, now time.Time) error
}

// Service implements IdentityService.
type Service struct {
	Store   Store
	Signer  *auth.Signer
	Clock   clock.Clock
	Cookies auth.Cookies
	// Google verifies Google ID tokens. While it is nil, SignInWithGoogle
	// answers UNIMPLEMENTED.
	Google GoogleVerifier
	// RefreshGrace defaults to DefaultRefreshGrace when zero. A negative
	// value disables the grace period.
	RefreshGrace time.Duration
	Log          *slog.Logger
}

var _ identityv1connect.IdentityServiceHandler = (*Service)(nil)

// AnyoneProcedures are the IdentityService RPCs that run without a session.
var AnyoneProcedures = []string{
	identityv1connect.IdentityServiceSignInWithGoogleProcedure,
	identityv1connect.IdentityServiceRefreshSessionProcedure,
	identityv1connect.IdentityServiceSignOutProcedure,
}

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

func (s *Service) grace() time.Duration {
	switch {
	case s.RefreshGrace == 0:
		return DefaultRefreshGrace
	case s.RefreshGrace < 0:
		return 0
	}
	return s.RefreshGrace
}

// internal logs err and returns a generic INTERNAL error.
func (s *Service) internal(ctx context.Context, op string, err error) error {
	s.log().ErrorContext(ctx, op+" failed", "error", err)
	return connect.NewError(connect.CodeInternal, errors.New("internal error"))
}

func unauthenticated(msg string, clear *auth.Cookies) error {
	err := connect.NewError(connect.CodeUnauthenticated, errors.New(msg))
	if clear != nil {
		clear.Clear(err.Meta())
	}
	return err
}

// ToProto converts a store user to the API message.
func ToProto(u store.User) *identityv1.User {
	return &identityv1.User{
		Id:        u.ID.String(),
		Email:     u.Email,
		Name:      u.Name,
		AvatarUrl: u.AvatarURL,
		Timezone:  u.TimeZone,
		CreatedAt: timestamppb.New(u.CreatedAt),
	}
}

// HashRefreshToken returns the SHA-256 of a refresh token, the only form
// identity stores.
func HashRefreshToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// newRefreshToken returns a random refresh token and its stored form.
func (s *Service) newRefreshToken() (string, store.NewRefresh) {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never fails.
	tok := base64.RawURLEncoding.EncodeToString(b)
	return tok, store.NewRefresh{Hash: HashRefreshToken(tok), ExpiresAt: s.Clock.Now().Add(auth.RefreshTTL)}
}

// setAccess issues an access token for u and sets its cookie on h.
func (s *Service) setAccess(h http.Header, u store.User) error {
	tok, _, err := s.Signer.Issue(auth.User{ID: u.ID.String(), TimeZone: u.TimeZone})
	if err != nil {
		return err
	}
	s.Cookies.SetAccess(h, tok)
	return nil
}

// signIn finds or creates the user for login, then sets both session
// cookies on h. SignInWithGoogle and DevSignIn share it.
func (s *Service) signIn(ctx context.Context, h http.Header, requestID string, login store.Login, tz string) (store.SignInResult, error) {
	if err := ValidateTimeZone(tz); err != nil {
		return store.SignInResult{}, invalidTimeZone(tz)
	}
	rid, err := parseRequestID(requestID)
	if err != nil {
		return store.SignInResult{}, err
	}
	refresh, stored := s.newRefreshToken()
	res, err := s.Store.SignIn(ctx, store.SignInParams{
		RequestID: rid,
		Login:     login,
		TimeZone:  tz,
		Now:       s.Clock.Now(),
		Refresh:   stored,
	})
	switch {
	case errors.Is(err, store.ErrRequestReused):
		return store.SignInResult{}, connect.NewError(connect.CodeInvalidArgument, err)
	case err != nil:
		return store.SignInResult{}, s.internal(ctx, "sign in", err)
	}
	if err := s.setAccess(h, res.User); err != nil {
		return store.SignInResult{}, s.internal(ctx, "issue access token", err)
	}
	s.Cookies.SetRefresh(h, refresh)
	return res, nil
}

// SignInWithGoogle implements IdentityService.
func (s *Service) SignInWithGoogle(ctx context.Context, req *connect.Request[identityv1.SignInWithGoogleRequest]) (*connect.Response[identityv1.SignInWithGoogleResponse], error) {
	m := req.Msg
	if err := ValidateTimeZone(m.Timezone); err != nil {
		return nil, invalidTimeZone(m.Timezone)
	}
	if s.Google == nil {
		return nil, connect.NewError(connect.CodeUnimplemented,
			errors.New("sign-in with Google is not configured yet (no OAuth client); in dev use momentum.dev.v1.DevAuthService/DevSignIn"))
	}
	g, err := s.Google.VerifyIDToken(ctx, m.IdToken)
	if err != nil {
		s.log().InfoContext(ctx, "Google ID token rejected", "error", err)
		return nil, unauthenticated("Google sign-in failed", nil)
	}
	if g.Subject == "" || !g.EmailVerified {
		return nil, unauthenticated("Google account has no verified email", nil)
	}
	name := strings.TrimSpace(g.Name)
	if name == "" {
		name, _, _ = strings.Cut(g.Email, "@")
	}
	res := connect.NewResponse(&identityv1.SignInWithGoogleResponse{InviteCode: m.InviteCode})
	r, err := s.signIn(ctx, res.Header(), m.RequestId, store.Login{
		Provider:  store.ProviderGoogle,
		Subject:   g.Subject,
		Email:     g.Email,
		Name:      truncate(name, 50),
		AvatarURL: g.Picture,
	}, m.Timezone)
	if err != nil {
		return nil, err
	}
	res.Msg.User, res.Msg.IsNewUser = ToProto(r.User), r.IsNew
	return res, nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// RefreshSession implements IdentityService.
func (s *Service) RefreshSession(ctx context.Context, req *connect.Request[identityv1.RefreshSessionRequest]) (*connect.Response[identityv1.RefreshSessionResponse], error) {
	old := auth.RefreshToken(req.Header())
	if old == "" {
		return nil, unauthenticated("no refresh token", nil)
	}
	refresh, next := s.newRefreshToken()
	u, err := s.Store.Refresh(ctx, HashRefreshToken(old), next, s.Clock.Now(), s.grace())
	switch {
	case errors.Is(err, store.ErrRefreshReused):
		s.log().WarnContext(ctx, "refresh token reused; session family revoked")
		return nil, unauthenticated("session expired; sign in again", &s.Cookies)
	case errors.Is(err, store.ErrInvalidRefresh), errors.Is(err, store.ErrNotFound):
		return nil, unauthenticated("session expired; sign in again", &s.Cookies)
	case err != nil:
		return nil, s.internal(ctx, "refresh session", err)
	}
	res := connect.NewResponse(&identityv1.RefreshSessionResponse{User: ToProto(u)})
	if err := s.setAccess(res.Header(), u); err != nil {
		return nil, s.internal(ctx, "issue access token", err)
	}
	s.Cookies.SetRefresh(res.Header(), refresh)
	return res, nil
}

// parseRequestID parses a request_id. The validation interceptor has
// already checked it; this guards direct calls.
func parseRequestID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, connect.NewError(connect.CodeInvalidArgument, errors.New("request_id must be a UUID"))
	}
	return id, nil
}

// currentUserID returns the signed-in user's ID from the context.
func currentUserID(ctx context.Context) (uuid.UUID, error) {
	u, ok := auth.UserFrom(ctx)
	if !ok {
		return uuid.Nil, unauthenticated("sign-in required", nil)
	}
	id, err := uuid.Parse(u.ID)
	if err != nil {
		return uuid.Nil, unauthenticated("sign-in required", nil)
	}
	return id, nil
}

// GetCurrentUser implements IdentityService.
func (s *Service) GetCurrentUser(ctx context.Context, _ *connect.Request[identityv1.GetCurrentUserRequest]) (*connect.Response[identityv1.GetCurrentUserResponse], error) {
	id, err := currentUserID(ctx)
	if err != nil {
		return nil, err
	}
	u, err := s.Store.GetUser(ctx, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, unauthenticated("account not found", &s.Cookies)
	case err != nil:
		return nil, s.internal(ctx, "get user", err)
	}
	return connect.NewResponse(&identityv1.GetCurrentUserResponse{User: ToProto(u)}), nil
}

// UpdateProfile implements IdentityService. A changed time zone also
// reissues the access cookie, so its tz claim is current.
func (s *Service) UpdateProfile(ctx context.Context, req *connect.Request[identityv1.UpdateProfileRequest]) (*connect.Response[identityv1.UpdateProfileResponse], error) {
	id, err := currentUserID(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	rid, err := parseRequestID(m.RequestId)
	if err != nil {
		return nil, err
	}
	c := store.ProfileChange{RequestID: rid, UserID: id, Now: s.Clock.Now()}
	if m.Name != nil {
		name := strings.TrimSpace(m.GetName())
		if name == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name must not be blank"))
		}
		c.Name = &name
	}
	if m.Timezone != nil {
		if err := ValidateTimeZone(m.GetTimezone()); err != nil {
			return nil, invalidTimeZone(m.GetTimezone())
		}
		tz := m.GetTimezone()
		c.TimeZone = &tz
	}
	u, err := s.Store.UpdateProfile(ctx, c)
	switch {
	case errors.Is(err, store.ErrRequestReused):
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, store.ErrNotFound):
		return nil, unauthenticated("account not found", &s.Cookies)
	case err != nil:
		return nil, s.internal(ctx, "update profile", err)
	}
	res := connect.NewResponse(&identityv1.UpdateProfileResponse{User: ToProto(u)})
	if caller, _ := auth.UserFrom(ctx); caller.TimeZone != u.TimeZone {
		if err := s.setAccess(res.Header(), u); err != nil {
			return nil, s.internal(ctx, "issue access token", err)
		}
	}
	return res, nil
}

// SignOut implements IdentityService. It revokes the refresh token's
// family when the cookie is present and always clears both cookies.
func (s *Service) SignOut(ctx context.Context, req *connect.Request[identityv1.SignOutRequest]) (*connect.Response[identityv1.SignOutResponse], error) {
	if tok := auth.RefreshToken(req.Header()); tok != "" {
		if err := s.Store.RevokeFamily(ctx, HashRefreshToken(tok), s.Clock.Now()); err != nil {
			return nil, s.internal(ctx, "sign out", err)
		}
	}
	res := connect.NewResponse(&identityv1.SignOutResponse{})
	s.Cookies.Clear(res.Header())
	return res, nil
}

// DeleteAccount implements IdentityService. It deletes the user and its
// sessions, publishes UserDeleted, and clears both cookies.
func (s *Service) DeleteAccount(ctx context.Context, req *connect.Request[identityv1.DeleteAccountRequest]) (*connect.Response[identityv1.DeleteAccountResponse], error) {
	id, err := currentUserID(ctx)
	if err != nil {
		return nil, err
	}
	rid, err := parseRequestID(req.Msg.RequestId)
	if err != nil {
		return nil, err
	}
	_, err = s.Store.DeleteUser(ctx, rid, id, s.Clock.Now())
	switch {
	case errors.Is(err, store.ErrRequestReused):
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	case err != nil:
		return nil, s.internal(ctx, "delete account", err)
	}
	res := connect.NewResponse(&identityv1.DeleteAccountResponse{})
	s.Cookies.Clear(res.Header())
	return res, nil
}
