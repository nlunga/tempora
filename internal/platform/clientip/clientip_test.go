package clientip

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAddr(t *testing.T) {
	r, err := New(DefaultTrusted)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, remote string
		xff          []string
		want         string
	}{
		{"direct public peer ignores XFF", "203.0.113.9:1234", []string{"198.51.100.1"}, "203.0.113.9"},
		{"trusted proxy uses XFF", "172.18.0.2:5555", []string{"198.51.100.7"}, "198.51.100.7"},
		{"spoofed left entries ignored", "172.18.0.2:5555", []string{"1.1.1.1, 198.51.100.7"}, "198.51.100.7"},
		{"multiple trusted hops skipped", "127.0.0.1:1", []string{"198.51.100.7, 10.0.0.5", "172.18.0.3"}, "198.51.100.7"},
		{"garbage XFF falls back to last trusted", "172.18.0.2:5555", []string{"not-an-ip"}, "172.18.0.2"},
		{"ipv4-mapped ipv6 unmapped", "[::ffff:203.0.113.9]:80", nil, "203.0.113.9"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := httptest.NewRequest("GET", "/", nil)
			q.RemoteAddr = tc.remote
			for _, h := range tc.xff {
				q.Header.Add("X-Forwarded-For", h)
			}
			if got := r.Addr(q).String(); got != tc.want {
				t.Fatalf("Addr = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestKeyIsOpaqueAndGroupsIPv6Slash64(t *testing.T) {
	r, _ := New("")
	key := func(remote string) string {
		q := httptest.NewRequest("GET", "/", nil)
		q.RemoteAddr = remote
		return r.Key(q)
	}
	k := key("203.0.113.9:1")
	if strings.Contains(k, "203") || len(k) != 32 {
		t.Fatalf("key looks like it leaks the IP: %q", k)
	}
	if key("203.0.113.9:2") != k {
		t.Error("same IP should give the same key regardless of port")
	}
	if key("203.0.113.10:1") == k {
		t.Error("different IPv4 addresses should differ")
	}
	if key("[2001:db8:1:2::1]:1") != key("[2001:db8:1:2:ffff::9]:1") {
		t.Error("addresses in the same /64 should share a key")
	}
	if key("[2001:db8:1:2::1]:1") == key("[2001:db8:1:3::1]:1") {
		t.Error("different /64s should differ")
	}
	other, _ := New("")
	q := httptest.NewRequest("GET", "/", nil)
	q.RemoteAddr = "203.0.113.9:1"
	if other.Key(q) == k {
		t.Error("keys must not be stable across resolver instances (restarts)")
	}
}

func TestKeysGroupIPv6Networks(t *testing.T) {
	r, _ := New("")
	keys := func(remote string) ClientKeys {
		q := httptest.NewRequest("GET", "/", nil)
		q.RemoteAddr = remote
		return r.Keys(q)
	}
	a, b := keys("[2001:db8:1:2::1]:1"), keys("[2001:db8:1:ff::1]:1")
	if a.Client == b.Client || a.Network != b.Network || a.Network == "" {
		t.Fatalf("different /64s in one /48 must share only the network key: %+v %+v", a, b)
	}
	if keys("[2001:db8:2::1]:1").Network == a.Network {
		t.Error("different /48s must differ")
	}
	if a.Network == a.Client || strings.Contains(a.Network, "2001") {
		t.Errorf("network key must be opaque and distinct: %+v", a)
	}
	if v4 := keys("203.0.113.9:1"); v4.Network != "" || v4.Client == "" {
		t.Errorf("IPv4 clients have no network key: %+v", v4)
	}
}

func TestNewRejectsBadCIDR(t *testing.T) {
	if _, err := New("10.0.0.0/8, nope"); err == nil {
		t.Fatal("expected error")
	}
}
