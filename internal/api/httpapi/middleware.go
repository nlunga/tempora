package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/platform/httpx"
	"github.com/nlunga/tempora/internal/platform/ratelimit"
)

// CSRFHeader must accompany every state-changing request. Browsers cannot
// add custom headers to cross-site requests without a CORS preflight, and
// Tempora answers no preflights, so its presence proves same-origin intent.
const CSRFHeader = "X-Tempora-Request"

// csrf rejects unsafe requests that are not demonstrably same-origin. This
// is defence in depth on top of SameSite=Strict cookies.
func csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get(CSRFHeader) != "1" {
			httpx.Error(w, r, http.StatusForbidden, "csrf_rejected", "Missing request verification header.")
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			httpx.Error(w, r, http.StatusForbidden, "csrf_rejected", "Cross-site requests are not allowed.")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !strings.EqualFold(u.Host, r.Host) {
				httpx.Error(w, r, http.StatusForbidden, "csrf_rejected", "Cross-origin requests are not allowed.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func tooMany(w http.ResponseWriter, r *http.Request, retry time.Duration, msg string) {
	secs := max(1, int(retry.Seconds()+0.999))
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	httpx.Error(w, r, http.StatusTooManyRequests, "rate_limited", msg)
}

// limit applies a per-client limiter to a handler.
func (a *api) limit(l *ratelimit.Tiered, name string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		k := a.clientIP.Keys(r)
		if ok, retry := l.Allow(k.Client, k.Network); !ok {
			a.metrics.rateLimit(name)
			tooMany(w, r, retry, "Too many requests. Please slow down.")
			return
		}
		next(w, r)
	}
}

const maxBodyBytes = 16 << 10

var errEmptyBody = errors.New("empty body")

// decodeJSON strictly decodes a small JSON body into v. It returns
// errEmptyBody (without writing a response) for an empty body; every other
// failure writes a 4xx response and returns a non-nil error.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	if r.ContentLength == 0 && r.Body == http.NoBody {
		return errEmptyBody
	}
	body := http.MaxBytesReader(w, r.Body, maxBodyBytes)
	peek := make([]byte, 1)
	n, _ := body.Read(peek)
	if n == 0 {
		return errEmptyBody
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		httpx.Error(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type", "Request body must be application/json.")
		return errors.New("content type")
	}
	dec := json.NewDecoder(io.MultiReader(strings.NewReader(string(peek[:n])), body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			httpx.Error(w, r, http.StatusRequestEntityTooLarge, "body_too_large", "Request body is too large.")
		} else {
			httpx.Error(w, r, http.StatusBadRequest, "invalid_json", "Request body is not valid JSON for this endpoint.")
		}
		return err
	}
	if dec.More() {
		httpx.Error(w, r, http.StatusBadRequest, "invalid_json", "Request body must contain a single JSON object.")
		return errors.New("trailing data")
	}
	return nil
}
