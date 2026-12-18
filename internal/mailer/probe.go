package mailer

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

// smtpProbe checks that Postfix accepts connections and greets with 220.
// It sends QUIT immediately, so it never starts a mail transaction.
type smtpProbe struct {
	addr string

	mu        sync.RWMutex
	checked   bool
	up        bool
	checkedAt time.Time
	latency   time.Duration
	lastError string
}

func (p *smtpProbe) dial(ctx context.Context) (time.Duration, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", p.addr)
	if err != nil {
		return 0, err
	}
	defer func() { _ = conn.Close() }()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return 0, fmt.Errorf("read greeting: %w", err)
	}
	elapsed := time.Since(start)
	_, _ = conn.Write([]byte("QUIT\r\n"))
	if !strings.HasPrefix(line, "220") {
		return 0, fmt.Errorf("unexpected greeting %q", strings.TrimSpace(line[:min(len(line), 3)]))
	}
	return elapsed, nil
}

// check probes once and reports whether the state changed.
func (p *smtpProbe) check(ctx context.Context) (changed bool, err error) {
	latency, err := p.dial(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	up := err == nil
	changed = !p.checked || up != p.up
	p.checked, p.up, p.checkedAt, p.latency, p.lastError = true, up, time.Now(), latency, ""
	if err != nil {
		p.lastError = err.Error()
	}
	return changed, err
}

func (p *smtpProbe) snapshot() map[string]any {
	p.mu.RLock()
	defer p.mu.RUnlock()
	s := map[string]any{"configured": true, "checked": p.checked, "up": p.up, "last_error": p.lastError}
	if p.checked {
		s["checked_at"] = p.checkedAt.UTC().Format(time.RFC3339)
		s["greeting_ms"] = p.latency.Milliseconds()
	}
	return s
}
