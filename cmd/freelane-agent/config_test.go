package main

import (
	"slices"
	"strings"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(map[string]string{
		"FREELANE_SERVER_URL": "https://freelane.example.com/",
		"FREELANE_POOLS":      "linux, linux-large",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ServerURL != "https://freelane.example.com" || !slices.Equal(cfg.Pools, []string{"linux", "linux-large"}) ||
		cfg.Slots != 1 || cfg.StateDir != "/var/lib/freelane" || cfg.DockerHost != "unix:///var/run/docker.sock" || cfg.CacheURL != "" {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestLoadCache(t *testing.T) {
	cfg, err := load(map[string]string{
		"FREELANE_SERVER_URL":     "http://127.0.0.1:8080",
		"FREELANE_POOLS":          "linux",
		"FREELANE_SLOTS":          "3",
		"FREELANE_RUNNER_NETWORK": "runners",
		"FREELANE_CACHE_URL":      "http://freelane-agent:8081",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CacheURL != "http://freelane-agent:8081/" || cfg.CacheUpstream.String() != defaultResultsURL || cfg.Slots != 3 {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestLoadRunnerEnv(t *testing.T) {
	cfg, err := load(map[string]string{
		"FREELANE_SERVER_URL":               "https://freelane.example.com",
		"FREELANE_POOLS":                    "linux",
		"FREELANE_RUNNER_ENV_BUILDKIT_HOST": "tcp://buildkitd:1234",
		"FREELANE_RUNNER_ENV_TZ":            "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.RunnerEnv, []string{"BUILDKIT_HOST=tcp://buildkitd:1234", "TZ=UTC"}) {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestLoadRejects(t *testing.T) {
	base := map[string]string{"FREELANE_SERVER_URL": "https://freelane.example.com", "FREELANE_POOLS": "linux"}
	for name, tc := range map[string]struct {
		set  map[string]string
		want string
	}{
		"missing server":    {map[string]string{"FREELANE_SERVER_URL": ""}, "FREELANE_SERVER_URL"},
		"bad server":        {map[string]string{"FREELANE_SERVER_URL": "freelane:8080"}, "FREELANE_SERVER_URL"},
		"plain http server": {map[string]string{"FREELANE_SERVER_URL": "http://freelane.example.com:8080"}, "https"},
		"no pools":          {map[string]string{"FREELANE_POOLS": " , "}, "FREELANE_POOLS"},
		"bad pool":          {map[string]string{"FREELANE_POOLS": "Linux"}, "not a pool name"},
		"zero slots":        {map[string]string{"FREELANE_SLOTS": "0"}, "FREELANE_SLOTS"},
		"tcp docker":        {map[string]string{"DOCKER_HOST": "tcp://10.0.0.2:2375"}, "DOCKER_HOST"},
		"cache, no network": {map[string]string{"FREELANE_CACHE_URL": "http://agent:8081/"}, "FREELANE_RUNNER_NETWORK"},
		"reserved env":      {map[string]string{"FREELANE_RUNNER_ENV_FREELANE_JIT_CONFIG": "x"}, "can't be given"},
		"http upstream":     {map[string]string{"FREELANE_CACHE_URL": "http://agent:8081/", "FREELANE_RUNNER_NETWORK": "r", "FREELANE_CACHE_UPSTREAM": "http://x"}, "FREELANE_CACHE_UPSTREAM"},
	} {
		t.Run(name, func(t *testing.T) {
			vars := map[string]string{}
			for k, v := range base {
				vars[k] = v
			}
			for k, v := range tc.set {
				vars[k] = v
			}
			if _, err := load(vars); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %s", err, tc.want)
			}
		})
	}
}
