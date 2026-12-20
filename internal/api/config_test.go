package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/platform/config"
)

func load(env map[string]string) (Config, error) {
	base := map[string]string{
		"TEMPORA_INTERNAL_TOKEN": strings.Repeat("i", 32),
		"TEMPORA_MAILBOX_KEY":    strings.Repeat("m", 32),
	}
	for k, v := range env {
		base[k] = v
	}
	return LoadConfig(config.NewWithLookup(func(k string) (string, bool) { v, ok := base[k]; return v, ok }))
}

func TestConfigDefaults(t *testing.T) {
	c, err := load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.MailboxLifetime != 2*time.Hour || c.MailboxMaxLifetime != 24*time.Hour || c.MaxMailboxesPerClient != 5 ||
		!c.SecureCookies || !c.GenerationEnabled || c.LocalPartLength != 12 {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestConfigDomains(t *testing.T) {
	c, err := load(map[string]string{"TEMPORA_DOMAINS": " Mail.Example.com, ,beta.example. "})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Domains) != 2 || c.Domains[0] != "mail.example.com" || c.Domains[1] != "beta.example" {
		t.Fatalf("domains = %v", c.Domains)
	}
	if _, err := load(map[string]string{"TEMPORA_DOMAINS": "ok.example,not valid"}); err == nil {
		t.Fatal("invalid domain accepted")
	}
}

func TestConfigValidation(t *testing.T) {
	cases := map[string]map[string]string{
		"max lifetime below lifetime": {"TEMPORA_MAILBOX_LIFETIME": "3h", "TEMPORA_MAILBOX_MAX_LIFETIME": "2h"},
		"missing mailbox key":         {"TEMPORA_MAILBOX_KEY": ""},
		"bad trusted proxy":           {"TEMPORA_TRUSTED_PROXIES": "10.0.0.0/8,banana"},
		"previous key without version": {
			"TEMPORA_MAILBOX_PREVIOUS_KEY": strings.Repeat("p", 32),
		},
		"previous version not below current": {
			"TEMPORA_MAILBOX_KEY_VERSION": "2", "TEMPORA_MAILBOX_PREVIOUS_KEY": strings.Repeat("p", 32),
			"TEMPORA_MAILBOX_PREVIOUS_KEY_VERSION": "2",
		},
		"local part too short":      {"TEMPORA_MAILBOX_LOCAL_PART_LENGTH": "6"},
		"short admin key":           {"TEMPORA_ADMIN_KEY": "short"},
		"bad admin network":         {"TEMPORA_ADMIN_ALLOWED_NETWORKS": "10.0.0.0/8,office"},
		"session shorter than idle": {"TEMPORA_ADMIN_IDLE_TIMEOUT": "2h", "TEMPORA_ADMIN_SESSION_LIFETIME": "1h"},
		"mailer status not http":    {"TEMPORA_MAILER_STATUS_URL": "ftp://mailer/status"},
		"webhook with credentials":  {"TEMPORA_ALERT_WEBHOOK_URL": "https://user:pw@hooks.example/x"},
		"backup interval too short": {"TEMPORA_BACKUP_INTERVAL": "10m"},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := load(env); err == nil {
				t.Fatal("expected configuration error")
			}
		})
	}
	if _, err := load(map[string]string{
		"TEMPORA_MAILBOX_KEY_VERSION": "2", "TEMPORA_MAILBOX_PREVIOUS_KEY": strings.Repeat("p", 32),
		"TEMPORA_MAILBOX_PREVIOUS_KEY_VERSION": "1",
	}); err != nil {
		t.Fatalf("valid rotation config rejected: %v", err)
	}
}

func TestConfigDomainHealthAndStrategy(t *testing.T) {
	c, err := load(map[string]string{
		"TEMPORA_DOMAIN_STRATEGY":    "preferred",
		"TEMPORA_DOMAIN_PREFERRED":   "Main.Example",
		"TEMPORA_DOMAIN_EXPECTED_MX": "mx1.example., MX2.example",
		"TEMPORA_DOMAIN_PUBLIC_IPS":  "203.0.113.10, ::ffff:198.51.100.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.DomainStrategy != "preferred" || c.DomainPreferred != "main.example" || len(c.ExpectedMX) != 2 ||
		c.ExpectedMX[1] != "mx2.example" || c.PublicIPs[1].String() != "198.51.100.1" || !c.HealthChecks {
		t.Fatalf("config = %+v", c)
	}
	for name, env := range map[string]map[string]string{
		"preferred without domain": {"TEMPORA_DOMAIN_STRATEGY": "preferred"},
		"unknown strategy":         {"TEMPORA_DOMAIN_STRATEGY": "random"},
		"bad MX":                   {"TEMPORA_DOMAIN_EXPECTED_MX": "not valid"},
		"bad IP":                   {"TEMPORA_DOMAIN_PUBLIC_IPS": "300.1.1.1"},
		"interval too short":       {"TEMPORA_DOMAIN_HEALTH_INTERVAL": "5s"},
	} {
		if _, err := load(env); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestConfigPreviewOrigins(t *testing.T) {
	cases := []struct {
		preview, app string
		ok           bool
	}{
		{"", "", true}, // previews disabled
		{"https://preview.example", "https://app.example", true},
		{"http://127.0.0.1:8089/", "http://localhost:8088", true},
		{"https://preview.example", "", false},                        // app origin required
		{"http://localhost:8089", "http://localhost:8088", false},     // same host, different port: shared cookies
		{"https://APP.example", "https://app.example", false},         // same host
		{"https://preview.example/v", "https://app.example", false},   // not an origin
		{"ftp://preview.example", "https://app.example", false},       // scheme
		{"https://u:p@preview.example", "https://app.example", false}, // userinfo
		{"https://preview.example", "app.example", false},
	}
	for _, c := range cases {
		errs := validatePreviewOrigins(strings.TrimSuffix(c.preview, "/"), c.app)
		if (len(errs) == 0) != c.ok {
			t.Errorf("preview=%q app=%q: errs=%v, want ok=%v", c.preview, c.app, errs, c.ok)
		}
	}
}

func TestConfigAdministration(t *testing.T) {
	c, err := load(map[string]string{
		"TEMPORA_ADMIN_ALLOWED_NETWORKS": "192.0.2.0/24, 2001:db8::1, 10.1.2.3/8",
		"TEMPORA_BACKUP_INTERVAL":        "0",
		"TEMPORA_MAILER_STATUS_URL":      "http://mailer:8082/internal/v1/status",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(c.AdminNetworks); got != "[192.0.2.0/24 2001:db8::1/128 10.0.0.0/8]" {
		t.Errorf("networks = %s", got)
	}
	if c.BackupInterval != 0 || c.BackupKeep != 7 || c.AdminIdleTimeout != 30*time.Minute || c.AdminKey != "" {
		t.Errorf("unexpected: %+v", c)
	}
}
