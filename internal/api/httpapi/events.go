package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/nlunga/tempora/internal/api/events"
	"github.com/nlunga/tempora/internal/platform/httpx"
)

const (
	// streamMaxAge bounds one stream; EventSource reconnects by itself, which
	// also re-authorizes the mailbox set.
	streamMaxAge   = 10 * time.Minute
	streamPing     = 25 * time.Second
	streamRetryMil = 5000
)

// publish notifies live streams; a nil broker (tests, tools) is a no-op.
func publish(b *events.Broker, e events.Event) {
	if b != nil {
		b.Publish(e)
	}
}

// GET /api/v1/events — Server-Sent Events for every mailbox the browser
// holds a credential for. Events carry identifiers only; the client
// refetches what changed through the regular endpoints.
func (a *api) streamEvents(w http.ResponseWriter, r *http.Request) {
	if a.events == nil {
		httpx.Error(w, r, http.StatusNotFound, "not_found", "The requested endpoint does not exist.")
		return
	}
	active, err := a.activeMailboxes(w, r)
	if err != nil {
		a.internalError(w, r, "list client mailboxes", err)
		return
	}
	if len(active) == 0 {
		// 204 tells EventSource not to reconnect until the page opens a
		// new stream (after creating a mailbox).
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ids := make([]string, 0, len(active))
	deadline := a.now().Add(streamMaxAge)
	for _, m := range active {
		ids = append(ids, m.ID)
		if m.ExpiresAt.Before(deadline) {
			deadline = m.ExpiresAt.Add(time.Second)
		}
	}
	sub, err := a.events.Subscribe(a.clientIP.Key(r), ids)
	if errors.Is(err, events.ErrBusy) || errors.Is(err, events.ErrClosed) {
		tooMany(w, r, time.Minute, "Too many live connections. Updates will use polling.")
		return
	}
	if err != nil {
		a.internalError(w, r, "subscribe", err)
		return
	}
	defer sub.Close()

	rc := http.NewResponseController(w)
	// The server's write timeout protects ordinary requests; a stream
	// manages its own lifetime instead.
	_ = rc.SetWriteDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	send := func(format string, args ...any) bool {
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	ready, _ := json.Marshal(map[string]any{"address_ids": ids})
	if !send("retry: %d\nevent: ready\ndata: %s\n\n", streamRetryMil, ready) {
		return
	}

	ping := time.NewTicker(streamPing)
	defer ping.Stop()
	end := time.NewTimer(time.Until(deadline))
	defer end.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-a.events.Done():
			return
		case <-end.C:
			return
		case <-ping.C:
			if !send(": ping\n\n") {
				return
			}
		case e := <-sub.C:
			data, _ := json.Marshal(e)
			if !send("event: %s\ndata: %s\n\n", e.Kind, data) {
				return
			}
		}
	}
}
