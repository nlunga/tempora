package metrics

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestTextExposition(t *testing.T) {
	r := New()
	c := r.NewCounter("tempora_things_total", "Things.")
	c.Add(3)
	v := r.NewCounterVec("tempora_http_requests_total", "Requests.", "class")
	v.Inc("2xx")
	v.Inc("2xx")
	v.Inc("5xx")
	r.NewGaugeFunc("tempora_streams", "Streams.", func() float64 { return 4 })
	h := r.NewHistogram("tempora_latency_seconds", "Latency.", []float64{0.1, 1})
	h.Observe(0.05)
	h.Observe(0.5)
	h.Observe(5)

	var b strings.Builder
	r.WriteText(&b)
	out := b.String()
	for _, want := range []string{
		"# TYPE tempora_things_total counter\ntempora_things_total 3\n",
		`tempora_http_requests_total{class="2xx"} 2`, `tempora_http_requests_total{class="5xx"} 1`,
		"# TYPE tempora_streams gauge\ntempora_streams 4\n",
		`tempora_latency_seconds_bucket{le="0.1"} 1`, `tempora_latency_seconds_bucket{le="1"} 2`,
		`tempora_latency_seconds_bucket{le="+Inf"} 3`, "tempora_latency_seconds_sum 5.55", "tempora_latency_seconds_count 3",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if q := h.Quantile(0.5); q != 1 {
		t.Errorf("p50 = %v", q)
	}
	if q := h.Quantile(0.99); !math.IsInf(q, 1) {
		t.Errorf("p99 = %v", q)
	}
}

func TestDuplicateNamePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	r := New()
	r.NewCounter("x", "")
	r.NewCounter("x", "")
}

func TestWindow(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	w := New().NewWindow("w", "").WithClock(func() time.Time { return now })
	w.Inc()
	w.Inc()
	now = now.Add(10 * time.Minute)
	w.Inc()
	if got := w.Last(5 * time.Minute); got != 1 {
		t.Errorf("last 5m = %d", got)
	}
	if got := w.Last(time.Hour); got != 3 {
		t.Errorf("last hour = %d", got)
	}
	now = now.Add(55 * time.Minute) // first events now older than an hour
	if got := w.Last(time.Hour); got != 1 {
		t.Errorf("after an hour = %d", got)
	}
	now = now.Add(2 * time.Hour) // slots reused without stale counts
	w.Inc()
	if got := w.Last(time.Hour); got != 1 || w.Total() != 4 {
		t.Errorf("reuse: last=%d total=%d", got, w.Total())
	}
}
