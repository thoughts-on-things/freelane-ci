// Command freelane-agent runs runners for the Freelane control plane, on a
// server or on someone's own computer as a workstation. It needs an outbound
// connection to the control plane and nothing else: no GitHub credentials and
// no open ports.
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
	"github.com/thoughts-on-things/freelane-ci/internal/engine"
)

const usage = `freelane-agent runs GitHub Actions jobs for a Freelane control plane.

Make this computer a workstation that runs your own jobs:
  up <url>                 connect it, set up what it can run, and start it in the background
  status                   show whether it takes jobs now, and why not
  pause [for]              take no new jobs, for a while (such as 2h) or until you resume
  resume                   take jobs again
  image import <vhdx>      Windows: run Windows jobs in VMs made from this Hyper-V disk
  uninstall                stop it and disconnect this computer
  run                      serve jobs in the foreground, as the background service does
  version                  print the version

On a server, run it with no command and FREELANE_* variables set.
Docs: https://github.com/thoughts-on-things/freelane-ci/blob/main/docs/workstations.md
`

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	if len(os.Args) < 2 {
		err = serveServer(ctx, logger)
	} else {
		err = command(ctx, os.Args[1], os.Args[2:], logger)
	}
	if errors.Is(err, errUsage) {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "freelane-agent:", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("usage")

func command(ctx context.Context, name string, args []string, logger *slog.Logger) error {
	switch name {
	case "up":
		return up(ctx, args)
	case "status":
		return status(ctx, args)
	case "pause":
		return pause(ctx, args)
	case "resume":
		return resume(ctx, args)
	case "image":
		if len(args) == 0 || args[0] != "import" {
			return errUsage
		}
		return importImage(ctx, args[1:])
	case "uninstall":
		return uninstall(ctx, args)
	case "run":
		return runCommand(ctx, args, logger)
	case "version", "--version":
		fmt.Println(version())
		return nil
	}
	return errUsage
}

// serveServer runs a server's agent, configured by FREELANE_* variables.
func serveServer(ctx context.Context, logger *slog.Logger) error {
	vars := map[string]string{}
	for _, kv := range os.Environ() {
		if key, value, ok := strings.Cut(kv, "="); ok {
			vars[key] = value
		}
	}
	cfg, err := load(vars)
	if err != nil {
		return err
	}
	return run(ctx, cfg, logger)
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
	var observe func([]engine.Container)
	if cfg.CacheURL != "" {
		runners := cache.NewRunners()
		if err := serveCache(ctx, cfg, control, runners, client, logger); err != nil {
			return err
		}
		env = append(env, "ACTIONS_RESULTS_URL="+cfg.CacheURL)
		observe = func(containers []engine.Container) {
			byAddr := map[string]string{}
			for _, c := range containers {
				if c.Addr != "" {
					byAddr[c.Addr] = c.Name
				}
			}
			runners.Set(byAddr)
		}
	}

	dockerClient, err := docker.Client(cfg.DockerHost)
	if err != nil {
		return err
	}
	engine := docker.New(dockerClient, "http://docker", docker.Config{Agent: id.AgentID, Network: cfg.Network, Env: env})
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
