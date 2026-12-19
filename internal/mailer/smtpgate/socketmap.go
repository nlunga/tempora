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

// Postfix socketmap protocol (http://www.postfix.org/socketmap_table.5.html):
// each request is the netstring "<name> <key>", each reply is one of
// "OK <value>", "NOTFOUND ", "TEMP <reason>", "TIMEOUT <reason>" or
// "PERM <reason>". A connection carries any number of requests.

// Map names configured in Postfix main.cf.
const (
	MapDomains    = "domains"
	MapRecipients = "recipients"
)

const maxNetstring = 100000 // limit from the protocol specification

func readNetstring(r *bufio.Reader) (string, error) {
	// Read the length prefix a byte at a time so input without a ':' can
	// never be buffered beyond the 6 digits that maxNetstring needs.
	var digits []byte
	for {
		c, err := r.ReadByte()
		if err != nil {
			return "", err
		}
		if c == ':' {
			break
		}
		if c < '0' || c > '9' || len(digits) >= 6 {
			return "", fmt.Errorf("invalid netstring length %q", append(digits, c))
		}
		digits = append(digits, c)
	}
	n, err := strconv.Atoi(string(digits))
	if err != nil || n > maxNetstring {
		return "", fmt.Errorf("invalid netstring length %q", digits)
	}
	buf := make([]byte, n+1)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", err
	}
	if buf[n] != ',' {
		return "", errors.New("netstring missing terminator")
	}
	return string(buf[:n]), nil
}

func writeNetstring(w *bufio.Writer, s string) error {
	if _, err := fmt.Fprintf(w, "%d:%s,", len(s), s); err != nil {
		return err
	}
	return w.Flush()
}

// SocketmapHandler serves socketmap lookups.
type SocketmapHandler struct {
	Resolver *Resolver
	Logger   *slog.Logger
	Stats    *stats.Stats // optional
}

// Lookup answers one request, returning the reply payload.
func (h *SocketmapHandler) Lookup(ctx context.Context, request string) string {
	name, key, ok := strings.Cut(request, " ")
	if !ok || key == "" {
		return "PERM malformed request"
	}
	key = strings.ToLower(key)
	switch name {
	case MapDomains:
		d, found, err := h.Resolver.Domain(ctx, key)
		if err != nil {
			h.Stats.DomainLookup(stats.DomainError)
			h.Logger.Warn("domain lookup failed", "error", err)
			return "TEMP domain lookup unavailable"
		}
		if !found {
			h.Stats.DomainLookup(stats.DomainNotOurs)
			return "NOTFOUND "
		}
		h.Stats.DomainLookup(stats.DomainReceiving)
		return "OK " + d.Name
	case MapRecipients:
		// Postfix also asks for "@domain" (catch-all); there is none.
		if strings.HasPrefix(key, "@") || !strings.Contains(key, "@") {
			return "NOTFOUND "
		}
		_, found, err := h.Resolver.Recipient(ctx, key)
		if err != nil {
			h.Stats.Recipient(stats.LookupError)
			h.Logger.Warn("recipient lookup failed", "error", err)
			return "TEMP recipient lookup unavailable"
		}
		if !found {
			h.Stats.Recipient(stats.RecipientUnknown)
			return "NOTFOUND "
		}
		h.Stats.Recipient(stats.RecipientAccepted)
		return "OK ok"
	}
	return "PERM unknown map " + name
}

// Serve handles one Postfix connection until it closes.
func (h *SocketmapHandler) Serve(ctx context.Context, rw io.ReadWriter) error {
	r := bufio.NewReader(rw)
	w := bufio.NewWriter(rw)
	for {
		req, err := readNetstring(r)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if err := writeNetstring(w, h.Lookup(ctx, req)); err != nil {
			return err
		}
	}
}
