// Package runnerkit fetches the GitHub Actions runner that VM guests run. The
// agent downloads it once, checks it against a pinned checksum, and shares it
// into each VM, so guests need no internet access to get started.
package runnerkit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
)

// Version is the actions/runner release guests run. docker/runner.Dockerfile
// pins the same one for containers, and a test keeps the two equal.
const Version = "2.338.2"

// DefaultSource is where actions/runner releases are published.
const DefaultSource = "https://github.com/actions/runner/releases/download"

// Package is one platform's runner release.
type Package struct {
	File   string
	SHA256 string
}

// Packages holds the runner release for each guest platform a VM engine
// runs, as GOOS/GOARCH. Sums are from the release's own assets.
var Packages = map[string]Package{
	"darwin/arm64":  {"actions-runner-osx-arm64-" + Version + ".tar.gz", "25a065af409ffa317ab4d5a3b614dd15fc9c40f2172bc1b35a1b1258e919a388"},
	"windows/amd64": {"actions-runner-win-x64-" + Version + ".zip", "a1f17aa987fc8158bc7521d284912267a0d01b7c2c4684b33c86783b5e8221cc"},
	"windows/arm64": {"actions-runner-win-arm64-" + Version + ".zip", "0790e3f586c2c5388ed8e293e7cef01bd0e8a2c5c68dd0a628f848b61da4b3a7"},
}

// Fetch returns the path of platform's runner package in dir, downloading it
// from source first unless a verified copy is already there.
func Fetch(ctx context.Context, client *http.Client, source, dir, platform string) (string, error) {
	pkg, ok := Packages[platform]
	if !ok {
		return "", fmt.Errorf("no GitHub Actions runner for %s guests", platform)
	}
	path := filepath.Join(dir, pkg.File)
	sum, err := fileSum(path)
	switch {
	case err == nil && sum == pkg.SHA256:
		return path, nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("creating %s: %w", dir, err)
	}
	if err := download(ctx, client, source+"/v"+Version+"/"+pkg.File, path, pkg.SHA256); err != nil {
		return "", fmt.Errorf("downloading the GitHub Actions runner %s: %w", Version, err)
	}
	return path, nil
}

// download writes url to path only once its checksum matches.
func download(ctx context.Context, client *http.Client, url, path, want string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".download-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmp, h), resp.Body)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("%s has checksum %s, want %s", url, got, want)
	}
	return os.Rename(tmp.Name(), path)
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
