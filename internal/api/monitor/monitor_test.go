package monitor_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/monitor"
	"github.com/nlunga/tempora/internal/api/retention"
	"github.com/nlunga/tempora/internal/api/store/sqlite"
	"github.com/nlunga/tempora/internal/platform/sqlitedb"
	"github.com/nlunga/tempora/internal/platform/svcauth"
)

type check struct {
	name string
	err  error
}

func (c check) Name() string                { return c.name }
func (c check) Check(context.Context) error { return c.err }

var token = strings.Repeat("t", 40)

func TestOverview(t *testing.T) {
	env := apitest.New(t, "alpha.test", "beta.test")
	ctx := context.Background()
	m, _ := env.CreateMailbox(t)
	env.AddMessage(t, m.ID, "hello")

	mailer := httptest.NewServer(svcauth.Require(token, slog.New(slog.NewTextHandler(io.Discard, nil)), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"service":"tempora-mailer","version":"v1","api":{"reachable":true,"last_error":""},
			"queue":{"jobs":{"queued":3,"retry":1,"failed":2},"oldest_pending_age_seconds":42,"recent_failures":[]},
			"smtp":{"configured":true,"checked":true,"up":true,"last_error":""},
			"traffic":{"recipient_checks":{"accepted":{"total":5,"last_hour":2}}},"logs":[]}}`))
	})))
	defer mailer.Close()

	admin := domain.NewAdmin(env.Domains, nil)
	mon := monitor.New(monitor.Sources{
		Version: "test",
		Checks:  []monitor.Checker{check{"database", nil}, check{"migrations", errors.New("2 pending")}},
		Counts:  env.Store.OperationalCounts,
		DB:      env.DB,
		Schema: func(ctx context.Context) (sqlitedb.MigrationStatus, error) {
			return env.DB.Status(ctx, sqlite.Migrations())
		},
		DataDir:   t.TempDir(),
		Retention: func() retention.Status { return retention.Status{TotalExpired: 4} },
		Mailer:    monitor.NewMailerClient(mailer.URL, token),
		Traffic:   func() monitor.Traffic { return monitor.Traffic{RequestsLast5m: 9} },
		Streams:   func() int { return 2 },
		Domains:   admin.List,
		Generation: func(context.Context) (bool, error) {
			return false, nil
		},
		Now: env.Clock.Now,
	})
	o := mon.Overview(ctx)
	if len(o.Errors) != 0 {
		t.Fatalf("errors: %v", o.Errors)
	}
	if o.Health[1].OK || o.Health[1].Error != "2 pending" || !o.Health[0].OK {
		t.Errorf("health = %+v", o.Health)
	}
	if o.Volume.ActiveMailboxes != 1 || o.Volume.Messages != 1 || o.Volume.MessagesLastHour != 1 || o.Volume.MailboxesLastHour != 1 {
		t.Errorf("volume = %+v", o.Volume)
	}
	if o.Database.SizeBytes == 0 || o.Database.SchemaVersion == 0 || o.Database.SchemaVersion != o.Database.LatestVersion {
		t.Errorf("database = %+v", o.Database)
	}
	if o.Storage.TotalBytes == 0 || o.Storage.Error != "" {
		t.Errorf("storage = %+v", o.Storage)
	}
	if !o.Mailer.Reachable || o.Mailer.QueueDepth() != 4 || *o.Mailer.Queue.OldestPending != 42 ||
		o.Mailer.Traffic.Recipients["accepted"].LastHour != 2 || !o.Mailer.SMTP.Up {
		t.Errorf("mailer = %+v", o.Mailer)
	}
	if o.Domains.Total != 2 || o.Domains.Receiving != 2 || o.Generation || o.LiveStreams != 2 ||
		o.Traffic.RequestsLast5m != 9 || o.Retention.TotalExpired != 4 {
		t.Errorf("overview = %+v", o)
	}

	// An unreachable or misconfigured mailer is reported, not fatal.
	bad := monitor.NewMailerClient(mailer.URL, strings.Repeat("x", 40)).Status(ctx)
	if bad.Reachable || !strings.Contains(bad.Error, "401") {
		t.Errorf("bad token: %+v", bad)
	}
	mailer.Close()
	if down := monitor.NewMailerClient(mailer.URL, token).Status(ctx); down.Reachable || down.Error == "" || !down.Configured {
		t.Errorf("down: %+v", down)
	}
}
