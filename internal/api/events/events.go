// Package events delivers live inbox notifications to connected browsers.
//
// The core API is the only process that stores messages, so an in-memory
// broker is enough: no external queue is needed. Events carry identifiers
// only (never message content), and subscribers that fall behind lose
// events rather than slowing publishers; the browser refetches its inbox on
// every event and on reconnect, so a lost event delays an update but never
// loses data.
package events

import (
	"errors"
	"sync"
)

// Kinds of events.
const (
	// KindMessage: a new message was stored.
	KindMessage = "message"
	// KindChanged: messages were deleted or the mailbox changed.
	KindChanged = "changed"
)

// Event is one notification for a mailbox.
type Event struct {
	Kind      string `json:"kind"`
	MailboxID string `json:"address_id"`
	MessageID string `json:"message_id,omitempty"`
}

// ErrBusy is returned when a subscription limit is reached.
var ErrBusy = errors.New("too many live connections")

// ErrClosed is returned after the broker shuts down.
var ErrClosed = errors.New("broker closed")

// Limits bound the resources live connections can hold.
type Limits struct {
	MaxSubscribers    int // whole process
	MaxPerClient      int // per rate-limit client key
	MailboxesPerSub   int // mailboxes one subscription may watch
	SubscriberBacklog int // buffered events per subscriber
}

// Broker fans events out to subscribers.
type Broker struct {
	lim       Limits
	mu        sync.Mutex
	byMailbox map[string]map[*Subscription]struct{}
	perClient map[string]int
	total     int
	closed    bool
	done      chan struct{}
}

// Subscription receives events for a fixed set of mailboxes.
type Subscription struct {
	C         <-chan Event
	ch        chan Event
	b         *Broker
	client    string
	mailboxes []string
	once      sync.Once
}

// New returns a broker.
func New(lim Limits) *Broker {
	return &Broker{lim: lim, byMailbox: map[string]map[*Subscription]struct{}{},
		perClient: map[string]int{}, done: make(chan struct{})}
}

// Done is closed when the broker shuts down; streams must end then.
func (b *Broker) Done() <-chan struct{} { return b.done }

// Subscribe watches the given mailboxes on behalf of client.
func (b *Broker) Subscribe(client string, mailboxes []string) (*Subscription, error) {
	if len(mailboxes) > b.lim.MailboxesPerSub {
		mailboxes = mailboxes[:b.lim.MailboxesPerSub]
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	if b.total >= b.lim.MaxSubscribers || b.perClient[client] >= b.lim.MaxPerClient {
		return nil, ErrBusy
	}
	ch := make(chan Event, b.lim.SubscriberBacklog)
	s := &Subscription{C: ch, ch: ch, b: b, client: client, mailboxes: append([]string(nil), mailboxes...)}
	for _, id := range s.mailboxes {
		set := b.byMailbox[id]
		if set == nil {
			set = map[*Subscription]struct{}{}
			b.byMailbox[id] = set
		}
		set[s] = struct{}{}
	}
	b.total++
	b.perClient[client]++
	return s, nil
}

// Publish delivers e to every subscriber watching its mailbox. It never
// blocks: a subscriber whose backlog is full misses the event.
func (b *Broker) Publish(e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.byMailbox[e.MailboxID] {
		select {
		case s.ch <- e:
		default:
		}
	}
}

// Subscribers reports the number of open subscriptions.
func (b *Broker) Subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total
}

// Close ends every stream (called on server shutdown).
func (b *Broker) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.closed {
		b.closed = true
		close(b.done)
	}
}

// Close releases the subscription. It is safe to call more than once.
func (s *Subscription) Close() {
	s.once.Do(func() {
		b := s.b
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, id := range s.mailboxes {
			if set := b.byMailbox[id]; set != nil {
				delete(set, s)
				if len(set) == 0 {
					delete(b.byMailbox, id)
				}
			}
		}
		b.total--
		if b.perClient[s.client]--; b.perClient[s.client] <= 0 {
			delete(b.perClient, s.client)
		}
	})
}
