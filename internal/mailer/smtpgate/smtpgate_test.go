package smtpgate

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/mailer/apiclient"
	"github.com/nlunga/tempora/internal/mailer/stats"
	"github.com/nlunga/tempora/internal/platform/metrics"
)

type fakeAPI struct {
	domains     map[string]contract.DomainResponse
	recipients  map[string]bool
	down        bool
	domainCalls atomic.Int32
}

var errDown = errors.New("connection refused")

func (f *fakeAPI) Domain(_ context.Context, name string) (contract.DomainResponse, error) {
	f.domainCalls.Add(1)
	if f.down {
		return contract.DomainResponse{}, errDown
	}
	if d, ok := f.domains[name]; ok {
		return d, nil
	}
	return contract.DomainResponse{}, &apiclient.StatusError{Status: 404, Code: "domain_not_found"}
}

func (f *fakeAPI) Recipient(_ context.Context, addr string) (contract.RecipientResponse, error) {
	if f.down {
		return contract.RecipientResponse{}, errDown
	}
	if f.recipients[addr] {
		return contract.RecipientResponse{Address: addr}, nil
	}
	return contract.RecipientResponse{}, &apiclient.StatusError{Status: 404, Code: "recipient_not_found"}
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newAPI() *fakeAPI {
	return &fakeAPI{
		domains: map[string]contract.DomainResponse{
			"alpha.test": {Name: "alpha.test", AcceptsMail: true},
			"small.test": {Name: "small.test", AcceptsMail: true, MaxMessageBytes: 1000},
			"tiny.test":  {Name: "tiny.test", AcceptsMail: true, MaxMessageBytes: 500},
		},
		recipients: map[string]bool{"box@alpha.test": true},
	}
}

func TestNetstrings(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("11:domains a.b,0:,"))
	if s, err := readNetstring(r); err != nil || s != "domains a.b" {
		t.Fatalf("got %q %v", s, err)
	}
	if s, err := readNetstring(r); err != nil || s != "" {
		t.Fatalf("empty netstring: %q %v", s, err)
	}
	for _, bad := range []string{"5:abc,", "3:abcd", "x:abc,", "-1:,", "99999999:x,", "100001:" + strings.Repeat("a", 100001) + ","} {
		if _, err := readNetstring(bufio.NewReader(strings.NewReader(bad))); err == nil {
			t.Errorf("accepted %q", bad[:min(len(bad), 20)])
		}
	}
}

// endless yields the same byte forever and counts what was read.
type endless struct {
	b    byte
	read int
}

func (e *endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = e.b
	}
	e.read += len(p)
	return len(p), nil
}

func TestReadersAreBoundedOnEndlessInput(t *testing.T) {
	for _, b := range []byte{'1', 'a'} {
		src := &endless{b: b}
		if _, err := readNetstring(bufio.NewReaderSize(src, 16)); err == nil {
			t.Fatalf("netstring of endless %q accepted", b)
		}
		if src.read > 64 {
			t.Errorf("netstring reader consumed %d bytes of an endless prefix", src.read)
		}
	}
	src := &endless{b: 'x'}
	if _, err := readPolicyRequest(bufio.NewReaderSize(src, maxPolicyLine+2)); err == nil {
		t.Fatal("endless policy line accepted")
	}
	if src.read > 2*maxPolicyLine {
		t.Errorf("policy reader consumed %d bytes of an endless line", src.read)
	}
}

func TestSocketmapLookups(t *testing.T) {
	api := newAPI()
	h := &SocketmapHandler{Resolver: NewResolver(api, time.Minute, time.Second), Logger: discard()}
	ctx := context.Background()
	cases := map[string]string{
		"domains alpha.test":        "OK alpha.test",
		"domains ALPHA.test":        "OK alpha.test",
		"domains other.test":        "NOTFOUND ",
		"recipients box@alpha.test": "OK ok",
		"recipients BOX@Alpha.Test": "OK ok",
		"recipients no@alpha.test":  "NOTFOUND ",
		"recipients @alpha.test":    "NOTFOUND ", // catch-all probe
		"recipients box":            "NOTFOUND ",
		"aliases x":                 "PERM unknown map aliases",
		"garbage":                   "PERM malformed request",
	}
	for req, want := range cases {
		if got := h.Lookup(ctx, req); got != want {
			t.Errorf("Lookup(%q) = %q, want %q", req, got, want)
		}
	}
	// Fail closed: API unreachable → temporary failure, never OK.
	api.down = true
	h.Resolver = NewResolver(api, time.Minute, time.Second)
	for _, req := range []string{"domains alpha.test", "recipients box@alpha.test"} {
		if got := h.Lookup(ctx, req); !strings.HasPrefix(got, "TEMP ") {
			t.Errorf("Lookup(%q) with API down = %q, want TEMP", req, got)
		}
	}
}

func TestDomainCache(t *testing.T) {
	api := newAPI()
	r := NewResolver(api, time.Minute, time.Second)
	now := time.Unix(0, 0)
	r.now = func() time.Time { return now }
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		_, _, _ = r.Domain(ctx, "alpha.test")
		_, _, _ = r.Domain(ctx, "spam.test") // negative answers are cached too
	}
	if n := api.domainCalls.Load(); n != 2 {
		t.Fatalf("API calls = %d, want 2", n)
	}
	now = now.Add(2 * time.Minute)
	_, _, _ = r.Domain(ctx, "alpha.test")
	if n := api.domainCalls.Load(); n != 3 {
		t.Fatalf("expired entry not refreshed: %d calls", n)
	}
	// Errors are not cached.
	api.down = true
	now = now.Add(2 * time.Minute)
	if _, _, err := r.Domain(ctx, "alpha.test"); err == nil {
		t.Fatal("expected error")
	}
	api.down = false
	if _, found, err := r.Domain(ctx, "alpha.test"); err != nil || !found {
		t.Fatal("error was cached")
	}
}

func TestPolicyPerDomainSize(t *testing.T) {
	h := &PolicyHandler{Resolver: NewResolver(newAPI(), time.Minute, time.Second), Logger: discard(), GlobalLimit: 10000}
	ctx := context.Background()
	var st policyState
	req := func(state, instance, rcpt string, size int) string {
		return h.decide(ctx, &st, map[string]string{
			"protocol_state": state, "instance": instance, "recipient": rcpt, "size": itoa(size),
		})
	}
	// Declared size over the domain limit: refused at RCPT.
	if got := req("RCPT", "i1", "a@small.test", 5000); !strings.HasPrefix(got, "552 5.3.4") {
		t.Fatalf("declared oversize = %q", got)
	}
	// No declared size: accepted at RCPT, enforced at end of message.
	if got := req("RCPT", "i2", "a@alpha.test", 0); got != "DUNNO" {
		t.Fatal(got)
	}
	if got := req("RCPT", "i2", "a@small.test", 0); got != "DUNNO" {
		t.Fatal(got)
	}
	if got := req("RCPT", "i2", "a@tiny.test", 0); got != "DUNNO" {
		t.Fatal(got)
	}
	if got := req("END-OF-MESSAGE", "i2", "", 800); !strings.Contains(got, "tiny.test (limit 500 bytes)") {
		t.Fatalf("smallest limit not enforced: %q", got)
	}
	// A new message (instance) starts fresh.
	_ = req("RCPT", "i3", "a@alpha.test", 0)
	if got := req("END-OF-MESSAGE", "i3", "", 9000); got != "DUNNO" {
		t.Fatalf("state leaked between messages: %q", got)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}

// TestServersOverTCP drives both protocols over real connections.
func TestServersOverTCP(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	res := NewResolver(newAPI(), time.Minute, time.Second)
	start := func(h ConnHandler) string {
		ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		s := &Server{Name: "t", Handler: h, MaxConns: 4, Idle: time.Minute, Logger: discard()}
		go func() { _ = s.Serve(ctx, ln) }()
		return ln.Addr().String()
	}
	sm := start(&SocketmapHandler{Resolver: res, Logger: discard()})
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", sm)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	for req, want := range map[string]string{"domains alpha.test": "OK alpha.test", "recipients x@alpha.test": "NOTFOUND "} {
		if _, err := io.WriteString(conn, itoa(len(req))+":"+req+","); err != nil {
			t.Fatal(err)
		}
		got, err := readNetstring(r)
		if err != nil || got != want {
			t.Fatalf("%q → %q %v", req, got, err)
		}
	}

	pol := start(&PolicyHandler{Resolver: res, Logger: discard(), GlobalLimit: 10000})
	pc, err := (&net.Dialer{}).DialContext(ctx, "tcp", pol)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close() }()
	_, _ = io.WriteString(pc, "request=smtpd_access_policy\nprotocol_state=RCPT\ninstance=a\nrecipient=x@small.test\nsize=4000\n\n")
	line, _ := bufio.NewReader(pc).ReadString('\n')
	if !strings.HasPrefix(line, "action=552 5.3.4") {
		t.Fatalf("policy reply = %q", line)
	}
}

func TestGateCountsOutcomes(t *testing.T) {
	api := newAPI()
	st := stats.New(metrics.New())
	res := NewResolver(api, time.Minute, time.Second)
	sm := &SocketmapHandler{Resolver: res, Logger: discard(), Stats: st}
	ctx := context.Background()
	sm.Lookup(ctx, "recipients box@alpha.test")
	sm.Lookup(ctx, "recipients nobody@alpha.test")
	sm.Lookup(ctx, "domains other.test")
	sm.Lookup(ctx, "domains alpha.test")
	sm.Lookup(ctx, "recipients @alpha.test") // catch-all probe: not a recipient check
	api.down = true
	sm.Lookup(ctx, "recipients new@alpha.test")
	api.down = false

	pol := &PolicyHandler{Resolver: res, Logger: discard(), GlobalLimit: 1 << 20, Stats: st}
	pol.decide(ctx, &policyState{}, map[string]string{"instance": "1", "protocol_state": "RCPT", "recipient": "a@small.test", "size": "5000"})

	snap := st.Snapshot()
	for result, want := range map[string]uint64{
		stats.RecipientAccepted: 1, stats.RecipientUnknown: 1, stats.LookupError: 1,
	} {
		if got := snap.Recipients[result].Total; got != want {
			t.Errorf("%s = %d, want %d", result, got, want)
		}
	}
	// Domain-table misses are not recipient rejections (Postfix also looks
	// up sender domains), so they are counted on their own.
	if snap.DomainLookups[stats.DomainNotOurs].Total != 1 || snap.DomainLookups[stats.DomainReceiving].Total != 1 {
		t.Errorf("domain lookups = %+v", snap.DomainLookups)
	}
	if snap.SizeRejections.Total != 1 {
		t.Errorf("size rejections = %d", snap.SizeRejections.Total)
	}
}
