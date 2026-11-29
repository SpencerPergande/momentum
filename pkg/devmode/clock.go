package devmode

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/SpencerPergande/momentum/pkg/clock"
)

const (
	// ClockBucket is the NATS KV bucket that holds the dev time.
	ClockBucket = "dev-clock"
	// ClockKey is the key in ClockBucket.
	ClockKey = "now"
)

// FormatTime encodes t as the value stored under ClockKey: RFC 3339 with
// nanoseconds, in UTC ("2026-11-28T09:00:00.5Z").
func FormatTime(t time.Time) []byte {
	return []byte(t.UTC().Format(time.RFC3339Nano))
}

// ParseTime decodes a ClockKey value. Any RFC 3339 offset is accepted; the
// result is in UTC.
func ParseTime(b []byte) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, string(b))
	if err != nil {
		return time.Time{}, fmt.Errorf("devmode: dev-clock value %q is not RFC 3339: %w", b, err)
	}
	return t.UTC(), nil
}

// ClockKV returns the dev-clock bucket, creating it when it is missing
// (dev NATS normally has it already).
func ClockKV(ctx context.Context, js jetstream.JetStream) (jetstream.KeyValue, error) {
	kv, err := js.KeyValue(ctx, ClockBucket)
	if errors.Is(err, jetstream.ErrBucketNotFound) {
		kv, err = js.CreateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: ClockBucket, History: 1})
		if errors.Is(err, jetstream.ErrBucketExists) {
			kv, err = js.KeyValue(ctx, ClockBucket)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("devmode: bucket %s: %w", ClockBucket, err)
	}
	return kv, nil
}

// ReadClock returns the stored dev time. ok is false when the key is not
// set, in which case services use real time.
func ReadClock(ctx context.Context, kv jetstream.KeyValue) (t time.Time, ok bool, err error) {
	e, err := kv.Get(ctx, ClockKey)
	if errors.Is(err, jetstream.ErrKeyNotFound) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("devmode: read %s/%s: %w", ClockBucket, ClockKey, err)
	}
	t, err = ParseTime(e.Value())
	if err != nil {
		return time.Time{}, false, err
	}
	return t, true, nil
}

// WriteClock stores t as the dev time. Only identity's ClockService calls
// it; it is responsible for never moving time backwards.
func WriteClock(ctx context.Context, kv jetstream.KeyValue, t time.Time) error {
	if _, err := kv.Put(ctx, ClockKey, FormatTime(t)); err != nil {
		return fmt.Errorf("devmode: write %s/%s: %w", ClockBucket, ClockKey, err)
	}
	return nil
}

// KVClock is a clock.Clock that follows the dev-clock key. While the key
// is set, Now returns its value: the time stands still until ClockService
// moves it. While the key is unset (or deleted), Now is real time.
type KVClock struct {
	mu        sync.RWMutex
	now       time.Time
	set       bool
	listeners []func(time.Time)
	done      chan struct{}
}

// NewClock returns the clock a service should use: a KVClock when
// MOMENTUM_DEV_CLOCK=1, otherwise clock.Real. js may be nil when the flag
// is off.
func NewClock(ctx context.Context, js jetstream.JetStream, log *slog.Logger) (clock.Clock, error) {
	if !ClockEnabled() {
		return clock.Real{}, nil
	}
	if js == nil {
		return nil, fmt.Errorf("devmode: %s=1 needs a NATS connection", EnvClock)
	}
	return StartKVClock(ctx, js, log)
}

// StartKVClock watches the dev-clock key until ctx is cancelled. It
// returns once the current value has been read, so Now is right from the
// start.
func StartKVClock(ctx context.Context, js jetstream.JetStream, log *slog.Logger) (*KVClock, error) {
	if log == nil {
		log = slog.Default()
	}
	kv, err := ClockKV(ctx, js)
	if err != nil {
		return nil, err
	}
	w, err := kv.Watch(ctx, ClockKey)
	if err != nil {
		return nil, fmt.Errorf("devmode: watch %s/%s: %w", ClockBucket, ClockKey, err)
	}
	c := &KVClock{done: make(chan struct{})}

	// The watcher sends the current value (if any), then nil.
	for initial := true; initial; {
		select {
		case <-ctx.Done():
			_ = w.Stop()
			return nil, ctx.Err()
		case e, ok := <-w.Updates():
			if !ok {
				return nil, errors.New("devmode: dev-clock watcher closed")
			}
			if e == nil {
				initial = false
				continue
			}
			c.apply(e, log, false)
		}
	}

	go func() {
		defer close(c.done)
		defer func() { _ = w.Stop() }()
		for {
			select {
			case <-ctx.Done():
				return
			case e, ok := <-w.Updates():
				if !ok {
					return
				}
				if e != nil {
					c.apply(e, log, true)
				}
			}
		}
	}()
	return c, nil
}

func (c *KVClock) apply(e jetstream.KeyValueEntry, log *slog.Logger, notify bool) {
	var now time.Time
	set := false
	if e.Operation() == jetstream.KeyValuePut {
		t, err := ParseTime(e.Value())
		if err != nil {
			log.Error("ignoring bad dev-clock value", "error", err)
			return
		}
		now, set = t, true
	}
	c.mu.Lock()
	c.now, c.set = now, set
	listeners := c.listeners
	c.mu.Unlock()
	if !notify {
		return
	}
	cur := c.Now()
	for _, f := range listeners {
		f(cur)
	}
}

// Now returns the dev time, or real time while the key is unset.
func (c *KVClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.set {
		return c.now
	}
	return time.Now()
}

// OnChange registers f to run after each change of the dev time, with the
// new time. Callbacks run one at a time on the watcher goroutine, so f
// should only signal (for example, a non-blocking send that wakes a
// scheduler).
func (c *KVClock) OnChange(f func(time.Time)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listeners = append(c.listeners, f)
}

// Done is closed when the watcher stops (ctx cancelled).
func (c *KVClock) Done() <-chan struct{} { return c.done }

// Notifier is a clock that reports changes; KVClock is one.
type Notifier interface {
	OnChange(func(time.Time))
}

// OnChange registers f on c when c reports changes (the dev clock), and
// does nothing otherwise (the real clock). Schedulers call it so that a
// test that moves the clock runs them at once:
//
//	devmode.OnChange(clk, func(time.Time) { select { case wake <- struct{}{}: default: } })
func OnChange(c clock.Clock, f func(time.Time)) {
	if n, ok := c.(Notifier); ok {
		n.OnChange(f)
	}
}
