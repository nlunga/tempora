// Command tempora-mailer runs the Tempora email processing engine.
//
// Usage:
//
//	tempora-mailer [serve]     start the engine
//	tempora-mailer healthcheck probe the local health endpoint (for Docker)
//	tempora-mailer version     print the build version
//	tempora-mailer queue ...   inspect the queue and recover failed jobs
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/nlunga/tempora/internal/mailer"
	"github.com/nlunga/tempora/internal/mailer/queuecli"
	"github.com/nlunga/tempora/internal/platform/config"
	"github.com/nlunga/tempora/internal/platform/httpx"
	"github.com/nlunga/tempora/internal/platform/logging"
)

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if err := run(cmd); err != nil {
		fmt.Fprintln(os.Stderr, "tempora-mailer:", err)
		os.Exit(1)
	}
}

func run(cmd string) error {
	switch cmd {
	case "version":
		fmt.Println(mailer.Version)
		return nil
	case "healthcheck":
		addr := config.New().String("TEMPORA_MAILER_HTTP_ADDR", ":8082")
		if strings.HasPrefix(addr, ":") {
			addr = "127.0.0.1" + addr
		}
		return httpx.Probe("http://" + addr + "/healthz")
	case "help", "-h", "--help":
		fmt.Println("Usage: tempora-mailer [serve|healthcheck|version]\n\n" + queuecli.Usage)
		return nil
	case "serve", "queue":
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}

	cfg, err := mailer.LoadConfig(config.New())
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	logger := logging.New(os.Stderr, "tempora-mailer", cfg.LogFormat, cfg.LogLevel)
	if cmd == "queue" {
		// Keep CLI output readable: only warnings and errors are logged.
		logger = logging.New(os.Stderr, "tempora-mailer", "text", "warn")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	svc, err := mailer.New(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer func() {
		if err := svc.Close(); err != nil {
			logger.Error("closing service", "error", err)
		}
	}()
	if cmd == "queue" {
		return (&queuecli.CLI{Queue: svc.Queue, Out: os.Stdout, Now: time.Now}).Run(ctx, os.Args[2:])
	}
	logger.Info("starting", "version", mailer.Version)
	return svc.Run(ctx)
}
