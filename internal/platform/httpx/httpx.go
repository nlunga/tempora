// Package httpx contains HTTP plumbing shared by Tempora services: server
// lifecycle with graceful shutdown, JSON response helpers and common
// middleware. It holds no business logic.
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"time"
)

// NewServer returns an http.Server with conservative timeouts suitable for
// a small VPS. Long-lived streaming endpoints must manage their own
// deadlines via http.ResponseController.
func NewServer(addr string, h http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
}

// Serve runs srv until ctx is cancelled, then shuts it down gracefully,
// waiting up to grace for in-flight requests.
func Serve(ctx context.Context, srv *http.Server, grace time.Duration, logger *slog.Logger) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", srv.Addr)
	if err != nil {
		return err
	}
	logger.Info("http listener started", "addr", ln.Addr().String())
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	logger.Info("http listener shutting down", "addr", srv.Addr)
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	return nil
}

// ErrorBody is the consistent error envelope for every Tempora API.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail carries a stable machine-readable code and a safe message.
type ErrorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

// JSON writes v as a JSON response with the given status.
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Error writes a consistent JSON error response.
func Error(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	JSON(w, status, ErrorBody{Error: ErrorDetail{Code: code, Message: msg, RequestID: RequestID(r.Context())}})
}

type ctxKey int

const requestIDKey ctxKey = iota

// RequestID returns the request ID stored in ctx, if any.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

func newRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the underlying writer
// (needed for flushing Server-Sent Events).
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Observe assigns a request ID, recovers panics and writes one structured
// access-log line per request. Only the path is logged: query strings,
// headers, cookies and client IPs are deliberately omitted.
func Observe(logger *slog.Logger, next http.Handler) http.Handler {
	return observe(logger, next, func(r *http.Request) string { return r.URL.Path }, nil)
}

// ObserveFunc is Observe with a callback after each request, for metrics.
func ObserveFunc(logger *slog.Logger, next http.Handler, done func(r *http.Request, status int, elapsed time.Duration)) http.Handler {
	return observe(logger, next, func(r *http.Request) string { return r.URL.Path }, done)
}

// ObserveRoutes is Observe for handlers whose paths carry secrets (such
// as preview tickets): it logs the matched route pattern, never the path.
func ObserveRoutes(logger *slog.Logger, next http.Handler) http.Handler {
	return observe(logger, next, func(r *http.Request) string {
		if r.Pattern == "" {
			return "unmatched"
		}
		return r.Pattern
	}, nil)
}

func observe(logger *slog.Logger, next http.Handler, path func(*http.Request) string,
	done func(*http.Request, int, time.Duration),
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := newRequestID()
		w.Header().Set("X-Request-Id", id)
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey, id))
		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			if p := recover(); p != nil {
				logger.Error("panic recovered", "request_id", id, "panic", p, "stack", string(debug.Stack()))
				if rec.status == 0 {
					Error(rec, r, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
				}
			}
			logger.Info("http request",
				"request_id", id,
				"method", r.Method,
				"path", path(r),
				"status", rec.status,
				"bytes", rec.bytes,
				"duration_ms", time.Since(start).Milliseconds(),
			)
			if done != nil {
				status := rec.status
				if status == 0 {
					status = http.StatusOK
				}
				done(r, status, time.Since(start))
			}
		}()
		next.ServeHTTP(rec, r)
	})
}

// SecurityHeaders sets baseline headers for API responses. The reverse
// proxy adds HSTS; the preview origin sets its own stricter policy.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// Probe performs a local HTTP GET and returns an error unless it answers
// 2xx. Distroless images have no curl, so each binary exposes a
// "healthcheck" subcommand built on this for Docker HEALTHCHECK.
func Probe(url string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errors.New("unhealthy: " + resp.Status)
	}
	return nil
}
