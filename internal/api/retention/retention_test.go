package retention_test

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

	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/attachments"
	"github.com/nlunga/tempora/internal/api/ingest"
	"github.com/nlunga/tempora/internal/api/mailbox"
	"github.com/nlunga/tempora/internal/api/retention"
	"github.com/nlunga/tempora/internal/contract"
)

func TestSweepExpiresInBatchesAndPurgesTombstones(t *testing.T) {
	ctx := context.Background()
	env := apitest.New(t)
	var tokens []string
	var boxes []mailbox.Mailbox
	for i := 0; i < 7; i++ {
		m, tok := env.CreateMailbox(t)
		env.AddMessage(t, m.ID, "msg")
		boxes, tokens = append(boxes, m), append(tokens, tok)
	}
	w := retention.NewWorker(env.Store, retention.Config{
		Interval: time.Minute, TombstoneRetention: 24 * time.Hour, BatchSize: 3,
	}, slog.New(slog.NewTextHandler(io.Discard, nil))).WithClock(env.Clock.Now)

	if r, err := w.Sweep(ctx); err != nil || r.Expired != 0 {
		t.Fatalf("nothing due yet: %+v %v", r, err)
	}
	env.Clock.Advance(2 * time.Hour)
	r, err := w.Sweep(ctx)
	if err != nil || r.Expired != 7 || r.Purged != 0 {
		t.Fatalf("sweep = %+v, %v", r, err)
	}
	for i, m := range boxes {
		if _, err := env.Mailboxes.Authorize(ctx, m.ID, tokens[i]); !errors.Is(err, mailbox.ErrExpired) {
			t.Fatalf("expired mailbox %d: %v", i, err)
		}
	}
	env.Clock.Advance(24*time.Hour + time.Second)
	r, err = w.Sweep(ctx)
	if err != nil || r.Purged != 7 {
		t.Fatalf("purge sweep = %+v, %v", r, err)
	}
	for i, m := range boxes {
		if _, err := env.Mailboxes.Authorize(ctx, m.ID, tokens[i]); !errors.Is(err, mailbox.ErrNotFound) {
			t.Fatalf("purged mailbox %d: %v", i, err)
		}
	}
}

// TestExpiredMailboxAttachmentsAreRemoved follows attachment files through
// the whole lifecycle: stored with a message, orphaned when the mailbox
// expires (its messages are deleted immediately), then removed by the
// orphan sweep.
func TestExpiredMailboxAttachmentsAreRemoved(t *testing.T) {
	ctx := context.Background()
	env := apitest.New(t)
	dir := t.TempDir()
	files, err := attachments.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := env.CreateMailbox(t)
	svc := ingest.New(env.Store, files, ingest.Limits{MaxMessageBytes: 1 << 20, MaxAttachmentBytes: 1 << 20,
		MaxAttachments: 5, MaxTextBytes: 1 << 20, MaxHTMLBytes: 1 << 20}).WithClock(env.Clock.Now)
	d, _, err := svc.Begin(ctx, contract.IngestMessage{IngestKey: strings.Repeat("a", 64), Recipient: m.Address,
		ReceivedAt: env.Clock.Now(), Attachments: []contract.IngestAttachment{{Filename: "a.txt", SizeBytes: 5}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.AddAttachment(strings.NewReader("hello")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	d.Close()
	countFiles := func() int {
		n := 0
		_ = filepath.WalkDir(dir, func(_ string, e os.DirEntry, _ error) error {
			if e != nil && !e.IsDir() {
				n++
			}
			return nil
		})
		return n
	}
	// File mtimes are real time; the sweep's "now" must be ahead of them.
	realNow := func() time.Time { return time.Now().Add(time.Hour) }
	w := retention.NewWorker(env.Store, retention.Config{
		Interval: time.Minute, TombstoneRetention: time.Hour, BatchSize: 10, OrphanInterval: time.Nanosecond,
		OrphanSweep: func(ctx context.Context, _ time.Time) (int, error) {
			return files.SweepOrphans(ctx, 10*time.Minute, realNow(), env.Store.AttachmentExists)
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil))).WithClock(env.Clock.Now)

	if r, err := w.Sweep(ctx); err != nil || r.OrphanFiles != 0 || countFiles() != 1 {
		t.Fatalf("referenced file swept: %+v %v (files %d)", r, err, countFiles())
	}
	env.Clock.Advance(2 * time.Hour) // expire: messages and attachment rows deleted
	r, err := w.Sweep(ctx)
	if err != nil || r.Expired != 1 || r.OrphanFiles != 1 || countFiles() != 0 {
		t.Fatalf("after expiry: %+v %v (files %d)", r, err, countFiles())
	}
}

// fakeStore counts calls and can fail, to test the worker loop on its own.
type fakeStore struct {
	expire  []int // results returned by successive ExpireMailboxes calls
	calls   int
	failErr error
}

func (f *fakeStore) ExpireMailboxes(context.Context, time.Time, int) (int, error) {
	f.calls++
	if f.failErr != nil {
		return 0, f.failErr
	}
	if len(f.expire) == 0 {
		return 0, nil
	}
	n := f.expire[0]
	f.expire = f.expire[1:]
	return n, nil
}

func (f *fakeStore) PurgeTombstones(context.Context, time.Time, int) (int, error) { return 0, nil }

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestRunRecordsStatusAndTotals(t *testing.T) {
	st := &fakeStore{expire: []int{2, 0, 3}}
	orphanRuns := 0
	w := retention.NewWorker(st, retention.Config{
		Interval: 10 * time.Millisecond, BatchSize: 100, OrphanInterval: time.Hour,
		OrphanSweep: func(context.Context, time.Time) (int, error) { orphanRuns++; return 1, nil },
	}, discard())
	if (w.Last() != retention.Status{}) {
		t.Fatal("status before the first sweep must be zero")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for w.Last().TotalExpired < 5 {
		if time.Now().After(deadline) {
			t.Fatalf("status = %+v, want 5 expired in total", w.Last())
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	s := w.Last()
	if s.At.IsZero() || s.Error != "" || s.TotalOrphans != 1 {
		t.Fatalf("status = %+v", s)
	}
	// The orphan sweep walks the attachment directory, so it is throttled to
	// once per OrphanInterval however often the worker runs.
	if orphanRuns != 1 {
		t.Fatalf("orphan sweep ran %d times, want 1 per OrphanInterval", orphanRuns)
	}
}

func TestRunRecordsFailures(t *testing.T) {
	st := &fakeStore{failErr: errors.New("database is locked")}
	w := retention.NewWorker(st, retention.Config{Interval: time.Hour}, discard())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for w.Last().Error == "" {
		if time.Now().After(deadline) {
			t.Fatal("failed sweep was not recorded")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if got := w.Last().Error; got != "database is locked" {
		t.Fatalf("error = %q", got)
	}
}
