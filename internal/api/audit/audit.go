// Package audit records privileged configuration changes. Every
// administrative mutation (domains, settings, admin accounts) writes
// one event naming the actor, the action, the target and a JSON summary of
// what changed. Secrets and message content are never recorded.
package audit

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nlunga/tempora/internal/platform/ids"
)

// Event is one audit record.
type Event struct {
	ID        string
	Actor     string
	Action    string
	Target    string
	Details   map[string]any
	CreatedAt time.Time
}

// Store persists audit events.
type Store interface {
	InsertAuditEvent(ctx context.Context, e Event, detailsJSON string) error
	ListAuditEvents(ctx context.Context, q Query) ([]Event, error)
}

// Query selects events, newest first. Before is the ID of the last event
// of the previous page (keyset pagination); filters are optional.
type Query struct {
	Limit        int
	Before       string
	Actor        string
	ActionPrefix string // e.g. "domain." or "admin."
}

// Log writes audit events.
type Log struct {
	store Store
	now   func() time.Time
}

// New returns an audit log.
func New(store Store) *Log { return &Log{store: store, now: time.Now} }

// WithClock overrides the time source (tests).
func (l *Log) WithClock(now func() time.Time) *Log { l.now = now; return l }

// Record writes one event.
func (l *Log) Record(ctx context.Context, actor, action, target string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	now := l.now()
	return l.store.InsertAuditEvent(ctx, Event{
		ID: ids.NewTimeOrdered(now), Actor: actor, Action: action, Target: target, Details: details, CreatedAt: now,
	}, string(raw))
}

// Recent returns the most recent events, newest first.
func (l *Log) Recent(ctx context.Context, limit int) ([]Event, error) {
	return l.store.ListAuditEvents(ctx, Query{Limit: limit})
}

// Search returns one page of events matching q, newest first.
func (l *Log) Search(ctx context.Context, q Query) ([]Event, error) {
	return l.store.ListAuditEvents(ctx, q)
}
