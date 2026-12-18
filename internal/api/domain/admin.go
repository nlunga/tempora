package domain

import (
	"context"
	"errors"
	"fmt"
)

// Auditor records privileged changes (implemented by audit.Log).
type Auditor interface {
	Record(ctx context.Context, actor, action, target string, details map[string]any) error
}

// Admin performs audited administrative changes to domains. It is used by
// the tempora-api CLI now and by the admin interface in Phase 8.
type Admin struct {
	svc   *Service
	audit Auditor
}

// NewAdmin returns a domain administration service.
func NewAdmin(svc *Service, audit Auditor) *Admin { return &Admin{svc: svc, audit: audit} }

// Options are optional configuration values; nil fields are left unchanged.
type Options struct {
	UserSelectable     *bool
	AcceptsMail        *bool
	HealthCheckEnabled *bool
	Weight             *int
	// MaxMessageBytes: nil = unchanged, 0 = clear override, >0 = set.
	MaxMessageBytes *int64
}

func (o Options) validate() error {
	if o.Weight != nil && (*o.Weight < 0 || *o.Weight > 10000) {
		return errors.New("weight must be between 0 and 10000")
	}
	if o.MaxMessageBytes != nil && (*o.MaxMessageBytes < 0 || *o.MaxMessageBytes > 100<<20) {
		return errors.New("max message size must be between 0 (no override) and 104857600 bytes")
	}
	return nil
}

func (o Options) apply(d *Domain) map[string]any {
	changes := map[string]any{}
	if o.UserSelectable != nil && *o.UserSelectable != d.UserSelectable {
		d.UserSelectable = *o.UserSelectable
		changes["user_selectable"] = d.UserSelectable
	}
	if o.AcceptsMail != nil && *o.AcceptsMail != d.AcceptsMail {
		d.AcceptsMail = *o.AcceptsMail
		changes["accepts_mail"] = d.AcceptsMail
	}
	if o.HealthCheckEnabled != nil && *o.HealthCheckEnabled != d.HealthCheckEnabled {
		d.HealthCheckEnabled = *o.HealthCheckEnabled
		changes["health_check_enabled"] = d.HealthCheckEnabled
	}
	if o.Weight != nil && *o.Weight != d.Weight {
		d.Weight = *o.Weight
		changes["weight"] = d.Weight
	}
	if o.MaxMessageBytes != nil {
		switch {
		case *o.MaxMessageBytes == 0 && d.MaxMessageBytes != nil:
			d.MaxMessageBytes = nil
			changes["max_message_bytes"] = nil
		case *o.MaxMessageBytes > 0 && (d.MaxMessageBytes == nil || *d.MaxMessageBytes != *o.MaxMessageBytes):
			v := *o.MaxMessageBytes
			d.MaxMessageBytes = &v
			changes["max_message_bytes"] = v
		}
	}
	return changes
}

func (a *Admin) record(ctx context.Context, actor, action, target string, details map[string]any) error {
	if err := a.audit.Record(ctx, actor, action, target, details); err != nil {
		return fmt.Errorf("change applied but audit event could not be written: %w", err)
	}
	return nil
}

// Add creates a new domain (active, health unknown until first check).
func (a *Admin) Add(ctx context.Context, actor, rawName string, o Options) (Domain, error) {
	name, err := NormalizeName(rawName)
	if err != nil {
		return Domain{}, err
	}
	if err := o.validate(); err != nil {
		return Domain{}, err
	}
	d := newDomain(name, a.svc.now())
	changes := o.apply(&d)
	if err := a.svc.store.CreateDomain(ctx, d); err != nil {
		return Domain{}, err
	}
	changes["status"] = d.Status
	return d, a.record(ctx, actor, "domain.add", name, changes)
}

func (a *Admin) load(ctx context.Context, rawName string) (Domain, error) {
	name, err := NormalizeName(rawName)
	if err != nil {
		return Domain{}, err
	}
	return a.svc.store.GetDomainByName(ctx, name)
}

// Update changes configuration fields.
func (a *Admin) Update(ctx context.Context, actor, name string, o Options) (Domain, error) {
	if err := o.validate(); err != nil {
		return Domain{}, err
	}
	d, err := a.load(ctx, name)
	if err != nil {
		return Domain{}, err
	}
	changes := o.apply(&d)
	if len(changes) == 0 {
		return d, nil
	}
	d.UpdatedAt = a.svc.now()
	if err := a.svc.store.UpdateDomain(ctx, d); err != nil {
		return Domain{}, err
	}
	return d, a.record(ctx, actor, "domain.update", d.Name, changes)
}

// SetStatus enables or disables new-address creation on a domain. Existing
// mailboxes keep receiving mail unless AcceptsMail is also turned off.
func (a *Admin) SetStatus(ctx context.Context, actor, name, status string) (Domain, error) {
	if status != StatusActive && status != StatusDisabled {
		return Domain{}, fmt.Errorf("invalid status %q", status)
	}
	d, err := a.load(ctx, name)
	if err != nil {
		return Domain{}, err
	}
	if d.Status == status {
		return d, nil
	}
	prev := d.Status
	d.Status, d.UpdatedAt = status, a.svc.now()
	if err := a.svc.store.UpdateDomain(ctx, d); err != nil {
		return Domain{}, err
	}
	action := "domain.enable"
	if status == StatusDisabled {
		action = "domain.disable"
	}
	return d, a.record(ctx, actor, action, d.Name, map[string]any{"status": status, "previous_status": prev})
}

// SetHealth lets an operator set health manually (for domains whose
// automatic checks are disabled).
func (a *Admin) SetHealth(ctx context.Context, actor, name, health, detail string) (Domain, error) {
	switch health {
	case HealthUnknown, HealthHealthy, HealthDegraded, HealthFailing:
	default:
		return Domain{}, fmt.Errorf("invalid health %q", health)
	}
	d, err := a.load(ctx, name)
	if err != nil {
		return Domain{}, err
	}
	if detail == "" {
		detail = "Set manually by " + actor
	}
	now := a.svc.now()
	if _, err := a.svc.store.RecordHealth(ctx, d.ID, health, detail, now); err != nil {
		return Domain{}, err
	}
	d.HealthStatus, d.HealthDetail, d.HealthCheckedAt = health, detail, &now
	return d, a.record(ctx, actor, "domain.set_health", d.Name, map[string]any{"health_status": health})
}

// Remove deletes a domain that has no remaining addresses (including
// tombstones). Use SetStatus to retire a domain that is still in use.
func (a *Admin) Remove(ctx context.Context, actor, name string) error {
	d, err := a.load(ctx, name)
	if err != nil {
		return err
	}
	if err := a.svc.store.DeleteDomain(ctx, d.ID); err != nil {
		return err
	}
	return a.record(ctx, actor, "domain.remove", d.Name, nil)
}

// Overview is a domain with operational counters for administrators.
type Overview struct {
	Domain
	ActiveAddresses int
}

// List returns every domain with its active mailbox count.
func (a *Admin) List(ctx context.Context) ([]Overview, error) {
	all, err := a.svc.store.ListDomains(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := a.svc.store.ActiveAddressCounts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Overview, 0, len(all))
	for _, d := range all {
		out = append(out, Overview{Domain: d, ActiveAddresses: counts[d.ID]})
	}
	return out, nil
}

// History returns recent health status changes for a domain.
func (a *Admin) History(ctx context.Context, name string, limit int) ([]HealthEvent, error) {
	d, err := a.load(ctx, name)
	if err != nil {
		return nil, err
	}
	return a.svc.store.DomainHealthEvents(ctx, d.ID, limit)
}

// Get returns one domain.
func (a *Admin) Get(ctx context.Context, name string) (Domain, error) { return a.load(ctx, name) }
