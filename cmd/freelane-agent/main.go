// Command freelane-agent runs a node's runners for the Freelane control plane.
// It needs the node's Docker socket and an outbound connection to the control
// plane, and nothing else: no GitHub credentials and no open ports.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/agent"
	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/cache"
	"github.com/thoughts-on-things/freelane-ci/internal/docker"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	vars := map[string]string{}
	for _, kv := range os.Environ() {
		if key, value, ok := strings.Cut(kv, "="); ok {
			vars[key] = value
		}
	}
	cfg, err := load(vars)
	if err == nil {
		err = run(ctx, cfg, logger)
	}
	if err != nil {
		logger.Error("freelane-agent stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config, logger *slog.Logger) error {
	// No overall timeout: the command stream stays open, and archive uploads
	// can take minutes. Calls end with their context.
	client := &http.Client{}
	id, err := agent.LoadOrEnroll(ctx, freelanev1connect.NewAgentServiceClient(client, cfg.ServerURL), cfg.StateDir, cfg.EnrollmentToken)
	if err != nil {
		return err
	}
	logger = logger.With("agent", id.Name)
	control := agent.NewClient(client, cfg.ServerURL, id.Credential)

	env := slices.Clone(cfg.RunnerEnv)
	var observe func([]docker.Container)
	if cfg.CacheURL != "" {
		runners := cache.NewRunners()
		if err := serveCache(ctx, cfg, control, runners, client, logger); err != nil {
			return err
		}
		env = append(env, "ACTIONS_RESULTS_URL="+cfg.CacheURL)
		observe = func(containers []docker.Container) {
			byAddr := map[string]string{}
			for _, c := range containers {
				if c.Addr != "" {
					byAddr[c.Addr] = c.Name
				}
			}
			runners.Set(byAddr)
		}
	}

	engine := docker.New(docker.UnixClient(cfg.DockerSocket), "http://docker", docker.Config{Agent: id.AgentID, Network: cfg.Network, Env: env})
	a := agent.New(agent.Config{
		Client: control,
		Engine: engine,
		Offer: &freelanev1.ConnectRequest{
			Arch: runtime.GOARCH, Slots: int32(cfg.Slots), Pools: cfg.Pools, Version: version(), Cache: cfg.CacheURL != "",
		},
		Observe: observe,
		Logger:  logger,
	})
	logger.Info("freelane-agent starting", "server", cfg.ServerURL, "pools", cfg.Pools, "slots", cfg.Slots, "arch", runtime.GOARCH, "cache", cfg.CacheURL != "")
	if err := a.Run(ctx); err != nil {
		return fmt.Errorf("%w (if the agent was revoked, delete %s and enroll it again)", err, filepath.Join(cfg.StateDir, agent.IdentityFile))
	}
	return nil
}

// serveCache serves the actions cache to this node's runners until ctx ends.
func serveCache(ctx context.Context, cfg config, index cache.Index, runners *cache.Runners, client *http.Client, logger *slog.Logger) error {
	server, err := cache.New(cache.Config{
		Index:    index,
		Runners:  runners,
		Upstream: cfg.CacheUpstream,
		Client:   client,
		Staging:  filepath.Join(cfg.StateDir, "cache-staging"),
		Logger:   logger,
	})
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.CacheListen)
	if err != nil {
		return fmt.Errorf("listening for cache requests: %w", err)
	}
	httpServer := &http.Server{Handler: server, ReadHeaderTimeout: 10 * time.Second}
	go server.Run(ctx)
	go func() {
		if err := httpServer.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			logger.Error("cache server stopped", "error", err)
		}
	}()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdown); err != nil {
			logger.Warn("cut cache transfers short at shutdown", "error", err)
		}
	}()
	logger.Info("serving the actions cache", "url", cfg.CacheURL, "listen", cfg.CacheListen)
	return nil
}

// buildVersion is set at build time with -ldflags "-X main.buildVersion=...".
var buildVersion = ""

func version() string {
	if buildVersion != "" {
		return buildVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return "unknown"
}
