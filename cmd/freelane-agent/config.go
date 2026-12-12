package main

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
)

// config is the agent's configuration, from FREELANE_* variables.
type config struct {
	ServerURL       string
	EnrollmentToken string
	StateDir        string
	Pools           []string
	Slots           int
	// Network the runners join. The agent must be on it too when the cache is on.
	Network string
	// DockerHost is the Engine's address, a unix:// socket.
	DockerHost string
	// CacheURL is how runners reach this agent's cache; empty turns the cache off.
	CacheURL    string
	CacheListen string
	// CacheUpstream is GitHub's results service, for non-cache calls.
	CacheUpstream *url.URL
	// RunnerEnv is KEY=value pairs every runner gets, from FREELANE_RUNNER_ENV_<KEY>.
	RunnerEnv []string
}

// runnerEnvPrefix passes node-level settings, such as BUILDKIT_HOST, to runners.
const runnerEnvPrefix = "FREELANE_RUNNER_ENV_"

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// defaultResultsURL is the ACTIONS_RESULTS_URL GitHub gives jobs on github.com.
const defaultResultsURL = "https://results-receiver.actions.githubusercontent.com/"

// maxSlots bounds FREELANE_SLOTS to something a single node could run.
const maxSlots = 256

// load reads the agent's configuration from vars, the process environment.
func load(vars map[string]string) (config, error) {
	get := func(key, fallback string) string {
		if v := strings.TrimSpace(vars[key]); v != "" {
			return v
		}
		return fallback
	}
	cfg := config{
		ServerURL:       strings.TrimSuffix(get("FREELANE_SERVER_URL", ""), "/"),
		EnrollmentToken: get("FREELANE_ENROLLMENT_TOKEN", ""),
		StateDir:        get("FREELANE_STATE_DIR", "/var/lib/freelane"),
		Network:         get("FREELANE_RUNNER_NETWORK", ""),
		CacheURL:        get("FREELANE_CACHE_URL", ""),
		CacheListen:     get("FREELANE_CACHE_LISTEN", ":8081"),
	}
	var errs []error
	// The agent's credential travels in every request, so it only goes over
	// TLS, or to the same machine.
	if u, err := url.Parse(cfg.ServerURL); err != nil || u.Host == "" || !secure(u) {
		errs = append(errs, errors.New("FREELANE_SERVER_URL must be the control plane's https URL, such as https://freelane.example.com:8443 (http only on localhost)"))
	}

	for _, p := range strings.Split(get("FREELANE_POOLS", ""), ",") {
		if p = strings.TrimSpace(p); p != "" {
			cfg.Pools = append(cfg.Pools, p)
		}
	}
	if len(cfg.Pools) == 0 {
		errs = append(errs, errors.New("FREELANE_POOLS must name the pools this agent serves, such as linux,linux-large"))
	}
	for _, p := range cfg.Pools {
		if !protocol.PoolName.MatchString(p) {
			errs = append(errs, fmt.Errorf("FREELANE_POOLS: %q is not a pool name", p))
		}
	}

	slots, err := strconv.Atoi(get("FREELANE_SLOTS", "1"))
	if err != nil || slots < 1 || slots > maxSlots {
		errs = append(errs, fmt.Errorf("FREELANE_SLOTS must be a whole number of runners from 1 to %d", maxSlots))
	}
	cfg.Slots = slots

	cfg.DockerHost = get("DOCKER_HOST", "unix:///var/run/docker.sock")
	if socket, ok := strings.CutPrefix(cfg.DockerHost, "unix://"); !ok || socket == "" {
		errs = append(errs, fmt.Errorf("DOCKER_HOST must be a unix:// socket, got %q", cfg.DockerHost))
	}

	if cfg.CacheURL != "" {
		if u, err := url.Parse(cfg.CacheURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, errors.New("FREELANE_CACHE_URL must be the http(s) URL runners reach this agent's cache at, such as http://freelane-agent:8081/"))
		}
		// The toolkit appends paths to ACTIONS_RESULTS_URL as is.
		cfg.CacheURL = strings.TrimSuffix(cfg.CacheURL, "/") + "/"
		upstream, err := url.Parse(get("FREELANE_CACHE_UPSTREAM", defaultResultsURL))
		if err != nil || upstream.Scheme != "https" || upstream.Host == "" {
			errs = append(errs, errors.New("FREELANE_CACHE_UPSTREAM must be an https:// URL"))
		}
		cfg.CacheUpstream = upstream
		if cfg.Network == "" {
			errs = append(errs, errors.New("FREELANE_CACHE_URL needs FREELANE_RUNNER_NETWORK, a network the agent and its runners share"))
		}
	}
	for key, value := range vars {
		name, ok := strings.CutPrefix(key, runnerEnvPrefix)
		if !ok {
			continue
		}
		if !envName.MatchString(name) || strings.HasPrefix(name, "FREELANE_") || name == "ACTIONS_RESULTS_URL" {
			errs = append(errs, fmt.Errorf("%s: runners can't be given %q", key, name))
			continue
		}
		cfg.RunnerEnv = append(cfg.RunnerEnv, name+"="+value)
	}
	slices.Sort(cfg.RunnerEnv)
	return cfg, errors.Join(errs...)
}

// secure reports whether u is https, or http to this machine.
func secure(u *url.URL) bool {
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	if u.Hostname() == "localhost" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}
