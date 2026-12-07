package main

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/cache"
)

const (
	defaultImage = "ghcr.io/thoughts-on-things/freelane-runner:latest"
	// defaultResultsURL is the ACTIONS_RESULTS_URL GitHub gives jobs on github.com.
	defaultResultsURL = "https://results-receiver.actions.githubusercontent.com/"
)

// Scale set names become the runs-on label and prefix container names.
var scaleSetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

type config struct {
	appID  string
	appKey string
	// registration is where the scale set registers: an org or repository URL.
	registration string
	// installation is the API path that finds the App's installation for that scope.
	installation  string
	scaleSet      string
	runnerGroupID int
	minRunners    int
	maxRunners    int
	image         string
	network       string
	nanoCPUs      int64
	memory        int64
	dockerSocket  string
	// dashboardAddr is where the dashboard and its API listen.
	dashboardAddr string
	cache         cacheConfig
}

// cacheConfig is zero when the cache is off.
type cacheConfig struct {
	// url is where runners reach the cache, given to them as ACTIONS_RESULTS_URL.
	url      string
	listen   string
	dir      string
	maxSize  int64
	upstream string
	// s3 is used when s3.Bucket is set; otherwise archives stay in dir.
	s3 cache.S3Config
}

// loadConfig reads FREELANE_* variables, using the same names as the JIT broker where they overlap.
func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		appID: getenv("FREELANE_APP_ID"),
		// Secret stores often flatten newlines.
		appKey:   strings.ReplaceAll(getenv("FREELANE_APP_KEY"), `\n`, "\n"),
		scaleSet: getenv("FREELANE_SCALE_SET"),
		image:    or(getenv("FREELANE_RUNNER_IMAGE"), defaultImage),
		network:  getenv("FREELANE_RUNNER_NETWORK"),
		// Local only by default: the dashboard has no login of its own.
		dashboardAddr: or(getenv("FREELANE_DASHBOARD_ADDR"), "127.0.0.1:7878"),
	}
	if cfg.appID == "" || cfg.appKey == "" {
		return config{}, errors.New("set FREELANE_APP_ID and FREELANE_APP_KEY")
	}

	org, repo := getenv("FREELANE_ORG"), getenv("FREELANE_REPO")
	switch {
	case org != "" && repo != "":
		return config{}, errors.New("set FREELANE_ORG or FREELANE_REPO, not both")
	case org != "":
		cfg.registration = "https://github.com/" + org
		cfg.installation = "orgs/" + org + "/installation"
	case repo != "":
		if owner, name, ok := strings.Cut(repo, "/"); !ok || owner == "" || name == "" || strings.Contains(name, "/") {
			return config{}, fmt.Errorf("FREELANE_REPO must be owner/name, got %q", repo)
		}
		cfg.registration = "https://github.com/" + repo
		cfg.installation = "repos/" + repo + "/installation"
	default:
		return config{}, errors.New("set FREELANE_ORG or FREELANE_REPO")
	}

	if !scaleSetName.MatchString(cfg.scaleSet) {
		return config{}, fmt.Errorf("FREELANE_SCALE_SET must be a label such as freelane-pool, got %q", cfg.scaleSet)
	}

	var err error
	if cfg.runnerGroupID, err = intVar(getenv, "FREELANE_RUNNER_GROUP_ID", 1); err != nil {
		return config{}, err
	}
	if cfg.minRunners, err = intVar(getenv, "FREELANE_MIN_RUNNERS", 0); err != nil {
		return config{}, err
	}
	if cfg.maxRunners, err = intVar(getenv, "FREELANE_MAX_RUNNERS", 1); err != nil {
		return config{}, err
	}
	if cfg.runnerGroupID < 1 || cfg.minRunners < 0 || cfg.maxRunners < 1 {
		return config{}, errors.New("FREELANE_RUNNER_GROUP_ID and FREELANE_MAX_RUNNERS must be at least 1, FREELANE_MIN_RUNNERS at least 0")
	}
	if cfg.maxRunners < cfg.minRunners {
		return config{}, errors.New("FREELANE_MAX_RUNNERS must be at least FREELANE_MIN_RUNNERS")
	}

	if cpus := getenv("FREELANE_RUNNER_CPUS"); cpus != "" {
		value, err := strconv.ParseFloat(cpus, 64)
		if err != nil || value <= 0 {
			return config{}, fmt.Errorf("FREELANE_RUNNER_CPUS must be a positive number such as 2 or 1.5, got %q", cpus)
		}
		cfg.nanoCPUs = int64(value * 1e9)
	}
	if memory := getenv("FREELANE_RUNNER_MEMORY"); memory != "" {
		if cfg.memory, err = parseBytes(memory); err != nil {
			return config{}, fmt.Errorf("FREELANE_RUNNER_MEMORY: %w", err)
		}
	}

	host := or(getenv("DOCKER_HOST"), "unix:///var/run/docker.sock")
	socket, ok := strings.CutPrefix(host, "unix://")
	if !ok || socket == "" {
		return config{}, fmt.Errorf("DOCKER_HOST must be a unix:// socket, got %q", host)
	}
	cfg.dockerSocket = socket

	if _, _, err := net.SplitHostPort(cfg.dashboardAddr); err != nil {
		return config{}, fmt.Errorf("FREELANE_DASHBOARD_ADDR must be host:port such as 127.0.0.1:7878, got %q", cfg.dashboardAddr)
	}
	if cfg.cache, err = loadCacheConfig(getenv, cfg.scope()+"/"+cfg.scaleSet+"/"); err != nil {
		return config{}, err
	}
	return cfg, nil
}

// loadCacheConfig reads FREELANE_CACHE_* variables. The bucket prefix defaults
// to one per daemon, because the index in it has a single writer.
func loadCacheConfig(getenv func(string) string, defaultPrefix string) (cacheConfig, error) {
	s3 := cache.S3Config{
		Endpoint:  getenv("FREELANE_CACHE_S3_ENDPOINT"),
		Bucket:    getenv("FREELANE_CACHE_S3_BUCKET"),
		Region:    or(getenv("FREELANE_CACHE_S3_REGION"), "us-east-1"),
		Prefix:    or(getenv("FREELANE_CACHE_S3_PREFIX"), defaultPrefix),
		AccessKey: getenv("FREELANE_CACHE_S3_ACCESS_KEY_ID"),
		SecretKey: getenv("FREELANE_CACHE_S3_SECRET_ACCESS_KEY"),
	}
	raw := getenv("FREELANE_CACHE_URL")
	if raw == "" {
		if s3.Bucket != "" || s3.Endpoint != "" {
			return cacheConfig{}, errors.New("set FREELANE_CACHE_URL to turn the cache on")
		}
		return cacheConfig{}, nil
	}

	target, err := url.Parse(raw)
	if err != nil || target.Scheme != "http" || target.Host == "" || strings.Trim(target.Path, "/") != "" {
		return cacheConfig{}, fmt.Errorf("FREELANE_CACHE_URL must be an http:// address runners reach, such as http://freelaned:8080, got %q", raw)
	}
	port := or(target.Port(), "80")
	cfg := cacheConfig{
		url:      "http://" + target.Host + "/",
		listen:   ":" + port,
		dir:      or(getenv("FREELANE_CACHE_DIR"), "/var/lib/freelane/cache"),
		upstream: or(getenv("FREELANE_CACHE_UPSTREAM"), defaultResultsURL),
	}
	if cfg.maxSize, err = parseBytes(or(getenv("FREELANE_CACHE_MAX_SIZE"), "10g")); err != nil {
		return cacheConfig{}, fmt.Errorf("FREELANE_CACHE_MAX_SIZE: %w", err)
	}
	if upstream, err := url.Parse(cfg.upstream); err != nil || upstream.Scheme != "https" || upstream.Host == "" {
		return cacheConfig{}, fmt.Errorf("FREELANE_CACHE_UPSTREAM must be an https:// URL, got %q", cfg.upstream)
	}

	if s3.Bucket != "" || s3.Endpoint != "" {
		if s3.Bucket == "" || s3.Endpoint == "" || s3.AccessKey == "" || s3.SecretKey == "" {
			return cacheConfig{}, errors.New("an S3 cache needs FREELANE_CACHE_S3_ENDPOINT, FREELANE_CACHE_S3_BUCKET, " +
				"FREELANE_CACHE_S3_ACCESS_KEY_ID and FREELANE_CACHE_S3_SECRET_ACCESS_KEY")
		}
		if endpoint, err := url.Parse(s3.Endpoint); err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" {
			return cacheConfig{}, fmt.Errorf("FREELANE_CACHE_S3_ENDPOINT must be a URL such as https://s3.us-east-1.amazonaws.com, got %q", s3.Endpoint)
		}
		cfg.s3 = s3
	}
	return cfg, nil
}

// scope is the org login or owner/name the scale set is registered to.
func (c config) scope() string {
	return strings.TrimPrefix(c.registration, "https://github.com/")
}

// settings describes the pool in the variables that configure it. The App ID
// and key stay out.
func (c config) settings() []*freelanev1.Setting {
	scope, scopeName := c.scope(), "FREELANE_ORG"
	if strings.Contains(scope, "/") {
		scopeName = "FREELANE_REPO"
	}
	cpus := ""
	if c.nanoCPUs > 0 {
		cpus = strconv.FormatFloat(float64(c.nanoCPUs)/1e9, 'f', -1, 64)
	}
	return []*freelanev1.Setting{
		{Name: scopeName, Value: scope, Help: "registered to"},
		{Name: "FREELANE_SCALE_SET", Value: c.scaleSet, Help: "scale set and runs-on label"},
		{Name: "FREELANE_MIN_RUNNERS", Value: strconv.Itoa(c.minRunners), Help: "kept warm"},
		{Name: "FREELANE_MAX_RUNNERS", Value: strconv.Itoa(c.maxRunners), Help: "most at once"},
		{Name: "FREELANE_RUNNER_GROUP_ID", Value: strconv.Itoa(c.runnerGroupID), Help: "runner group"},
		{Name: "FREELANE_RUNNER_IMAGE", Value: c.image, Help: "image"},
		{Name: "FREELANE_RUNNER_CPUS", Value: cpus, Help: "cpus per runner"},
		{Name: "FREELANE_RUNNER_MEMORY", Value: formatBytes(c.memory), Help: "memory per runner"},
		{Name: "FREELANE_RUNNER_NETWORK", Value: c.network, Help: "docker network"},
		{Name: "FREELANE_CACHE_URL", Value: strings.TrimSuffix(c.cache.url, "/"), Help: "actions cache, empty when off"},
		{Name: "FREELANE_CACHE_MAX_SIZE", Value: formatBytes(c.cache.maxSize), Help: "cache size"},
		{Name: "FREELANE_CACHE_S3_BUCKET", Value: c.cache.s3.Bucket, Help: "cache bucket, empty for disk"},
	}
}

func intVar(getenv func(string) string, key string, fallback int) (int, error) {
	raw := getenv(key)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number, got %q", key, raw)
	}
	return value, nil
}

// parseBytes reads sizes like 512, 64k, 512m or 3g, as Docker's --memory does.
func parseBytes(raw string) (int64, error) {
	units := map[byte]int64{'k': 1 << 10, 'm': 1 << 20, 'g': 1 << 30}
	number, unit := strings.ToLower(raw), int64(1)
	if n := len(number); n > 0 {
		if scale, ok := units[number[n-1]]; ok {
			number, unit = number[:n-1], scale
		}
	}
	value, err := strconv.ParseInt(number, 10, 64)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("want a size such as 512m or 3g, got %q", raw)
	}
	return value * unit, nil
}

// formatBytes writes sizes the way parseBytes reads them, in the largest exact unit.
func formatBytes(n int64) string {
	if n <= 0 {
		return ""
	}
	for _, u := range []struct {
		suffix string
		size   int64
	}{{"g", 1 << 30}, {"m", 1 << 20}, {"k", 1 << 10}} {
		if n%u.size == 0 {
			return strconv.FormatInt(n/u.size, 10) + u.suffix
		}
	}
	return strconv.FormatInt(n, 10)
}

func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
