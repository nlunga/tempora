// Package intake receives messages from Postfix over LMTP and makes them
// durable before acknowledging them.
//
// Order of operations for each message:
//  1. Stream it to the spool and fsync (spool.Write).
//  2. Commit one queue job per recipient (queue.Enqueue).
//  3. Only then reply 250 per recipient.
//
// If anything fails before step 3, Postfix gets a temporary error (4xx),
// keeps the message in its own queue and retries, so nothing is lost. A
// redelivery of a message that was in fact already queued is recognised by
// its content hash and not queued twice.
//
// Recipients are never rejected permanently here. Postfix already
// validated them during the SMTP session, and a 5xx at this stage would
// make Postfix send a bounce, which a receive-only service must never do.
// A recipient that stopped accepting mail in the meantime is resolved
// later, when the job is processed.
package intake

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/mailer/stats"

	"github.com/emersion/go-smtp"

	"github.com/nlunga/tempora/internal/mailer/queue"
	"github.com/nlunga/tempora/internal/mailer/spool"
)

// ErrBusy is returned when too many messages are waiting to be processed.
var ErrBusy = errors.New("queue is full")

// Intake accepts messages into the spool and queue.
type Intake struct {
	Spool      *spool.Spool
	Queue      *queue.Queue
	MaxBytes   int64
	MaxPending int
	// Notify wakes the workers after new jobs are committed.
	Notify func()
	Logger *slog.Logger
	Now    func() time.Time
}

// Accept durably stores a message for the given recipients.
func (in *Intake) Accept(ctx context.Context, r io.Reader, recipients []string) error {
	pending, err := in.Queue.Pending(ctx)
	if err != nil {
		return err
	}
	if pending >= in.MaxPending {
		return ErrBusy
	}
	entry, err := in.Spool.Write(r, in.MaxBytes)
	if err != nil {
		return err
	}
	added, err := in.Queue.Enqueue(ctx, queue.Message{
		SpoolPath: entry.Name, SizeBytes: entry.Size, SHA256: entry.SHA256,
		Recipients: recipients, ReceivedAt: in.Now(),
	})
	if err != nil || added == 0 {
		// Not committed (Postfix will retry), or a redelivery of a message
		// that is already queued: this copy is not needed.
		_ = in.Spool.Remove(entry.Name)
		return err
	}
	in.Logger.Info("message queued", "size_bytes", entry.Size, "recipients", added)
	in.Notify()
	return nil
}

// Backend adapts Intake to go-smtp's LMTP server.
type Backend struct {
	Intake        *Intake
	MaxRecipients int
	Logger        *slog.Logger
	Stats         *stats.Stats // optional
}

// NewSession implements smtp.Backend.
func (b *Backend) NewSession(*smtp.Conn) (smtp.Session, error) {
	return &session{b: b}, nil
}

type session struct {
	b     *Backend
	rcpts []string
}

func (s *session) Reset()        { s.rcpts = nil }
func (s *session) Logout() error { return nil }

func (s *session) Mail(string, *smtp.MailOptions) error { return nil }

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	to = strings.ToLower(strings.TrimSpace(to))
	if len(s.rcpts) >= s.b.MaxRecipients {
		return &smtp.SMTPError{Code: 452, EnhancedCode: smtp.EnhancedCode{4, 5, 3}, Message: "Too many recipients"}
	}
	if !strings.Contains(to, "@") || len(to) > 320 {
		return &smtp.SMTPError{Code: 501, EnhancedCode: smtp.EnhancedCode{5, 1, 3}, Message: "Bad recipient address syntax"}
	}
	s.rcpts = append(s.rcpts, to)
	return nil
}

// Data is used for plain SMTP; LMTP uses LMTPData.
func (s *session) Data(r io.Reader) error {
	return s.accept(r)
}

// LMTPData reports the per-recipient status. Storage is shared, so all
// recipients succeed or fail together: go-smtp applies the returned error
// to every recipient.
func (s *session) LMTPData(r io.Reader, _ smtp.StatusCollector) error {
	return s.accept(r)
}

func (s *session) accept(r io.Reader) error {
	err := s.b.Intake.Accept(context.Background(), r, s.rcpts)
	switch {
	case err == nil:
		s.b.Stats.LMTP(stats.LMTPAccepted)
		return nil
	case errors.Is(err, spool.ErrTooLarge):
		s.b.Stats.LMTP(stats.LMTPTooLarge)
		_, _ = io.Copy(io.Discard, r)
		return &smtp.SMTPError{Code: 552, EnhancedCode: smtp.EnhancedCode{5, 3, 4}, Message: "Message too large"}
	case errors.Is(err, ErrBusy):
		s.b.Stats.LMTP(stats.LMTPQueueFull)
		_, _ = io.Copy(io.Discard, r)
		s.b.Logger.Warn("deferring mail: processing queue is full")
		return &smtp.SMTPError{Code: 452, EnhancedCode: smtp.EnhancedCode{4, 3, 1}, Message: "Queue full, try again later"}
	default:
		s.b.Stats.LMTP(stats.LMTPError)
		_, _ = io.Copy(io.Discard, r)
		s.b.Logger.Error("could not queue message", "error", err)
		return &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "Temporary failure, try again later"}
	}
}
