package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/api/monitor"
	"github.com/nlunga/tempora/internal/platform/metrics"
)

// Metrics counts public API traffic and abuse signals. Methods on a nil
// *Metrics are no-ops.
type Metrics struct {
	requests       map[string]*metrics.Window // by status class
	latency        *metrics.Histogram
	rateLimited    map[string]*metrics.Window // by limiter
	authFailures   *metrics.Window
	created        *metrics.Window
	internalErrors *metrics.Window
	adminLogins    map[string]*metrics.Window // success / failure
}

var statusClasses = []string{"2xx", "3xx", "4xx", "5xx"}

// Rate limiter names.
const (
	limiterCreate = "create"
	limiterAPI    = "api"
	limiterAuth   = "auth"
	limiterAdmin  = "admin_login"
)

// NewMetrics registers the API metrics in reg.
func NewMetrics(reg *metrics.Registry) *Metrics {
	m := &Metrics{requests: map[string]*metrics.Window{}, rateLimited: map[string]*metrics.Window{}, adminLogins: map[string]*metrics.Window{}}
	for _, c := range statusClasses {
		m.requests[c] = reg.NewWindow("tempora_api_requests_"+c+"_total", "Public API responses with a "+c+" status.")
	}
	m.latency = reg.NewHistogram("tempora_api_request_seconds", "Public API response time (live event streams excluded).",
		[]float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5})
	for _, l := range []string{limiterCreate, limiterAPI, limiterAuth, limiterAdmin} {
		m.rateLimited[l] = reg.NewWindow("tempora_api_rate_limited_"+l+"_total", "Requests refused by the "+l+" rate limit.")
	}
	m.authFailures = reg.NewWindow("tempora_api_mailbox_auth_failures_total", "Mailbox requests with a missing or invalid credential.")
	m.created = reg.NewWindow("tempora_api_mailboxes_created_total", "Temporary addresses created.")
	m.internalErrors = reg.NewWindow("tempora_api_internal_errors_total", "Requests that failed with an internal error (mostly database failures).")
	for _, r := range []string{"success", "failure"} {
		m.adminLogins[r] = reg.NewWindow("tempora_api_admin_logins_"+r+"_total", "Administrator sign-in attempts: "+r+".")
	}
	return m
}

// WithClock overrides the windows' time source (tests).
func (m *Metrics) WithClock(now func() time.Time) *Metrics {
	for _, group := range []map[string]*metrics.Window{m.requests, m.rateLimited, m.adminLogins} {
		for _, w := range group {
			w.WithClock(now)
		}
	}
	m.authFailures.WithClock(now)
	m.created.WithClock(now)
	m.internalErrors.WithClock(now)
	return m
}

func (m *Metrics) observe(r *http.Request, status int, elapsed time.Duration) {
	if m == nil {
		return
	}
	class := statusClasses[0]
	switch {
	case status >= 500:
		class = "5xx"
	case status >= 400:
		class = "4xx"
	case status >= 300:
		class = "3xx"
	}
	m.requests[class].Inc()
	if !strings.HasPrefix(r.URL.Path, "/api/v1/events") {
		m.latency.ObserveDuration(elapsed)
	}
}

func (m *Metrics) rateLimit(limiter string) {
	if m != nil {
		m.rateLimited[limiter].Inc()
	}
}

func (m *Metrics) authFailure() {
	if m != nil {
		m.authFailures.Inc()
	}
}

func (m *Metrics) mailboxCreated() {
	if m != nil {
		m.created.Inc()
	}
}

func (m *Metrics) internalError() {
	if m != nil {
		m.internalErrors.Inc()
	}
}

func (m *Metrics) adminLogin(ok bool) {
	if m != nil {
		m.adminLogins[map[bool]string{true: "success", false: "failure"}[ok]].Inc()
	}
}

func count(w *metrics.Window) monitor.Count {
	return monitor.Count{Total: w.Total(), LastHour: w.Last(time.Hour)}
}

func ms(h *metrics.Histogram, q float64) *float64 {
	if h.Count() == 0 {
		return nil
	}
	v := h.Quantile(q)
	if v > 1e9 {
		v = 10 // beyond the largest bucket
	}
	v *= 1000
	return &v
}

// Snapshot returns the current traffic summary.
func (m *Metrics) Snapshot() monitor.Traffic {
	s := monitor.Traffic{Requests: map[string]monitor.Count{}, RateLimited: map[string]monitor.Count{}, AdminLogins: map[string]monitor.Count{}}
	var total, errors uint64
	for c, w := range m.requests {
		s.Requests[c] = count(w)
		n := w.Last(5 * time.Minute)
		total += n
		if c == "5xx" {
			errors = n
		}
	}
	s.RequestsLast5m = total
	if total > 0 {
		s.ErrorRatePercent = float64(errors) * 100 / float64(total)
	}
	s.LatencyP50Ms, s.LatencyP95Ms = ms(m.latency, 0.5), ms(m.latency, 0.95)
	for l, w := range m.rateLimited {
		s.RateLimited[l] = count(w)
	}
	for r, w := range m.adminLogins {
		s.AdminLogins[r] = count(w)
	}
	s.AuthFailures, s.AuthFailures5m = count(m.authFailures), m.authFailures.Last(5*time.Minute)
	s.MailboxesCreated, s.InternalErrors = count(m.created), count(m.internalErrors)
	return s
}
