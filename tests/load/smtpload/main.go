// Command smtpload is a load generator for a Tempora test stack. It creates
// mailboxes through the public API, delivers real mail to them over SMTP
// with a configurable concurrency, and waits until every message is stored,
// reporting SMTP acceptance rate, end-to-end delivery throughput and
// latency, and checking that each message was stored exactly once.
//
// It can run a shell command part-way through sending (-during), for
// example killing and restarting the mailer to test queue recovery.
//
// Only point it at a disposable test stack.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/smtp"
	"net/textproto"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type mailbox struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Cookie  string `json:"cookie"`
	client  *http.Client
	want    int
}

type seed struct {
	MailboxID    string   `json:"mailbox_id"`
	Cookie       string   `json:"cookie"`
	MessageIDs   []string `json:"message_ids"`
	AttachmentID string   `json:"attachment_id"`
}

type report struct {
	Mailboxes        int     `json:"mailboxes"`
	Messages         int     `json:"messages"`
	Concurrency      int     `json:"concurrency"`
	AttachmentBytes  int     `json:"attachment_bytes"`
	Accepted         int64   `json:"smtp_accepted"`
	SMTPErrors       int64   `json:"smtp_errors"`
	SMTPRetries      int64   `json:"smtp_temporary_failures_retried"`
	SendSeconds      float64 `json:"send_seconds"`
	SMTPPerSecond    float64 `json:"smtp_accepted_per_second"`
	SMTPAvgMillis    float64 `json:"smtp_avg_ms"`
	SMTPP95Millis    float64 `json:"smtp_p95_ms"`
	Stored           int     `json:"stored"`
	Duplicates       int     `json:"duplicates"`
	Missing          int     `json:"missing"`
	DeliverySeconds  float64 `json:"all_stored_after_seconds"`
	StoredPerSecond  float64 `json:"stored_per_second"`
	DuringCommand    string  `json:"during_command,omitempty"`
	DuringCommandErr string  `json:"during_command_error,omitempty"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "smtpload:", err)
		os.Exit(1)
	}
}

func run() error {
	base := flag.String("http", "http://localhost:8188", "Tempora web origin")
	smtpAddr := flag.String("smtp", "127.0.0.1:2625", "SMTP server")
	nBoxes := flag.Int("mailboxes", 20, "mailboxes to create")
	nMsgs := flag.Int("messages", 200, "messages to deliver (spread over the mailboxes)")
	conc := flag.Int("concurrency", 10, "concurrent SMTP sessions")
	attBytes := flag.Int("attachment-bytes", 16<<10, "attachment size per message (0 for none)")
	during := flag.String("during", "", "shell command to run after half of the messages were accepted")
	timeout := flag.Duration("timeout", 10*time.Minute, "give up waiting for delivery after this long")
	seedOut := flag.String("seed", "", "write mailbox credentials and IDs for the HTTP load test to this file")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	boxes := make([]*mailbox, *nBoxes)
	for i := range boxes {
		b, err := createMailbox(ctx, *base)
		if err != nil {
			return fmt.Errorf("creating mailbox %d: %w", i, err)
		}
		boxes[i] = b
	}

	payload := make([]byte, *attBytes)
	_, _ = rand.Read(payload)
	rep := report{Mailboxes: *nBoxes, Messages: *nMsgs, Concurrency: *conc, AttachmentBytes: *attBytes, DuringCommand: *during}
	run := fmt.Sprintf("%x", time.Now().UnixNano())

	jobs := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var lat []time.Duration
	var duringOnce sync.Once
	start := time.Now()
	for w := 0; w < *conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				b := boxes[i%len(boxes)]
				msg := buildMessage(b.Address, fmt.Sprintf("load %s #%05d", run, i), payload)
				t0 := time.Now()
				err := sendWithRetry(ctx, *smtpAddr, b.Address, msg, &rep.SMTPRetries)
				d := time.Since(t0)
				if err != nil {
					atomic.AddInt64(&rep.SMTPErrors, 1)
					fmt.Fprintln(os.Stderr, "smtp:", err)
					continue
				}
				mu.Lock()
				lat = append(lat, d)
				b.want++
				mu.Unlock()
				if atomic.AddInt64(&rep.Accepted, 1) == int64(*nMsgs/2) && *during != "" {
					duringOnce.Do(func() {
						// The command is supplied by the operator running the
						// test, like any other argument of this tool.
						out, err := exec.CommandContext(ctx, "sh", "-c", *during).CombinedOutput() //nolint:gosec // operator-supplied test command
						if err != nil {
							rep.DuringCommandErr = fmt.Sprintf("%v: %s", err, bytes.TrimSpace(out))
						}
					})
				}
			}
		}()
	}
	for i := 0; i < *nMsgs; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	rep.SendSeconds = time.Since(start).Seconds()
	rep.SMTPPerSecond = float64(rep.Accepted) / rep.SendSeconds
	rep.SMTPAvgMillis, rep.SMTPP95Millis = stats(lat)

	// Wait until every accepted message is stored.
	for {
		stored, dups, err := countStored(ctx, *base, boxes, run)
		if err != nil {
			return err
		}
		rep.Stored, rep.Duplicates = stored, dups
		if stored >= int(rep.Accepted) {
			break
		}
		select {
		case <-ctx.Done():
			rep.Missing = int(rep.Accepted) - stored
			return emit(rep, fmt.Errorf("timed out with %d of %d stored", stored, rep.Accepted))
		case <-time.After(250 * time.Millisecond):
		}
	}
	rep.DeliverySeconds = time.Since(start).Seconds()
	rep.StoredPerSecond = float64(rep.Stored) / rep.DeliverySeconds
	if *seedOut != "" {
		if err := writeSeed(ctx, *base, boxes, *seedOut); err != nil {
			return err
		}
	}
	var failure error
	if rep.Duplicates > 0 || rep.SMTPErrors > 0 {
		failure = fmt.Errorf("%d duplicates, %d SMTP errors", rep.Duplicates, rep.SMTPErrors)
	}
	return emit(rep, failure)
}

// sendWithRetry delivers one message the way a real sending server does:
// temporary failures (4xx replies, refused or dropped connections) are
// retried after a pause; permanent failures (5xx) are returned at once.
func sendWithRetry(ctx context.Context, addr, to string, msg []byte, retries *int64) error {
	for attempt := 0; ; attempt++ {
		err := sendOnce(ctx, addr, to, msg)
		if err == nil {
			return nil
		}
		var te *textproto.Error
		if errors.As(err, &te) && te.Code >= 500 {
			return err
		}
		if attempt >= 120 {
			return fmt.Errorf("still failing after %d attempts: %w", attempt+1, err)
		}
		atomic.AddInt64(retries, 1)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// sendOnce runs one SMTP conversation under a deadline. Without one, a
// connection that is accepted but never greeted (seen through Docker
// Desktop's port forwarder while Postfix was at its process limit) blocks
// forever; real servers give up and retry, and so does this.
func sendOnce(ctx context.Context, addr, to string, msg []byte) error {
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(sessionTimeout)); err != nil {
		return err
	}
	host, _, _ := net.SplitHostPort(addr)
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	if err := c.Mail("load@example.org"); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// sessionTimeout bounds one SMTP conversation, greeting included.
const sessionTimeout = 2 * time.Minute

func emit(rep report, err error) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if e := enc.Encode(rep); e != nil {
		return e
	}
	return err
}

func stats(d []time.Duration) (avg, p95 float64) {
	if len(d) == 0 {
		return 0, 0
	}
	slices.Sort(d)
	var sum time.Duration
	for _, x := range d {
		sum += x
	}
	return float64(sum.Microseconds()) / float64(len(d)) / 1000, float64(d[(len(d)*95)/100].Microseconds()) / 1000
}

func buildMessage(to, subject string, attachment []byte) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "From: Load Test <load@example.org>\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\n",
		to, subject, time.Now().UTC().Format(time.RFC1123Z))
	if len(attachment) == 0 {
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\nLoad test body.\r\n")
		return []byte(b.String())
	}
	b.WriteString("Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nLoad test body.\r\n")
	b.WriteString("--b\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=data.bin\r\nContent-Transfer-Encoding: base64\r\n\r\n")
	enc := base64.StdEncoding.EncodeToString(attachment)
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n--b--\r\n")
	return []byte(b.String())
}

func createMailbox(ctx context.Context, base string) (*mailbox, error) {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/addresses", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Tempora-Request", "1")
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return nil, fmt.Errorf("status %d: %s", res.StatusCode, body)
	}
	var out struct {
		Data struct {
			ID      string `json:"id"`
			Address string `json:"address"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	var cookies []string
	for _, ck := range res.Cookies() {
		cookies = append(cookies, ck.Name+"="+ck.Value)
	}
	return &mailbox{ID: out.Data.ID, Address: out.Data.Address, Cookie: strings.Join(cookies, "; "), client: c}, nil
}

type summary struct {
	ID          string `json:"id"`
	Subject     string `json:"subject"`
	Attachments bool   `json:"has_attachments"`
}

func listAll(ctx context.Context, base string, b *mailbox) ([]summary, error) {
	var all []summary
	cursor := ""
	for {
		u := base + "/api/v1/inbox/" + b.ID + "?limit=100"
		if cursor != "" {
			u += "&cursor=" + cursor
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		res, err := b.client.Do(req)
		if err != nil {
			return nil, err
		}
		var page struct {
			Data struct {
				Messages []summary `json:"messages"`
				Next     *string   `json:"next_cursor"`
			} `json:"data"`
		}
		err = json.NewDecoder(res.Body).Decode(&page)
		_ = res.Body.Close()
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("inbox %s: status %d", b.ID, res.StatusCode)
		}
		all = append(all, page.Data.Messages...)
		if page.Data.Next == nil || *page.Data.Next == "" {
			return all, nil
		}
		cursor = *page.Data.Next
	}
}

func countStored(ctx context.Context, base string, boxes []*mailbox, run string) (stored, dups int, err error) {
	for _, b := range boxes {
		msgs, err := listAll(ctx, base, b)
		if err != nil {
			return 0, 0, err
		}
		seen := map[string]bool{}
		for _, m := range msgs {
			if !strings.Contains(m.Subject, run) {
				continue
			}
			if seen[m.Subject] {
				dups++
				continue
			}
			seen[m.Subject] = true
			stored++
		}
	}
	return stored, dups, nil
}

func writeSeed(ctx context.Context, base string, boxes []*mailbox, path string) error {
	var out []seed
	for _, b := range boxes {
		msgs, err := listAll(ctx, base, b)
		if err != nil {
			return err
		}
		s := seed{MailboxID: b.ID, Cookie: b.Cookie}
		for _, m := range msgs {
			s.MessageIDs = append(s.MessageIDs, m.ID)
		}
		if len(msgs) > 0 && msgs[0].Attachments {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/messages/"+msgs[0].ID, nil)
			res, err := b.client.Do(req)
			if err != nil {
				return err
			}
			var full struct {
				Data struct {
					Attachments []struct {
						ID string `json:"id"`
					} `json:"attachments"`
				} `json:"data"`
			}
			err = json.NewDecoder(res.Body).Decode(&full)
			_ = res.Body.Close()
			if err != nil {
				return err
			}
			if len(full.Data.Attachments) > 0 {
				s.AttachmentID = full.Data.Attachments[0].ID
			}
		}
		out = append(out, s)
	}
	data, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
