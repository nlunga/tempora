package queuecli

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/mailer/queue"
	"github.com/nlunga/tempora/internal/platform/sqlitedb"
)

func TestQueueCommands(t *testing.T) {
	ctx := context.Background()
	db, err := sqlitedb.Open(ctx, filepath.Join(t.TempDir(), "q.db"), sqlitedb.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(ctx, queue.Migrations()); err != nil {
		t.Fatal(err)
	}
	q := queue.New(db)
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	_, _ = q.Enqueue(ctx, queue.Message{SpoolPath: "a.eml", SizeBytes: 9, SHA256: strings.Repeat("a", 64),
		Recipients: []string{"x@d.test"}, ReceivedAt: now})
	j, _ := q.Claim(ctx, now, time.Minute)
	_ = q.Failed(ctx, j.ID, "invalid message upload", now)

	var out bytes.Buffer
	cli := &CLI{Queue: q, Out: &out, Now: func() time.Time { return now }}
	run := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := cli.Run(ctx, args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out.String()
	}
	if s := run("stats"); !strings.Contains(s, "Failed jobs need attention") {
		t.Fatalf("stats = %q", s)
	}
	if s := run("list", "--state=failed"); !strings.Contains(s, j.ID) || !strings.Contains(s, "invalid message upload") {
		t.Fatalf("list = %q", s)
	}
	if s := run("show", j.ID); !strings.Contains(s, "x@d.test") || !strings.Contains(s, "a.eml") {
		t.Fatalf("show = %q", s)
	}
	if s := run("retry", "--all-failed"); !strings.Contains(s, "Requeued 1") {
		t.Fatalf("retry = %q", s)
	}
	if got, _ := q.Get(ctx, j.ID); got.State != queue.StateQueued {
		t.Fatalf("state after retry = %s", got.State)
	}
	for _, bad := range [][]string{{}, {"nope"}, {"list", "--state=bogus"}, {"retry"}, {"retry", "--all-failed", j.ID}, {"show"}} {
		if err := cli.Run(ctx, bad); !errors.Is(err, ErrUsage) {
			t.Errorf("%v: err = %v, want usage error", bad, err)
		}
	}
}
