package admin

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TOTPCodeForTest returns the current code for a base32 secret.
func TOTPCodeForTest(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	raw, err := b32.DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	return totpCode(raw, uint64(now.Unix()/30)) //nolint:gosec // G115: test times are positive
}

func TestTOTPRFC6238Vectors(t *testing.T) {
	// RFC 6238 Appendix B (SHA-1 seed), truncated to 6 digits.
	secret := []byte("12345678901234567890")
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037"} {
		if got := totpCode(secret, uint64(unix/30)); got != want { //nolint:gosec // G115: constants
			t.Errorf("t=%d: %s, want %s", unix, got, want)
		}
	}
	now := time.Unix(1111111111, 0)
	// 081804 is the previous 30 s step: accepted as clock drift.
	if _, ok := totpVerify(secret, "050471", now); !ok {
		t.Fatal("current code rejected")
	}
	if _, ok := totpVerify(secret, "081804", now); !ok {
		t.Error("valid or drifted code rejected")
	}
	if !rejects(secret, "050471", now.Add(2*time.Minute)) || !rejects(secret, "05047", now) || !rejects(secret, "abcdef", now) {
		t.Error("invalid code accepted")
	}
}

func rejects(secret []byte, code string, now time.Time) bool {
	_, ok := totpVerify(secret, code, now)
	return !ok
}

func TestTOTPReportsMatchedStep(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(1111111111, 0)
	if step, ok := totpVerify(secret, "050471", now); !ok || step != 1111111111/30 {
		t.Errorf("current: step %d ok %v", step, ok)
	}
	if step, ok := totpVerify(secret, "081804", now); !ok || step != 1111111111/30-1 {
		t.Errorf("previous: step %d ok %v", step, ok)
	}
}

func TestPasswordHashing(t *testing.T) {
	h := newHasher()
	ctx := context.Background()
	enc, err := h.hash(ctx, "correct horse battery")
	if err != nil || !strings.HasPrefix(enc, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("hash = %q %v", enc, err)
	}
	if ok, _ := h.verify(ctx, enc, "correct horse battery"); !ok {
		t.Error("right password rejected")
	}
	if ok, _ := h.verify(ctx, enc, "correct horse batterY"); ok {
		t.Error("wrong password accepted")
	}
	for _, bad := range []string{"", "$bcrypt$x", "$argon2id$v=19$m=99999999,t=2,p=1$AAAA$AAAA", "$argon2id$v=19$m=19456,t=2,p=1$!!$AAAA"} {
		if _, err := h.verify(ctx, bad, "x"); err == nil {
			t.Errorf("accepted hash %q", bad)
		}
	}
}

func TestSealerBindsToUser(t *testing.T) {
	s, err := newSealer("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := s.seal([]byte("secret"), []byte("user-1"))
	if got, err := s.open(sealed, []byte("user-1")); err != nil || string(got) != "secret" {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := s.open(sealed, []byte("user-2")); err == nil {
		t.Error("secret moved to another user")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := s.open(sealed, []byte("user-1")); err == nil {
		t.Error("tampering not detected")
	}
	other, _ := newSealer("another-key-0123456789abcdef0123456789")
	fresh, _ := s.seal([]byte("secret"), []byte("user-1"))
	if _, err := other.open(fresh, []byte("user-1")); err == nil {
		t.Error("opened with a different key")
	}
}
