package stats

import (
	"strings"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/platform/metrics"
)

func TestStats(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	reg := metrics.New()
	s := New(reg).WithClock(clock)
	s.Recipient(RecipientAccepted)
	s.Recipient(RecipientUnknown)
	s.Recipient("bogus") // unknown labels are ignored
	s.SizeRejected()
	s.LMTP(LMTPAccepted)
	s.Delivery(Delivered, 300*time.Millisecond)
	s.Delivery(Retried, time.Hour)
	now = now.Add(2 * time.Hour)
	s.Recipient(RecipientAccepted)

	snap := s.Snapshot()
	if c := snap.Recipients[RecipientAccepted]; c.Total != 2 || c.LastHour != 1 {
		t.Errorf("accepted = %+v", c)
	}
	if snap.Deliveries[Retried].Total != 1 || snap.SizeRejections.Total != 1 || snap.LMTP[LMTPAccepted].Total != 1 {
		t.Errorf("snapshot = %+v", snap)
	}
	if snap.LatencyP50 == nil || *snap.LatencyP50 != 0.5 {
		t.Errorf("p50 = %v", snap.LatencyP50)
	}
	var b strings.Builder
	reg.WriteText(&b)
	for _, want := range []string{"tempora_mailer_recipient_checks_accepted_total 2", "tempora_mailer_delivery_seconds_count 1"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("metrics missing %q", want)
		}
	}

	var none *Stats // nil is a no-op
	none.Recipient(RecipientAccepted)
	none.Delivery(Delivered, time.Second)
	none.LMTP(LMTPError)
	none.SizeRejected()
}
