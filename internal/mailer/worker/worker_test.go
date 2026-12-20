package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/mailer/apiclient"
	"github.com/nlunga/tempora/internal/mailer/parse"
	"github.com/nlunga/tempora/internal/mailer/queue"
	"github.com/nlunga/tempora/internal/mailer/spool"
	"github.com/nlunga/tempora/internal/platform/sqlitedb"
)

type fakeIngest struct {
	err   error
	calls []contract.IngestMessage
	files [][]string
}

func (f *fakeIngest) Ingest(_ context.Context, m contract.IngestMessage, files []string) (contract.IngestResult, error) {
	f.calls = append(f.calls, m)
	var contents []string
	for _, p := range files {
		b, _ := os.ReadFile(p)
		contents = append(contents, string(b))
	}
	f.files = append(f.files, contents)
	if f.err != nil {
		return contract.IngestResult{}, f.err
	}
	return contract.IngestResult{ID: "stored-1"}, nil
}

type env struct {
	pool  *Pool
	q     *queue.Queue
	sp    *spool.Spool
	api   *fakeIngest
	now   time.Time
	spDir string
}

const rawMessage = "From: Sender <s@example.org>\r\nSubject: Hello\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
	"--b\r\nContent-Type: text/plain\r\n\r\nBody text\r\n--b\r\nContent-Disposition: attachment; filename=a.txt\r\n\r\nfile data\r\n--b--\r\n"

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	db, err := sqlitedb.Open(context.Background(), filepath.Join(dir, "q.db"), sqlitedb.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(context.Background(), queue.Migrations()); err != nil {
		t.Fatal(err)
	}
	sp, _ := spool.New(filepath.Join(dir, "spool"))
	e := &env{q: queue.New(db), sp: sp, api: &fakeIngest{}, now: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC), spDir: filepath.Join(dir, "spool")}
	e.pool = New(Config{Workers: 1, Lease: time.Minute, MaxAttempts: 3, BaseBackoff: 30 * time.Second,
		MaxBackoff: 10 * time.Minute, PollInterval: time.Second, UploadTimeout: time.Minute},
		e.q, sp, e.api, parse.DefaultLimits(1<<20, 10), filepath.Join(dir, "work"),
		slog.New(slog.NewTextHandler(io.Discard, nil))).WithClock(func() time.Time { return e.now })
	return e
}

func (e *env) enqueue(t *testing.T, raw string, rcpts ...string) spool.Entry {
	t.Helper()
	ent, err := e.sp.Write(strings.NewReader(raw), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.Enqueue(context.Background(), queue.Message{SpoolPath: ent.Name, SizeBytes: ent.Size,
		SHA256: ent.SHA256, Recipients: rcpts, ReceivedAt: e.now}); err != nil {
		t.Fatal(err)
	}
	return ent
}

func (e *env) only(t *testing.T) queue.Job {
	t.Helper()
	jobs, err := e.q.List(context.Background(), "", 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs = %+v %v", jobs, err)
	}
	return jobs[0]
}

func exists(dir, name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }

func TestDeliverParsesAndCleansUp(t *testing.T) {
	e := newEnv(t)
	ent := e.enqueue(t, rawMessage, "box@alpha.test")
	if worked, err := e.pool.ProcessOne(context.Background()); !worked || err != nil {
		t.Fatalf("process = %v %v", worked, err)
	}
	if len(e.api.calls) != 1 {
		t.Fatalf("ingest calls = %d", len(e.api.calls))
	}
	m := e.api.calls[0]
	if m.IngestKey != ent.SHA256 || m.Recipient != "box@alpha.test" || m.Subject != "Hello" ||
		m.FromName != "Sender" || !m.ReceivedAt.Equal(e.now) || len(m.Attachments) != 1 {
		t.Fatalf("ingested = %+v", m)
	}
	if e.api.files[0][0] != "file data" {
		t.Fatalf("attachment content = %q", e.api.files[0][0])
	}
	if j := e.only(t); j.State != queue.StateDelivered || j.MessageID != "stored-1" {
		t.Fatalf("job = %+v", j)
	}
	if exists(e.spDir, ent.Name) {
		t.Fatal("spool file kept after delivery")
	}
	if entries, _ := os.ReadDir(filepath.Join(filepath.Dir(e.spDir), "work")); len(entries) != 0 {
		t.Fatalf("work files left behind: %v", entries)
	}
}

func TestSharedSpoolKeptUntilAllRecipientsDone(t *testing.T) {
	e := newEnv(t)
	ent := e.enqueue(t, rawMessage, "a@alpha.test", "b@alpha.test")
	_, _ = e.pool.ProcessOne(context.Background())
	if !exists(e.spDir, ent.Name) {
		t.Fatal("spool removed while another recipient still needs it")
	}
	_, _ = e.pool.ProcessOne(context.Background())
	if exists(e.spDir, ent.Name) {
		t.Fatal("spool not removed after last recipient")
	}
}

func TestOutcomes(t *testing.T) {
	cases := map[string]struct {
		err   error
		state string
		spool bool // spool file kept
	}{
		"mailbox gone → dropped":   {&apiclient.StatusError{Status: 422, Code: contract.CodeMailboxInactive}, queue.StateDropped, false},
		"API down → retry":         {errors.New("dial tcp: connection refused"), queue.StateRetry, true},
		"server error → retry":     {&apiclient.StatusError{Status: 503}, queue.StateRetry, true},
		"rate limited → retry":     {&apiclient.StatusError{Status: 429}, queue.StateRetry, true},
		"bad token → retry":        {&apiclient.StatusError{Status: 401}, queue.StateRetry, true},
		"invalid message → failed": {&apiclient.StatusError{Status: 400, Code: contract.CodeInvalidMessage}, queue.StateFailed, true},
		"too large → failed":       {&apiclient.StatusError{Status: 413, Code: contract.CodeTooLarge}, queue.StateFailed, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.api.err = c.err
			ent := e.enqueue(t, rawMessage, "box@alpha.test")
			if _, err := e.pool.ProcessOne(context.Background()); err != nil {
				t.Fatal(err)
			}
			j := e.only(t)
			if j.State != c.state {
				t.Fatalf("state = %s (%s)", j.State, j.LastError)
			}
			if exists(e.spDir, ent.Name) != c.spool {
				t.Fatalf("spool kept = %v, want %v", !c.spool, c.spool)
			}
		})
	}
}

func TestBackoffAndGiveUp(t *testing.T) {
	e := newEnv(t)
	e.api.err = &apiclient.StatusError{Status: 502}
	e.enqueue(t, rawMessage, "box@alpha.test")
	ctx := context.Background()
	wantDelays := []time.Duration{30 * time.Second, time.Minute}
	for i, d := range wantDelays {
		if worked, _ := e.pool.ProcessOne(ctx); !worked {
			t.Fatalf("attempt %d not processed", i+1)
		}
		j := e.only(t)
		if j.State != queue.StateRetry || !j.NextAttempt.Equal(e.now.Add(d)) {
			t.Fatalf("attempt %d: state %s next %v, want +%v", i+1, j.State, j.NextAttempt, d)
		}
		if worked, _ := e.pool.ProcessOne(ctx); worked {
			t.Fatal("job retried before its backoff elapsed")
		}
		e.now = j.NextAttempt
	}
	_, _ = e.pool.ProcessOne(ctx) // third attempt = MaxAttempts
	if j := e.only(t); j.State != queue.StateFailed || !strings.Contains(j.LastError, "giving up after 3 attempts") {
		t.Fatalf("after max attempts: %+v", j)
	}
	// Operator recovery: requeue, API healthy again, delivered.
	e.api.err = nil
	if n, err := e.q.Requeue(ctx, e.now); err != nil || n != 1 {
		t.Fatalf("requeue = %d %v", n, err)
	}
	_, _ = e.pool.ProcessOne(ctx)
	if j := e.only(t); j.State != queue.StateDelivered {
		t.Fatalf("after recovery: %+v", j)
	}
}

func TestBackoffIsCapped(t *testing.T) {
	p := &Pool{cfg: Config{BaseBackoff: 30 * time.Second, MaxBackoff: time.Hour}}
	if got := p.backoff(50); got != time.Hour {
		t.Fatalf("backoff(50) = %v", got)
	}
}

func TestMissingSpoolFails(t *testing.T) {
	e := newEnv(t)
	ent := e.enqueue(t, rawMessage, "box@alpha.test")
	_ = e.sp.Remove(ent.Name)
	_, _ = e.pool.ProcessOne(context.Background())
	if j := e.only(t); j.State != queue.StateFailed || !strings.Contains(j.LastError, "spool file missing") {
		t.Fatalf("job = %+v", j)
	}
}

// TestRunRecoversInterruptedJobsAndWakesOnNotify runs the real worker loop:
// a job claimed by a process that crashed is recovered as soon as the pool
// starts, even though its lease has not expired, and delivered; a job enqueued later is picked up on
// Notify without waiting for the poll interval.
func TestRunRecoversInterruptedJobsAndWakesOnNotify(t *testing.T) {
	e := newEnv(t)
	e.pool.cfg.PollInterval = time.Hour // only Notify or recovery can drive work
	ctx := context.Background()
	e.enqueue(t, rawMessage, "first@alpha.test")
	// Simulate the crash: the job is claimed, then its owner disappears.
	// Its lease is still valid; a restarted pool must not wait for it.
	if _, err := e.q.Claim(ctx, e.now, time.Hour); err != nil {
		t.Fatal(err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { e.pool.Run(runCtx); close(done) }()
	waitDelivered := func(n int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			jobs, err := e.q.List(ctx, queue.StateDelivered, 10)
			if err == nil && len(jobs) == n {
				return
			}
			if time.Now().After(deadline) {
				all, _ := e.q.List(ctx, "", 10)
				t.Fatalf("delivered %d jobs, want %d; jobs: %+v", len(jobs), n, all)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitDelivered(1)

	e.enqueue(t, strings.Replace(rawMessage, "Hello", "Second", 1), "second@alpha.test")
	e.pool.Notify()
	waitDelivered(2)

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancellation")
	}
	if len(e.api.calls) != 2 || e.api.calls[0].Recipient != "first@alpha.test" || e.api.calls[1].Subject != "Second" {
		t.Fatalf("ingested = %+v", e.api.calls)
	}
}
