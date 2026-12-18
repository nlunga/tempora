package retention_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/mailbox"
	"github.com/nlunga/tempora/internal/api/retention"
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
