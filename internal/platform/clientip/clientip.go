// Package clientip derives a privacy-preserving client key for rate
// limiting and abuse controls.
//
// The client address is taken from the TCP peer, or — only when the peer is
// a trusted proxy — from the right-most untrusted X-Forwarded-For entry, so
// clients cannot spoof it. IPv6 addresses are reduced to their /64 (one
// subscriber), IPv4 to the full address. The result is an HMAC under a key
// generated at process start and never persisted: raw IPs are not stored or
// logged, and keys cannot be correlated across restarts.
package clientip

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Resolver extracts client keys from requests.
type Resolver struct {
	trusted []netip.Prefix
	key     [32]byte
}

// DefaultTrusted covers loopback and private ranges used by Docker networks.
const DefaultTrusted = "127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7"

// New parses a comma-separated list of trusted proxy CIDRs.
func New(trustedCIDRs string) (*Resolver, error) {
	r := &Resolver{}
	for _, s := range strings.Split(trustedCIDRs, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy CIDR %q: %w", s, err)
		}
		r.trusted = append(r.trusted, p.Masked())
	}
	_, _ = rand.Read(r.key[:])
	return r, nil
}

func (r *Resolver) isTrusted(a netip.Addr) bool {
	for _, p := range r.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Addr returns the best-effort client address for req.
func (r *Resolver) Addr(req *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		host = req.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	peer = peer.Unmap()
	if !r.isTrusted(peer) {
		return peer
	}
	// Walk X-Forwarded-For from the right, skipping trusted hops.
	var hops []string
	for _, h := range req.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(h, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		a = a.Unmap()
		if !r.isTrusted(a) {
			return a
		}
		peer = a
	}
	return peer
}

// Key returns an opaque, non-reversible key identifying the client.
func (r *Resolver) Key(req *http.Request) string {
	a := r.Addr(req)
	var subject string
	switch {
	case !a.IsValid():
		subject = "unknown"
	case a.Is6():
		p, _ := a.Prefix(64)
		subject = p.String()
	default:
		subject = a.String()
	}
	m := hmac.New(sha256.New, r.key[:])
	m.Write([]byte(subject))
	return hex.EncodeToString(m.Sum(nil)[:16])
}
