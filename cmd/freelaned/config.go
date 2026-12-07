package main

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const defaultImage = "ghcr.io/thoughts-on-things/freelane-runner:latest"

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
	return cfg, nil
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

func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
