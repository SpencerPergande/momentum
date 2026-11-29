package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1"
	"github.com/SpencerPergande/momentum/gen/go/momentum/identity/v1/identityv1connect"
	"github.com/SpencerPergande/momentum/pkg/clock"
)

var start = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

func newKeys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestIssueVerifyAndExpiry(t *testing.T) {
	pub, priv := newKeys(t)
	clk := clock.NewFake(start)
	s := NewSigner(priv, clk)
	v := NewVerifier(pub, clk)

	want := User{ID: "6f1c1a8e-0d7a-4a43-9a51-0e6c1e0b4a11", TimeZone: "Europe/Berlin"}
	tok, exp, err := s.Issue(want)
	if err != nil {
		t.Fatal(err)
	}
	if !exp.Equal(start.Add(AccessTTL)) {
		t.Fatalf("exp = %v, want %v", exp, start.Add(AccessTTL))
	}
	got, err := v.Verify(tok)
	if err != nil || got != want {
		t.Fatalf("Verify = %+v, %v; want %+v", got, err, want)
	}

	clk.Advance(AccessTTL - time.Second)
	if _, err := v.Verify(tok); err != nil {
		t.Fatalf("token should be valid just before expiry: %v", err)
	}
	clk.Advance(2 * time.Second)
	if _, err := v.Verify(tok); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expired token: err = %v, want ErrInvalidToken", err)
	}
}

func TestVerifyRejects(t *testing.T) {
	pub, priv := newKeys(t)
	otherPub, _ := newKeys(t)
	clk := clock.NewFake(start)
	tok, _, err := NewSigner(priv, clk).Issue(User{ID: "u1"})
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string]struct {
		key   ed25519.PublicKey
		token string
	}{
		"empty":     {pub, ""},
		"garbage":   {pub, "not.a.jwt"},
		"wrong key": {otherPub, tok},
		"tampered":  {pub, tamper(tok)},
		"alg none":  {pub, "eyJhbGciOiJub25lIiwidHlwIjoiSldUIn0.eyJzdWIiOiJ1MSJ9."},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := NewVerifier(c.key, clk).Verify(c.token); !errors.Is(err, ErrInvalidToken) {
				t.Fatalf("err = %v, want ErrInvalidToken", err)
			}
		})
	}

	if _, _, err := NewSigner(priv, clk).Issue(User{}); err == nil {
		t.Fatal("Issue with empty ID should fail")
	}
}

func TestPEMRoundTripAndEnv(t *testing.T) {
	pub, priv := newKeys(t)
	privPEM, err := MarshalPrivateKeyPEM(priv)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM, err := MarshalPublicKeyPEM(pub)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvPrivateKey, string(privPEM))
	t.Setenv(EnvPublicKey, string(pubPEM))

	gotPriv, err := PrivateKeyFromEnv()
	if err != nil || !gotPriv.Equal(priv) {
		t.Fatalf("PrivateKeyFromEnv = %v", err)
	}
	gotPub, err := PublicKeyFromEnv()
	if err != nil || !gotPub.Equal(pub) {
		t.Fatalf("PublicKeyFromEnv = %v", err)
	}

	if _, err := ParsePublicKeyPEM(privPEM); err == nil {
		t.Fatal("parsing a private key as public should fail")
	}
	if _, err := ParsePrivateKeyPEM([]byte("junk")); err == nil {
		t.Fatal("junk should fail")
	}
	t.Setenv(EnvPublicKey, "")
	if _, err := PublicKeyFromEnv(); err == nil {
		t.Fatal("empty env should fail")
	}
}

func TestCookies(t *testing.T) {
	h := http.Header{}
	Cookies{Secure: true}.SetAccess(h, "acc")
	Cookies{Secure: true}.SetRefresh(h, "ref")
	got := h.Values("Set-Cookie")
	if len(got) != 2 {
		t.Fatalf("Set-Cookie = %q", got)
	}
	wantAccess := "momentum_access=acc; Path=/; Max-Age=900; HttpOnly; Secure; SameSite=Lax"
	wantRefresh := "momentum_refresh=ref; Path=/momentum.identity.v1.IdentityService/; Max-Age=2592000; HttpOnly; Secure; SameSite=Lax"
	if got[0] != wantAccess || got[1] != wantRefresh {
		t.Fatalf("Set-Cookie =\n%q\n%q\nwant\n%q\n%q", got[0], got[1], wantAccess, wantRefresh)
	}

	h = http.Header{}
	Cookies{Secure: false}.Clear(h)
	got = h.Values("Set-Cookie")
	if len(got) != 2 ||
		got[0] != "momentum_access=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax" ||
		got[1] != "momentum_refresh=; Path=/momentum.identity.v1.IdentityService/; Max-Age=0; HttpOnly; SameSite=Lax" {
		t.Fatalf("Clear Set-Cookie = %q", got)
	}

	req := http.Header{}
	req.Add("Cookie", `other="bad value; momentum_access=tok1; momentum_refresh=r1`)
	if AccessToken(req) != "tok1" || RefreshToken(req) != "r1" {
		t.Fatalf("AccessToken=%q RefreshToken=%q", AccessToken(req), RefreshToken(req))
	}
	if CookieValue(http.Header{}, AccessCookie) != "" {
		t.Fatal("missing cookie should be empty")
	}
}

func TestCookieSecureFromEnv(t *testing.T) {
	t.Setenv(EnvCookieSecure, "")
	if s, err := CookieSecureFromEnv(); err != nil || !s {
		t.Fatalf("default = %v, %v; want true", s, err)
	}
	t.Setenv(EnvCookieSecure, "false")
	if s, err := CookieSecureFromEnv(); err != nil || s {
		t.Fatalf("false = %v, %v", s, err)
	}
	t.Setenv(EnvCookieSecure, "maybe")
	if _, err := CookieSecureFromEnv(); err == nil {
		t.Fatal("bad value should fail")
	}
}

func TestMustUserPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("MustUser without a user should panic")
		}
	}()
	MustUser(context.Background())
}

// identityStub reports what the handler saw in its context.
type identityStub struct {
	identityv1connect.UnimplementedIdentityServiceHandler
}

func (identityStub) GetCurrentUser(ctx context.Context, _ *connect.Request[identityv1.GetCurrentUserRequest]) (*connect.Response[identityv1.GetCurrentUserResponse], error) {
	u := MustUser(ctx)
	return connect.NewResponse(&identityv1.GetCurrentUserResponse{User: &identityv1.User{Id: u.ID, Timezone: u.TimeZone}}), nil
}

func (identityStub) SignOut(ctx context.Context, _ *connect.Request[identityv1.SignOutRequest]) (*connect.Response[identityv1.SignOutResponse], error) {
	res := connect.NewResponse(&identityv1.SignOutResponse{})
	if u, ok := UserFrom(ctx); ok {
		res.Header().Set("X-User", u.ID)
	}
	return res, nil
}

func TestInterceptor(t *testing.T) {
	pub, priv := newKeys(t)
	clk := clock.NewFake(start)
	icpt := NewInterceptor(NewVerifier(pub, clk), identityv1connect.IdentityServiceSignOutProcedure, "/momentum.dev.v1.ClockService/")
	path, h := identityv1connect.NewIdentityServiceHandler(identityStub{}, connect.WithInterceptors(icpt))
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := identityv1connect.NewIdentityServiceClient(srv.Client(), srv.URL)

	tok, _, err := NewSigner(priv, clk).Issue(User{ID: "u1", TimeZone: "Asia/Tokyo"})
	if err != nil {
		t.Fatal(err)
	}
	withCookie := func(r interface{ Header() http.Header }, tok string) {
		if tok != "" {
			r.Header().Set("Cookie", AccessCookie+"="+tok)
		}
	}
	ctx := context.Background()

	// Signed-in RPC with a valid token: the user reaches the handler.
	req := connect.NewRequest(&identityv1.GetCurrentUserRequest{})
	withCookie(req, tok)
	res, err := client.GetCurrentUser(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.GetUser().GetId() != "u1" || res.Msg.GetUser().GetTimezone() != "Asia/Tokyo" {
		t.Fatalf("user = %v", res.Msg.GetUser())
	}

	// Missing and invalid tokens are unauthenticated.
	for _, bad := range []string{"", "junk"} {
		req := connect.NewRequest(&identityv1.GetCurrentUserRequest{})
		withCookie(req, bad)
		_, err := client.GetCurrentUser(ctx, req)
		if connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Fatalf("token %q: err = %v, want Unauthenticated", bad, err)
		}
		if strings.Contains(err.Error(), "jwt") || strings.Contains(err.Error(), "signature") {
			t.Fatalf("error leaks details: %v", err)
		}
	}

	// Anyone RPC: runs without a session, and sees the user when present.
	sres, err := client.SignOut(ctx, connect.NewRequest(&identityv1.SignOutRequest{}))
	if err != nil || sres.Header().Get("X-User") != "" {
		t.Fatalf("anonymous SignOut: %v, user %q", err, sres.Header().Get("X-User"))
	}
	sreq := connect.NewRequest(&identityv1.SignOutRequest{})
	withCookie(sreq, tok)
	sres, err = client.SignOut(ctx, sreq)
	if err != nil || sres.Header().Get("X-User") != "u1" {
		t.Fatalf("signed-in SignOut: %v, user %q", err, sres.Header().Get("X-User"))
	}

	// After 15 minutes on the clock, the token is expired.
	clk.Advance(AccessTTL + time.Second)
	req = connect.NewRequest(&identityv1.GetCurrentUserRequest{})
	withCookie(req, tok)
	if _, err := client.GetCurrentUser(ctx, req); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("expired: err = %v, want Unauthenticated", err)
	}
	// An expired token on an Anyone RPC is ignored, not rejected.
	sreq = connect.NewRequest(&identityv1.SignOutRequest{})
	withCookie(sreq, tok)
	if _, err := client.SignOut(ctx, sreq); err != nil {
		t.Fatalf("expired token on Anyone RPC: %v", err)
	}

	if !icpt.isAnyone("/momentum.dev.v1.ClockService/SetTime") || icpt.isAnyone("/momentum.dev.v1.DevAuthService/DevSignIn") {
		t.Fatal("prefix matching is wrong")
	}
}

// tamper changes one character in the middle of the signature. Changing the
// last characters is not enough: the final base64 character carries unused
// bits, so a swap there can decode to the same signature.
func tamper(tok string) string {
	i := strings.LastIndex(tok, ".") + 10
	b := []byte(tok)
	if b[i] == 'A' {
		b[i] = 'B'
	} else {
		b[i] = 'A'
	}
	return string(b)
}
