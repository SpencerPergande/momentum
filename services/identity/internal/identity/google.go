package identity

import "context"

// GoogleIdentity is what identity keeps from a verified Google ID token.
type GoogleIdentity struct {
	// Subject is the token's "sub": Google's stable account ID.
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	// Picture is the photo URL, or empty.
	Picture string
}

// GoogleVerifier checks a Google ID token from Google Identity Services and
// returns who it belongs to. Any failure is an error; the caller answers
// UNAUTHENTICATED without details.
//
// TODO(phase 3): add the JWKS verifier once there is an OAuth client ID. It
// must fetch and cache https://www.googleapis.com/oauth2/v3/certs (honoring
// Cache-Control), check the RS256 signature, iss in {"accounts.google.com",
// "https://accounts.google.com"}, aud equal to the client ID, and exp/iat
// against the service clock; then pass it as Service.Google in app.Run.
type GoogleVerifier interface {
	VerifyIDToken(ctx context.Context, idToken string) (GoogleIdentity, error)
}
