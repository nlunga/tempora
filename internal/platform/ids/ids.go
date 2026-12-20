// Package ids generates identifiers and secrets from crypto/rand.
//
// Nothing in Tempora uses sequential or guessable identifiers. Every public
// identifier is 128 bits encoded in lowercase Crockford base32 (26
// characters, ASCII-sortable). Time-ordered IDs put a 48-bit millisecond
// timestamp in front of 80 random bits so they sort by creation time while
// remaining unguessable.
package ids

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"time"
)

// crockford is ascending in ASCII order, so encoded IDs sort like their bytes.
const crockford = "0123456789abcdefghjkmnpqrstvwxyz"

var enc = base32.NewEncoding(crockford).WithPadding(base32.NoPadding)

// IDLength is the encoded length of every identifier.
const IDLength = 26

// localAlphabet is used for email local parts: 32 symbols (a power of two,
// so masking a random byte is unbiased) excluding the look-alikes l, o, 0, 1.
const localAlphabet = "abcdefghijkmnpqrstuvwxyz23456789"

// TokenLength is the encoded length of an access token (32 bytes, base64url).
const TokenLength = 43

func read(b []byte) {
	// crypto/rand.Read never returns an error on supported platforms (Go 1.24+
	// documents that it crashes the program irrecoverably instead).
	_, _ = rand.Read(b)
}

// New returns a random 128-bit identifier.
func New() string {
	var b [16]byte
	read(b[:])
	return enc.EncodeToString(b[:])
}

// NewTimeOrdered returns a 128-bit identifier whose first 48 bits encode t
// in milliseconds, followed by 80 random bits.
func NewTimeOrdered(t time.Time) string {
	var b [16]byte
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(t.UnixMilli())) //nolint:gosec // G115: post-1970 timestamps are positive
	copy(b[:6], ts[2:])
	read(b[6:])
	return enc.EncodeToString(b[:])
}

// Valid reports whether s is syntactically a Tempora identifier. Handlers
// use it to reject garbage before touching the database.
func Valid(s string) bool {
	if len(s) != IDLength {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !inSet(s[i], crockford) {
			return false
		}
	}
	return true
}

// LocalPart returns a random email local part of n characters
// (5 bits of entropy per character).
func LocalPart(n int) string {
	b := make([]byte, n)
	read(b)
	for i := range b {
		b[i] = localAlphabet[b[i]&31]
	}
	return string(b)
}

// Token returns a new 256-bit secret, base64url-encoded without padding.
func Token() string {
	var b [32]byte
	read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// ValidToken reports whether s has the exact shape of a Token.
func ValidToken(s string) bool {
	if len(s) != TokenLength {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil
}

func inSet(c byte, set string) bool {
	for i := 0; i < len(set); i++ {
		if set[i] == c {
			return true
		}
	}
	return false
}
