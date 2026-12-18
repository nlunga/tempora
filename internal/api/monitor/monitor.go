// Package monitor assembles the operational overview shown in the admin
// console and evaluated by alert rules: readiness, volume, database,
// storage, retention, mailer, API traffic, domains and backups.
//
// It reads counts, sizes and statuses only. Message content, addresses,
// credentials and client IPs never appear in an overview.
package monitor

import (
	"context"
	"database/sql"
	"time"

	"github.com/nlunga/tempora/internal/api/backup"
	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/retention"
	"github.com/nlunga/tempora/internal/platform/diskusage"
	"github.com/nlunga/tempora/internal/platform/sqlitedb"
)

// Count is a total since start and the count in the last hour.
type Count struct {
	Total    uint64 `json:"total"`
	LastHour uint64 `json:"last_hour"`
}

// Traffic summarises public API traffic (produced by httpapi.Metrics).
type Traffic struct {
	Requests         map[string]Count `json:"requests"`
	RequestsLast5m   uint64           `json:"requests_last_5m"`
	ErrorRatePercent float64          `json:"error_rate_percent"` // 5xx share of the last 5 minutes
	LatencyP50Ms     *float64         `json:"latency_p50_ms"`
	LatencyP95Ms     *float64         `json:"latency_p95_ms"`
	RateLimited      map[string]Count `json:"rate_limited"`
	AuthFailures     Count            `json:"mailbox_auth_failures"`
	AuthFailures5m   uint64           `json:"mailbox_auth_failures_last_5m"`
	MailboxesCreated Count            `json:"mailboxes_created"`
	InternalErrors   Count            `json:"internal_errors"`
	AdminLogins      map[string]Count `json:"admin_logins"`
}

// Counts are volume figures from the database.
type Counts struct {
	ActiveMailboxes   int   `json:"active_mailboxes"`
	MailboxesLastHour int   `json:"mailboxes_created_last_hour"`
	Messages          int   `json:"messages"`
	MessagesLastHour  int   `json:"messages_received_last_hour"`
	MessageBytes      int64 `json:"message_bytes"`
	Attachments       int   `json:"attachments"`
	AttachmentBytes   int64 `json:"attachment_bytes"`
}

// CheckResult is one readiness check.
type CheckResult struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Pool summarises a connection pool. WaitCount growing means requests
// queued for a connection: for the single writer this is lock contention.
type Pool struct {
	Open        int   `json:"open"`
	InUse       int   `json:"in_use"`
	WaitCount   int64 `json:"wait_count"`
	WaitTotalMs int64 `json:"wait_total_ms"`
}

// Database describes the core database.
type Database struct {
	SizeBytes        int64  `json:"size_bytes"`
	SchemaVersion    int64  `json:"schema_version"`
	LatestVersion    int64  `json:"latest_version"`
	PendingMigration int    `json:"pending_migrations"`
	Writer           Pool   `json:"writer"`
	Readers          Pool   `json:"readers"`
	Error            string `json:"error,omitempty"`
}

// Storage describes the data volume.
type Storage struct {
	TotalBytes  uint64  `json:"total_bytes"`
	FreeBytes   uint64  `json:"free_bytes"`
	FreePercent float64 `json:"free_percent"`
	Error       string  `json:"error,omitempty"`
}

// Domains summarises receiving domains.
type Domains struct {
	Total     int            `json:"total"`
	Active    int            `json:"active"`
	Receiving int            `json:"receiving"` // active and accepting mail
	Health    map[string]int `json:"health"`
}

// Overview is the full operational snapshot.
type Overview struct {
	GeneratedAt time.Time        `json:"generated_at"`
	Version     string           `json:"version"`
	Health      []CheckResult    `json:"health"`
	Generation  bool             `json:"generation_enabled"`
	Volume      Counts           `json:"volume"`
	Database    Database         `json:"database"`
	Storage     Storage          `json:"storage"`
	Retention   retention.Status `json:"retention"`
	Mailer      MailerStatus     `json:"mailer"`
	Traffic     Traffic          `json:"traffic"`
	LiveStreams int              `json:"live_streams"`
	Domains     Domains          `json:"domains"`
	Backup      backup.Status    `json:"backup"`
	Errors      []string         `json:"errors,omitempty"` // sections that could not be read
}

// Checker is a readiness check (the same checks as GET /api/v1/ready).
type Checker interface {
	Name() string
	Check(ctx context.Context) error
}

// Sources are the collaborators the monitor reads. Optional fields may
// be nil.
type Sources struct {
	Version    string
	Checks     []Checker
	Counts     func(ctx context.Context, now time.Time) (Counts, error)
	DB         *sqlitedb.DB
	Schema     func(ctx context.Context) (sqlitedb.MigrationStatus, error)
	DataDir    string
	Retention  func() retention.Status
	Mailer     *MailerClient
	Traffic    func() Traffic
	Streams    func() int
	Domains    func(ctx context.Context) ([]domain.Overview, error)
	Backup     func(ctx context.Context) (backup.Status, error)
	Generation func(ctx context.Context) (bool, error)
	Now        func() time.Time
}

// Monitor builds overviews.
type Monitor struct{ src Sources }

// New returns a monitor.
func New(src Sources) *Monitor {
	if src.Now == nil {
		src.Now = time.Now
	}
	return &Monitor{src: src}
}

func pool(s sql.DBStats) Pool {
	return Pool{Open: s.OpenConnections, InUse: s.InUse, WaitCount: s.WaitCount, WaitTotalMs: s.WaitDuration.Milliseconds()}
}

// Overview gathers a snapshot. Sections that fail are reported in Errors
// and left empty rather than failing the whole overview.
func (m *Monitor) Overview(ctx context.Context) Overview {
	s := m.src
	o := Overview{GeneratedAt: s.Now().UTC(), Version: s.Version, Health: []CheckResult{}, Generation: true}
	fail := func(section string, err error) { o.Errors = append(o.Errors, section+": "+err.Error()) }

	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	for _, c := range s.Checks {
		r := CheckResult{Name: c.Name(), OK: true}
		if err := c.Check(cctx); err != nil {
			r.OK, r.Error = false, err.Error()
		}
		o.Health = append(o.Health, r)
	}
	cancel()

	if s.Generation != nil {
		on, err := s.Generation(ctx)
		if err != nil {
			fail("settings", err)
		}
		o.Generation = on
	}
	if s.Counts != nil {
		c, err := s.Counts(ctx, s.Now())
		if err != nil {
			fail("volume", err)
		}
		o.Volume = c
	}
	if s.DB != nil {
		if size, err := s.DB.SizeBytes(); err != nil {
			o.Database.Error = err.Error()
		} else {
			o.Database.SizeBytes = size
		}
		o.Database.Writer, o.Database.Readers = pool(s.DB.W.Stats()), pool(s.DB.R.Stats())
	}
	if s.Schema != nil {
		if st, err := s.Schema(ctx); err != nil {
			o.Database.Error = err.Error()
		} else {
			o.Database.SchemaVersion, o.Database.LatestVersion, o.Database.PendingMigration = st.Current, st.Latest, st.Pending
		}
	}
	if s.DataDir != "" {
		if u, err := diskusage.Of(s.DataDir); err != nil {
			o.Storage.Error = err.Error()
		} else {
			o.Storage = Storage{TotalBytes: u.TotalBytes, FreeBytes: u.FreeBytes, FreePercent: u.FreePercent()}
		}
	}
	if s.Retention != nil {
		o.Retention = s.Retention()
	}
	if s.Mailer != nil {
		o.Mailer = s.Mailer.Status(ctx)
	}
	if s.Traffic != nil {
		o.Traffic = s.Traffic()
	}
	if s.Streams != nil {
		o.LiveStreams = s.Streams()
	}
	if s.Domains != nil {
		ds, err := s.Domains(ctx)
		if err != nil {
			fail("domains", err)
		}
		o.Domains.Health = map[string]int{}
		for _, d := range ds {
			o.Domains.Total++
			o.Domains.Health[d.HealthStatus]++
			if d.Status == domain.StatusActive {
				o.Domains.Active++
				if d.AcceptsMail {
					o.Domains.Receiving++
				}
			}
		}
	}
	if s.Backup != nil {
		b, err := s.Backup(ctx)
		if err != nil {
			fail("backup", err)
		}
		o.Backup = b
	}
	return o
}
