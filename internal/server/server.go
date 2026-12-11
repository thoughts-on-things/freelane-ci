package server

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/actions/scaleset"

	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/archives"
	"github.com/thoughts-on-things/freelane-ci/internal/auth"
	"github.com/thoughts-on-things/freelane-ci/internal/console"
	"github.com/thoughts-on-things/freelane-ci/internal/dispatch"
	"github.com/thoughts-on-things/freelane-ci/internal/github"
	"github.com/thoughts-on-things/freelane-ci/internal/janitor"
	"github.com/thoughts-on-things/freelane-ci/internal/pool"
	"github.com/thoughts-on-things/freelane-ci/internal/s3"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

// Run serves the control plane until ctx ends.
func Run(ctx context.Context, cfg Config, logger *slog.Logger) error {
	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.SyncPools(ctx, cfg.Pools); err != nil {
		return err
	}

	client := &http.Client{Timeout: 30 * time.Second}
	app, err := github.NewApp(cfg.AppID, cfg.AppKey, client, github.DefaultAPIURL, time.Now)
	if err != nil {
		return err
	}
	var arch *archives.Archives
	if cfg.Cache.Bucket != "" {
		arch = archives.New(s3.New(cfg.Cache, client, time.Now), cfg.CachePrefix, s3.MaxPutSize)
	}
	holder, err := replicaID()
	if err != nil {
		return err
	}

	authCfg := auth.Config{PublicURL: cfg.PublicURL, Org: cfg.GitHubOrg, Team: cfg.GitHubTeam, TrustedProxies: cfg.TrustedProxies}
	if cfg.Auth == "github" {
		authCfg.GitHub = signIn{
			OAuth: github.OAuth{ClientID: cfg.GitHubClientID, ClientSecret: cfg.GitHubClientSecret, WebURL: github.DefaultWebURL, APIURL: github.DefaultAPIURL, Client: client},
			App:   app,
		}
	}
	guard := auth.New(authCfg, db, time.Now, logger)
	services := console.New(db, app, github.NewOIDC(github.ActionsIssuer, cfg.PublicURL.String(), client, time.Now), guard, time.Now, logger)
	handler := Handler(db, dispatch.New(db, app, arch, time.Now, logger), services, guard)

	// Background work must end before the database closes: the pool manager
	// releases its leases and closes its message sessions on the way out.
	var background sync.WaitGroup
	defer background.Wait()
	// Runs before the wait, so returning on a serve error stops the work too.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	background.Go(func() { db.Listen(ctx, func(err error) { logger.Error("listening for changes", "error", err) }) })
	background.Go(func() {
		pool.NewManager(db, sessions{app}, holder, pool.DefaultTiming, time.Now, logger).Run(ctx, poolNames(cfg.Pools))
	})
	background.Go(func() {
		janitor.New(janitor.Config{JobRetention: cfg.JobRetention, Archives: arch, CacheMaxSize: cfg.CacheMaxSize}, db, app, holder, time.Now, logger).Run(ctx)
	})

	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", cfg.Listen, err)
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	logger.Info("control plane listening", "addr", listener.Addr().String(), "public_url", cfg.PublicURL.String(), "replica", holder, "pools", len(cfg.Pools))
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case err := <-served:
		return fmt.Errorf("serving: %w", err)
	case <-ctx.Done():
	}
	// Streams end with ctx; give unary calls a moment to finish.
	shutdown, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if err := server.Shutdown(shutdown); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("shutting down: %w", err)
	}
	return nil
}

// Handler routes every endpoint of the control plane.
func Handler(db *store.Store, agents *dispatch.Service, services *console.Services, guard *auth.Auth) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(freelanev1connect.NewAgentServiceHandler(agents))
	mux.Handle(freelanev1connect.NewCapacityServiceHandler(services))
	for _, route := range []func() (string, http.Handler){
		func() (string, http.Handler) { return freelanev1connect.NewFleetServiceHandler(services) },
		func() (string, http.Handler) { return freelanev1connect.NewAgentsServiceHandler(services) },
		func() (string, http.Handler) { return freelanev1connect.NewSessionServiceHandler(services) },
	} {
		path, h := route()
		mux.Handle(path, guard.Require(h))
	}
	guard.Routes(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := db.Ping(r.Context()); err != nil {
			http.Error(w, "database unreachable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

// replicaID names this replica in leases and message sessions.
func replicaID() (string, error) {
	host, err := os.Hostname()
	if err != nil {
		return "", fmt.Errorf("reading hostname: %w", err)
	}
	return host + "-" + strings.ToLower(rand.Text()[:6]), nil
}

func poolNames(pools []store.Pool) []string {
	names := make([]string, len(pools))
	for i, p := range pools {
		names[i] = p.Name
	}
	return names
}

// signIn joins the OAuth exchange and the App's membership check for auth.
type signIn struct {
	github.OAuth
	*github.App
}

// sessions opens scale set message sessions for the pools.
type sessions struct{ *github.App }

func (s sessions) OpenSession(ctx context.Context, scope string, scaleSetID int64, owner string) (pool.Session, error) {
	client, err := s.ScaleSets(ctx, scope)
	if err != nil {
		return nil, err
	}
	session, err := client.MessageSessionClient(ctx, int(scaleSetID), owner)
	if err != nil {
		return nil, fmt.Errorf("opening message session: %w", err)
	}
	return session, nil
}

var _ pool.Session = (*scaleset.MessageSessionClient)(nil)
