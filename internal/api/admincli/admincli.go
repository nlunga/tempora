// Package admincli implements the administrative subcommands of
// tempora-api (domains, settings, audit).
//
// The CLI runs inside the api container (`docker compose exec api
// tempora-api domains ...`), so using it requires host access. Every change
// is audited. It talks to the same database as the running server, and
// changes take effect immediately without a restart.
package admincli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nlunga/tempora/internal/api"
	"github.com/nlunga/tempora/internal/api/domain"
	"github.com/nlunga/tempora/internal/api/settings"
)

// Usage describes the admin commands.
const Usage = `Domain administration:
  tempora-api domains list
  tempora-api domains show <domain>
  tempora-api domains add <domain> [options] [--skip-check]
  tempora-api domains update <domain> [options]
  tempora-api domains enable <domain>
  tempora-api domains disable <domain> [--stop-receiving]
  tempora-api domains check <domain>
  tempora-api domains set-health <domain> <unknown|healthy|degraded|failing> [--detail text]
  tempora-api domains remove <domain>
  tempora-api domains settings [--user-selection=true|false] [--strategy=name] [--preferred=domain] [--reset]
  tempora-api audit [--limit n]

Mailbox settings (apply immediately to new addresses and later extensions):
  tempora-api mailboxes settings [--generation=true|false] [--lifetime=2h] [--max-lifetime=24h]
                                 [--max-extensions=n] [--max-per-client=n] [--reset]

Backups (copies of the core database in TEMPORA_BACKUP_DIR):
  tempora-api backup run        back up now (also runs on TEMPORA_BACKUP_INTERVAL)
  tempora-api backup status

Administrator accounts (passwords are generated and shown once unless --password-stdin):
  tempora-api admin users list
  tempora-api admin users add <username> [--role=admin|viewer] [--password-stdin]
  tempora-api admin users passwd <username> [--password-stdin]
  tempora-api admin users role <username> <admin|viewer>
  tempora-api admin users mfa <enable|disable> <username>
  tempora-api admin users unlock <username>
  tempora-api admin users revoke <username>     sign out all sessions
  tempora-api admin users remove <username>

Domain options:
  --selectable=true|false     visitors may choose this domain
  --accepts-mail=true|false   false rejects all mail for the domain
  --health-check=true|false   run automatic DNS health checks
  --weight=n                  rotation weight 0-10000 (0 = out of automatic rotation)
  --max-size=bytes            per-domain message size limit (0 = use the global limit)

Every command accepts --actor=name (recorded in the audit log; default "cli").
Strategies: ` + "least_recently_used, weighted_random, preferred"

// Commands are the top-level commands Run accepts.
var Commands = []string{"domains", "audit", "admin", "mailboxes", "backup"}

// IsCommand reports whether name is one of Commands.
func IsCommand(name string) bool { return slices.Contains(Commands, name) }

// CLI runs admin commands against the services.
type CLI struct {
	svc *api.Services
	in  io.Reader
	out io.Writer
	now func() time.Time
}

// New returns a CLI writing to out.
func New(svc *api.Services, out io.Writer) *CLI {
	return &CLI{svc: svc, in: os.Stdin, out: out, now: time.Now}
}

// Run executes one command, e.g. ["domains", "list"].
func (c *CLI) Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageErr("missing command")
	}
	switch args[0] {
	case "audit":
		return c.auditCmd(ctx, args[1:])
	case "admin":
		return c.adminCmd(ctx, args[1:])
	case "mailboxes":
		return c.mailboxesCmd(ctx, args[1:])
	case "backup":
		return c.backupCmd(ctx, args[1:])
	case "domains":
		if len(args) < 2 {
			return usageErr("missing domains subcommand")
		}
		return c.domainsCmd(ctx, args[1], args[2:])
	}
	return usageErr("unknown command " + args[0])
}

// ErrUsage marks invalid invocations.
var ErrUsage = errors.New("usage")

func usageErr(msg string) error { return fmt.Errorf("%w: %s\n\n%s", ErrUsage, msg, Usage) }

// parse splits "<positional...> --flags" and parses the flags.
func parse(fs *flag.FlagSet, args []string, positional int) ([]string, error) {
	fs.SetOutput(io.Discard)
	if len(args) < positional {
		return nil, usageErr(fmt.Sprintf("%s needs %d argument(s)", fs.Name(), positional))
	}
	for _, a := range args[:positional] {
		if strings.HasPrefix(a, "-") {
			return nil, usageErr(fmt.Sprintf("%s needs %d argument(s) before options", fs.Name(), positional))
		}
	}
	if err := fs.Parse(args[positional:]); err != nil {
		return nil, usageErr(err.Error())
	}
	if fs.NArg() > 0 {
		return nil, usageErr("unexpected argument " + fs.Arg(0))
	}
	return args[:positional], nil
}

type domainFlags struct {
	fs                                 *flag.FlagSet
	selectable, acceptsMail, healthChk bool
	weight                             int
	maxSize                            int64
}

func newDomainFlags(name string) *domainFlags {
	f := &domainFlags{fs: flag.NewFlagSet(name, flag.ContinueOnError)}
	f.fs.BoolVar(&f.selectable, "selectable", true, "")
	f.fs.BoolVar(&f.acceptsMail, "accepts-mail", true, "")
	f.fs.BoolVar(&f.healthChk, "health-check", true, "")
	f.fs.IntVar(&f.weight, "weight", 100, "")
	f.fs.Int64Var(&f.maxSize, "max-size", 0, "")
	return f
}

// options returns only the options explicitly given.
func (f *domainFlags) options() domain.Options {
	var o domain.Options
	f.fs.Visit(func(fl *flag.Flag) {
		switch fl.Name {
		case "selectable":
			o.UserSelectable = &f.selectable
		case "accepts-mail":
			o.AcceptsMail = &f.acceptsMail
		case "health-check":
			o.HealthCheckEnabled = &f.healthChk
		case "weight":
			o.Weight = &f.weight
		case "max-size":
			o.MaxMessageBytes = &f.maxSize
		}
	})
	return o
}

func actorFlag(fs *flag.FlagSet) *string {
	return fs.String("actor", "cli", "")
}

func (c *CLI) domainsCmd(ctx context.Context, sub string, args []string) error {
	admin := c.svc.Admin
	switch sub {
	case "list":
		fs := flag.NewFlagSet("list", flag.ContinueOnError)
		if _, err := parse(fs, args, 0); err != nil {
			return err
		}
		return c.list(ctx)

	case "show":
		fs := flag.NewFlagSet("show", flag.ContinueOnError)
		pos, err := parse(fs, args, 1)
		if err != nil {
			return err
		}
		return c.show(ctx, pos[0])

	case "add", "update":
		f := newDomainFlags(sub)
		actor := actorFlag(f.fs)
		skip := f.fs.Bool("skip-check", false, "")
		pos, err := parse(f.fs, args, 1)
		if err != nil {
			return err
		}
		var d domain.Domain
		if sub == "add" {
			d, err = admin.Add(ctx, *actor, pos[0], f.options())
		} else {
			d, err = admin.Update(ctx, *actor, pos[0], f.options())
		}
		if err != nil {
			return err
		}
		c.printf("%s: saved.\n", d.Name)
		if sub == "add" && !*skip && d.HealthCheckEnabled && c.svc.HealthChecks {
			return c.check(ctx, d.Name)
		}
		return nil

	case "enable", "disable":
		fs := flag.NewFlagSet(sub, flag.ContinueOnError)
		actor := actorFlag(fs)
		stop := false
		if sub == "disable" {
			fs.BoolVar(&stop, "stop-receiving", false, "")
		}
		pos, err := parse(fs, args, 1)
		if err != nil {
			return err
		}
		status := domain.StatusActive
		if sub == "disable" {
			status = domain.StatusDisabled
		}
		d, err := admin.SetStatus(ctx, *actor, pos[0], status)
		if err != nil {
			return err
		}
		if stop {
			off := false
			if d, err = admin.Update(ctx, *actor, d.Name, domain.Options{AcceptsMail: &off}); err != nil {
				return err
			}
		}
		switch {
		case sub == "enable":
			c.printf("%s: enabled for new addresses.\n", d.Name)
			if !d.AcceptsMail {
				c.printf("Note: receiving is stopped. Resume it with: tempora-api domains update %s --accepts-mail=true\n", d.Name)
			}
		case !d.AcceptsMail:
			c.printf("%s: disabled; all mail for it is now rejected.\n", d.Name)
		default:
			c.printf("%s: disabled for new addresses; existing mailboxes keep receiving until they expire.\n", d.Name)
		}
		return nil

	case "check":
		fs := flag.NewFlagSet("check", flag.ContinueOnError)
		pos, err := parse(fs, args, 1)
		if err != nil {
			return err
		}
		return c.check(ctx, pos[0])

	case "set-health":
		fs := flag.NewFlagSet("set-health", flag.ContinueOnError)
		actor := actorFlag(fs)
		detail := fs.String("detail", "", "")
		pos, err := parse(fs, args, 2)
		if err != nil {
			return err
		}
		d, err := admin.SetHealth(ctx, *actor, pos[0], pos[1], *detail)
		if err != nil {
			return err
		}
		c.printf("%s: health set to %s.\n", d.Name, d.HealthStatus)
		if d.HealthCheckEnabled && c.svc.HealthChecks {
			c.printf("Note: automatic checks are on and will overwrite this. Turn them off with --health-check=false.\n")
		}
		return nil

	case "remove":
		fs := flag.NewFlagSet("remove", flag.ContinueOnError)
		actor := actorFlag(fs)
		pos, err := parse(fs, args, 1)
		if err != nil {
			return err
		}
		if err := admin.Remove(ctx, *actor, pos[0]); err != nil {
			if errors.Is(err, domain.ErrInUse) {
				return fmt.Errorf("%w; disable it instead (addresses and their records must age out first)", err)
			}
			return err
		}
		c.printf("%s: removed.\n", pos[0])
		return nil

	case "settings":
		return c.settingsCmd(ctx, args)
	}
	return usageErr("unknown domains subcommand " + sub)
}

func (c *CLI) printf(format string, args ...any) { _, _ = fmt.Fprintf(c.out, format, args...) }

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func ago(now time.Time, t *time.Time) string {
	if t == nil {
		return "never"
	}
	return now.Sub(*t).Truncate(time.Second).String() + " ago"
}

func (c *CLI) list(ctx context.Context) error {
	all, err := c.svc.Admin.List(ctx)
	if err != nil {
		return err
	}
	if len(all) == 0 {
		c.printf("No domains. Add one with: tempora-api domains add <domain>\n")
		return nil
	}
	tw := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "DOMAIN\tSTATUS\tRECEIVING\tHEALTH\tSELECTABLE\tWEIGHT\tACTIVE ADDRESSES\tNEW ADDRESSES")
	for _, d := range all {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%s\n", d.Name, d.Status, yesNo(d.AcceptsMail),
			d.HealthStatus, yesNo(d.UserSelectable), d.Weight, d.ActiveAddresses, yesNo(d.Eligible()))
	}
	return tw.Flush()
}

func (c *CLI) show(ctx context.Context, name string) error {
	d, err := c.svc.Admin.Get(ctx, name)
	if err != nil {
		return err
	}
	now := c.now()
	maxSize := "global limit"
	if d.MaxMessageBytes != nil {
		maxSize = fmt.Sprintf("%d bytes", *d.MaxMessageBytes)
	}
	tw := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	rows := [][2]string{
		{"Domain", d.Name},
		{"Status", d.Status},
		{"New addresses", yesNo(d.Eligible())},
		{"Receiving", yesNo(d.AcceptsMail)},
		{"User selectable", yesNo(d.UserSelectable)},
		{"Rotation weight", fmt.Sprint(d.Weight)},
		{"Max message size", maxSize},
		{"Health", d.HealthStatus},
		{"Health detail", d.HealthDetail},
		{"Health checked", ago(now, d.HealthCheckedAt)},
		{"Automatic checks", yesNo(d.HealthCheckEnabled && c.svc.HealthChecks)},
		{"Last assigned", ago(now, d.LastAssignedAt)},
		{"Last received", ago(now, d.LastReceivedAt)},
	}
	for _, r := range rows {
		_, _ = fmt.Fprintf(tw, "%s:\t%s\n", r[0], r[1])
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	events, err := c.svc.Admin.History(ctx, d.Name, 10)
	if err != nil {
		return err
	}
	if len(events) > 0 {
		c.printf("\nRecent health changes:\n")
		for _, e := range events {
			c.printf("  %s  %-8s  %s\n", e.CreatedAt.Format(time.RFC3339), e.Status, e.Detail)
		}
	}
	return nil
}

func (c *CLI) check(ctx context.Context, raw string) error {
	name, err := domain.NormalizeName(raw)
	if err != nil {
		return err
	}
	rep := c.svc.Health.Check(ctx, name)
	for _, f := range rep.Findings {
		c.printf("[%-4s] %-7s %s\n", f.Level, f.Check, f.Message)
	}
	c.printf("Result: %s\n", rep.Status)
	d, err := c.svc.Store.GetDomainByName(ctx, name)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		c.printf("(%s is not configured in Tempora; result not saved.)\n", name)
		return nil
	case err != nil:
		return err
	case !d.HealthCheckEnabled:
		c.printf("(Automatic checks are off for %s; result not saved.)\n", name)
		return nil
	}
	_, err = c.svc.Store.RecordHealth(ctx, d.ID, rep.Status, rep.Summary(), c.now())
	return err
}

func (c *CLI) settingsCmd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("settings", flag.ContinueOnError)
	actor := actorFlag(fs)
	userSel := fs.Bool("user-selection", true, "")
	strategy := fs.String("strategy", "", "")
	preferred := fs.String("preferred", "", "")
	reset := fs.Bool("reset", false, "")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	var u settings.DomainUpdate
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "user-selection":
			u.UserSelection = userSel
		case "strategy":
			u.Strategy = strategy
		case "preferred":
			u.Preferred = preferred
		}
	})
	var (
		set domain.Settings
		err error
	)
	switch {
	case *reset:
		set, err = c.svc.Settings.ResetDomainSettings(ctx, *actor)
	case u.UserSelection != nil || u.Strategy != nil || u.Preferred != nil:
		set, err = c.svc.Settings.UpdateDomainSettings(ctx, *actor, u)
	default:
		set, err = c.svc.Settings.DomainSettings(ctx)
	}
	if err != nil {
		return err
	}
	preferredName := set.Preferred
	if preferredName == "" {
		preferredName = "(none)"
	}
	c.printf("User domain selection: %s\nRotation strategy:     %s\nPreferred domain:      %s\n",
		yesNo(set.UserSelection), set.Strategy, preferredName)
	return nil
}

func (c *CLI) auditCmd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	limit := fs.Int("limit", 20, "")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if *limit < 1 || *limit > 1000 {
		return usageErr("--limit must be between 1 and 1000")
	}
	events, err := c.svc.Audit.Recent(ctx, *limit)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "TIME\tACTOR\tACTION\tTARGET\tDETAILS")
	for _, e := range events {
		var parts []string
		for k, v := range e.Details {
			parts = append(parts, fmt.Sprintf("%s=%v", k, v))
		}
		slices.Sort(parts)
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", e.CreatedAt.Format(time.RFC3339), e.Actor, e.Action, e.Target,
			strings.Join(parts, " "))
	}
	return tw.Flush()
}
