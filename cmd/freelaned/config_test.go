package main

import (
	"strings"
	"testing"
)

func env(overrides map[string]string) func(string) string {
	values := map[string]string{
		"FREELANE_APP_ID":    "123",
		"FREELANE_APP_KEY":   "-----BEGIN RSA PRIVATE KEY-----\\nabc\\n-----END RSA PRIVATE KEY-----",
		"FREELANE_ORG":       "my-org",
		"FREELANE_SCALE_SET": "freelane-pool",
	}
	for k, v := range overrides {
		values[k] = v
	}
	return func(key string) string { return values[key] }
}

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := loadConfig(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := config{
		appID:         "123",
		appKey:        "-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY-----",
		registration:  "https://github.com/my-org",
		installation:  "orgs/my-org/installation",
		scaleSet:      "freelane-pool",
		runnerGroupID: 1,
		minRunners:    0,
		maxRunners:    1,
		image:         defaultImage,
		dockerSocket:  "/var/run/docker.sock",
		dashboardAddr: "127.0.0.1:7878",
	}
	if cfg != want {
		t.Fatalf("config = %+v\nwant     %+v", cfg, want)
	}
}

func TestLoadConfigOverrides(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{
		"FREELANE_ORG":             "",
		"FREELANE_REPO":            "my-org/app",
		"FREELANE_MIN_RUNNERS":     "1",
		"FREELANE_MAX_RUNNERS":     "4",
		"FREELANE_RUNNER_GROUP_ID": "3",
		"FREELANE_RUNNER_IMAGE":    "runner:2",
		"FREELANE_RUNNER_NETWORK":  "runners",
		"FREELANE_RUNNER_CPUS":     "1.5",
		"FREELANE_RUNNER_MEMORY":   "3g",
		"DOCKER_HOST":              "unix:///run/docker.sock",
		"FREELANE_DASHBOARD_ADDR":  ":8080",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.registration != "https://github.com/my-org/app" || cfg.installation != "repos/my-org/app/installation" {
		t.Fatalf("scope = %q %q", cfg.registration, cfg.installation)
	}
	if cfg.minRunners != 1 || cfg.maxRunners != 4 || cfg.runnerGroupID != 3 {
		t.Fatalf("sizes = %d %d %d", cfg.minRunners, cfg.maxRunners, cfg.runnerGroupID)
	}
	if cfg.image != "runner:2" || cfg.network != "runners" || cfg.nanoCPUs != 1_500_000_000 || cfg.memory != 3<<30 {
		t.Fatalf("runner = %q %q %d %d", cfg.image, cfg.network, cfg.nanoCPUs, cfg.memory)
	}
	if cfg.dockerSocket != "/run/docker.sock" || cfg.dashboardAddr != ":8080" {
		t.Fatalf("socket = %q, dashboard = %q", cfg.dockerSocket, cfg.dashboardAddr)
	}
}

func TestLoadConfigCacheOnDisk(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{"FREELANE_CACHE_URL": "http://freelaned:8080"}))
	if err != nil {
		t.Fatal(err)
	}
	want := cacheConfig{
		url:      "http://freelaned:8080/",
		listen:   ":8080",
		dir:      "/var/lib/freelane/cache",
		maxSize:  10 << 30,
		upstream: defaultResultsURL,
	}
	if cfg.cache != want {
		t.Fatalf("cache = %+v\nwant    %+v", cfg.cache, want)
	}
}

func TestLoadConfigCacheInS3(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{
		"FREELANE_CACHE_URL":                  "http://freelaned",
		"FREELANE_CACHE_MAX_SIZE":             "50g",
		"FREELANE_CACHE_S3_ENDPOINT":          "https://account.r2.cloudflarestorage.com",
		"FREELANE_CACHE_S3_BUCKET":            "ci-cache",
		"FREELANE_CACHE_S3_ACCESS_KEY_ID":     "key",
		"FREELANE_CACHE_S3_SECRET_ACCESS_KEY": "secret",
	}))
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.cache
	if c.listen != ":80" || c.maxSize != 50<<30 {
		t.Fatalf("cache = %+v", c)
	}
	if c.s3.Bucket != "ci-cache" || c.s3.Region != "us-east-1" || c.s3.Prefix != "my-org/freelane-pool/" {
		t.Fatalf("s3 = %+v, want a per-daemon prefix", c.s3)
	}
}

func TestLoadConfigRejects(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"missing app id", map[string]string{"FREELANE_APP_ID": ""}, "FREELANE_APP_ID"},
		{"missing key", map[string]string{"FREELANE_APP_KEY": ""}, "FREELANE_APP_KEY"},
		{"no scope", map[string]string{"FREELANE_ORG": ""}, "FREELANE_ORG or FREELANE_REPO"},
		{"both scopes", map[string]string{"FREELANE_REPO": "my-org/app"}, "not both"},
		{"bad repo", map[string]string{"FREELANE_ORG": "", "FREELANE_REPO": "app"}, "owner/name"},
		{"missing scale set", map[string]string{"FREELANE_SCALE_SET": ""}, "FREELANE_SCALE_SET"},
		{"scale set with spaces", map[string]string{"FREELANE_SCALE_SET": "my pool"}, "FREELANE_SCALE_SET"},
		{"max below min", map[string]string{"FREELANE_MIN_RUNNERS": "3", "FREELANE_MAX_RUNNERS": "2"}, "at least FREELANE_MIN_RUNNERS"},
		{"zero max", map[string]string{"FREELANE_MAX_RUNNERS": "0"}, "FREELANE_MAX_RUNNERS"},
		{"not a number", map[string]string{"FREELANE_MAX_RUNNERS": "lots"}, "FREELANE_MAX_RUNNERS"},
		{"bad cpus", map[string]string{"FREELANE_RUNNER_CPUS": "-1"}, "FREELANE_RUNNER_CPUS"},
		{"bad memory", map[string]string{"FREELANE_RUNNER_MEMORY": "3q"}, "FREELANE_RUNNER_MEMORY"},
		{"dashboard without port", map[string]string{"FREELANE_DASHBOARD_ADDR": "localhost"}, "FREELANE_DASHBOARD_ADDR"},
		{"tcp docker host", map[string]string{"DOCKER_HOST": "tcp://10.0.0.1:2375"}, "DOCKER_HOST"},
		{"cache url with a path", map[string]string{"FREELANE_CACHE_URL": "http://freelaned:8080/cache"}, "FREELANE_CACHE_URL"},
		{"https cache url", map[string]string{"FREELANE_CACHE_URL": "https://freelaned"}, "FREELANE_CACHE_URL"},
		{"bad cache size", map[string]string{"FREELANE_CACHE_URL": "http://freelaned", "FREELANE_CACHE_MAX_SIZE": "big"}, "FREELANE_CACHE_MAX_SIZE"},
		{"s3 without cache url", map[string]string{"FREELANE_CACHE_S3_BUCKET": "ci-cache"}, "FREELANE_CACHE_URL"},
		{"s3 without keys", map[string]string{
			"FREELANE_CACHE_URL": "http://freelaned", "FREELANE_CACHE_S3_ENDPOINT": "https://s3.example.com", "FREELANE_CACHE_S3_BUCKET": "ci-cache",
		}, "FREELANE_CACHE_S3_ACCESS_KEY_ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadConfig(env(tt.env))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want mention of %q", err, tt.want)
			}
		})
	}
}

func TestParseBytes(t *testing.T) {
	tests := map[string]int64{"512": 512, "64k": 64 << 10, "512m": 512 << 20, "3g": 3 << 30, "2G": 2 << 30}
	for in, want := range tests {
		got, err := parseBytes(in)
		if err != nil || got != want {
			t.Fatalf("parseBytes(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
}

func TestSettingsShowConfigWithoutSecrets(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{
		"FREELANE_MAX_RUNNERS": "4", "FREELANE_RUNNER_CPUS": "1.5", "FREELANE_RUNNER_MEMORY": "3g",
		"FREELANE_CACHE_URL": "http://freelaned:8080", "FREELANE_CACHE_S3_ENDPOINT": "https://s3.example.com",
		"FREELANE_CACHE_S3_BUCKET": "ci-cache", "FREELANE_CACHE_S3_ACCESS_KEY_ID": "key", "FREELANE_CACHE_S3_SECRET_ACCESS_KEY": "s3-secret",
	}))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range cfg.settings() {
		if s.GetHelp() == "" {
			t.Fatalf("%s has no help", s.GetName())
		}
		got[s.GetName()] = s.GetValue()
	}
	want := map[string]string{
		"FREELANE_ORG":             "my-org",
		"FREELANE_SCALE_SET":       "freelane-pool",
		"FREELANE_MIN_RUNNERS":     "0",
		"FREELANE_MAX_RUNNERS":     "4",
		"FREELANE_RUNNER_GROUP_ID": "1",
		"FREELANE_RUNNER_IMAGE":    defaultImage,
		"FREELANE_RUNNER_CPUS":     "1.5",
		"FREELANE_RUNNER_MEMORY":   "3g",
		"FREELANE_RUNNER_NETWORK":  "",
		"FREELANE_CACHE_URL":       "http://freelaned:8080",
		"FREELANE_CACHE_MAX_SIZE":  "10g",
		"FREELANE_CACHE_S3_BUCKET": "ci-cache",
	}
	for name, value := range want {
		if v, ok := got[name]; !ok || v != value {
			t.Fatalf("%s = %q (present %v), want %q", name, v, ok, value)
		}
	}
	for name, value := range got {
		if strings.Contains(name, "APP_KEY") || strings.Contains(value, "PRIVATE KEY") || value == "s3-secret" {
			t.Fatalf("settings leak a secret: %s", name)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	tests := map[int64]string{0: "", 512: "512", 64 << 10: "64k", 512 << 20: "512m", 3 << 30: "3g", 1536 << 20: "1536m"}
	for in, want := range tests {
		if got := formatBytes(in); got != want {
			t.Fatalf("formatBytes(%d) = %q, want %q", in, got, want)
		}
	}
}
