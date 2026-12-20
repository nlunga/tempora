// Package logring keeps the most recent warning and error log records in
// memory so administrators can see them without shell access. Records
// pass through the normal handler unchanged; the ring stores a copy with
// attributes rendered as strings. Logs already exclude secrets, credentials
// and message content; attribute values are additionally truncated.
package logring

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Record is one stored log entry.
type Record struct {
	Time    time.Time         `json:"time"`
	Level   string            `json:"level"`
	Message string            `json:"message"`
	Attrs   map[string]string `json:"attrs,omitempty"`
}

// Ring is a fixed-size buffer of recent records.
type Ring struct {
	mu   sync.Mutex
	buf  []Record
	next int
	full bool
}

// New returns a ring holding up to size records.
func New(size int) *Ring { return &Ring{buf: make([]Record, size)} }

func (r *Ring) add(rec Record) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf[r.next] = rec
	r.next = (r.next + 1) % len(r.buf)
	if r.next == 0 {
		r.full = true
	}
}

// Recent returns up to limit records, newest first.
func (r *Ring) Recent(limit int) []Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.next
	if r.full {
		n = len(r.buf)
	}
	limit = min(limit, n)
	out := make([]Record, 0, limit)
	for i := 1; i <= limit; i++ {
		out = append(out, r.buf[(r.next-i+len(r.buf))%len(r.buf)])
	}
	return out
}

const maxValue = 300

// Handler tees records at or above Level into the ring.
type Handler struct {
	next  slog.Handler
	ring  *Ring
	level slog.Level
	attrs []slog.Attr
	group string
}

// Wrap returns a handler that writes to next and copies records at or
// above level into ring.
func Wrap(next slog.Handler, ring *Ring, level slog.Level) *Handler {
	return &Handler{next: next, ring: ring, level: level}
}

// Enabled implements slog.Handler.
func (h *Handler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

// Handle implements slog.Handler.
func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= h.level {
		rec := Record{Time: r.Time, Level: r.Level.String(), Message: r.Message, Attrs: map[string]string{}}
		add := func(key string, a slog.Attr) {
			v := a.Value.Resolve().String()
			if len(v) > maxValue {
				v = v[:maxValue] + "…"
			}
			rec.Attrs[key] = v
		}
		for _, a := range h.attrs {
			add(a.Key, a) // already prefixed by WithAttrs
		}
		r.Attrs(func(a slog.Attr) bool { add(h.prefix(a.Key), a); return true })
		h.ring.add(rec)
	}
	return h.next.Handle(ctx, r)
}

// WithAttrs implements slog.Handler.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.next = h.next.WithAttrs(attrs)
	c.attrs = append([]slog.Attr{}, h.attrs...)
	for _, a := range attrs {
		c.attrs = append(c.attrs, slog.Attr{Key: h.prefix(a.Key), Value: a.Value})
	}
	return &c
}

func (h *Handler) prefix(key string) string {
	if h.group == "" {
		return key
	}
	return h.group + "." + key
}

// WithGroup implements slog.Handler.
func (h *Handler) WithGroup(name string) slog.Handler {
	c := *h
	c.next = h.next.WithGroup(name)
	if c.group != "" {
		name = c.group + "." + name
	}
	c.group = name
	return &c
}
