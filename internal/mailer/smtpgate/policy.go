package smtpgate

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"

	"github.com/nlunga/tempora/internal/mailer/stats"
)

// Postfix policy delegation protocol
// (http://www.postfix.org/SMTPD_POLICY_README.html): a request is
// "name=value" lines ending with an empty line; the reply is
// "action=<action>" followed by an empty line.
//
// The policy enforces per-domain message size limits during the SMTP
// session, so oversized mail is refused (552) instead of accepted and then
// bounced:
//   - RCPT stage: rejects a recipient whose domain limit is below the size
//     the client declared (SIZE= on MAIL FROM).
//   - END-OF-MESSAGE stage: rejects the message if its actual size exceeds
//     the smallest limit among the accepted recipients.
//
// Postfix keeps one policy connection per smtpd process, and smtpd handles
// one session at a time, so per-message state is kept per connection,
// keyed by the "instance" attribute.

const (
	maxPolicyLine  = 2048
	maxPolicyAttrs = 64
)

// PolicyHandler serves policy requests.
type PolicyHandler struct {
	Resolver *Resolver
	Logger   *slog.Logger
	// GlobalLimit is Postfix's message_size_limit; per-domain limits at or
	// above it need no enforcement here.
	GlobalLimit int64
	Stats       *stats.Stats // optional
}

type policyState struct {
	instance string
	limit    int64 // smallest per-domain limit among accepted recipients; 0 = none
	domain   string
}

func readPolicyRequest(r *bufio.Reader) (map[string]string, error) {
	attrs := map[string]string{}
	for {
		// ReadSlice is bounded by the reader's buffer (maxPolicyLine+2), so
		// an endless line cannot grow memory before the length check.
		raw, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) || len(raw) > maxPolicyLine {
			return nil, errors.New("policy attribute too long")
		}
		if err != nil {
			return nil, err
		}
		line := strings.TrimRight(string(raw), "\r\n")
		if line == "" {
			return attrs, nil
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("malformed policy attribute %q", line)
		}
		if len(attrs) >= maxPolicyAttrs {
			return nil, errors.New("too many policy attributes")
		}
		attrs[k] = v
	}
}

func domainOf(address string) string {
	_, d, ok := strings.Cut(strings.ToLower(address), "@")
	if !ok {
		return ""
	}
	return d
}

// decide returns the action for one request, updating state.
func (h *PolicyHandler) decide(ctx context.Context, st *policyState, a map[string]string) string {
	if a["instance"] != st.instance {
		*st = policyState{instance: a["instance"]}
	}
	size, _ := strconv.ParseInt(a["size"], 10, 64)

	switch a["protocol_state"] {
	case "RCPT":
		d := domainOf(a["recipient"])
		if d == "" {
			return "DUNNO"
		}
		resp, found, err := h.Resolver.Domain(ctx, d)
		if err != nil || !found || resp.MaxMessageBytes <= 0 || resp.MaxMessageBytes >= h.GlobalLimit {
			// Lookup failures do not block here: recipient validation
			// (socketmap) already fails closed, and the global limit
			// still applies.
			return "DUNNO"
		}
		if size > resp.MaxMessageBytes {
			h.Stats.SizeRejected()
			return fmt.Sprintf("552 5.3.4 Message too large for %s (limit %d bytes)", d, resp.MaxMessageBytes)
		}
		if st.limit == 0 || resp.MaxMessageBytes < st.limit {
			st.limit, st.domain = resp.MaxMessageBytes, d
		}
	case "END-OF-MESSAGE":
		if st.limit > 0 && size > st.limit {
			h.Stats.SizeRejected()
			return fmt.Sprintf("552 5.3.4 Message too large for %s (limit %d bytes)", st.domain, st.limit)
		}
	}
	return "DUNNO"
}

// Serve handles one Postfix connection until it closes.
func (h *PolicyHandler) Serve(ctx context.Context, rw io.ReadWriter) error {
	r := bufio.NewReaderSize(rw, maxPolicyLine+2)
	w := bufio.NewWriter(rw)
	var st policyState
	for {
		attrs, err := readPolicyRequest(r)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if _, err := fmt.Fprintf(w, "action=%s\n\n", h.decide(ctx, &st, attrs)); err != nil {
			return err
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
}
