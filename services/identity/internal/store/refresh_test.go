package store

import (
	"testing"
	"time"
)

func TestDecideRefresh(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	grace := 10 * time.Second
	tests := []struct {
		name string
		s    RefreshState
		want RefreshDecision
	}{
		{"fresh", RefreshState{ExpiresAt: now.Add(time.Hour)}, RefreshRotate},
		{"expired", RefreshState{ExpiresAt: now}, RefreshReject},
		{"revoked", RefreshState{ExpiresAt: now.Add(time.Hour), RevokedAt: at(-time.Minute)}, RefreshReject},
		{"rotated just now", RefreshState{ExpiresAt: now.Add(time.Hour), RotatedAt: at(-grace)}, RefreshSibling},
		{"rotated earlier", RefreshState{ExpiresAt: now.Add(time.Hour), RotatedAt: at(-grace - time.Nanosecond)}, RefreshReuse},
		{"revoked and rotated", RefreshState{ExpiresAt: now.Add(time.Hour), RotatedAt: at(-time.Hour), RevokedAt: at(-time.Minute)}, RefreshReject},
	}
	for _, tt := range tests {
		if got := DecideRefresh(tt.s, now, grace); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}
