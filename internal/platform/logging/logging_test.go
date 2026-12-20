package logging

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestJSONLoggerTagsServiceAndFiltersLevel(t *testing.T) {
	var buf bytes.Buffer
	log := New(&buf, "tempora-test", "json", "WARN")
	log.Info("hidden")
	log.Warn("shown", "k", "v")
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want only the warning: %q", len(lines), buf.String())
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["service"] != "tempora-test" || rec["msg"] != "shown" || rec["k"] != "v" || rec["level"] != "WARN" {
		t.Fatalf("record = %v", rec)
	}
}

func TestTextFormatAndLevels(t *testing.T) {
	var buf bytes.Buffer
	New(&buf, "svc", "text", "debug").Debug("dbg")
	if !strings.Contains(buf.String(), "msg=dbg") || !strings.Contains(buf.String(), "service=svc") {
		t.Fatalf("text output = %q", buf.String())
	}
	for in, want := range map[string]string{"debug": "DEBUG", "warning": "WARN", "error": "ERROR", "": "INFO", "bogus": "INFO"} {
		if got := parseLevel(in).String(); got != want {
			t.Errorf("parseLevel(%q) = %s, want %s", in, got, want)
		}
	}
}
