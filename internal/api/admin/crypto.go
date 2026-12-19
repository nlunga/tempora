package admin

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // G505: RFC 6238 TOTP is defined over HMAC-SHA1; authenticator apps expect it
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

// ---- passwords (argon2id) ---------------------------------------------------

// Parameters follow the OWASP minimum recommendation for argon2id
// (19 MiB, t=2, p=1), chosen for a small VPS. Hashing is limited to two
// concurrent operations so login floods cannot exhaust memory.
const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
)

type hasher struct {
	sem   chan struct{}
	dummy string
}

func newHasher() *hasher {
	h := &hasher{sem: make(chan struct{}, 2)}
	h.dummy = h.encode(make([]byte, 16), []byte("tempora-dummy"))
	return h
}

func (h *hasher) acquire(ctx context.Context) error {
	select {
	case h.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *hasher) release() { <-h.sem }

func (h *hasher) encode(salt, password []byte) string {
	key := argon2.IDKey(password, salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func (h *hasher) hash(ctx context.Context, password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	if err := h.acquire(ctx); err != nil {
		return "", err
	}
	defer h.release()
	return h.encode(salt, []byte(password)), nil
}

func (h *hasher) verify(ctx context.Context, encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("unsupported password hash")
	}
	var v, m, t int
	var p int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return false, errors.New("unsupported argon2 version")
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil ||
		m < 1 || m > 1<<20 || t < 1 || t > 10 || p < 1 || p > 16 {
		return false, errors.New("invalid argon2 parameters")
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 || len(want) > 64 {
		return false, errors.New("invalid argon2 encoding")
	}
	if err := h.acquire(ctx); err != nil {
		return false, err
	}
	defer h.release()
	got := argon2.IDKey([]byte(password), salt, uint32(t), uint32(m), uint8(p), uint32(len(want))) //nolint:gosec // G115: bounds checked above
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

func (h *hasher) verifyDummy(ctx context.Context, password string) {
	_, _ = h.verify(ctx, h.dummy, password)
}

// ---- sealing TOTP secrets (AES-256-GCM) -----------------------------------

type sealer struct{ aead cipher.AEAD }

func newSealer(key string) (*sealer, error) {
	if len(key) < 32 {
		return nil, errors.New("TEMPORA_ADMIN_KEY must be at least 32 characters")
	}
	k, err := hkdf.Key(sha256.New, []byte(key), nil, "tempora admin totp v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &sealer{aead: aead}, nil
}

// seal encrypts plain, binding it to ad (the user ID) so a sealed secret
// cannot be moved to another account.
func (s *sealer) seal(plain, ad []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, plain, ad), nil
}

func (s *sealer) open(sealed, ad []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("sealed value too short")
	}
	return s.aead.Open(nil, sealed[:n], sealed[n:], ad)
}

// ---- TOTP (RFC 6238: SHA-1, 6 digits, 30 s) ----------------------------------

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func totpEncode(secret []byte) string { return b32.EncodeToString(secret) }

func totpURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}

func totpCode(secret []byte, counter uint64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000)
}

// totpVerify accepts the current code and one step either side (clock
// drift), returning the time step that matched. Codes are compared in
// constant time.
func totpVerify(secret []byte, code string, now time.Time) (uint64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 {
		return 0, false
	}
	step := uint64(now.Unix() / 30) //nolint:gosec // G115: time is after 1970
	var matched uint64
	ok := 0
	for _, c := range []uint64{step - 1, step, step + 1} {
		eq := subtle.ConstantTimeCompare([]byte(totpCode(secret, c)), []byte(code))
		matched = uint64(subtle.ConstantTimeSelect(eq, int(c), int(matched))) //nolint:gosec // G115: steps fit in int on 64-bit
		ok |= eq
	}
	return matched, ok == 1
}
