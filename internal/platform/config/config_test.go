package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func lookup(m map[string]string) Lookup {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestDefaultsAndValues(t *testing.T) {
	l := NewWithLookup(lookup(map[string]string{
		"S": " hello ", "I": "42", "D": "90m", "B": "true", "E": "json",
	}))
	if got := l.String("S", "x"); got != "hello" {
		t.Errorf("String = %q", got)
	}
	if got := l.String("MISSING", "def"); got != "def" {
		t.Errorf("String default = %q", got)
	}
	if got := l.Int("I", 1, 0, 100); got != 42 {
		t.Errorf("Int = %d", got)
	}
	if got := l.Duration("D", time.Second, 0, 24*time.Hour); got != 90*time.Minute {
		t.Errorf("Duration = %s", got)
	}
	if got := l.Bool("B", false); !got {
		t.Errorf("Bool = false")
	}
	if got := l.OneOf("E", "text", "text", "json"); got != "json" {
		t.Errorf("OneOf = %q", got)
	}
	if err := l.Err(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestErrorsAccumulate(t *testing.T) {
	l := NewWithLookup(lookup(map[string]string{
		"I": "abc", "R": "500", "D": "soon", "B": "maybe", "E": "xml",
	}))
	l.Int("I", 1, 0, 10)
	l.Int("R", 1, 0, 10)
	l.Duration("D", time.Second, 0, time.Hour)
	l.Bool("B", false)
	l.OneOf("E", "text", "text", "json")
	l.Secret("TOKEN", 32)
	err := l.Err()
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"I:", "R:", "D:", "B:", "E:", "TOKEN"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

func TestSecretFromFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "tok")
	secret := strings.Repeat("a", 40)
	if err := os.WriteFile(p, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewWithLookup(lookup(map[string]string{"TOKEN_FILE": p, "TOKEN": "ignored"}))
	if got := l.Secret("TOKEN", 32); got != secret {
		t.Errorf("Secret = %q", got)
	}
	if err := l.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestSecretTooShort(t *testing.T) {
	l := NewWithLookup(lookup(map[string]string{"TOKEN": "short"}))
	if got := l.Secret("TOKEN", 32); got != "" {
		t.Errorf("expected empty secret, got %q", got)
	}
	if l.Err() == nil {
		t.Fatal("expected error for short secret")
	}
}

func TestOptionalSecret(t *testing.T) {
	l := NewWithLookup(lookup(map[string]string{"SHORT": "x"}))
	if got := l.OptionalSecret("ABSENT", 32); got != "" || l.Err() != nil {
		t.Fatalf("absent optional secret: %q %v", got, l.Err())
	}
	l.OptionalSecret("SHORT", 32)
	if l.Err() == nil {
		t.Fatal("present-but-short optional secret must be rejected")
	}
}

func TestOptionalSecretEmptyFileIsUnset(t *testing.T) {
	dir := t.TempDir()
	empty, full := filepath.Join(dir, "empty"), filepath.Join(dir, "full")
	if err := os.WriteFile(empty, []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(strings.Repeat("k", 40)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewWithLookup(lookup(map[string]string{"A_FILE": empty, "B_FILE": full, "C_FILE": filepath.Join(dir, "missing")}))
	if got := l.OptionalSecret("A", 32); got != "" || l.Err() != nil {
		t.Fatalf("empty file: %q %v", got, l.Err())
	}
	if got := l.OptionalSecret("B", 32); got != strings.Repeat("k", 40) || l.Err() != nil {
		t.Fatalf("filled file: %q %v", got, l.Err())
	}
	// A configured file that cannot be read is still an error.
	l.OptionalSecret("C", 32)
	if l.Err() == nil {
		t.Fatal("missing secret file must be reported")
	}
}
