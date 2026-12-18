// Package stats counts mail-flow events in the mailer: recipient checks
// answered for Postfix, size-policy rejections, LMTP intake results and
// delivery outcomes. Counters are exported in Prometheus text format and
// summarised (total and last hour) in the authenticated status endpoint.
//
// Postfix does not report SMTP connections to the mailer, so "SMTP
// activity" here is what Postfix asks of us: one recipient check per RCPT
// TO and one policy request per protocol stage. Domain-table lookups are
// counted separately: Postfix consults that table to classify every
// address it handles (senders included), so a miss there is not a
// rejected recipient. Methods on a nil *Stats
// are no-ops, so components work without instrumentation in tests.
package stats

import (
	"time"

	"github.com/nlunga/tempora/internal/platform/metrics"
)

// Recipient-check results.
const (
	RecipientAccepted = "accepted"
	RecipientUnknown  = "unknown_recipient"
	LookupError       = "lookup_error"
)

// Domain-table lookup results.
const (
	DomainReceiving = "receiving"
	DomainNotOurs   = "not_ours"
	DomainError     = "error"
)

// LMTP intake results.
const (
	LMTPAccepted  = "accepted"
	LMTPTooLarge  = "too_large"
	LMTPQueueFull = "queue_full"
	LMTPError     = "error"
)

// Delivery outcomes.
const (
	Delivered = "delivered"
	Dropped   = "dropped"
	Retried   = "retry"
	Failed    = "failed"
)

// Stats holds the mailer's counters.
type Stats struct {
	recipients map[string]*metrics.Window
	domains    map[string]*metrics.Window
	lmtp       map[string]*metrics.Window
	deliveries map[string]*metrics.Window
	sizeReject *metrics.Window
	latency    *metrics.Histogram
}

// New registers the mailer metrics in reg.
func New(reg *metrics.Registry) *Stats {
	s := &Stats{
		recipients: map[string]*metrics.Window{}, domains: map[string]*metrics.Window{},
		lmtp: map[string]*metrics.Window{}, deliveries: map[string]*metrics.Window{},
	}
	for _, r := range []string{RecipientAccepted, RecipientUnknown, LookupError} {
		s.recipients[r] = reg.NewWindow("tempora_mailer_recipient_checks_"+r+"_total", "Recipient checks answered for Postfix: "+r+".")
	}
	for _, r := range []string{DomainReceiving, DomainNotOurs, DomainError} {
		s.domains[r] = reg.NewWindow("tempora_mailer_domain_lookups_"+r+"_total", "Domain-table lookups answered for Postfix (any address, not only recipients): "+r+".")
	}
	for _, r := range []string{LMTPAccepted, LMTPTooLarge, LMTPQueueFull, LMTPError} {
		s.lmtp[r] = reg.NewWindow("tempora_mailer_lmtp_messages_"+r+"_total", "Messages offered over LMTP: "+r+".")
	}
	for _, r := range []string{Delivered, Dropped, Retried, Failed} {
		s.deliveries[r] = reg.NewWindow("tempora_mailer_deliveries_"+r+"_total", "Delivery attempts to the core API: "+r+".")
	}
	s.sizeReject = reg.NewWindow("tempora_mailer_policy_size_rejections_total", "Messages rejected by a per-domain size limit.")
	s.latency = reg.NewHistogram("tempora_mailer_delivery_seconds", "Time from LMTP acceptance to storage in the core API.",
		[]float64{0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 300, 1800})
	return s
}

// WithClock overrides the time source of the windows (tests).
func (s *Stats) WithClock(now func() time.Time) *Stats {
	for _, m := range []map[string]*metrics.Window{s.recipients, s.domains, s.lmtp, s.deliveries} {
		for _, w := range m {
			w.WithClock(now)
		}
	}
	s.sizeReject.WithClock(now)
	return s
}

func inc(m map[string]*metrics.Window, key string) {
	if w, ok := m[key]; ok {
		w.Inc()
	}
}

// Recipient records a recipient-check result.
func (s *Stats) Recipient(result string) {
	if s != nil {
		inc(s.recipients, result)
	}
}

// DomainLookup records a domain-table lookup result.
func (s *Stats) DomainLookup(result string) {
	if s != nil {
		inc(s.domains, result)
	}
}

// SizeRejected records a per-domain size rejection.
func (s *Stats) SizeRejected() {
	if s != nil {
		s.sizeReject.Inc()
	}
}

// LMTP records an intake result.
func (s *Stats) LMTP(result string) {
	if s != nil {
		inc(s.lmtp, result)
	}
}

// Delivery records a delivery outcome; latency is measured from receipt
// and only recorded for delivered messages.
func (s *Stats) Delivery(result string, latency time.Duration) {
	if s == nil {
		return
	}
	inc(s.deliveries, result)
	if result == Delivered {
		s.latency.ObserveDuration(latency)
	}
}

// Count is a total since start and the count in the last hour.
type Count struct {
	Total    uint64 `json:"total"`
	LastHour uint64 `json:"last_hour"`
}

// Snapshot is the summary included in the status endpoint.
type Snapshot struct {
	Recipients     map[string]Count `json:"recipient_checks"`
	DomainLookups  map[string]Count `json:"domain_lookups"`
	LMTP           map[string]Count `json:"lmtp"`
	Deliveries     map[string]Count `json:"deliveries"`
	SizeRejections Count            `json:"size_rejections"`
	// Delivery latency estimates in seconds (bucket upper bounds); nil
	// before the first delivery.
	LatencyP50 *float64 `json:"delivery_latency_p50_seconds"`
	LatencyP95 *float64 `json:"delivery_latency_p95_seconds"`
}

func counts(m map[string]*metrics.Window) map[string]Count {
	out := make(map[string]Count, len(m))
	for k, w := range m {
		out[k] = Count{Total: w.Total(), LastHour: w.Last(time.Hour)}
	}
	return out
}

func quantile(h *metrics.Histogram, q float64) *float64 {
	if h.Count() == 0 {
		return nil
	}
	v := h.Quantile(q)
	if v > 1e9 { // +Inf bucket: report the largest bound instead
		v = 1800
	}
	return &v
}

// Snapshot summarises the counters.
func (s *Stats) Snapshot() Snapshot {
	return Snapshot{
		Recipients: counts(s.recipients), DomainLookups: counts(s.domains), LMTP: counts(s.lmtp), Deliveries: counts(s.deliveries),
		SizeRejections: Count{Total: s.sizeReject.Total(), LastHour: s.sizeReject.Last(time.Hour)},
		LatencyP50:     quantile(s.latency, 0.5), LatencyP95: quantile(s.latency, 0.95),
	}
}
