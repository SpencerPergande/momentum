package devmode

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/SpencerPergande/momentum/pkg/clock"
)

func TestGuardEnv(t *testing.T) {
	cases := []struct {
		env     []string
		wantErr string
	}{
		{[]string{"MOMENTUM_ENV=dev", "MOMENTUM_DEV_AUTH=1"}, ""},
		{[]string{"MOMENTUM_ENV=prod", "PATH=/bin"}, ""},
		{[]string{"MOMENTUM_DEV_CLOCK=1"}, ""},
		{[]string{"MOMENTUM_ENV=prod", "MOMENTUM_DEV_CLOCK=1", "MOMENTUM_DEV_AUTH=0"}, "MOMENTUM_DEV_AUTH, MOMENTUM_DEV_CLOCK"},
		{[]string{"MOMENTUM_ENV=prod", "MOMENTUM_DEV_ANYTHING="}, "MOMENTUM_DEV_ANYTHING"},
	}
	for _, c := range cases {
		err := GuardEnv(c.env)
		if c.wantErr == "" && err != nil {
			t.Errorf("%v: unexpected %v", c.env, err)
		}
		if c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
			t.Errorf("%v: err = %v, want %q", c.env, err, c.wantErr)
		}
	}
}

func TestGuardReadsProcessEnv(t *testing.T) {
	t.Setenv("MOMENTUM_ENV", "prod")
	t.Setenv("MOMENTUM_DEV_AUTH", "1")
	if Guard() == nil {
		t.Fatal("Guard should fail")
	}
	if !AuthEnabled() {
		t.Fatal("AuthEnabled should be true")
	}
}

func TestTimeFormat(t *testing.T) {
	in := time.Date(2026, 11, 28, 10, 0, 0, 500, time.FixedZone("x", 3600))
	b := FormatTime(in)
	if string(b) != "2026-11-28T09:00:00.0000005Z" {
		t.Fatalf("FormatTime = %s", b)
	}
	got, err := ParseTime(b)
	if err != nil || !got.Equal(in) || got.Location() != time.UTC {
		t.Fatalf("ParseTime = %v, %v", got, err)
	}
	if _, err := ParseTime([]byte("yesterday")); err == nil {
		t.Fatal("bad value should fail")
	}
}

func TestNewClockRealWhenDisabled(t *testing.T) {
	t.Setenv(EnvClock, "")
	c, err := NewClock(context.Background(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.(clock.Real); !ok {
		t.Fatalf("clock = %T, want clock.Real", c)
	}
	OnChange(c, func(time.Time) { t.Fatal("real clock never changes") })

	t.Setenv(EnvClock, "1")
	if _, err := NewClock(context.Background(), nil, nil); err == nil {
		t.Fatal("dev clock without NATS should fail")
	}
}

type entry struct {
	jetstream.KeyValueEntry
	op    jetstream.KeyValueOp
	value []byte
}

func (e entry) Operation() jetstream.KeyValueOp { return e.op }
func (e entry) Value() []byte                   { return e.value }

func TestKVClockApply(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := &KVClock{}
	if d := time.Since(c.Now()); d < 0 || d > time.Second {
		t.Fatal("unset clock should be real time")
	}
	var seen []time.Time
	OnChange(c, func(t time.Time) { seen = append(seen, t) })

	fake := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	c.apply(entry{op: jetstream.KeyValuePut, value: FormatTime(fake)}, log, true)
	if !c.Now().Equal(fake) || len(seen) != 1 || !seen[0].Equal(fake) {
		t.Fatalf("after put: now %v, seen %v", c.Now(), seen)
	}
	c.apply(entry{op: jetstream.KeyValuePut, value: []byte("bad")}, log, true)
	if !c.Now().Equal(fake) || len(seen) != 1 {
		t.Fatal("a bad value must be ignored")
	}
	c.apply(entry{op: jetstream.KeyValueDelete}, log, true)
	if c.Now().Equal(fake) || len(seen) != 2 {
		t.Fatal("after delete the clock should be real time again")
	}
}
