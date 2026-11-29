// Package auth issues and checks Momentum access tokens: 15-minute EdDSA
// (Ed25519) JWTs in the momentum_access cookie. identity signs them with
// MOMENTUM_JWT_PRIVATE_KEY; every service verifies them with
// MOMENTUM_JWT_PUBLIC_KEY through the Connect interceptor from
// NewInterceptor. Times come from a clock.Clock, so the dev clock and fake
// clocks in tests move token expiry too.
package auth

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/SpencerPergande/momentum/pkg/clock"
	"github.com/SpencerPergande/momentum/pkg/config"
)

const (
	// EnvPrivateKey holds identity's Ed25519 private key (PKCS #8 PEM).
	EnvPrivateKey = "MOMENTUM_JWT_PRIVATE_KEY"
	// EnvPublicKey holds the matching public key (PKIX PEM).
	EnvPublicKey = "MOMENTUM_JWT_PUBLIC_KEY"

	// AccessTTL is how long an access token is valid.
	AccessTTL = 15 * time.Minute
	// RefreshTTL is how long a refresh token is valid.
	RefreshTTL = 30 * 24 * time.Hour

	// Issuer is the JWT iss claim.
	Issuer = "momentum-identity"
)

// ErrInvalidToken is returned (wrapped) by Verify for any token that is
// missing, malformed, badly signed or expired.
var ErrInvalidToken = errors.New("auth: invalid access token")

// User is the signed-in caller.
type User struct {
	// ID is the user's UUID (the JWT sub claim).
	ID string
	// TimeZone is the user's IANA time zone (the JWT tz claim).
	TimeZone string
}

type claims struct {
	TimeZone string `json:"tz"`
	jwt.RegisteredClaims
}

// Signer issues access tokens. Only identity uses it.
type Signer struct {
	key   ed25519.PrivateKey
	clock clock.Clock
}

// NewSigner returns a Signer that signs with key and reads the time from c.
func NewSigner(key ed25519.PrivateKey, c clock.Clock) *Signer {
	return &Signer{key: key, clock: c}
}

// Issue returns a signed access token for u and when it expires
// (AccessTTL after the clock's now).
func (s *Signer) Issue(u User) (string, time.Time, error) {
	if u.ID == "" {
		return "", time.Time{}, errors.New("auth: issue: empty user ID")
	}
	now := s.clock.Now().UTC()
	exp := now.Add(AccessTTL)
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims{
		TimeZone: u.TimeZone,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    Issuer,
			Subject:   u.ID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	})
	signed, err := tok.SignedString(s.key)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("auth: sign: %w", err)
	}
	return signed, exp, nil
}

// Verifier checks access tokens.
type Verifier struct {
	parser *jwt.Parser
	key    ed25519.PublicKey
}

// NewVerifier returns a Verifier that checks signatures with key and
// expiry against c.
func NewVerifier(key ed25519.PublicKey, c clock.Clock) *Verifier {
	return &Verifier{
		key: key,
		parser: jwt.NewParser(
			jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
			jwt.WithIssuer(Issuer),
			jwt.WithExpirationRequired(),
			jwt.WithTimeFunc(c.Now),
		),
	}
}

// Verify checks token and returns its user. Every failure wraps
// ErrInvalidToken.
func (v *Verifier) Verify(token string) (User, error) {
	if token == "" {
		return User{}, fmt.Errorf("%w: empty", ErrInvalidToken)
	}
	var c claims
	_, err := v.parser.ParseWithClaims(token, &c, func(*jwt.Token) (any, error) { return v.key, nil })
	if err != nil {
		return User{}, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	if c.Subject == "" {
		return User{}, fmt.Errorf("%w: no subject", ErrInvalidToken)
	}
	return User{ID: c.Subject, TimeZone: c.TimeZone}, nil
}

// ParsePrivateKeyPEM parses an Ed25519 private key in PKCS #8 PEM
// ("BEGIN PRIVATE KEY"), as made by `openssl genpkey -algorithm ed25519`.
func ParsePrivateKeyPEM(b []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("auth: private key: no PEM block")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("auth: private key: %w", err)
	}
	ek, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("auth: private key is %T, not Ed25519", k)
	}
	return ek, nil
}

// ParsePublicKeyPEM parses an Ed25519 public key in PKIX PEM
// ("BEGIN PUBLIC KEY"), as made by `openssl pkey -pubout`.
func ParsePublicKeyPEM(b []byte) (ed25519.PublicKey, error) {
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("auth: public key: no PEM block")
	}
	k, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("auth: public key: %w", err)
	}
	ek, ok := k.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("auth: public key is %T, not Ed25519", k)
	}
	return ek, nil
}

// PrivateKeyFromEnv reads MOMENTUM_JWT_PRIVATE_KEY.
func PrivateKeyFromEnv() (ed25519.PrivateKey, error) {
	v, err := config.Required(EnvPrivateKey)
	if err != nil {
		return nil, err
	}
	return ParsePrivateKeyPEM([]byte(v))
}

// PublicKeyFromEnv reads MOMENTUM_JWT_PUBLIC_KEY.
func PublicKeyFromEnv() (ed25519.PublicKey, error) {
	v, err := config.Required(EnvPublicKey)
	if err != nil {
		return nil, err
	}
	return ParsePublicKeyPEM([]byte(v))
}

// MarshalPrivateKeyPEM encodes key as PKCS #8 PEM. Useful for tests and dev
// key generation.
func MarshalPrivateKeyPEM(key ed25519.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// MarshalPublicKeyPEM encodes key as PKIX PEM.
func MarshalPublicKeyPEM(key ed25519.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}
