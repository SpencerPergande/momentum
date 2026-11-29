package auth

import (
	"net/http"
	"time"

	"github.com/SpencerPergande/momentum/pkg/config"
)

const (
	// AccessCookie holds the access JWT.
	AccessCookie = "momentum_access"
	// RefreshCookie holds the opaque refresh token.
	RefreshCookie = "momentum_refresh"
	// RefreshCookiePath limits the refresh cookie to IdentityService.
	RefreshCookiePath = "/momentum.identity.v1.IdentityService/"
	// EnvCookieSecure controls the cookies' Secure attribute.
	EnvCookieSecure = "MOMENTUM_COOKIE_SECURE"
)

// CookieSecureFromEnv reads MOMENTUM_COOKIE_SECURE. It defaults to true, so
// a missing setting never sends cookies over plain HTTP by accident.
func CookieSecureFromEnv() (bool, error) {
	return config.Bool(EnvCookieSecure, true)
}

// Cookies sets and clears the session cookies. The cookies use Max-Age,
// not Expires, so they last the right time even when the dev clock is
// far from the browser's clock.
type Cookies struct {
	// Secure sets the Secure attribute: true in prod, false in dev (plain
	// HTTP).
	Secure bool
}

func (c Cookies) cookie(name, value, path string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   c.Secure,
		SameSite: http.SameSiteLaxMode,
	}
}

func seconds(d time.Duration) int {
	s := int(d / time.Second)
	if s < 1 {
		s = 1
	}
	return s
}

// SetAccess adds a Set-Cookie header for the access token, valid for
// AccessTTL. In a Connect handler pass res.Header().
func (c Cookies) SetAccess(h http.Header, token string) {
	h.Add("Set-Cookie", c.cookie(AccessCookie, token, "/", seconds(AccessTTL)).String())
}

// SetRefresh adds a Set-Cookie header for the refresh token, valid for
// RefreshTTL, on RefreshCookiePath.
func (c Cookies) SetRefresh(h http.Header, token string) {
	h.Add("Set-Cookie", c.cookie(RefreshCookie, token, RefreshCookiePath, seconds(RefreshTTL)).String())
}

// Clear adds Set-Cookie headers that delete both cookies.
func (c Cookies) Clear(h http.Header) {
	h.Add("Set-Cookie", c.cookie(AccessCookie, "", "/", -1).String())
	h.Add("Set-Cookie", c.cookie(RefreshCookie, "", RefreshCookiePath, -1).String())
}

// CookieValue returns the value of the named cookie in request headers h,
// or "" when it is absent. In a Connect handler pass req.Header().
func CookieValue(h http.Header, name string) string {
	// http.Request.Cookie skips malformed cookies instead of failing the
	// whole header, which matters when other cookies share the origin.
	r := http.Request{Header: h}
	ck, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return ck.Value
}

// AccessToken returns the access token cookie from request headers h.
func AccessToken(h http.Header) string { return CookieValue(h, AccessCookie) }

// RefreshToken returns the refresh token cookie from request headers h.
func RefreshToken(h http.Header) string { return CookieValue(h, RefreshCookie) }
