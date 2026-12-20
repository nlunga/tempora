package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/nlunga/tempora/internal/platform/logring"
	"github.com/nlunga/tempora/internal/platform/svcauth"
)

// MailerStatus is the mailer's status endpoint response, plus whether it
// could be reached at all.
type MailerStatus struct {
	Configured bool   `json:"configured"`
	Reachable  bool   `json:"reachable"`
	Error      string `json:"error,omitempty"`
	Version    string `json:"version,omitempty"`
	API        struct {
		Reachable bool   `json:"reachable"`
		LastError string `json:"last_error"`
	} `json:"api"`
	Queue struct {
		Jobs           map[string]int `json:"jobs"`
		OldestPending  *int           `json:"oldest_pending_age_seconds,omitempty"`
		RecentFailures []struct {
			JobID     string `json:"job_id"`
			State     string `json:"state"`
			Attempts  int    `json:"attempts"`
			LastError string `json:"last_error"`
			UpdatedAt string `json:"updated_at"`
		} `json:"recent_failures"`
	} `json:"queue"`
	SMTP struct {
		Configured bool   `json:"configured"`
		Checked    bool   `json:"checked"`
		Up         bool   `json:"up"`
		LastError  string `json:"last_error"`
		CheckedAt  string `json:"checked_at,omitempty"`
		GreetingMs *int64 `json:"greeting_ms,omitempty"`
	} `json:"smtp"`
	Traffic struct {
		Recipients     map[string]Count `json:"recipient_checks"`
		DomainLookups  map[string]Count `json:"domain_lookups"`
		LMTP           map[string]Count `json:"lmtp"`
		Deliveries     map[string]Count `json:"deliveries"`
		SizeRejections Count            `json:"size_rejections"`
		LatencyP50     *float64         `json:"delivery_latency_p50_seconds"`
		LatencyP95     *float64         `json:"delivery_latency_p95_seconds"`
	} `json:"traffic"`
	Logs []logring.Record `json:"logs"`
}

// QueueDepth is the number of jobs waiting or in progress.
func (s MailerStatus) QueueDepth() int {
	return s.Queue.Jobs["queued"] + s.Queue.Jobs["processing"] + s.Queue.Jobs["retry"]
}

// MailerClient fetches the mailer's authenticated status.
type MailerClient struct {
	url   string
	token string
	http  *http.Client
}

// NewMailerClient returns a client for the status URL.
func NewMailerClient(url, token string) *MailerClient {
	return &MailerClient{url: url, token: token, http: &http.Client{Timeout: 3 * time.Second}}
}

// Status fetches the status; failures are reported in the result.
func (c *MailerClient) Status(ctx context.Context) MailerStatus {
	st := MailerStatus{Configured: true}
	if err := c.fetch(ctx, &st); err != nil {
		st = MailerStatus{Configured: true, Error: err.Error()}
		return st
	}
	st.Configured, st.Reachable = true, true
	return st
}

func (c *MailerClient) fetch(ctx context.Context, st *MailerStatus) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return err
	}
	svcauth.Sign(req, c.token, "tempora-api")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("mailer status returned %d", resp.StatusCode)
	}
	var body struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return fmt.Errorf("decode mailer status: %w", err)
	}
	return json.Unmarshal(body.Data, st)
}
