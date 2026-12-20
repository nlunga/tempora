package logring

import (
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestRingKeepsRecentWarnings(t *testing.T) {
	ring := New(3)
	logger := slog.New(Wrap(slog.NewTextHandler(io.Discard, nil), ring, slog.LevelWarn)).With("service", "api")
	logger.Info("ignored")
	for _, m := range []string{"one", "two", "three", "four"} {
		logger.Warn(m, "n", m)
	}
	logger.WithGroup("db").Error("failed", "error", strings.Repeat("x", 500))
	got := ring.Recent(10)
	if len(got) != 3 || got[0].Message != "failed" || got[1].Message != "four" || got[2].Message != "three" {
		t.Fatalf("recent = %+v", got)
	}
	if got[0].Attrs["service"] != "api" || got[1].Attrs["service"] != "api" || got[1].Attrs["n"] != "four" {
		t.Errorf("attrs = %v", got[1].Attrs)
	}
	if v := got[0].Attrs["db.error"]; len(v) > maxValue+4 || !strings.HasSuffix(v, "…") {
		t.Errorf("value not truncated: %d", len(v))
	}
	if len(ring.Recent(1)) != 1 {
		t.Error("limit not applied")
	}
}
