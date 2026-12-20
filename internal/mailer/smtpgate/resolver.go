// Package smtpgate answers Postfix's questions while an SMTP session is in
// progress: "is this domain ours?", "does this recipient exist?" (socketmap
// protocol) and "is this message within the recipient domain's size
// limit?" (policy delegation protocol).
//
// Fail closed: when the core API cannot be reached, recipient lookups
// return a temporary failure, so Postfix answers 451 and the sender
// retries later. Mail is never accepted for an address that has not been
// confirmed.
package smtpgate

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nlunga/tempora/internal/contract"
	"github.com/nlunga/tempora/internal/mailer/apiclient"
)

// API is the subset of the core API client used for lookups.
type API interface {
	Domain(ctx context.Context, name string) (contract.DomainResponse, error)
	Recipient(ctx context.Context, address string) (contract.RecipientResponse, error)
}

type cachedDomain struct {
	resp  contract.DomainResponse
	found bool
	at    time.Time
}

// Resolver performs lookups. Domain answers (including "not ours") are
// cached briefly because spam to random domains is common. Recipient
// answers are not cached, so a mailbox stops receiving the moment it
// ends.
type Resolver struct {
	api     API
	ttl     time.Duration
	timeout time.Duration
	now     func() time.Time

	mu      sync.Mutex
	domains map[string]cachedDomain
}

const maxCachedDomains = 4096

// NewResolver returns a resolver.
func NewResolver(api API, domainTTL, timeout time.Duration) *Resolver {
	return &Resolver{api: api, ttl: domainTTL, timeout: timeout, now: time.Now, domains: map[string]cachedDomain{}}
}

func notFound(err error) bool {
	var se *apiclient.StatusError
	return errors.As(err, &se) && se.Status == http.StatusNotFound
}

// Domain reports whether name is a configured receiving domain.
func (r *Resolver) Domain(ctx context.Context, name string) (contract.DomainResponse, bool, error) {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	now := r.now()
	r.mu.Lock()
	c, ok := r.domains[name]
	r.mu.Unlock()
	if ok && now.Sub(c.at) < r.ttl {
		return c.resp, c.found, nil
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	resp, err := r.api.Domain(ctx, name)
	found := err == nil
	if err != nil && !notFound(err) {
		return resp, false, err
	}
	r.mu.Lock()
	if len(r.domains) >= maxCachedDomains {
		r.domains = map[string]cachedDomain{}
	}
	r.domains[name] = cachedDomain{resp: resp, found: found, at: now}
	r.mu.Unlock()
	return resp, found, nil
}

// Recipient reports whether address can receive mail now.
func (r *Resolver) Recipient(ctx context.Context, address string) (contract.RecipientResponse, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	resp, err := r.api.Recipient(ctx, strings.ToLower(address))
	if notFound(err) {
		return resp, false, nil
	}
	return resp, err == nil, err
}
