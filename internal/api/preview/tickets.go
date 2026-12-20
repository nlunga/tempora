package preview

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"sync"
	"time"
)

// ErrBusy is returned when too many tickets are outstanding.
var ErrBusy = errors.New("too many outstanding preview tickets")

// Ticket grants one preview of one message. It is not a mailbox
// credential: it cannot list, read, delete or reach any other message,
// opens the document once, and expires within TicketTTL.
type Ticket struct {
	MailboxID    string
	MessageID    string
	RemoteImages bool
	Expires      time.Time
	served       bool
}

// TicketTTL is how long a ticket (and the inline images of its document)
// remains usable.
const TicketTTL = 60 * time.Second

// Tickets is an in-memory ticket store. Tickets are short-lived and tied
// to a single API process, so no shared storage is needed; a restart only
// invalidates open previews, which the client re-requests.
type Tickets struct {
	mu   sync.Mutex
	max  int
	now  func() time.Time
	byID map[[32]byte]*Ticket
}

// NewTickets returns a store holding at most max outstanding tickets.
func NewTickets(max int, now func() time.Time) *Tickets {
	if now == nil {
		now = time.Now
	}
	return &Tickets{max: max, now: now, byID: make(map[[32]byte]*Ticket)}
}

// Issue creates a ticket and returns its secret token.
func (t *Tickets) Issue(mailboxID, messageID string, remoteImages bool, notAfter time.Time) (string, time.Time, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	now := t.now()
	expires := now.Add(TicketTTL)
	if !notAfter.IsZero() && notAfter.Before(expires) {
		expires = notAfter
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.byID) >= t.max {
		t.sweepLocked(now)
		if len(t.byID) >= t.max {
			return "", time.Time{}, ErrBusy
		}
	}
	t.byID[sha256.Sum256([]byte(token))] = &Ticket{
		MailboxID: mailboxID, MessageID: messageID, RemoteImages: remoteImages, Expires: expires,
	}
	return token, expires, nil
}

// OpenDocument returns the ticket for its one document request and marks
// it served. Later document requests with the same token fail.
func (t *Tickets) OpenDocument(token string) (Ticket, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tk, ok := t.lookupLocked(token)
	if !ok || tk.served {
		return Ticket{}, false
	}
	tk.served = true
	return *tk, true
}

// Resource returns the ticket for a subresource (an inline image) of its
// document; it stays valid until the ticket expires.
func (t *Tickets) Resource(token string) (Ticket, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tk, ok := t.lookupLocked(token)
	if !ok {
		return Ticket{}, false
	}
	return *tk, true
}

// Len reports outstanding (possibly expired, not yet swept) tickets.
func (t *Tickets) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.byID)
}

func (t *Tickets) lookupLocked(token string) (*Ticket, bool) {
	if len(token) != 43 {
		return nil, false
	}
	key := sha256.Sum256([]byte(token))
	tk, ok := t.byID[key]
	if !ok {
		return nil, false
	}
	if !t.now().Before(tk.Expires) {
		delete(t.byID, key)
		return nil, false
	}
	return tk, true
}

func (t *Tickets) sweepLocked(now time.Time) {
	for k, tk := range t.byID {
		if !now.Before(tk.Expires) {
			delete(t.byID, k)
		}
	}
}
