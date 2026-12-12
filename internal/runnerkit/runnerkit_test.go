package runnerkit

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestFetch(t *testing.T) {
	body := "runner"
	sum := sha256.Sum256([]byte(body))
	original := Packages
	t.Cleanup(func() { Packages = original })
	Packages = map[string]Package{
		"darwin/arm64":  {"runner.tar.gz", hex.EncodeToString(sum[:])},
		"windows/amd64": {"tampered.zip", hex.EncodeToString(sum[:])},
	}
	downloads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads++
		switch r.URL.Path {
		case "/v" + Version + "/runner.tar.gz":
			_, _ = w.Write([]byte(body))
		case "/v" + Version + "/tampered.zip":
			_, _ = w.Write([]byte("evil"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()

	for range 2 {
		path, err := Fetch(t.Context(), server.Client(), server.URL, dir, "darwin/arm64")
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != body {
			t.Fatalf("%s holds %q", path, got)
		}
	}
	if downloads != 1 {
		t.Fatalf("%d downloads, want one, then the verified copy", downloads)
	}
	if _, err := Fetch(t.Context(), server.Client(), server.URL, dir, "windows/amd64"); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("tampered download: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("dir holds %v, want only the verified package", entries)
	}
	if _, err := Fetch(t.Context(), server.Client(), server.URL, dir, "linux/riscv64"); err == nil {
		t.Fatal("fetched a runner for a platform without one")
	}
}

// Containers and VMs run the same runner.
func TestVersionMatchesTheRunnerImage(t *testing.T) {
	dockerfile, err := os.ReadFile(filepath.Join("..", "..", "docker", "runner.Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`FROM ghcr.io/actions/actions-runner:(\S+)`).FindSubmatch(dockerfile)
	if m == nil || string(m[1]) != Version {
		t.Fatalf("runner.Dockerfile pins %q, runnerkit %s", m, Version)
	}
	for platform, pkg := range Packages {
		if !strings.Contains(pkg.File, Version) || len(pkg.SHA256) != 64 {
			t.Errorf("%s: %+v doesn't name version %s with a sha256", platform, pkg, Version)
		}
	}
}
