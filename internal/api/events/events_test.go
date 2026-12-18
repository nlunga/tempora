package events

import (
	"errors"
	"sync"
	"testing"
)

func lim() Limits {
	return Limits{MaxSubscribers: 3, MaxPerClient: 2, MailboxesPerSub: 2, SubscriberBacklog: 2}
}

func TestPublishReachesOnlyWatchers(t *testing.T) {
	b := New(lim())
	a, _ := b.Subscribe("c1", []string{"m1", "m2"})
	other, _ := b.Subscribe("c2", []string{"m3"})
	b.Publish(Event{Kind: KindMessage, MailboxID: "m2", MessageID: "x"})
	if e := <-a.C; e.MailboxID != "m2" || e.MessageID != "x" {
		t.Fatalf("event = %+v", e)
	}
	select {
	case e := <-other.C:
		t.Fatalf("unrelated subscriber got %+v", e)
	default:
	}
}

func TestLimits(t *testing.T) {
	b := New(lim())
	s1, _ := b.Subscribe("c1", []string{"m1"})
	if _, err := b.Subscribe("c1", []string{"m1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Subscribe("c1", []string{"m1"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("per-client limit: %v", err)
	}
	if _, err := b.Subscribe("c2", []string{"m1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Subscribe("c3", []string{"m1"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("global limit: %v", err)
	}
	s1.Close()
	s1.Close() // idempotent
	if b.Subscribers() != 2 {
		t.Fatalf("subscribers = %d", b.Subscribers())
	}
	if _, err := b.Subscribe("c1", []string{"m1"}); err != nil {
		t.Fatalf("slot not released: %v", err)
	}
	// Mailbox list is capped.
	s, _ := New(lim()).Subscribe("c", []string{"a", "b", "c"})
	if len(s.mailboxes) != 2 {
		t.Fatalf("watching %d mailboxes", len(s.mailboxes))
	}
}

func TestSlowSubscriberNeverBlocksPublisher(t *testing.T) {
	b := New(lim())
	s, _ := b.Subscribe("c", []string{"m"})
	for i := 0; i < 100; i++ {
		b.Publish(Event{Kind: KindMessage, MailboxID: "m"})
	}
	if len(s.C) != 2 {
		t.Fatalf("backlog = %d, want 2 (rest dropped)", len(s.C))
	}
}

func TestCloseEndsStreamsAndRefusesNew(t *testing.T) {
	b := New(lim())
	b.Close()
	b.Close()
	select {
	case <-b.Done():
	default:
		t.Fatal("done not closed")
	}
	if _, err := b.Subscribe("c", []string{"m"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("subscribe after close: %v", err)
	}
}

func TestConcurrentUse(t *testing.T) {
	b := New(Limits{MaxSubscribers: 1000, MaxPerClient: 1000, MailboxesPerSub: 5, SubscriberBacklog: 4})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				s, err := b.Subscribe("c", []string{"m"})
				if err == nil {
					s.Close()
				}
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				b.Publish(Event{Kind: KindChanged, MailboxID: "m"})
			}
		}()
	}
	wg.Wait()
	if b.Subscribers() != 0 {
		t.Fatalf("leaked %d subscriptions", b.Subscribers())
	}
}
