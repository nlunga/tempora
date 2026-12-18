// Package metrics is a small, dependency-free metrics registry: counters,
// gauges, histograms and windowed counters (recent activity), exported in
// the Prometheus text format and as snapshots for the admin interface.
// It is sized for a single small VPS, not a metrics platform.
package metrics

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Registry holds named metrics. Names follow Prometheus conventions.
type Registry struct {
	mu      sync.Mutex
	entries map[string]entry
}

type entry interface {
	write(w io.Writer, name string)
	help() string
	kind() string
}

// New returns an empty registry.
func New() *Registry { return &Registry{entries: map[string]entry{}} }

func (r *Registry) add(name string, e entry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.entries[name]; dup {
		panic("metrics: duplicate metric " + name)
	}
	r.entries[name] = e
}

// WriteText writes all metrics in the Prometheus text exposition format.
func (r *Registry) WriteText(w io.Writer) {
	r.mu.Lock()
	names := make([]string, 0, len(r.entries))
	for n := range r.entries {
		names = append(names, n)
	}
	entries := r.entries
	r.mu.Unlock()
	sort.Strings(names)
	for _, n := range names {
		e := entries[n]
		_, _ = fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", n, e.help(), n, e.kind())
		e.write(w, n)
	}
}

// ---- counter ----------------------------------------------------------

// Counter is a monotonically increasing count.
type Counter struct {
	v    atomic.Uint64
	desc string
}

// NewCounter registers a counter.
func (r *Registry) NewCounter(name, help string) *Counter {
	c := &Counter{desc: help}
	r.add(name, c)
	return c
}

// Inc adds one.
func (c *Counter) Inc() { c.v.Add(1) }

// Add adds n.
func (c *Counter) Add(n uint64) { c.v.Add(n) }

// Value returns the current count.
func (c *Counter) Value() uint64 { return c.v.Load() }

func (c *Counter) write(w io.Writer, n string) { _, _ = fmt.Fprintf(w, "%s %d\n", n, c.Value()) }
func (c *Counter) help() string                { return c.desc }
func (c *Counter) kind() string                { return "counter" }

// ---- labelled counter ---------------------------------------------------

// CounterVec is a set of counters distinguished by one label.
type CounterVec struct {
	label string
	desc  string
	mu    sync.Mutex
	m     map[string]*atomic.Uint64
}

// NewCounterVec registers a counter family with one label.
func (r *Registry) NewCounterVec(name, help, label string) *CounterVec {
	c := &CounterVec{label: label, desc: help, m: map[string]*atomic.Uint64{}}
	r.add(name, c)
	return c
}

// Inc adds one to the counter for value.
func (c *CounterVec) Inc(value string) {
	c.mu.Lock()
	v, ok := c.m[value]
	if !ok {
		v = &atomic.Uint64{}
		c.m[value] = v
	}
	c.mu.Unlock()
	v.Add(1)
}

// Values returns a copy of all counts.
func (c *CounterVec) Values() map[string]uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]uint64, len(c.m))
	for k, v := range c.m {
		out[k] = v.Load()
	}
	return out
}

func (c *CounterVec) write(w io.Writer, n string) {
	vals := c.Values()
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		_, _ = fmt.Fprintf(w, "%s{%s=%s} %d\n", n, c.label, strconv.Quote(k), vals[k])
	}
}
func (c *CounterVec) help() string { return c.desc }
func (c *CounterVec) kind() string { return "counter" }

// ---- gauge ------------------------------------------------------------------

// GaugeFunc reports a value computed on demand.
type GaugeFunc struct {
	f    func() float64
	desc string
}

// NewGaugeFunc registers a gauge whose value is computed by f.
func (r *Registry) NewGaugeFunc(name, help string, f func() float64) {
	r.add(name, &GaugeFunc{f: f, desc: help})
}

func (g *GaugeFunc) write(w io.Writer, n string) {
	_, _ = fmt.Fprintf(w, "%s %s\n", n, formatFloat(g.f()))
}
func (g *GaugeFunc) help() string { return g.desc }
func (g *GaugeFunc) kind() string { return "gauge" }

// ---- histogram ----------------------------------------------------------------

// Histogram counts observations in fixed buckets (upper bounds, seconds).
type Histogram struct {
	desc    string
	bounds  []float64
	mu      sync.Mutex
	counts  []uint64 // per bucket, plus +Inf at the end
	sum     float64
	samples uint64
}

// NewHistogram registers a histogram with the given ascending bounds.
func (r *Registry) NewHistogram(name, help string, bounds []float64) *Histogram {
	h := &Histogram{desc: help, bounds: bounds, counts: make([]uint64, len(bounds)+1)}
	r.add(name, h)
	return h
}

// Observe records one value.
func (h *Histogram) Observe(v float64) {
	i := sort.SearchFloat64s(h.bounds, v)
	h.mu.Lock()
	h.counts[i]++
	h.sum += v
	h.samples++
	h.mu.Unlock()
}

// ObserveDuration records d in seconds.
func (h *Histogram) ObserveDuration(d time.Duration) { h.Observe(d.Seconds()) }

// Quantile estimates the q-quantile (0..1) as the upper bound of the
// bucket containing it; NaN without samples.
func (h *Histogram) Quantile(q float64) float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.samples == 0 {
		return math.NaN()
	}
	target := uint64(math.Ceil(q * float64(h.samples)))
	var acc uint64
	for i, c := range h.counts {
		acc += c
		if acc >= target {
			if i < len(h.bounds) {
				return h.bounds[i]
			}
			return math.Inf(1)
		}
	}
	return math.Inf(1)
}

// Count returns the number of observations.
func (h *Histogram) Count() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.samples
}

func (h *Histogram) write(w io.Writer, n string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var acc uint64
	for i, b := range h.bounds {
		acc += h.counts[i]
		_, _ = fmt.Fprintf(w, "%s_bucket{le=%q} %d\n", n, formatFloat(b), acc)
	}
	acc += h.counts[len(h.bounds)]
	_, _ = fmt.Fprintf(w, "%s_bucket{le=\"+Inf\"} %d\n%s_sum %s\n%s_count %d\n", n, acc, n, formatFloat(h.sum), n, h.samples)
}
func (h *Histogram) help() string { return h.desc }
func (h *Histogram) kind() string { return "histogram" }

// ---- windowed counter -----------------------------------------------------

// Window counts events per minute over the last hour, for "recent
// activity" views and alert rules. It is also exported as a counter.
type Window struct {
	desc  string
	now   func() time.Time
	mu    sync.Mutex
	slots [60]uint64
	stamp [60]int64 // minute index the slot belongs to
	total uint64
}

// NewWindow registers a windowed counter.
func (r *Registry) NewWindow(name, help string) *Window {
	w := &Window{desc: help, now: time.Now}
	r.add(name, w)
	return w
}

// WithClock overrides the time source (tests).
func (w *Window) WithClock(now func() time.Time) *Window { w.now = now; return w }

// Inc records one event now.
func (w *Window) Inc() {
	m := w.now().Unix() / 60
	i := int(m % 60)
	w.mu.Lock()
	if w.stamp[i] != m {
		w.stamp[i], w.slots[i] = m, 0
	}
	w.slots[i]++
	w.total++
	w.mu.Unlock()
}

// Last returns events in the last d (rounded to whole minutes, max 60).
func (w *Window) Last(d time.Duration) uint64 {
	minutes := int64(min(60, max(1, int(d/time.Minute))))
	now := w.now().Unix() / 60
	w.mu.Lock()
	defer w.mu.Unlock()
	var sum uint64
	for i := range w.slots {
		if age := now - w.stamp[i]; age >= 0 && age < minutes {
			sum += w.slots[i]
		}
	}
	return sum
}

// Total returns all events since start.
func (w *Window) Total() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.total
}

func (w *Window) write(out io.Writer, n string) { _, _ = fmt.Fprintf(out, "%s %d\n", n, w.Total()) }
func (w *Window) help() string                  { return w.desc }
func (w *Window) kind() string                  { return "counter" }

func formatFloat(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsNaN(v):
		return "NaN"
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.ContainsAny(s, ".e") && len(s) > 15 {
		return strconv.FormatFloat(v, 'g', -1, 64)
	}
	return s
}
