// Package apiclient is the email engine's client for the core backend's
// internal API. Every request is signed with the service token and the
// contract version; the API rejects anything else.
package apiclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/platform/svcauth"
)

const serviceName = "tempora-mailer"

// Client talks to tempora-api's internal listener.
type Client struct {
	base  string
	token string
	http  *http.Client
}

// New returns a client for the internal API at baseURL.
func New(baseURL, token string) *Client {
	return &Client{
		base:  strings.TrimRight(baseURL, "/"),
		token: token,
		http:  &http.Client{Timeout: 10 * time.Second},
	}
}

// StatusError is returned for non-2xx responses.
type StatusError struct {
	Status int
	Code   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("internal api returned %d (%s)", e.Status, e.Code)
}

// Temporary reports whether the request may succeed if retried.
func (e *StatusError) Temporary() bool {
	return e.Status == http.StatusTooManyRequests || e.Status >= 500
}

func (c *Client) do(ctx context.Context, method, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, nil)
	if err != nil {
		return err
	}
	svcauth.Sign(req, c.token, serviceName)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body := io.LimitReader(resp.Body, 1<<20)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.NewDecoder(body).Decode(&e)
		return &StatusError{Status: resp.StatusCode, Code: e.Error.Code}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(body).Decode(out)
}

// Health checks connectivity, authentication and contract compatibility.
func (c *Client) Health(ctx context.Context) (contract.HealthResponse, error) {
	var h contract.HealthResponse
	err := c.do(ctx, http.MethodGet, contract.PathHealth, &h)
	return h, err
}
