// Package queuecli implements `tempora-mailer queue ...`, the operator
// tools for inspecting the ingestion queue and recovering failed jobs.
package queuecli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nlunga/tempora/internal/mailer/queue"
)

// Usage describes the commands.
const Usage = `Queue administration:
  tempora-mailer queue stats
  tempora-mailer queue list [--state=failed] [--limit=50]
  tempora-mailer queue show <job-id>
  tempora-mailer queue retry <job-id>...   requeue specific failed or retrying jobs
  tempora-mailer queue retry --all-failed  requeue every failed job

Requeued jobs are processed by the running mailer within seconds.`

// ErrUsage marks invalid invocations.
var ErrUsage = errors.New("usage")

func usageErr(msg string) error { return fmt.Errorf("%w: %s\n\n%s", ErrUsage, msg, Usage) }

// CLI runs queue commands.
type CLI struct {
	Queue *queue.Queue
	Out   io.Writer
	Now   func() time.Time
}

func (c *CLI) printf(format string, args ...any) { _, _ = fmt.Fprintf(c.Out, format, args...) }

// Run executes args (without the leading "queue").
func (c *CLI) Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageErr("missing queue subcommand")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	switch args[0] {
	case "stats":
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 {
			return usageErr("stats takes no arguments")
		}
		return c.stats(ctx)
	case "list":
		state := fs.String("state", "", "")
		limit := fs.Int("limit", 50, "")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 {
			return usageErr("invalid list arguments")
		}
		if *state != "" && !slices.Contains(queue.States, *state) {
			return usageErr("unknown state " + *state + " (valid: " + strings.Join(queue.States, ", ") + ")")
		}
		if *limit < 1 || *limit > 1000 {
			return usageErr("--limit must be between 1 and 1000")
		}
		return c.list(ctx, *state, *limit)
	case "show":
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 1 {
			return usageErr("show needs one job ID")
		}
		return c.show(ctx, fs.Arg(0))
	case "retry":
		all := fs.Bool("all-failed", false, "")
		if err := fs.Parse(args[1:]); err != nil {
			return usageErr(err.Error())
		}
		if *all == (fs.NArg() > 0) {
			return usageErr("give job IDs or --all-failed")
		}
		n, err := c.Queue.Requeue(ctx, c.Now(), fs.Args()...)
		if err != nil {
			return err
		}
		c.printf("Requeued %d job(s).\n", n)
		return nil
	}
	return usageErr("unknown queue subcommand " + args[0])
}

func (c *CLI) stats(ctx context.Context) error {
	st, err := c.Queue.Stats(ctx)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(c.Out, 0, 0, 2, ' ', 0)
	for _, s := range queue.States {
		_, _ = fmt.Fprintf(tw, "%s\t%d\n", s, st.Counts[s])
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if st.OldestPending != nil {
		c.printf("Oldest unfinished job: %s ago\n", c.Now().Sub(*st.OldestPending).Truncate(time.Second))
	}
	if st.Counts[queue.StateFailed] > 0 {
		c.printf("Failed jobs need attention: tempora-mailer queue list --state=failed\n")
	}
	return nil
}

func (c *CLI) list(ctx context.Context, state string, limit int) error {
	jobs, err := c.Queue.List(ctx, state, limit)
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		c.printf("No jobs.\n")
		return nil
	}
	tw := tabwriter.NewWriter(c.Out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "JOB\tSTATE\tATTEMPTS\tRECEIVED\tSIZE\tLAST ERROR")
	for _, j := range jobs {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%d\t%s\n", j.ID, j.State, j.Attempts,
			j.ReceivedAt.Format(time.RFC3339), j.SizeBytes, clip(j.LastError, 80))
	}
	return tw.Flush()
}

func (c *CLI) show(ctx context.Context, id string) error {
	j, err := c.Queue.Get(ctx, id)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(c.Out, 0, 0, 2, ' ', 0)
	for _, row := range [][2]string{
		{"Job", j.ID}, {"State", j.State}, {"Recipient", j.Recipient},
		{"Attempts", fmt.Sprint(j.Attempts)}, {"Next attempt", j.NextAttempt.Format(time.RFC3339)},
		{"Received", j.ReceivedAt.Format(time.RFC3339)}, {"Size", fmt.Sprintf("%d bytes", j.SizeBytes)},
		{"SHA-256", j.SHA256}, {"Spool file", j.SpoolPath}, {"Stored message", j.MessageID},
		{"Last error", j.LastError},
	} {
		_, _ = fmt.Fprintf(tw, "%s:\t%s\n", row[0], row[1])
	}
	return tw.Flush()
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}
