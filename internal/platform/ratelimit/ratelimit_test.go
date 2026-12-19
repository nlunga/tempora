package ratelimit

import (
	"fmt"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestBurstThenRefill(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l := New(10, time.Hour, 3, 100) // 10/hour, burst 3
	l.now = c.now
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("burst request %d denied", i)
		}
	}
	ok, retry := l.Allow("a")
	if ok {
		t.Fatal("4th request should be denied")
	}
	if retry < 5*time.Minute || retry > 7*time.Minute {
		t.Fatalf("retryAfter = %s, want ~6m", retry)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("other keys are independent")
	}
	c.t = c.t.Add(6 * time.Minute)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("should refill one token after 6 minutes")
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("only one token should have refilled")
	}
}

func TestBoundedMemoryFailsClosed(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l := New(1, time.Second, 1, 3)
	l.now = c.now
	for i := 0; i < 3; i++ {
		l.Allow(fmt.Sprint(i))
	}
	if ok, _ := l.Allow("new"); ok {
		t.Fatal("full table must refuse new keys")
	}
	// Once old buckets refill they are swept and room is made (sweeps are
	// throttled to one per sweepEvery).
	c.t = c.t.Add(sweepEvery)
	if ok, _ := l.Allow("new"); !ok {
		t.Fatal("expected sweep to free space")
	}
	if l.Len() != 1 {
		t.Fatalf("Len = %d, want 1", l.Len())
	}
}

func TestSweepsAreThrottled(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l := New(1, time.Second, 1, 4)
	l.now = c.now
	for i := 0; i < 4; i++ {
		l.Allow(fmt.Sprint(i))
	}
	l.Allow("x") // full: one sweep (nothing refilled yet)
	swept := l.lastSweep
	c.t = c.t.Add(time.Second) // buckets have refilled, but a sweep just ran
	if ok, _ := l.Allow("y"); ok {
		t.Fatal("no sweep may run within sweepEvery of the last one")
	}
	if l.lastSweep != swept {
		t.Fatal("sweep ran again too soon")
	}
}

func TestIdleBucketsAreSweptBeforeTheTableFills(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l := New(1, time.Second, 1, 10)
	l.now = c.now
	for i := 0; i < 5; i++ { // half full
		l.Allow(fmt.Sprint(i))
	}
	c.t = c.t.Add(sweepEvery)
	l.Allow("new")
	if l.Len() != 1 {
		t.Fatalf("Len = %d, want idle buckets swept at half capacity", l.Len())
	}
}

func TestTieredLimitsANetworkOfClients(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	tl := NewTiered(1, time.Hour, 2, 1000, 4) // client burst 2, network burst 8
	tl.withClock(c.now)
	allowed := 0
	for i := 0; i < 50; i++ { // 50 distinct clients in one network
		if ok, _ := tl.Allow(fmt.Sprint("client", i), "net"); ok {
			allowed++
		}
	}
	if allowed != 8 {
		t.Fatalf("allowed = %d, want the network burst (8)", allowed)
	}
	if n := tl.client.Len(); n != 8 {
		t.Fatalf("client buckets = %d: refused requests must not create client buckets", n)
	}
	if !tl.Exhausted("someone-new", "net") {
		t.Fatal("an exhausted network blocks its new clients")
	}
	// Other networks and network-less (IPv4) clients are unaffected.
	if ok, _ := tl.Allow("a", "other-net"); !ok {
		t.Fatal("other network refused")
	}
	if ok, _ := tl.Allow("b", ""); !ok {
		t.Fatal("client without a network refused")
	}
	if ok, _ := tl.Allow("b", ""); !ok {
		t.Fatal("second request within the client burst refused")
	}
	if ok, _ := tl.Allow("b", ""); ok {
		t.Fatal("client limit still applies without a network")
	}
}
