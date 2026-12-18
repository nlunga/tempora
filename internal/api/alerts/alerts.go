// Package alerts evaluates rules against the monitoring overview. Each
// rule is either firing or not; transitions are logged (firing at ERROR or
// WARN, resolved at INFO), kept for the admin console and optionally
// posted to a webhook. Alert text contains figures only, never message
// content, addresses, credentials or client IPs.
package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/nlunga/tempora/internal/api/monitor"
)

// Severities.
const (
	Critical = "critical"
	Warning  = "warning"
	Info     = "info"
)

// Thresholds configure the rules.
type Thresholds struct {
	QueueDepth       int
	QueueAge         time.Duration
	DiskFreePercent  int
	ErrorRatePercent int
	SMTPRejectRatio  int
	BackupMaxAge     time.Duration
	AuthFailures     int // per 5 minutes
}

// Alert is one firing condition.
type Alert struct {
	ID       string    `json:"id"`
	Severity string    `json:"severity"`
	Summary  string    `json:"summary"`
	Since    time.Time `json:"since"`
}

// Event is a firing or resolved transition.
type Event struct {
	Alert
	Status string    `json:"status"` // firing | resolved
	At     time.Time `json:"at"`
}

// Engine tracks alert state.
type Engine struct {
	th      Thresholds
	webhook string
	client  *http.Client
	logger  *slog.Logger
	now     func() time.Time

	mu     sync.Mutex
	active map[string]Alert
	recent []Event // newest last, bounded
}

const maxRecent = 100

// New returns an engine. webhook may be empty.
func New(th Thresholds, webhook string, logger *slog.Logger) *Engine {
	return &Engine{th: th, webhook: webhook, client: &http.Client{Timeout: 5 * time.Second}, logger: logger,
		now: time.Now, active: map[string]Alert{}}
}

// WithClock overrides the time source (tests).
func (e *Engine) WithClock(now func() time.Time) *Engine { e.now = now; return e }

type finding struct{ id, severity, summary string }

// rules returns the conditions currently true for o.
func (e *Engine) rules(o monitor.Overview) []finding {
	var f []finding
	add := func(id, sev, format string, args ...any) {
		f = append(f, finding{id, sev, fmt.Sprintf(format, args...)})
	}
	for _, c := range o.Health {
		if !c.OK {
			add("ready."+c.Name, Critical, "Readiness check %q is failing.", c.Name)
		}
	}
	m := o.Mailer
	switch {
	case m.Configured && !m.Reachable:
		add("mailer.unreachable", Critical, "The mail service cannot be reached; mail flow cannot be monitored.")
	case m.Reachable:
		if m.SMTP.Configured && m.SMTP.Checked && !m.SMTP.Up {
			add("smtp.down", Critical, "The SMTP listener is not accepting connections.")
		}
		if !m.API.Reachable {
			add("mailer.api_link", Warning, "The mail service cannot reach the core API; mail is queued until it can.")
		}
		if d := m.QueueDepth(); d >= e.th.QueueDepth {
			add("queue.depth", Warning, "%d messages are waiting in the delivery queue (threshold %d).", d, e.th.QueueDepth)
		}
		if a := m.Queue.OldestPending; a != nil && time.Duration(*a)*time.Second >= e.th.QueueAge {
			add("queue.age", Warning, "The oldest queued message has waited %s (threshold %s).",
				(time.Duration(*a) * time.Second).String(), e.th.QueueAge)
		}
		if n := m.Queue.Jobs["failed"]; n > 0 {
			add("queue.failed", Warning, "%d messages failed permanently and need attention (tempora-mailer queue list --state=failed).", n)
		}
		r := m.Traffic.Recipients
		rejected := r["unknown_recipient"].LastHour + r["unknown_domain"].LastHour
		if total := rejected + r["accepted"].LastHour; total >= 50 && rejected*100 >= uint64(e.th.SMTPRejectRatio)*total { //nolint:gosec // G115: positive threshold
			add("smtp.rejections", Warning, "%d of %d recipient checks in the last hour were rejected (possible address harvesting or spam run).",
				rejected, total)
		}
	}
	if o.Storage.TotalBytes > 0 && o.Storage.FreePercent < float64(e.th.DiskFreePercent) {
		add("disk.low", Critical, "Only %.1f%% of the data volume is free (threshold %d%%).", o.Storage.FreePercent, e.th.DiskFreePercent)
	}
	if t := o.Traffic; t.RequestsLast5m >= 20 && t.ErrorRatePercent >= float64(e.th.ErrorRatePercent) {
		add("api.errors", Warning, "%.1f%% of API requests in the last 5 minutes failed with a server error.", t.ErrorRatePercent)
	}
	if n := o.Traffic.AuthFailures5m; n >= uint64(e.th.AuthFailures) { //nolint:gosec // G115: positive threshold
		add("abuse.auth_failures", Warning, "%d failed mailbox authorizations in the last 5 minutes (possible guessing).", n)
	}
	if o.Domains.Total > 0 && o.Domains.Receiving == 0 {
		add("domains.none_receiving", Critical, "No receiving domain is active and accepting mail.")
	}
	if n := o.Domains.Health["failing"]; n > 0 {
		add("domains.failing", Warning, "%d domain(s) are failing health checks.", n)
	}
	if !o.Generation {
		add("generation.disabled", Info, "New address generation is disabled.")
	}
	if o.Retention.Error != "" {
		add("retention.failed", Warning, "The last retention sweep failed; expired data may not be purged.")
	}
	if b := o.Backup; b.ScheduleEnabled {
		switch {
		case b.LastAttempt != nil && b.LastError != "":
			add("backup.failed", Warning, "The last database backup failed.")
		case b.LastSuccess != nil && o.GeneratedAt.Sub(*b.LastSuccess) > e.th.BackupMaxAge:
			add("backup.stale", Warning, "The last successful backup is older than %s.", e.th.BackupMaxAge)
		}
	}
	return f
}

// Evaluate applies the rules to o, records transitions and returns the
// active alerts.
func (e *Engine) Evaluate(ctx context.Context, o monitor.Overview) []Alert {
	now := e.now().UTC()
	found := e.rules(o)
	var transitions []Event
	e.mu.Lock()
	seen := map[string]bool{}
	for _, f := range found {
		seen[f.id] = true
		if a, ok := e.active[f.id]; ok {
			a.Summary, a.Severity = f.summary, f.severity // figures change while firing
			e.active[f.id] = a
			continue
		}
		a := Alert{ID: f.id, Severity: f.severity, Summary: f.summary, Since: now}
		e.active[f.id] = a
		transitions = append(transitions, Event{Alert: a, Status: "firing", At: now})
	}
	for id, a := range e.active {
		if !seen[id] {
			delete(e.active, id)
			transitions = append(transitions, Event{Alert: a, Status: "resolved", At: now})
		}
	}
	e.recent = append(e.recent, transitions...)
	if len(e.recent) > maxRecent {
		e.recent = slices.Clone(e.recent[len(e.recent)-maxRecent:])
	}
	e.mu.Unlock()

	for _, t := range transitions {
		e.log(t)
		if e.webhook != "" {
			if err := e.post(ctx, t); err != nil {
				e.logger.Warn("alert webhook failed", "alert", t.ID, "error", err)
			}
		}
	}
	return e.Active()
}

func (e *Engine) log(t Event) {
	attrs := []any{"alert", t.ID, "severity", t.Severity, "summary", t.Summary}
	switch {
	case t.Status == "resolved":
		e.logger.Info("alert resolved", attrs...)
	case t.Severity == Critical:
		e.logger.Error("alert firing", attrs...)
	case t.Severity == Warning:
		e.logger.Warn("alert firing", attrs...)
	default:
		e.logger.Info("alert firing", attrs...)
	}
}

func (e *Engine) post(ctx context.Context, t Event) error {
	body, _ := json.Marshal(map[string]any{"source": "tempora", "status": t.Status, "alert": t.Alert, "at": t.At}) // plain values
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.webhook, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned %d", resp.StatusCode)
	}
	return nil
}

// Active returns firing alerts, most severe first.
func (e *Engine) Active() []Alert {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Alert, 0, len(e.active))
	for _, a := range e.active {
		out = append(out, a)
	}
	rank := map[string]int{Critical: 0, Warning: 1, Info: 2}
	slices.SortFunc(out, func(a, b Alert) int {
		if d := rank[a.Severity] - rank[b.Severity]; d != 0 {
			return d
		}
		return a.Since.Compare(b.Since)
	})
	return out
}

// Recent returns up to limit transitions, newest first.
func (e *Engine) Recent(limit int) []Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := min(limit, len(e.recent))
	out := make([]Event, 0, n)
	for i := len(e.recent) - 1; i >= len(e.recent)-n; i-- {
		out = append(out, e.recent[i])
	}
	return out
}

// Run evaluates every interval (first after one interval, so workers
// such as backups have started) until ctx is cancelled.
func (e *Engine) Run(ctx context.Context, interval time.Duration, overview func(context.Context) monitor.Overview) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.Evaluate(ctx, overview(ctx))
		}
	}
}
