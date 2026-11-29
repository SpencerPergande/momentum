//go:build integration

package devmode_test

import (
	"context"
	"testing"
	"time"

	"github.com/SpencerPergande/momentum/pkg/devmode"
	"github.com/SpencerPergande/momentum/pkg/internal/testinfra"
)

func TestKVClockIntegration(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, js := testinfra.NATS(t)

	kv, err := devmode.ClockKV(ctx, js)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := devmode.ReadClock(ctx, kv); err != nil || ok {
		t.Fatalf("ReadClock on empty bucket = %v, %v", ok, err)
	}
	start := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	if err := devmode.WriteClock(ctx, kv, start); err != nil {
		t.Fatal(err)
	}

	t.Setenv(devmode.EnvClock, "1")
	c, err := devmode.NewClock(ctx, js, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Now().Equal(start) {
		t.Fatalf("initial Now = %v, want %v", c.Now(), start)
	}

	changed := make(chan time.Time, 4)
	devmode.OnChange(c, func(t time.Time) { changed <- t })

	later := start.Add(36 * time.Hour)
	if err := devmode.WriteClock(ctx, kv, later); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-changed:
		if !got.Equal(later) || !c.Now().Equal(later) {
			t.Fatalf("after change: callback %v, Now %v, want %v", got, c.Now(), later)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no change notification")
	}
	if got, ok, err := devmode.ReadClock(ctx, kv); err != nil || !ok || !got.Equal(later) {
		t.Fatalf("ReadClock = %v, %v, %v", got, ok, err)
	}

	// Deleting the key falls back to real time.
	if err := kv.Delete(ctx, devmode.ClockKey); err != nil {
		t.Fatal(err)
	}
	testinfra.Eventually(t, 5*time.Second, "real time after delete", func() bool {
		return time.Since(c.Now()).Abs() < time.Minute
	})

	cancel()
	select {
	case <-c.(*devmode.KVClock).Done():
	case <-time.After(5 * time.Second):
		t.Fatal("watcher did not stop")
	}
}
