package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/thoughts-on-things/freelane-ci/internal/console"
)

func TestDownloads(t *testing.T) {
	dir := t.TempDir()
	builds := map[string]string{"freelane-agent-darwin-arm64": "mac", "freelane-agent-windows-amd64.exe": "windows"}
	for name, body := range builds {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d := newDownloads(console.AgentSetup{URL: "https://agents.example.com", Downloads: dir})
	if !d.Available() {
		t.Fatalf("downloads off: %s", d.err)
	}
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	cases := []struct {
		path       string
		code       int
		has, hasnt []string
	}{
		{"/agent/install.sh", 200, []string{"server='https://agents.example.com'", "freelane-agent-darwin-arm64) sum=" + sum("mac")}, []string{"windows", "linux-amd64)"}},
		{"/agent/install.ps1", 200, []string{"$server = 'https://agents.example.com'", "'freelane-agent-windows-amd64.exe' = '" + sum("windows") + "'"}, []string{"darwin"}},
		{"/agent/freelane-agent-darwin-arm64", 200, []string{"mac"}, nil},
		{"/agent/freelane-agent-linux-amd64", 404, nil, nil},
		{"/agent/../config.go", 404, nil, nil},
		{"/agent/unknown", 404, nil, nil},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		d.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://ci.example.com"+c.path, nil))
		body := rec.Body.String()
		if rec.Code != c.code {
			t.Errorf("%s: %d, want %d: %s", c.path, rec.Code, c.code, body)
		}
		for _, want := range c.has {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q:\n%s", c.path, want, body)
			}
		}
		for _, unwanted := range c.hasnt {
			if strings.Contains(body, unwanted) {
				t.Errorf("%s has %q:\n%s", c.path, unwanted, body)
			}
		}
	}
}

func TestDownloadsOff(t *testing.T) {
	cases := map[string]struct {
		setup console.AgentSetup
		want  string
	}{
		"no agent URL": {console.AgentSetup{Downloads: t.TempDir()}, "FREELANE_AGENT_URL"},
		"no builds":    {console.AgentSetup{URL: "https://agents.example.com", Downloads: filepath.Join(t.TempDir(), "missing")}, "no agent builds"},
	}
	for name, c := range cases {
		d := newDownloads(c.setup)
		rec := httptest.NewRecorder()
		d.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/agent/install.sh", nil))
		if d.Available() || rec.Code != 404 || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s: available %v, %d %q, want 404 mentioning %q", name, d.Available(), rec.Code, rec.Body, c.want)
		}
	}
}

// The published image must hold every build the install scripts offer.
func TestServerImageBuildsEveryAgent(t *testing.T) {
	dockerfile, err := os.ReadFile("../../docker/server.Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`for target in ([^;]+);`).FindSubmatch(dockerfile)
	if m == nil {
		t.Fatal("server.Dockerfile builds no agents")
	}
	var built []string
	for _, target := range strings.Fields(string(m[1])) {
		goos, arch, _ := strings.Cut(target, "/")
		name := "freelane-agent-" + goos + "-" + arch
		if goos == "windows" {
			name += ".exe"
		}
		built = append(built, name)
	}
	if !slices.Equal(built, AgentBuilds) {
		t.Fatalf("server.Dockerfile builds %v, AgentBuilds lists %v", built, AgentBuilds)
	}
}
