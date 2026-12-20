package queue_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/nlunga/tempora/internal/mailer/queue"
	"github.com/nlunga/tempora/internal/platform/sqlitedb"
)

var t0 = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

func open(t *testing.T) (*queue.Queue, *sqlitedb.DB) {
	t.Helper()
	db, err := sqlitedb.Open(context.Background(), filepath.Join(t.TempDir(), "q.db"), sqlitedb.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(context.Background(), queue.Migrations()); err != nil {
		t.Fatal(err)
	}
	return queue.New(db), db
}

func sha(c byte) string { return strings.Repeat(string(c), 64) }

func msg(c byte, rcpts ...string) queue.Message {
	return queue.Message{SpoolPath: string(c) + ".eml", SizeBytes: 10, SHA256: sha(c), Recipients: rcpts, ReceivedAt: t0}
}

func TestEnqueueIsIdempotentPerRecipient(t *testing.T) {
	q, _ := open(t)
	ctx := context.Background()
	if n, err := q.Enqueue(ctx, msg('a', "x@d.test", "y@d.test")); err != nil || n != 2 {
		t.Fatalf("enqueue = %d %v", n, err)
	}
	// Postfix redelivers the same message (it never saw our 250).
	if n, err := q.Enqueue(ctx, msg('a', "x@d.test", "y@d.test")); err != nil || n != 0 {
		t.Fatalf("redelivery queued again: %d %v", n, err)
	}
	if n, _ := q.Pending(ctx); n != 2 {
		t.Fatalf("pending = %d", n)
	}
}

func TestClaimLeaseRetryAndRecovery(t *testing.T) {
	q, _ := open(t)
	ctx := context.Background()
	if _, err := q.Enqueue(ctx, msg('a', "x@d.test")); err != nil {
		t.Fatal(err)
	}
	j, err := q.Claim(ctx, t0, time.Minute)
	if err != nil || j.State != queue.StateProcessing || j.Attempts != 1 {
		t.Fatalf("claim = %+v %v", j, err)
	}
	if _, err := q.Claim(ctx, t0, time.Minute); !errors.Is(err, queue.ErrNotFound) {
		t.Fatalf("claimed job handed out twice: %v", err)
	}
	// Worker crashed: the lease expires and the job comes back.
	if n, _ := q.RecoverExpired(ctx, t0.Add(30*time.Second)); n != 0 {
		t.Fatal("recovered before lease expiry")
	}
	if n, _ := q.RecoverExpired(ctx, t0.Add(2*time.Minute)); n != 1 {
		t.Fatal("expired lease not recovered")
	}
	j, err = q.Claim(ctx, t0.Add(2*time.Minute), time.Minute)
	if err != nil || j.Attempts != 2 {
		t.Fatalf("reclaim = %+v %v", j, err)
	}
	if err := q.Retry(ctx, j.ID, "api down", t0.Add(10*time.Minute), t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Claim(ctx, t0.Add(5*time.Minute), time.Minute); !errors.Is(err, queue.ErrNotFound) {
		t.Fatal("job claimed before its retry time")
	}
	j, err = q.Claim(ctx, t0.Add(10*time.Minute), time.Minute)
	if err != nil || j.LastError != "api down" {
		t.Fatalf("retry claim = %+v %v", j, err)
	}
	if err := q.Delivered(ctx, j.ID, "msg1", t0.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := q.Delivered(ctx, j.ID, "msg1", t0); err == nil {
		t.Fatal("finishing a job that is not processing must fail")
	}
	got, _ := q.Get(ctx, j.ID)
	if got.State != queue.StateDelivered || got.MessageID != "msg1" || got.LastError != "" {
		t.Fatalf("delivered job = %+v", got)
	}
}

func TestConcurrentClaimsNeverShareAJob(t *testing.T) {
	q, _ := open(t)
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		if _, err := q.Enqueue(ctx, msg(byte('a'+i), "x@d.test")); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				j, err := q.Claim(ctx, t0, time.Minute)
				if errors.Is(err, queue.ErrNotFound) {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				seen[j.ID]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != 20 {
		t.Fatalf("claimed %d distinct jobs, want 20", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("job %s claimed %d times", id, n)
		}
	}
}

func TestFailedRequeueStatsAndPurge(t *testing.T) {
	q, _ := open(t)
	ctx := context.Background()
	_, _ = q.Enqueue(ctx, msg('a', "x@d.test", "y@d.test"))
	j1, _ := q.Claim(ctx, t0, time.Minute)
	j2, _ := q.Claim(ctx, t0, time.Minute)
	_ = q.Failed(ctx, j1.ID, "bad", t0)
	_ = q.Dropped(ctx, j2.ID, "gone", t0)

	st, _ := q.Stats(ctx)
	if st.Counts[queue.StateFailed] != 1 || st.Counts[queue.StateDropped] != 1 || st.OldestPending != nil {
		t.Fatalf("stats = %+v", st)
	}
	// The failed job still needs the spool file; the dropped one does not.
	if used, _ := q.SpoolInUse(ctx, "a.eml"); !used {
		t.Fatal("spool of failed job reported unused")
	}
	if _, err := q.Requeue(ctx, t0, j2.ID); err == nil {
		t.Fatal("requeued a dropped job")
	}
	if n, err := q.Requeue(ctx, t0); err != nil || n != 1 {
		t.Fatalf("requeue all failed = %d %v", n, err)
	}
	j, _ := q.Claim(ctx, t0, time.Minute)
	if j.ID != j1.ID || j.Attempts != 1 {
		t.Fatalf("requeued job = %+v", j)
	}
	_ = q.Delivered(ctx, j.ID, "m", t0)

	// Purge: finished jobs older than the cutoff go, with their spool path.
	paths, err := q.PurgeFinished(ctx, t0.Add(time.Second), t0.Add(time.Second))
	if err != nil || len(paths) != 1 || paths[0] != "a.eml" {
		t.Fatalf("purge = %v %v", paths, err)
	}
	if ref, _ := q.SpoolReferenced(ctx, "a.eml"); ref {
		t.Fatal("spool still referenced after purge")
	}
}

func TestListFiltersByState(t *testing.T) {
	q, _ := open(t)
	ctx := context.Background()
	_, _ = q.Enqueue(ctx, msg('a', "x@d.test"))
	_, _ = q.Enqueue(ctx, msg('b', "x@d.test"))
	j, _ := q.Claim(ctx, t0, time.Minute)
	_ = q.Failed(ctx, j.ID, "boom", t0)
	failed, _ := q.List(ctx, queue.StateFailed, 10)
	all, _ := q.List(ctx, "", 10)
	if len(failed) != 1 || failed[0].LastError != "boom" || len(all) != 2 {
		t.Fatalf("failed %+v all %d", failed, len(all))
	}
}

func TestMigrationsRoundTrip(t *testing.T) {
	_, db := open(t)
	p, err := goose.NewProvider(goose.DialectSQLite3, db.W, queue.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := p.DownTo(ctx, 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}
}

func TestRecoverInterruptedIgnoresLeases(t *testing.T) {
	q, _ := open(t)
	ctx := context.Background()
	if _, err := q.Enqueue(ctx, msg('a', "x@d.test", "y@d.test")); err != nil {
		t.Fatal(err)
	}
	// Two jobs claimed with long leases by a process that then died.
	for i := 0; i < 2; i++ {
		if _, err := q.Claim(ctx, t0, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := q.RecoverExpired(ctx, t0.Add(time.Minute)); n != 0 {
		t.Fatal("RecoverExpired must respect live leases")
	}
	if n, err := q.RecoverInterrupted(ctx, t0.Add(time.Minute)); err != nil || n != 2 {
		t.Fatalf("RecoverInterrupted = %d %v, want both jobs", n, err)
	}
	// Both are due immediately, and nothing else was touched.
	for i := 0; i < 2; i++ {
		j, err := q.Claim(ctx, t0.Add(time.Minute), time.Minute)
		if err != nil || j.LastError != "processing interrupted" {
			t.Fatalf("claim after recovery = %+v %v", j, err)
		}
	}
	if n, _ := q.RecoverInterrupted(ctx, t0.Add(time.Minute)); n != 2 {
		t.Fatalf("re-claimed jobs are processing again; recovery should find %d", n)
	}
}

func TestClaimTakesEarliestThenLowestID(t *testing.T) {
	q, _ := open(t)
	ctx := context.Background()
	// Same receive time for all: the order falls to the job ID.
	for c := byte('a'); c <= 'j'; c++ {
		if _, err := q.Enqueue(ctx, msg(c, "x@d.test")); err != nil {
			t.Fatal(err)
		}
	}
	var prev string
	for i := 0; i < 10; i++ {
		j, err := q.Claim(ctx, t0, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if j.ID <= prev {
			t.Fatalf("claim %d: id %s after %s", i, j.ID, prev)
		}
		prev = j.ID
	}
	if _, err := q.Claim(ctx, t0, time.Minute); !errors.Is(err, queue.ErrNotFound) {
		t.Fatalf("drained queue claim = %v", err)
	}
}

// BenchmarkClaimBacklog claims from a queue holding 5,000 due jobs.
func BenchmarkClaimBacklog(b *testing.B) {
	db, err := sqlitedb.Open(context.Background(), filepath.Join(b.TempDir(), "q.db"), sqlitedb.Options{})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(context.Background(), queue.Migrations()); err != nil {
		b.Fatal(err)
	}
	q, ctx := queue.New(db), context.Background()
	const backlog = 5000
	rcpts := make([]string, backlog)
	for i := range rcpts {
		rcpts[i] = fmt.Sprintf("r%d@d.test", i)
	}
	if _, err := q.Enqueue(ctx, msg('a', rcpts...)); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		j, err := q.Claim(ctx, t0, time.Minute)
		if err != nil {
			b.Fatal(err)
		}
		// Put it back so the backlog stays at 5,000.
		b.StopTimer()
		if err := q.Retry(ctx, j.ID, "bench", t0, t0); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}
