package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/cache"
)

// serveCache starts the cache server for runners and returns the table of
// running jobs that the scaler keeps current. It stops when ctx ends.
func serveCache(ctx context.Context, cfg cacheConfig, logger *slog.Logger) (*cache.Jobs, error) {
	var store cache.Store
	if cfg.s3.Bucket != "" {
		// No overall timeout: archives can take minutes; requests end with ctx.
		store = cache.NewS3(&http.Client{}, cfg.s3, time.Now)
	} else {
		disk, err := cache.NewDisk(filepath.Join(cfg.dir, "store"))
		if err != nil {
			return nil, err
		}
		store = disk
	}
	upstream, err := url.Parse(cfg.upstream)
	if err != nil {
		return nil, fmt.Errorf("parsing cache upstream: %w", err)
	}

	jobs := cache.NewJobs()
	server, err := cache.New(ctx, cache.Config{
		Store:    store,
		Jobs:     jobs,
		Upstream: upstream,
		Client:   &http.Client{Timeout: time.Minute},
		Staging:  filepath.Join(cfg.dir, "staging"),
		MaxSize:  cfg.maxSize,
		Logger:   logger,
	})
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", cfg.listen)
	if err != nil {
		return nil, fmt.Errorf("listening for cache requests: %w", err)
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
	logger.Info("serving the actions cache", "url", cfg.url, "listen", cfg.listen, "s3", cfg.s3.Bucket != "", "max_size", cfg.maxSize)
	return jobs, nil
}

// refuseRunners keeps jobs away from the dashboard: with the cache on, runners
// share a network with freelaned and could otherwise reach it.
func refuseRunners(jobs *cache.Jobs, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || jobs.Runner(host) {
			http.Error(w, "the dashboard is not available to runners", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
