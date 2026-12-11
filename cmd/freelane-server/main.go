// Command freelane-server is the Freelane control plane: it holds the GitHub
// App key, listens to every pool's scale set, places runners on agents, and
// serves the dashboard API.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/thoughts-on-things/freelane-ci/internal/server"
)

// buildVersion is set at build time with -ldflags "-X main.buildVersion=...".
var buildVersion = "dev"

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := server.Load(os.Getenv, os.ReadFile, buildVersion)
	if err == nil {
		err = server.Run(ctx, cfg, logger)
	}
	if err != nil {
		logger.Error("freelane-server stopped", "error", err)
		os.Exit(1)
	}
}
