package api

import (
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
		"local part too short": {"TEMPORA_MAILBOX_LOCAL_PART_LENGTH": "6"},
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
