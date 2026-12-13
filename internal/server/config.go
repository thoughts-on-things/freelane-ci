// Package server wires the control plane together and serves it.
package server

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/thoughts-on-things/freelane-ci/internal/console"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
	"github.com/thoughts-on-things/freelane-ci/internal/s3"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

// The runner and agent images are published beside every control plane build.
const (
	runnerRepository = "ghcr.io/thoughts-on-things/freelane-runner"
	agentRepository  = "ghcr.io/thoughts-on-things/freelane-agent"
)

// published is an image released with a control plane build. Its tag never
// moves, so a machine's cached copy is never stale. A build without a version,
// such as go run, has none.
func published(repository, version string) string {
	if version == "" || version == "dev" {
		return ""
	}
	return repository + ":" + version
}

// RunnerImage is the runner image pools of a control plane build use unless
// they set one. Without a published one, pools must name an image.
func RunnerImage(version string) string { return published(runnerRepository, version) }

// Config is the control plane's configuration, from FREELANE_* variables.
type Config struct {
	DatabaseURL string
	// Listen is the address the API listens on.
	Listen    string
	PublicURL *url.URL
	AppID     string
	AppKey    string
	Pools     []store.Pool
	// Workstations is nil unless the pools file turns workstations on.
	Workstations *store.Workstations

	// GitHub sign-in, when Auth is "github".
	Auth               string
	GitHubClientID     string
	GitHubClientSecret string
	GitHubOrg          string
	GitHubTeam         string
	// GitHubAdminTeam's members are admins, with GitHub sign-in.
	GitHubAdminTeam string
	// Admins are more admins' logins, or proxy user names.
	Admins []string
	// TrustedProxies are the web services' addresses: only they may name
	// the user (proxy sign-in) and the client's address.
	TrustedProxies []netip.Prefix

	// Cache is zero when the control plane serves no cache.
	Cache        s3.Config
	CachePrefix  string
	CacheMaxSize int64

	JobRetention time.Duration

	// AgentSetup goes into the dashboard's command for a new machine.
	AgentSetup console.AgentSetup
}

// poolFile is the pools file's shape; schemas/pools.schema.json describes it
// for editors, and a test keeps the two in step.
type poolFile struct {
	Pools        map[string]poolSpec `yaml:"pools"`
	Workstations *workstationSpec    `yaml:"workstations"`
}

type workstationSpec struct {
	Scope         string `yaml:"scope"`
	RunnerGroupID int    `yaml:"runner_group_id"`
	MaxRunners    int    `yaml:"max_runners"`
	Image         string `yaml:"image"`
	Enroll        string `yaml:"enroll"`
}

// defaultWorkstationRunners caps an owner's jobs on one platform at once,
// across their machines, unless the pools file says otherwise.
const defaultWorkstationRunners = 4

type poolSpec struct {
	Scope         string  `yaml:"scope"`
	RunnerGroupID int     `yaml:"runner_group_id"`
	Arch          string  `yaml:"arch"`
	Image         string  `yaml:"image"`
	CPUs          float64 `yaml:"cpus"`
	Memory        string  `yaml:"memory"`
	MinRunners    int     `yaml:"min_runners"`
	MaxRunners    int     `yaml:"max_runners"`
}

var (
	// A scope is an org login or owner/name.
	scopePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*(/[A-Za-z0-9_.-]+)?$`)
)

// origin reads an https address with no path, or http on localhost.
func origin(name, raw, what string) (*url.URL, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "":
		return nil, fmt.Errorf("set %s to %s", name, what)
	case u.Scheme != "https" && (u.Scheme != "http" || !isLoopback(u.Hostname())):
		return nil, fmt.Errorf("%s must use https unless it is on localhost, got %q", name, u)
	}
	u.Path = ""
	return u, nil
}

// Load reads the configuration of a control plane build. readFile reads the
// pools file.
func Load(getenv func(string) string, readFile func(string) ([]byte, error), version string) (Config, error) {
	cfg := Config{
		DatabaseURL: getenv("FREELANE_DATABASE_URL"),
		Listen:      or(getenv("FREELANE_LISTEN"), ":8080"),
		AppID:       getenv("FREELANE_APP_ID"),
		AppKey:      getenv("FREELANE_APP_KEY"),
		Auth:        getenv("FREELANE_AUTH"),
	}
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if cfg.DatabaseURL == "" {
		fail("set FREELANE_DATABASE_URL to a Postgres URL, such as postgres://freelane@db:5432/freelane")
	}
	if cfg.AppID == "" || cfg.AppKey == "" {
		fail("set FREELANE_APP_ID and FREELANE_APP_KEY to the GitHub App's ID and private key")
	}
	if _, _, err := net.SplitHostPort(cfg.Listen); err != nil {
		fail("FREELANE_LISTEN must be host:port such as :8080, got %q", cfg.Listen)
	}
	public, err := origin("FREELANE_PUBLIC_URL", getenv("FREELANE_PUBLIC_URL"), "the dashboard's address, such as https://ci.example.com")
	if err != nil {
		errs = append(errs, err)
	}
	cfg.PublicURL = public
	cfg.AgentSetup.Image = published(agentRepository, version)
	if raw := getenv("FREELANE_AGENT_URL"); raw != "" {
		agents, err := origin("FREELANE_AGENT_URL", raw, "the address agents dial, such as https://agents.example.com")
		if err != nil {
			errs = append(errs, err)
		} else {
			cfg.AgentSetup.URL = agents.String()
		}
	}

	// Without the web service's addresses, every request through it would
	// share one client address, and so one rate limit.
	for _, cidr := range strings.FieldsFunc(getenv("FREELANE_TRUSTED_PROXIES"), isSeparator) {
		prefix, err := netip.ParsePrefix(cidr)
		if addr, addrErr := netip.ParseAddr(cidr); addrErr == nil {
			prefix, err = addr.Prefix(addr.BitLen())
		}
		if err != nil {
			fail("FREELANE_TRUSTED_PROXIES must list the web service's addresses or CIDRs such as 10.0.0.0/8, got %q", cidr)
			continue
		}
		cfg.TrustedProxies = append(cfg.TrustedProxies, prefix.Masked())
	}
	if len(cfg.TrustedProxies) == 0 {
		fail("set FREELANE_TRUSTED_PROXIES to the web service's addresses or CIDRs, such as 172.30.0.0/24")
	}
	cfg.Admins = strings.FieldsFunc(getenv("FREELANE_ADMINS"), isSeparator)

	switch cfg.Auth {
	case "github":
		cfg.GitHubClientID, cfg.GitHubClientSecret = getenv("FREELANE_GITHUB_CLIENT_ID"), getenv("FREELANE_GITHUB_CLIENT_SECRET")
		cfg.GitHubOrg, cfg.GitHubTeam = getenv("FREELANE_GITHUB_ORG"), getenv("FREELANE_GITHUB_TEAM")
		cfg.GitHubAdminTeam = getenv("FREELANE_GITHUB_ADMIN_TEAM")
		if cfg.GitHubClientID == "" || cfg.GitHubClientSecret == "" || cfg.GitHubOrg == "" {
			fail("GitHub sign-in needs FREELANE_GITHUB_CLIENT_ID, FREELANE_GITHUB_CLIENT_SECRET and FREELANE_GITHUB_ORG")
		}
		if cfg.GitHubAdminTeam == "" && len(cfg.Admins) == 0 {
			fail("name the admins, who may enroll and revoke agents: set FREELANE_GITHUB_ADMIN_TEAM to a team slug in FREELANE_GITHUB_ORG, or FREELANE_ADMINS to GitHub logins")
		}
	case "proxy":
		if len(cfg.Admins) == 0 {
			fail("name the admins, who may enroll and revoke agents: set FREELANE_ADMINS to the user names your sign-in proxy sends")
		}
	default:
		fail("set FREELANE_AUTH to github or proxy, got %q", cfg.Auth)
	}

	if cfg.Cache, cfg.CachePrefix, cfg.CacheMaxSize, err = loadCache(getenv); err != nil {
		errs = append(errs, err)
	}
	days, err := intVar(getenv, "FREELANE_JOB_RETENTION_DAYS", 90)
	if err != nil || days < 1 {
		fail("FREELANE_JOB_RETENTION_DAYS must be a whole number of days, at least 1")
	}
	cfg.JobRetention = time.Duration(days) * 24 * time.Hour

	if cfg.Pools, cfg.Workstations, err = loadPools(getenv, readFile, RunnerImage(version)); err != nil {
		errs = append(errs, err)
	}
	// A workstation's owner is matched against the GitHub login that starts
	// each job, which only GitHub sign-in vouches for.
	if cfg.Workstations != nil && cfg.Auth != "github" {
		fail("workstations need FREELANE_AUTH=github, so each one's owner is a GitHub login")
	}
	cfg.AgentSetup.Downloads = or(getenv("FREELANE_AGENT_DOWNLOADS"), "/usr/share/freelane/agents")
	return cfg, errors.Join(errs...)
}

func loadCache(getenv func(string) string) (s3.Config, string, int64, error) {
	cfg := s3.Config{
		Endpoint:  getenv("FREELANE_CACHE_S3_ENDPOINT"),
		Bucket:    getenv("FREELANE_CACHE_S3_BUCKET"),
		Region:    or(getenv("FREELANE_CACHE_S3_REGION"), "auto"),
		AccessKey: getenv("FREELANE_CACHE_S3_ACCESS_KEY_ID"),
		SecretKey: getenv("FREELANE_CACHE_S3_SECRET_ACCESS_KEY"),
	}
	if cfg.Endpoint == "" && cfg.Bucket == "" && cfg.AccessKey == "" && cfg.SecretKey == "" {
		return s3.Config{}, "", 0, nil
	}
	if cfg.Endpoint == "" || cfg.Bucket == "" || cfg.AccessKey == "" || cfg.SecretKey == "" {
		return s3.Config{}, "", 0, errors.New("the cache needs FREELANE_CACHE_S3_ENDPOINT, FREELANE_CACHE_S3_BUCKET, " +
			"FREELANE_CACHE_S3_ACCESS_KEY_ID and FREELANE_CACHE_S3_SECRET_ACCESS_KEY")
	}
	if endpoint, err := url.Parse(cfg.Endpoint); err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" {
		return s3.Config{}, "", 0, fmt.Errorf("FREELANE_CACHE_S3_ENDPOINT must be a URL such as https://s3.us-east-1.amazonaws.com, got %q", cfg.Endpoint)
	}
	prefix := or(getenv("FREELANE_CACHE_S3_PREFIX"), "freelane/")
	size, err := ParseBytes(or(getenv("FREELANE_CACHE_MAX_SIZE"), "10g"))
	if err != nil {
		return s3.Config{}, "", 0, fmt.Errorf("FREELANE_CACHE_MAX_SIZE: %w", err)
	}
	return cfg, prefix, size, nil
}

// loadPools reads FREELANE_POOLS_YAML, or else the file FREELANE_POOLS_FILE names.
func loadPools(getenv func(string) string, readFile func(string) ([]byte, error), defaultImage string) ([]store.Pool, *store.Workstations, error) {
	source, data := "FREELANE_POOLS_YAML", []byte(getenv("FREELANE_POOLS_YAML"))
	if len(data) == 0 {
		source = or(getenv("FREELANE_POOLS_FILE"), "/etc/freelane/pools.yaml")
		var err error
		if data, err = readFile(source); err != nil {
			return nil, nil, fmt.Errorf("reading pools from %s: %w (set FREELANE_POOLS_YAML or FREELANE_POOLS_FILE)", source, err)
		}
	}
	pools, ws, err := ParsePools(data, defaultImage)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", source, err)
	}
	return pools, ws, nil
}

// ParsePools reads a pools file: its pools, and its workstation settings,
// nil unless it has some. Unknown fields are errors, so typos fail loudly.
// Pools without an image, and workstations' Linux guests, get defaultImage,
// which must then be set.
func ParsePools(data []byte, defaultImage string) ([]store.Pool, *store.Workstations, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var file poolFile
	if err := decoder.Decode(&file); err != nil {
		return nil, nil, fmt.Errorf("parsing pools: %w", err)
	}
	if len(file.Pools) == 0 && file.Workstations == nil {
		return nil, nil, errors.New("define at least one pool under the pools key, or turn on workstations")
	}
	var pools []store.Pool
	var errs []error
	var ws *store.Workstations
	if file.Workstations != nil {
		w, err := file.Workstations.settings(defaultImage)
		if err != nil {
			errs = append(errs, fmt.Errorf("workstations: %w", err))
		}
		ws = &w
	}
	for name, spec := range file.Pools {
		p, err := spec.pool(name, defaultImage)
		if err != nil {
			errs = append(errs, fmt.Errorf("pool %s: %w", name, err))
			continue
		}
		pools = append(pools, p)
	}
	slices.SortFunc(pools, func(a, b store.Pool) int { return strings.Compare(a.Name, b.Name) })
	if err := errors.Join(errs...); err != nil {
		return nil, nil, err
	}
	return pools, ws, nil
}

func (s workstationSpec) settings(defaultImage string) (store.Workstations, error) {
	w := store.Workstations{
		Scope: s.Scope, RunnerGroupID: max(s.RunnerGroupID, 1), MaxRunners: s.MaxRunners, Image: or(s.Image, defaultImage),
		AdminsOnly: s.Enroll == "admins",
	}
	if s.MaxRunners == 0 {
		w.MaxRunners = defaultWorkstationRunners
	}
	switch {
	case !scopePattern.MatchString(s.Scope):
		return w, fmt.Errorf("scope must be an org login or owner/name, got %q", s.Scope)
	case w.MaxRunners < 1:
		return w, errors.New("max_runners must be at least 1")
	case s.Enroll != "" && s.Enroll != "members" && s.Enroll != "admins":
		return w, fmt.Errorf("enroll must be members or admins, got %q", s.Enroll)
	case w.Image == "":
		return w, errors.New("set image, the runner image for Linux guests: this control plane build has no version, so none is published for it")
	}
	return w, nil
}

func (s poolSpec) pool(name, defaultImage string) (store.Pool, error) {
	p := store.Pool{
		Name: name, Scope: s.Scope, RunnerGroupID: max(s.RunnerGroupID, 1), Arch: or(s.Arch, "amd64"),
		Image: or(s.Image, defaultImage), NanoCPUs: int64(s.CPUs * 1e9), MinRunners: s.MinRunners, MaxRunners: s.MaxRunners,
	}
	switch {
	case p.Image == "":
		return p, errors.New("set image: this control plane build has no version, so no runner image is published with it")
	case !protocol.PoolName.MatchString(name):
		return p, errors.New("names use lowercase letters, digits and dashes, up to 40 characters")
	case !scopePattern.MatchString(s.Scope):
		return p, fmt.Errorf("scope must be an org login or owner/name, got %q", s.Scope)
	case p.Arch != "amd64" && p.Arch != "arm64":
		return p, fmt.Errorf("arch must be amd64 or arm64, got %q", p.Arch)
	case s.CPUs < 0:
		return p, errors.New("cpus must be positive")
	case p.MinRunners < 0 || p.MaxRunners < 1 || p.MinRunners > p.MaxRunners:
		return p, errors.New("max_runners must be at least 1 and at least min_runners")
	}
	if s.Memory != "" {
		var err error
		if p.MemoryBytes, err = ParseBytes(s.Memory); err != nil {
			return p, fmt.Errorf("memory: %w", err)
		}
	}
	return p, nil
}

// ParseBytes reads sizes like 512m or 3g, as Docker's --memory does.
func ParseBytes(raw string) (int64, error) {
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

func intVar(getenv func(string) string, key string, fallback int) (int, error) {
	raw := getenv(key)
	if raw == "" {
		return fallback, nil
	}
	return strconv.Atoi(raw)
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

func isSeparator(r rune) bool { return r == ',' || r == ' ' }

func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
