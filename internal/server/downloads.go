package server

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"github.com/thoughts-on-things/freelane-ci/internal/console"
)

// AgentBuilds are the agent binaries a published control plane serves to
// workstations, built from the same commit.
var AgentBuilds = []string{
	"freelane-agent-darwin-arm64",
	"freelane-agent-linux-amd64",
	"freelane-agent-linux-arm64",
	"freelane-agent-windows-amd64.exe",
	"freelane-agent-windows-arm64.exe",
}

//go:embed install/install.sh install/install.ps1
var installScripts embed.FS

var scripts = template.Must(template.ParseFS(installScripts, "install/*"))

// Downloads serves workstations their agent binary and the scripts that
// install it, so a computer joins with one command and always gets the agent
// that matches this control plane.
type Downloads struct {
	dir string
	// scripts holds each rendered install script by its path.
	scripts map[string][]byte
	// err says why downloads are off.
	err string
}

type build struct {
	Name, Sum string
	Windows   bool
}

// newDownloads reads the binaries in setup.Downloads and renders the install
// scripts for setup.URL, the address agents dial. A missing directory, such
// as in a development build, turns downloads off.
func newDownloads(setup console.AgentSetup) *Downloads {
	d := &Downloads{dir: setup.Downloads}
	if setup.URL == "" {
		d.err = "set FREELANE_AGENT_URL on the control plane, so install scripts know the address agents dial"
		return d
	}
	var builds []build
	for _, name := range AgentBuilds {
		sum, err := fileSum(filepath.Join(setup.Downloads, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			d.err = "reading agent builds failed: " + err.Error()
			return d
		}
		builds = append(builds, build{Name: name, Sum: sum, Windows: strings.HasSuffix(name, ".exe")})
	}
	if len(builds) == 0 {
		d.err = "this control plane has no agent builds; use its published image, or build freelane-agent from source"
		return d
	}
	d.scripts = map[string][]byte{}
	for _, script := range []string{"install.sh", "install.ps1"} {
		var out bytes.Buffer
		if err := scripts.ExecuteTemplate(&out, script, map[string]any{"URL": setup.URL, "Files": builds}); err != nil {
			d.err = "rendering install scripts failed: " + err.Error()
			return d
		}
		d.scripts["/agent/"+script] = out.Bytes()
	}
	return d
}

// Available reports whether workstations can install the agent from here.
func (d *Downloads) Available() bool { return d.err == "" }

func (d *Downloads) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if d.err != "" {
		http.Error(w, d.err, http.StatusNotFound)
		return
	}
	if script, ok := d.scripts[r.URL.Path]; ok {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(script)
		return
	}
	// Serve only a known build, by its name from the list, never the request's.
	i := slices.Index(AgentBuilds, strings.TrimPrefix(r.URL.Path, "/agent/"))
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, filepath.Join(d.dir, AgentBuilds[i]))
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hashing %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
