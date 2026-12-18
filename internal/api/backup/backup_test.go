package backup_test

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
	"github.com/nlunga/tempora/internal/api/audit"
	"github.com/nlunga/tempora/internal/api/backup"
)

type failingDB struct{ backup.Database }

func (failingDB) BackupTo(context.Context, string) error { return errors.New("disk on fire") }

func newSvc(t *testing.T, db backup.Database, interval time.Duration) (*backup.Service, *apitest.Env, string) {
	t.Helper()
	env := apitest.New(t)
	dir := filepath.Join(t.TempDir(), "backups")
	if db == nil {
		db = env.DB
	}
	svc := backup.New(db, env.Store, audit.New(env.Store), backup.Config{Dir: dir, Interval: interval, Keep: 2},
		slog.New(slog.NewTextHandler(io.Discard, nil))).WithClock(env.Clock.Now)
	return svc, env, dir
}

func TestBackupRotationAndStatus(t *testing.T) {
	svc, env, dir := newSvc(t, nil, 24*time.Hour)
	ctx := context.Background()
	if due, _ := svc.Due(ctx); !due {
		t.Fatal("never-backed-up database not due")
	}
	env.CreateMailbox(t)
	for range 3 {
		st, err := svc.Run(ctx, "scheduler")
		if err != nil {
			t.Fatal(err)
		}
		if st.LastSuccess == nil || st.LastError != "" || st.LastSizeBytes == 0 || !strings.HasPrefix(st.LastFile, "tempora-") {
			t.Fatalf("status = %+v", st)
		}
		env.Clock.Advance(time.Hour)
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 2 {
		t.Fatalf("kept %d files, want 2", len(files))
	}
	st, _ := svc.Status(ctx)
	if st.Files != 2 || !st.ScheduleEnabled || st.Keep != 2 {
		t.Fatalf("status = %+v", st)
	}
	if due, _ := svc.Due(ctx); due {
		t.Fatal("due right after a backup")
	}
	env.Clock.Advance(24 * time.Hour)
	if due, _ := svc.Due(ctx); !due {
		t.Fatal("not due after the interval")
	}
	// Scheduled runs are not audited; manual runs are.
	if _, err := svc.Run(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	evs, _ := audit.New(env.Store).Recent(ctx, 10)
	if len(evs) != 1 || evs[0].Action != "backup.run" || evs[0].Actor != "alice" {
		t.Fatalf("audit = %+v", evs)
	}
}

func TestBackupFailureIsRecorded(t *testing.T) {
	_, env, dir := newSvc(t, nil, 24*time.Hour)
	svc := backup.New(failingDB{env.DB}, env.Store, audit.New(env.Store), backup.Config{Dir: dir, Interval: 24 * time.Hour, Keep: 2},
		slog.New(slog.NewTextHandler(io.Discard, nil))).WithClock(env.Clock.Now)
	ctx := context.Background()
	st, err := svc.Run(ctx, "scheduler")
	if err == nil || !strings.Contains(st.LastError, "disk on fire") || st.LastSuccess != nil {
		t.Fatalf("status = %+v, err = %v", st, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("partial file left behind: %v", entries)
	}
	// A failure is retried within the hour, not after a full interval.
	if due, _ := svc.Due(ctx); due {
		t.Fatal("retry immediately")
	}
	env.Clock.Advance(time.Hour)
	if due, _ := svc.Due(ctx); !due {
		t.Fatal("failed backup not retried")
	}
}

func TestScheduleDisabled(t *testing.T) {
	svc, _, _ := newSvc(t, nil, 0)
	if due, _ := svc.Due(context.Background()); due {
		t.Fatal("disabled schedule is due")
	}
}
