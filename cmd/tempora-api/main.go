// Command tempora-api runs the Tempora core backend.
//
// Usage:
//
//	tempora-api [serve]     start the public and internal HTTP listeners
//	tempora-api migrate     apply database migrations and exit
//	tempora-api healthcheck probe the local public listener (for Docker)
//	tempora-api version     print the build version
//	tempora-api domains ... manage receiving domains (see "tempora-api help")
//	tempora-api audit       show recent administrative changes
//	tempora-api mailboxes settings ...  view or change mailbox lifetimes and generation
//	tempora-api admin users ...         manage administrator accounts
//	tempora-api backup [run|status]     back up the database now, or show backup status
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/nlunga/tempora/internal/api"
	"github.com/nlunga/tempora/internal/api/admincli"
	"github.com/nlunga/tempora/internal/api/store/sqlite"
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
		fmt.Fprintln(os.Stderr, "tempora-api:", err)
		os.Exit(1)
	}
}

func run(cmd string) error {
	switch cmd {
	case "version":
		fmt.Println(api.Version)
		return nil
	case "healthcheck":
		addr := config.New().String("TEMPORA_API_PUBLIC_ADDR", ":8080")
		return httpx.Probe("http://" + loopback(addr) + "/api/v1/health")
	case "help", "-h", "--help":
		fmt.Println("Usage: tempora-api [serve|migrate|healthcheck|version]\n\n" + admincli.Usage)
		return nil
	case "serve", "migrate", "domains", "audit":
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}

	cfg, err := api.LoadConfig(config.New())
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	logger := logging.New(os.Stderr, "tempora-api", cfg.LogFormat, cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	switch cmd {
	case "migrate":
		db, err := api.OpenDatabase(ctx, cfg, logger)
		if err != nil {
			return err
		}
		return db.Close()
	case "domains", "audit", "admin", "mailboxes", "backup":
		// Admin commands log only warnings so their output stays readable.
		quiet := logging.New(os.Stderr, "tempora-api", "text", "warn")
		db, err := api.OpenDatabase(ctx, cfg, quiet)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()
		svc, err := api.NewServices(sqlite.New(db), cfg, quiet)
		if err != nil {
			return err
		}
		return admincli.New(svc, os.Stdout).Run(ctx, os.Args[1:])
	}
	logger.Info("starting", "version", api.Version)
	return api.Run(ctx, cfg, logger)
}

// loopback turns a listen address such as ":8080" into "127.0.0.1:8080".
func loopback(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	return addr
}
