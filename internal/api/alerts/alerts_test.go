package alerts

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/monitor"
)

var th = Thresholds{QueueDepth: 100, QueueAge: 10 * time.Minute, DiskFreePercent: 10, ErrorRatePercent: 5,
	SMTPRejectRatio: 80, BackupMaxAge: 36 * time.Hour, AuthFailures: 50}

func healthy(now time.Time) monitor.Overview {
	o := monitor.Overview{GeneratedAt: now, Generation: true,
		Health:  []monitor.CheckResult{{Name: "database", OK: true}},
		Storage: monitor.Storage{TotalBytes: 100, FreeBytes: 50, FreePercent: 50},
		Domains: monitor.Domains{Total: 1, Active: 1, Receiving: 1, Health: map[string]int{"healthy": 1}},
	}
	o.Mailer.Configured, o.Mailer.Reachable, o.Mailer.API.Reachable = true, true, true
	o.Mailer.SMTP.Configured, o.Mailer.SMTP.Checked, o.Mailer.SMTP.Up = true, true, true
	o.Mailer.Queue.Jobs = map[string]int{}
	ok := now.Add(-time.Hour)
	o.Backup.ScheduleEnabled, o.Backup.LastSuccess = true, &ok
	return o
}

func ids(as []Alert) map[string]string {
	out := map[string]string{}
	for _, a := range as {
		out[a.ID] = a.Severity
	}
	return out
}

func TestRules(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	e := New(th, "", slog.New(slog.NewTextHandler(io.Discard, nil))).WithClock(func() time.Time { return now })
	ctx := context.Background()
	if got := e.Evaluate(ctx, healthy(now)); len(got) != 0 {
		t.Fatalf("healthy overview fires %v", got)
	}

	o := healthy(now)
	o.Health[0].OK = false
	o.Mailer.SMTP.Up = false
	o.Mailer.API.Reachable = false
	o.Mailer.Queue.Jobs = map[string]int{"queued": 90, "retry": 20, "failed": 2}
	age := 3600
	o.Mailer.Queue.OldestPending = &age
	o.Mailer.Traffic.Recipients = map[string]monitor.Count{"accepted": {LastHour: 10}, "unknown_recipient": {LastHour: 90}}
	o.Storage.FreePercent = 5
	o.Traffic.RequestsLast5m, o.Traffic.ErrorRatePercent = 100, 20
	o.Traffic.AuthFailures5m = 500
	o.Domains.Receiving = 0
	o.Domains.Health = map[string]int{"failing": 1}
	o.Generation = false
	o.Retention.Error = "boom"
	old := now.Add(-48 * time.Hour)
	o.Backup.LastSuccess = &old

	want := map[string]string{
		"ready.database": Critical, "smtp.down": Critical, "mailer.api_link": Warning, "queue.depth": Warning,
		"queue.age": Warning, "queue.failed": Warning, "smtp.rejections": Warning, "disk.low": Critical,
		"api.errors": Warning, "abuse.auth_failures": Warning, "domains.none_receiving": Critical,
		"domains.failing": Warning, "generation.disabled": Info, "retention.failed": Warning, "backup.stale": Warning,
	}
	got := ids(e.Evaluate(ctx, o))
	for id, sev := range want {
		if got[id] != sev {
			t.Errorf("%s: got %q, want %q", id, got[id], sev)
		}
	}
	if len(got) != len(want) {
		t.Errorf("unexpected alerts: %v", got)
	}
	if first := e.Active()[0]; first.Severity != Critical {
		t.Errorf("not sorted by severity: %v", first)
	}

	// Mailer unreachable hides the mailer-derived rules.
	o2 := healthy(now)
	o2.Mailer = monitor.MailerStatus{Configured: true, Error: "connection refused"}
	got = ids(e.Evaluate(ctx, o2))
	if len(got) != 1 || got["mailer.unreachable"] != Critical {
		t.Errorf("unreachable: %v", got)
	}
	// A backup failure is reported instead of staleness.
	o3 := healthy(now)
	o3.Backup.LastAttempt, o3.Backup.LastError = &now, "disk full"
	if got := ids(e.Evaluate(ctx, o3)); got["backup.failed"] != Warning || len(got) != 1 {
		t.Errorf("backup failure: %v", got)
	}
}

func TestTransitionsAndWebhook(t *testing.T) {
	var mu sync.Mutex
	var posts []map[string]any
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		posts = append(posts, body)
		mu.Unlock()
	}))
	defer hook.Close()
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	e := New(th, hook.URL, slog.New(slog.NewTextHandler(io.Discard, nil))).WithClock(func() time.Time { return now })
	ctx := context.Background()

	o := healthy(now)
	o.Storage.FreePercent = 5
	e.Evaluate(ctx, o)
	now = now.Add(time.Minute)
	o.Storage.FreePercent = 4 // still firing: no new transition
	e.Evaluate(ctx, o)
	if a := e.Active(); len(a) != 1 || a[0].Since.Equal(now) || a[0].Summary != "Only 4.0% of the data volume is free (threshold 10%)." {
		t.Fatalf("active = %+v", a)
	}
	now = now.Add(time.Minute)
	e.Evaluate(ctx, healthy(now))

	recent := e.Recent(10)
	if len(recent) != 2 || recent[0].Status != "resolved" || recent[1].Status != "firing" {
		t.Fatalf("recent = %+v", recent)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(posts) != 2 || posts[0]["status"] != "firing" || posts[1]["status"] != "resolved" || posts[0]["source"] != "tempora" {
		t.Fatalf("webhook posts = %v", posts)
	}
}
