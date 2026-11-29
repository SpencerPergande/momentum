package store

import "time"

// RefreshState is what the store knows about a presented refresh token.
type RefreshState struct {
	ExpiresAt time.Time
	RotatedAt *time.Time
	RevokedAt *time.Time
}

// RefreshDecision is what RefreshSession does with a presented token.
type RefreshDecision int

const (
	// RefreshRotate marks the token rotated and issues its successor.
	RefreshRotate RefreshDecision = iota + 1
	// RefreshSibling issues another successor without revoking anything:
	// the token was rotated moments ago (within the grace period), which
	// is what two tabs refreshing at once look like.
	RefreshSibling
	// RefreshReject refuses the token (revoked or expired).
	RefreshReject
	// RefreshReuse refuses the token and revokes its whole family: an
	// already rotated token came back, so it may have been stolen.
	RefreshReuse
)

// DecideRefresh decides what to do with a presented refresh token at now.
// grace is how long after rotation the old token still yields a successor.
func DecideRefresh(s RefreshState, now time.Time, grace time.Duration) RefreshDecision {
	switch {
	case s.RevokedAt != nil:
		return RefreshReject
	case !now.Before(s.ExpiresAt):
		return RefreshReject
	case s.RotatedAt == nil:
		return RefreshRotate
	case now.Sub(*s.RotatedAt) <= grace:
		return RefreshSibling
	default:
		return RefreshReuse
	}
}
