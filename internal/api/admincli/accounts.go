package admincli

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nlunga/tempora/internal/api/admin"
	"github.com/nlunga/tempora/internal/api/backup"
	"github.com/nlunga/tempora/internal/api/settings"
)

// generatePassword returns a random passphrase (~120 bits) shown once.
func generatePassword() string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, 24)
	_, _ = rand.Read(b) // crypto/rand never fails on supported platforms
	var sb strings.Builder
	for i, v := range b {
		if i > 0 && i%6 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(alphabet[int(v)%len(alphabet)])
	}
	return sb.String()
}

// password reads one line from stdin (--password-stdin) or generates one.
func (c *CLI) password(fromStdin bool) (pw string, generated bool, err error) {
	if !fromStdin {
		return generatePassword(), true, nil
	}
	line, err := bufio.NewReader(c.in).ReadString('\n')
	if err != nil && line == "" {
		return "", false, errors.New("no password on standard input")
	}
	return strings.TrimRight(line, "\r\n"), false, nil
}

func (c *CLI) adminCmd(ctx context.Context, args []string) error {
	if len(args) < 2 || args[0] != "users" {
		return usageErr("usage: tempora-api admin users <subcommand>")
	}
	acc := c.svc.Accounts
	sub, args := args[1], args[2:]
	switch sub {
	case "list":
		if _, err := parse(flag.NewFlagSet("list", flag.ContinueOnError), args, 0); err != nil {
			return err
		}
		users, err := acc.ListUsers(ctx)
		if err != nil {
			return err
		}
		if len(users) == 0 {
			c.printf("No administrator accounts. Create one with: tempora-api admin users add <name> --role=admin\n")
			return nil
		}
		now := c.now()
		tw := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "USERNAME\tROLE\tMFA\tLAST LOGIN\tSTATUS")
		for _, u := range users {
			status := "active"
			if u.LockedUntil != nil && u.LockedUntil.After(now) {
				status = "locked until " + u.LockedUntil.UTC().Format(time.RFC3339)
			}
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", u.Username, u.Role, yesNo(u.MFAEnabled), ago(now, u.LastLoginAt), status)
		}
		return tw.Flush()
	case "add":
		fs := flag.NewFlagSet("add", flag.ContinueOnError)
		actor := actorFlag(fs)
		role := fs.String("role", admin.RoleViewer, "")
		stdin := fs.Bool("password-stdin", false, "")
		pos, err := parse(fs, args, 1)
		if err != nil {
			return err
		}
		pw, generated, err := c.password(*stdin)
		if err != nil {
			return err
		}
		u, err := acc.CreateUser(ctx, *actor, pos[0], pw, *role)
		if err != nil {
			return err
		}
		c.printf("Created %s (%s).\n", u.Username, u.Role)
		if generated {
			c.printf("Password (shown once, store it securely): %s\n", pw)
		}
		return nil
	case "passwd":
		fs := flag.NewFlagSet("passwd", flag.ContinueOnError)
		actor := actorFlag(fs)
		stdin := fs.Bool("password-stdin", false, "")
		pos, err := parse(fs, args, 1)
		if err != nil {
			return err
		}
		pw, generated, err := c.password(*stdin)
		if err != nil {
			return err
		}
		if err := acc.SetPassword(ctx, *actor, pos[0], pw); err != nil {
			return err
		}
		c.printf("Password changed; existing sessions were signed out.\n")
		if generated {
			c.printf("New password (shown once, store it securely): %s\n", pw)
		}
		return nil
	case "role":
		fs := flag.NewFlagSet("role", flag.ContinueOnError)
		actor := actorFlag(fs)
		pos, err := parse(fs, args, 2)
		if err != nil {
			return err
		}
		if err := acc.SetRole(ctx, *actor, pos[0], pos[1]); err != nil {
			return err
		}
		c.printf("%s is now %s.\n", pos[0], pos[1])
		return nil
	case "mfa":
		fs := flag.NewFlagSet("mfa", flag.ContinueOnError)
		actor := actorFlag(fs)
		issuer := fs.String("issuer", "Tempora", "")
		pos, err := parse(fs, args, 2)
		if err != nil {
			return err
		}
		switch pos[0] {
		case "enable":
			secret, uri, err := acc.EnableMFA(ctx, *actor, pos[1], *issuer)
			if err != nil {
				return err
			}
			c.printf("MFA enabled for %s. Add it to an authenticator app (shown once):\n  Secret: %s\n  URI:    %s\n", pos[1], secret, uri)
			return nil
		case "disable":
			if err := acc.DisableMFA(ctx, *actor, pos[1]); err != nil {
				return err
			}
			c.printf("MFA disabled for %s.\n", pos[1])
			return nil
		}
		return usageErr("mfa takes enable or disable")
	case "unlock", "revoke", "remove":
		fs := flag.NewFlagSet(sub, flag.ContinueOnError)
		actor := actorFlag(fs)
		pos, err := parse(fs, args, 1)
		if err != nil {
			return err
		}
		switch sub {
		case "unlock":
			err = acc.Unlock(ctx, *actor, pos[0])
		case "revoke":
			var n int
			if n, err = acc.RevokeSessions(ctx, *actor, pos[0]); err == nil {
				c.printf("Signed out %d session(s).\n", n)
			}
		case "remove":
			err = acc.DeleteUser(ctx, *actor, pos[0])
		}
		if err != nil {
			return err
		}
		if sub != "revoke" {
			c.printf("Done.\n")
		}
		return nil
	}
	return usageErr("unknown admin users subcommand " + sub)
}

func (c *CLI) mailboxesCmd(ctx context.Context, args []string) error {
	if len(args) < 1 || args[0] != "settings" {
		return usageErr("usage: tempora-api mailboxes settings [options]")
	}
	fs := flag.NewFlagSet("settings", flag.ContinueOnError)
	actor := actorFlag(fs)
	lifetime := fs.Duration("lifetime", 0, "")
	maxLifetime := fs.Duration("max-lifetime", 0, "")
	maxExt := fs.Int("max-extensions", 0, "")
	perClient := fs.Int("max-per-client", 0, "")
	generation := fs.Bool("generation", true, "")
	reset := fs.Bool("reset", false, "")
	if _, err := parse(fs, args[1:], 0); err != nil {
		return err
	}
	var u settings.MailboxUpdate
	changed := false
	fs.Visit(func(f *flag.Flag) {
		changed = changed || (f.Name != "actor" && f.Name != "reset")
		switch f.Name {
		case "lifetime":
			u.Lifetime = lifetime
		case "max-lifetime":
			u.MaxLifetime = maxLifetime
		case "max-extensions":
			u.MaxExtensions = maxExt
		case "max-per-client":
			u.MaxPerClient = perClient
		case "generation":
			u.GenerationEnabled = generation
		}
	})
	var (
		m   settings.Mailbox
		err error
	)
	switch {
	case *reset:
		m, err = c.svc.Settings.ResetMailboxSettings(ctx, *actor)
	case changed:
		m, err = c.svc.Settings.UpdateMailboxSettings(ctx, *actor, u)
	default:
		m, err = c.svc.Settings.MailboxSettings(ctx)
	}
	if err != nil {
		return err
	}
	c.printf("Address generation:      %s\nMailbox lifetime:        %s\nMaximum lifetime:        %s\nExtensions allowed:      %d\nAddresses per browser:   %d\n",
		map[bool]string{true: "enabled", false: "DISABLED"}[m.GenerationEnabled], m.Lifetime, m.MaxLifetime, m.MaxExtensions, m.MaxPerClient)
	return nil
}

func (c *CLI) backupCmd(ctx context.Context, args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	actor := actorFlag(fs)
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	var (
		st  backup.Status
		err error
	)
	switch sub {
	case "run":
		st, err = c.svc.Backups.Run(ctx, *actor)
	case "status":
		st, err = c.svc.Backups.Status(ctx)
	default:
		return usageErr("backup takes run or status")
	}
	if st.LastAttempt == nil && err == nil {
		c.printf("No backup has been made yet.\n")
	}
	if st.LastSuccess != nil {
		c.printf("Last successful backup: %s (%s, %d bytes)\n", st.LastSuccess.UTC().Format(time.RFC3339), st.LastFile, st.LastSizeBytes)
	}
	if st.LastError != "" {
		c.printf("Last attempt failed:    %s\n", st.LastError)
	}
	schedule := "disabled"
	if st.ScheduleEnabled {
		schedule = fmt.Sprintf("every %s, keeping %d", time.Duration(st.IntervalSeconds)*time.Second, st.Keep)
	}
	c.printf("Schedule:               %s\nBackups on disk:        %d\n", schedule, st.Files)
	return err
}
