// Command freelaned registers a GitHub runner scale set and runs one ephemeral
// runner per assigned job on the local Docker engine.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/actions/scaleset"
	"github.com/actions/scaleset/listener"

	"github.com/thoughts-on-things/freelane-ci/internal/autoscaler"
	"github.com/thoughts-on-things/freelane-ci/internal/docker"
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

	backend := docker.New(docker.UnixClient(cfg.dockerSocket), "http://docker", docker.Config{
		Image: cfg.image,
		// Daemons for different orgs or runner groups can share a host and a scale set name.
		Owner:    fmt.Sprintf("%s#%d", cfg.registration, scaleSet.ID),
		Network:  cfg.network,
		NanoCPUs: cfg.nanoCPUs,
		Memory:   cfg.memory,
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
		Logger:     logger.WithGroup("scaler"),
	})

	logger.Info("listening for jobs", "scale_set", cfg.scaleSet, "id", scaleSet.ID, "max_runners", cfg.maxRunners)
	// Runners are left running on shutdown: they finish their jobs, and the next start adopts idle ones.
	if err := poller.Run(ctx, scaler); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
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
