// Command freelaned registers a GitHub runner scale set, runs one ephemeral
// runner per assigned job on the local Docker engine, and serves a dashboard.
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
	"syscall"
	"time"

	"github.com/actions/scaleset"
	"github.com/actions/scaleset/listener"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/autoscaler"
	"github.com/thoughts-on-things/freelane-ci/internal/cache"
	"github.com/thoughts-on-things/freelane-ci/internal/dashboard"
	"github.com/thoughts-on-things/freelane-ci/internal/docker"
	"github.com/thoughts-on-things/freelane-ci/internal/fleet"
	"github.com/thoughts-on-things/freelane-ci/web"
)

const githubAPI = "https://api.github.com"

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, logger); err != nil {
		logger.Error("freelaned stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	signer, err := appJWT(cfg.appID, cfg.appKey)
	if err != nil {
		return err
	}
	installation, err := installationID(ctx, &http.Client{Timeout: 30 * time.Second}, githubAPI, signer, cfg.installation)
	if err != nil {
		return err
	}
	client, err := scaleset.NewClientWithJWTProvider(scaleset.ClientWithJWTProviderConfig{
		GitHubConfigURL: cfg.registration,
		InstallationID:  installation,
		SystemInfo:      scaleset.SystemInfo{System: "freelane", Subsystem: "freelaned"},
	}, signer)
	if err != nil {
		return fmt.Errorf("creating scale set client: %w", err)
	}

	scaleSet, err := ensureScaleSet(ctx, client, cfg)
	if err != nil {
		return err
	}
	client.SetSystemInfo(scaleset.SystemInfo{System: "freelane", Subsystem: "freelaned", ScaleSetID: scaleSet.ID})

	var runnerEnv []string
	var jobs *cache.Jobs
	var publishJobs func(map[string]string)
	if cfg.cache.url != "" {
		if jobs, err = serveCache(ctx, cfg.cache, logger.WithGroup("cache")); err != nil {
			return err
		}
		// The runner image points jobs at the cache when this is set.
		runnerEnv = []string{"ACTIONS_RESULTS_URL=" + cfg.cache.url}
		publishJobs = jobs.Set
	}

	backend := docker.New(docker.UnixClient(cfg.dockerSocket), "http://docker", docker.Config{
		Image: cfg.image,
		// Daemons for different orgs or runner groups can share a host and a scale set name.
		Owner:    fmt.Sprintf("%s#%d", cfg.registration, scaleSet.ID),
		Network:  cfg.network,
		NanoCPUs: cfg.nanoCPUs,
		Memory:   cfg.memory,
		Env:      runnerEnv,
	})
	logger.Info("pulling runner image", "image", cfg.image)
	if err := backend.Pull(ctx); err != nil {
		return err
	}

	hostname, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("reading hostname for the session owner: %w", err)
	}
	session, err := client.MessageSessionClient(ctx, scaleSet.ID, hostname)
	if err != nil {
		return fmt.Errorf("opening message session: %w", err)
	}
	defer func() {
		if err := session.Close(context.WithoutCancel(ctx)); err != nil {
			logger.Warn("closing message session", "error", err)
		}
	}()

	poller, err := listener.New(session, listener.Config{
		ScaleSetID: scaleSet.ID,
		MaxRunners: cfg.maxRunners,
		Logger:     logger.WithGroup("listener"),
	})
	if err != nil {
		return fmt.Errorf("creating listener: %w", err)
	}
	scaler := autoscaler.New(scaleSetAPI{client, session}, backend, autoscaler.Config{
		ScaleSetID: scaleSet.ID,
		Name:       cfg.scaleSet,
		MinRunners: cfg.minRunners,
		MaxRunners: cfg.maxRunners,
		Jobs:       publishJobs,
		Logger:     logger.WithGroup("scaler"),
	})

	recorder := fleet.New(scaler, &freelanev1.Pool{
		Name:       cfg.scaleSet,
		ScaleSetId: int64(scaleSet.ID),
		Scope:      cfg.scope(),
		MinRunners: int32(cfg.minRunners),
		MaxRunners: int32(cfg.maxRunners),
		Backend:    "docker",
		Settings:   cfg.settings(),
	}, time.Now)

	dashboardHandler := dashboard.Handler(recorder, web.Dist())
	if jobs != nil {
		dashboardHandler = refuseRunners(jobs, dashboardHandler)
	}
	stopDashboard, err := serveDashboard(ctx, logger, cfg.dashboardAddr, dashboardHandler)
	if err != nil {
		return err
	}
	defer stopDashboard()

	logger.Info("listening for jobs", "scale_set", cfg.scaleSet, "id", scaleSet.ID, "max_runners", cfg.maxRunners)
	// Runners are left running on shutdown: they finish their jobs, and the next start adopts idle ones.
	if err := poller.Run(ctx, recorder); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// serveDashboard listens on addr before returning, so a taken port fails the
// start. Open streams end when ctx does.
func serveDashboard(ctx context.Context, logger *slog.Logger, addr string, handler http.Handler) (stop func(), err error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listening for the dashboard on %s: %w", addr, err)
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("dashboard stopped", "error", err)
		}
	}()
	logger.Info("dashboard listening", "url", "http://"+listener.Addr().String())
	return func() {
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			logger.Warn("stopping dashboard", "error", err)
		}
	}, nil
}

// ensureScaleSet reuses the scale set across restarts so queued jobs keep their target.
func ensureScaleSet(ctx context.Context, client *scaleset.Client, cfg config) (*scaleset.RunnerScaleSet, error) {
	existing, err := client.GetRunnerScaleSet(ctx, cfg.runnerGroupID, cfg.scaleSet)
	if err != nil {
		return nil, fmt.Errorf("looking up scale set %s: %w", cfg.scaleSet, err)
	}
	if existing != nil {
		return existing, nil
	}
	created, err := client.CreateRunnerScaleSet(ctx, &scaleset.RunnerScaleSet{
		Name:          cfg.scaleSet,
		RunnerGroupID: cfg.runnerGroupID,
		// The runner image is pinned and rebuilt by Renovate, so runners never self-update.
		RunnerSetting: scaleset.RunnerSetting{DisableUpdate: true},
	})
	if err != nil {
		return nil, fmt.Errorf("creating scale set %s: %w", cfg.scaleSet, err)
	}
	return created, nil
}

// scaleSetAPI joins the two scale set clients into the autoscaler's view of GitHub.
type scaleSetAPI struct {
	*scaleset.Client
	*scaleset.MessageSessionClient
}
