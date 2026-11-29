package momentum

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/SpencerPergande/momentum/pkg/clock"
)

func TestBlockedCloseLogsOncePerPeriod(t *testing.T) {
	var buf strings.Builder
	log := slog.New(slog.NewTextHandler(&buf, nil))
	clk := clock.NewFake(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	s := New(nil, clk, log)
	busy := []string{"momentum-TempoChanged: 1 pending, 0 in flight"}
	s.noteBlocked(busy)
	clk.Advance(5 * time.Minute)
	s.noteBlocked(busy)
	if buf.Len() != 0 {
		t.Fatalf("logged too early: %s", buf.String())
	}
	clk.Advance(time.Second)
	s.noteBlocked(busy)
	s.noteBlocked(busy)
	if n := strings.Count(buf.String(), "level=ERROR"); n != 1 || !strings.Contains(buf.String(), "momentum-TempoChanged") {
		t.Fatalf("log = %q", buf.String())
	}
}
