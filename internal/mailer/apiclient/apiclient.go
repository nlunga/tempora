// Package apiclient is the email engine's client for the core backend's
// internal API. Every request is signed with the service token and the
// contract version; the API rejects anything else.
package apiclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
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
	// upload has no overall timeout (large messages); callers bound it
	// with a context deadline.
	upload *http.Client
}

// New returns a client for the internal API at baseURL.
func New(baseURL, token string) *Client {
	return &Client{
		base:   strings.TrimRight(baseURL, "/"),
		token:  token,
		http:   &http.Client{Timeout: 10 * time.Second},
		upload: &http.Client{},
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
	return e.Status == http.StatusTooManyRequests || e.Status == http.StatusRequestTimeout || e.Status >= 500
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
	return decodeResponse(resp, out)
}

func decodeResponse(resp *http.Response, out any) error {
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

// Domain looks up a configured receiving domain. A 404 is returned as a
// *StatusError with Status 404.
func (c *Client) Domain(ctx context.Context, name string) (contract.DomainResponse, error) {
	var d contract.DomainResponse
	err := c.do(ctx, http.MethodGet, contract.PathDomainPrefix+url.PathEscape(name), &d)
	return d, err
}

// Recipient checks whether an address can receive mail now.
func (c *Client) Recipient(ctx context.Context, address string) (contract.RecipientResponse, error) {
	var r contract.RecipientResponse
	err := c.do(ctx, http.MethodGet, contract.PathRecipientPrefix+url.PathEscape(address), &r)
	return r, err
}

// Ingest uploads one parsed message. files[i] is the content of
// msg.Attachments[i]. The body is streamed from disk, never held in memory.
func (c *Client) Ingest(ctx context.Context, msg contract.IngestMessage, files []string) (contract.IngestResult, error) {
	if len(files) != len(msg.Attachments) {
		return contract.IngestResult{}, fmt.Errorf("ingest: %d files for %d attachments", len(files), len(msg.Attachments))
	}
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		pw.CloseWithError(writeIngestBody(mw, msg, files))
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+contract.PathMessages, pr)
	if err != nil {
		_ = pr.CloseWithError(err)
		return contract.IngestResult{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	svcauth.Sign(req, c.token, serviceName)
	resp, err := c.upload.Do(req)
	if err != nil {
		_ = pr.CloseWithError(err)
		return contract.IngestResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var res contract.IngestResult
	return res, decodeResponse(resp, &res)
}

func writeIngestBody(mw *multipart.Writer, msg contract.IngestMessage, files []string) error {
	w, err := mw.CreateFormField(contract.FieldMetadata)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(w).Encode(msg); err != nil {
		return err
	}
	for _, path := range files {
		w, err := mw.CreateFormFile(contract.FieldAttachment, "attachment")
		if err != nil {
			return err
		}
		f, err := os.Open(path) //nolint:gosec // G304: temporary file created by the parser
		if err != nil {
			return err
		}
		_, err = io.Copy(w, f)
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	return mw.Close()
}
