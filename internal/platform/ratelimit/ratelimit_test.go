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
	// Once old buckets refill they are swept and room is made.
	c.t = c.t.Add(2 * time.Second)
	if ok, _ := l.Allow("new"); !ok {
		t.Fatal("expected sweep to free space")
	}
	if l.Len() != 1 {
		t.Fatalf("Len = %d, want 1", l.Len())
	}
}
