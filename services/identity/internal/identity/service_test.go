package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	devv1 "github.com/SpencerPergande/momentum/gen/go/momentum/dev/v1"
	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	"github.com/SpencerPergande/momentum/pkg/auth"
)

func ctx() context.Context { return context.Background() }

func wantCode(t *testing.T, err error, code connect.Code) {
	t.Helper()
	if got := connect.CodeOf(err); err == nil || got != code {
		t.Fatalf("error = %v (code %v), want code %v", err, got, code)
	}
}

func (e *env) devSignIn(t *testing.T, name string) *connect.Response[devv1.DevSignInResponse] {
	t.Helper()
	res, err := e.devAuth.DevSignIn(ctx(), connect.NewRequest(&devv1.DevSignInRequest{
		RequestId: uuid.NewString(), TestUser: name, Timezone: "America/Chicago", InviteCode: "abc12345",
	}))
	if err != nil {
		t.Fatalf("DevSignIn: %v", err)
	}
	return res
}

func (e *env) me(t *testing.T) (*identityv1.User, error) {
	t.Helper()
	res, err := e.identity.GetCurrentUser(ctx(), connect.NewRequest(&identityv1.GetCurrentUserRequest{}))
	if err != nil {
		return nil, err
	}
	return res.Msg.User, nil
}

func setCookies(h http.Header) map[string]*http.Cookie {
	out := map[string]*http.Cookie{}
	for _, c := range (&http.Response{Header: h}).Cookies() {
		out[c.Name] = c
	}
	return out
}

// refreshCookie returns the refresh token the jar would send to
// IdentityService.
func (e *env) refreshCookie(t *testing.T) string {
	t.Helper()
	u, _ := url.Parse(e.url + auth.RefreshCookiePath + "RefreshSession")
	for _, c := range e.jar.Cookies(u) {
		if c.Name == auth.RefreshCookie {
			return c.Value
		}
	}
	return ""
}

func TestDevSignInSetsCookiesAndGetCurrentUser(t *testing.T) {
	e := newEnv(t)
	res := e.devSignIn(t, "priya")

	m := res.Msg
	if !m.IsNewUser || m.InviteCode != "abc12345" || m.User.Name != "Priya" ||
		m.User.Email != "priya@"+DevEmailDomain || m.User.Timezone != "America/Chicago" {
		t.Fatalf("unexpected response %v", m)
	}
	if !m.User.CreatedAt.AsTime().Equal(testStart) {
		t.Errorf("created_at = %v, want the clock's time %v", m.User.CreatedAt.AsTime(), testStart)
	}

	cs := setCookies(res.Header())
	acc, ref := cs[auth.AccessCookie], cs[auth.RefreshCookie]
	if acc == nil || ref == nil {
		t.Fatalf("cookies = %v", cs)
	}
	if acc.MaxAge != 900 || acc.Path != "/" || !acc.HttpOnly || acc.SameSite != http.SameSiteLaxMode {
		t.Errorf("access cookie = %+v", acc)
	}
	if ref.MaxAge != 30*24*3600 || ref.Path != auth.RefreshCookiePath || !ref.HttpOnly {
		t.Errorf("refresh cookie = %+v", ref)
	}

	u, err := e.me(t)
	if err != nil {
		t.Fatalf("GetCurrentUser: %v", err)
	}
	if u.Id != m.User.Id {
		t.Errorf("GetCurrentUser id = %s, want %s", u.Id, m.User.Id)
	}

	again := e.devSignIn(t, "priya")
	if again.Msg.IsNewUser || again.Msg.User.Id != m.User.Id {
		t.Errorf("second sign-in = %v, want the same existing user", again.Msg)
	}
	if got := e.store.eventNames(); !slices.Equal(got, []string{"UserCreated"}) {
		t.Errorf("events = %v", got)
	}
}

func TestDevSignInValidation(t *testing.T) {
	e := newEnv(t)
	for _, req := range []*devv1.DevSignInRequest{
		{RequestId: uuid.NewString(), TestUser: "Has Caps", Timezone: "UTC"},
		{RequestId: uuid.NewString(), TestUser: "", Timezone: "UTC"},
		{RequestId: uuid.NewString(), TestUser: strings.Repeat("x", 41), Timezone: "UTC"},
		{TestUser: "ok", Timezone: "UTC"},
		{RequestId: uuid.NewString(), TestUser: "ok", Timezone: "Mars/Olympus"},
		{RequestId: uuid.NewString(), TestUser: "ok", Timezone: "Local"},
	} {
		_, err := e.devAuth.DevSignIn(ctx(), connect.NewRequest(req))
		wantCode(t, err, connect.CodeInvalidArgument)
	}
}

func TestAccessTokenExpiresAfter15MinutesAndRefreshRenews(t *testing.T) {
	e := newEnv(t)
	e.devSignIn(t, "sam")

	e.clock.Advance(15*time.Minute - time.Second)
	if _, err := e.me(t); err != nil {
		t.Fatalf("GetCurrentUser just before expiry: %v", err)
	}
	e.clock.Advance(2 * time.Second)
	_, err := e.me(t)
	wantCode(t, err, connect.CodeUnauthenticated)

	old := e.refreshCookie(t)
	res, err := e.identity.RefreshSession(ctx(), connect.NewRequest(&identityv1.RefreshSessionRequest{}))
	if err != nil {
		t.Fatalf("RefreshSession: %v", err)
	}
	if res.Msg.User.Name != "Sam" {
		t.Errorf("refreshed user = %v", res.Msg.User)
	}
	if now := e.refreshCookie(t); now == "" || now == old {
		t.Errorf("refresh token was not rotated")
	}
	if _, err := e.me(t); err != nil {
		t.Fatalf("GetCurrentUser after refresh: %v", err)
	}
}

func TestRefreshReuseRevokesFamily(t *testing.T) {
	e := newEnv(t)
	e.devSignIn(t, "kim")
	stolen := e.refreshCookie(t)

	if _, err := e.identity.RefreshSession(ctx(), connect.NewRequest(&identityv1.RefreshSessionRequest{})); err != nil {
		t.Fatal(err)
	}
	current := e.refreshCookie(t)

	// Within the grace period the old token still works (two tabs).
	req := connect.NewRequest(&identityv1.RefreshSessionRequest{})
	req.Header().Set("Cookie", auth.RefreshCookie+"="+stolen)
	if _, err := e.identity.RefreshSession(ctx(), req); err != nil {
		t.Fatalf("refresh within grace: %v", err)
	}

	e.clock.Advance(DefaultRefreshGrace + time.Second)
	req = connect.NewRequest(&identityv1.RefreshSessionRequest{})
	req.Header().Set("Cookie", auth.RefreshCookie+"="+stolen)
	_, err := e.identity.RefreshSession(ctx(), req)
	wantCode(t, err, connect.CodeUnauthenticated)

	// The legitimate holder's newer token is revoked too.
	req = connect.NewRequest(&identityv1.RefreshSessionRequest{})
	req.Header().Set("Cookie", auth.RefreshCookie+"="+current)
	_, err = e.identity.RefreshSession(ctx(), req)
	wantCode(t, err, connect.CodeUnauthenticated)
	var ce *connect.Error
	if errors.As(err, &ce) {
		if c := setCookies(ce.Meta())[auth.AccessCookie]; c == nil || c.MaxAge >= 0 {
			t.Errorf("a failed refresh should clear the cookies, meta = %v", ce.Meta())
		}
	}
}

func TestRefreshWithoutCookie(t *testing.T) {
	e := newEnv(t)
	_, err := e.identity.RefreshSession(ctx(), connect.NewRequest(&identityv1.RefreshSessionRequest{}))
	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestRefreshTokenExpiresAfter30Days(t *testing.T) {
	e := newEnv(t)
	e.devSignIn(t, "old")
	e.clock.Advance(auth.RefreshTTL)
	_, err := e.identity.RefreshSession(ctx(), connect.NewRequest(&identityv1.RefreshSessionRequest{}))
	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestSignedInRPCsNeedASession(t *testing.T) {
	e := newEnv(t)
	_, err := e.me(t)
	wantCode(t, err, connect.CodeUnauthenticated)
	_, err = e.identity.UpdateProfile(ctx(), connect.NewRequest(&identityv1.UpdateProfileRequest{RequestId: uuid.NewString()}))
	wantCode(t, err, connect.CodeUnauthenticated)
	_, err = e.identity.DeleteAccount(ctx(), connect.NewRequest(&identityv1.DeleteAccountRequest{RequestId: uuid.NewString()}))
	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestSignInWithGoogleUnimplemented(t *testing.T) {
	e := newEnv(t)
	_, err := e.identity.SignInWithGoogle(ctx(), connect.NewRequest(&identityv1.SignInWithGoogleRequest{
		RequestId: uuid.NewString(), IdToken: "x", Timezone: "UTC",
	}))
	wantCode(t, err, connect.CodeUnimplemented)
}

type fakeGoogle map[string]GoogleIdentity

func (f fakeGoogle) VerifyIDToken(_ context.Context, tok string) (GoogleIdentity, error) {
	g, ok := f[tok]
	if !ok {
		return GoogleIdentity{}, errors.New("bad token")
	}
	return g, nil
}

func TestSignInWithGoogleWithVerifier(t *testing.T) {
	e := newEnv(t)
	e.svc.Google = fakeGoogle{
		"good":       {Subject: "g-1", Email: "ana@example.com", EmailVerified: true, Name: "Ana", Picture: "https://p/a.png"},
		"unverified": {Subject: "g-2", Email: "bo@example.com", Name: "Bo"},
	}
	call := func(tok, tz string) (*connect.Response[identityv1.SignInWithGoogleResponse], error) {
		return e.identity.SignInWithGoogle(ctx(), connect.NewRequest(&identityv1.SignInWithGoogleRequest{
			RequestId: uuid.NewString(), IdToken: tok, Timezone: tz, InviteCode: "inv",
		}))
	}
	res, err := call("good", "Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Msg.IsNewUser || res.Msg.InviteCode != "inv" || res.Msg.User.AvatarUrl != "https://p/a.png" || res.Msg.User.Timezone != "Europe/Paris" {
		t.Errorf("response = %v", res.Msg)
	}
	if _, err := e.me(t); err != nil {
		t.Errorf("GetCurrentUser after Google sign-in: %v", err)
	}
	_, err = call("bad", "UTC")
	wantCode(t, err, connect.CodeUnauthenticated)
	_, err = call("unverified", "UTC")
	wantCode(t, err, connect.CodeUnauthenticated)
	_, err = call("good", "Nowhere/City")
	wantCode(t, err, connect.CodeInvalidArgument)
}

func TestUpdateProfile(t *testing.T) {
	e := newEnv(t)
	e.devSignIn(t, "lee")

	_, err := e.identity.UpdateProfile(ctx(), connect.NewRequest(&identityv1.UpdateProfileRequest{
		RequestId: uuid.NewString(), Timezone: new("Not/AZone"),
	}))
	wantCode(t, err, connect.CodeInvalidArgument)
	_, err = e.identity.UpdateProfile(ctx(), connect.NewRequest(&identityv1.UpdateProfileRequest{
		RequestId: uuid.NewString(), Name: new("   "),
	}))
	wantCode(t, err, connect.CodeInvalidArgument)

	res, err := e.identity.UpdateProfile(ctx(), connect.NewRequest(&identityv1.UpdateProfileRequest{
		RequestId: uuid.NewString(), Name: new(" Lee Ann "), Timezone: new("Asia/Tokyo"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.User.Name != "Lee Ann" || res.Msg.User.Timezone != "Asia/Tokyo" {
		t.Errorf("user = %v", res.Msg.User)
	}
	acc := setCookies(res.Header())[auth.AccessCookie]
	if acc == nil {
		t.Fatal("a time zone change should reissue the access cookie")
	}
	claims, err := auth.NewVerifier(e.pub, e.clock).Verify(acc.Value)
	if err != nil || claims.TimeZone != "Asia/Tokyo" {
		t.Errorf("new access token = %+v, %v; want tz Asia/Tokyo", claims, err)
	}
	if !slices.Contains(e.store.eventNames(), "UserUpdated") {
		t.Errorf("events = %v", e.store.eventNames())
	}
}

func TestSignOutRevokesAndClears(t *testing.T) {
	e := newEnv(t)
	e.devSignIn(t, "out")
	tok := e.refreshCookie(t)

	res, err := e.identity.SignOut(ctx(), connect.NewRequest(&identityv1.SignOutRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	cs := setCookies(res.Header())
	if cs[auth.AccessCookie] == nil || cs[auth.AccessCookie].MaxAge >= 0 || cs[auth.RefreshCookie] == nil || cs[auth.RefreshCookie].MaxAge >= 0 {
		t.Errorf("SignOut cookies = %v", cs)
	}
	req := connect.NewRequest(&identityv1.RefreshSessionRequest{})
	req.Header().Set("Cookie", auth.RefreshCookie+"="+tok)
	_, err = e.identity.RefreshSession(ctx(), req)
	wantCode(t, err, connect.CodeUnauthenticated)

	// Signing out with no session is fine.
	if _, err := e.identity.SignOut(ctx(), connect.NewRequest(&identityv1.SignOutRequest{})); err != nil {
		t.Errorf("SignOut without a session: %v", err)
	}
}

func TestDeleteAccount(t *testing.T) {
	e := newEnv(t)
	e.devSignIn(t, "gone")
	res, err := e.identity.DeleteAccount(ctx(), connect.NewRequest(&identityv1.DeleteAccountRequest{RequestId: uuid.NewString()}))
	if err != nil {
		t.Fatal(err)
	}
	if c := setCookies(res.Header())[auth.AccessCookie]; c == nil || c.MaxAge >= 0 {
		t.Errorf("DeleteAccount should clear cookies")
	}
	if got := e.store.eventNames(); !slices.Equal(got, []string{"UserCreated", "UserDeleted"}) {
		t.Errorf("events = %v", got)
	}
	// The same name signs up again as a new user.
	if again := e.devSignIn(t, "gone"); !again.Msg.IsNewUser {
		t.Errorf("sign-in after delete should create a new user")
	}
}

func TestDeletedUserAccessTokenIsRefused(t *testing.T) {
	e := newEnv(t)
	res := e.devSignIn(t, "ghost")
	access := setCookies(res.Header())[auth.AccessCookie].Value
	if _, err := e.identity.DeleteAccount(ctx(), connect.NewRequest(&identityv1.DeleteAccountRequest{RequestId: uuid.NewString()})); err != nil {
		t.Fatal(err)
	}
	req := connect.NewRequest(&identityv1.GetCurrentUserRequest{})
	req.Header().Set("Cookie", auth.AccessCookie+"="+access)
	_, err := e.identity.GetCurrentUser(ctx(), req)
	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestClockService(t *testing.T) {
	e := newEnv(t)
	get := func() time.Time {
		t.Helper()
		r, err := e.clockSvc.GetTime(ctx(), connect.NewRequest(&devv1.GetTimeRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return r.Msg.Now.AsTime()
	}
	// Unset: the real clock (here, the fake one standing in for it).
	if got := get(); !got.Equal(testStart) {
		t.Errorf("GetTime unset = %v, want %v", got, testStart)
	}

	target := testStart.Add(4 * 24 * time.Hour)
	if _, err := e.clockSvc.SetTime(ctx(), connect.NewRequest(&devv1.SetTimeRequest{Now: timestamppb.New(target)})); err != nil {
		t.Fatal(err)
	}
	r, err := e.clockSvc.AdvanceTime(ctx(), connect.NewRequest(&devv1.AdvanceTimeRequest{By: durationpb.New(time.Hour)}))
	if err != nil {
		t.Fatal(err)
	}
	if want := target.Add(time.Hour); !r.Msg.Now.AsTime().Equal(want) || !get().Equal(want) {
		t.Errorf("after advance = %v, want %v", r.Msg.Now.AsTime(), want)
	}

	_, err = e.clockSvc.SetTime(ctx(), connect.NewRequest(&devv1.SetTimeRequest{Now: timestamppb.New(target)}))
	wantCode(t, err, connect.CodeFailedPrecondition)
	_, err = e.clockSvc.AdvanceTime(ctx(), connect.NewRequest(&devv1.AdvanceTimeRequest{By: durationpb.New(-time.Second)}))
	wantCode(t, err, connect.CodeInvalidArgument)
	_, err = e.clockSvc.SetTime(ctx(), connect.NewRequest(&devv1.SetTimeRequest{}))
	wantCode(t, err, connect.CodeInvalidArgument)
}

func TestValidateTimeZone(t *testing.T) {
	for _, tz := range []string{"UTC", "America/Chicago", "Asia/Kolkata"} {
		if err := ValidateTimeZone(tz); err != nil {
			t.Errorf("%s: %v", tz, err)
		}
	}
	for _, tz := range []string{"", "Local", "Mars/Base", "../etc/passwd"} {
		if err := ValidateTimeZone(tz); err == nil {
			t.Errorf("%q accepted", tz)
		}
	}
}
