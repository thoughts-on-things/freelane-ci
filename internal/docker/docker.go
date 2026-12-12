// Package docker runs ephemeral runners as containers through the Docker Engine API.
//
// It speaks the few endpoints it needs over plain HTTP instead of pulling in the
// Docker SDK and its dependency tree.
package docker

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/engine"
	"github.com/thoughts-on-things/freelane-ci/internal/guard"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
)

const (
	agentLabel = "dev.freelane.agent"
	poolLabel  = "dev.freelane.pool"
)

// Config describes what every runner container on this node shares.
type Config struct {
	// Agent labels containers so List only sees this agent's runners.
	Agent string
	// Network the runners join, for example one shared with a BuildKit daemon
	// and the cache. Empty means Docker's default bridge.
	Network string
	// Env adds KEY=value variables to every runner, such as the cache's ACTIONS_RESULTS_URL.
	Env []string
}

// Engine runs runners through the Docker Engine API.
type Engine struct {
	client *http.Client
	base   string
	cfg    Config
}

// New returns an Engine that sends Engine API requests to base through client.
func New(client *http.Client, base string, cfg Config) *Engine {
	return &Engine{client: client, base: strings.TrimSuffix(base, "/"), cfg: cfg}
}

// Client returns an HTTP client that dials the Engine at host, a DOCKER_HOST
// value: unix:///path/to/docker.sock, or npipe:////./pipe/name on Windows.
// Pair it with base "http://docker".
func Client(host string) (*http.Client, error) {
	dial, err := dialer(host)
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
	}}, nil
}

func unixDialer(socket string) func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}
}

// hookDir is where the owner hook goes in a workstation's runner container:
// outside the runner's home, owned by root, so jobs can't change it.
const hookDir = "freelane"

// hookArchive is a tar of the owner hook, for the Engine to unpack at /.
func hookArchive(owner string) (path string, archive []byte, err error) {
	name, body, err := guard.Hook("linux", owner)
	if err != nil {
		return "", nil, err
	}
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	err = errors.Join(
		w.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: hookDir + "/", Mode: 0o755}),
		w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: hookDir + "/" + name, Mode: 0o755, Size: int64(len(body))}),
	)
	if err == nil {
		_, err = w.Write(body)
	}
	if err = errors.Join(err, w.Close()); err != nil {
		return "", nil, fmt.Errorf("packing the owner hook: %w", err)
	}
	return "/" + hookDir + "/" + name, out.Bytes(), nil
}

// Ping checks that the Engine answers.
func (e *Engine) Ping(ctx context.Context) error {
	if err := e.do(ctx, http.MethodGet, "/_ping", nil, nil, nil); err != nil {
		return fmt.Errorf("reaching the Docker Engine: %w", err)
	}
	return nil
}

// pull fetches an image.
func (e *Engine) pull(ctx context.Context, image string) error {
	err := e.do(ctx, http.MethodPost, "/images/create", url.Values{"fromImage": {image}}, nil, func(body io.Reader) error {
		// The Engine answers 200 and reports pull failures inside the progress stream.
		scanner := bufio.NewScanner(body)
		for scanner.Scan() {
			var progress struct{ Error string }
			if json.Unmarshal(scanner.Bytes(), &progress) == nil && progress.Error != "" {
				return errors.New(progress.Error)
			}
		}
		return scanner.Err()
	})
	if err != nil {
		return fmt.Errorf("pulling %s: %w", image, err)
	}
	return nil
}

// Start creates and starts an unprivileged container that removes itself on
// exit, pulling its image first when the node doesn't have it.
func (e *Engine) Start(ctx context.Context, r engine.Runner) error {
	if !protocol.RunnerName.MatchString(r.Name) {
		return fmt.Errorf("refusing to start %q: not a runner name", r.Name)
	}
	// The entrypoint unsets the JIT config before the job starts.
	env := append([]string{"FREELANE_JIT_CONFIG=" + r.JITConfig}, e.cfg.Env...)
	var hook []byte
	if r.Owner != "" {
		path, archive, err := hookArchive(r.Owner)
		if err != nil {
			return fmt.Errorf("refusing to start %s: %w", r.Name, err)
		}
		env, hook = append(env, guard.HookVariable+"="+path), archive
	}
	spec := map[string]any{
		"Image": r.Image,
		"Env":   env,
		"Labels": map[string]string{
			agentLabel: e.cfg.Agent,
			poolLabel:  r.Pool,
		},
		"HostConfig": map[string]any{
			"AutoRemove":  true,
			"NetworkMode": e.cfg.Network,
			"NanoCpus":    r.NanoCPUs,
			"Memory":      r.Memory,
			// Without raw sockets a job can't spoof another runner's address,
			// which the cache uses to tell runners apart. Ping still works.
			"CapDrop": []string{"NET_RAW"},
		},
	}
	create := func() error {
		return e.do(ctx, http.MethodPost, "/containers/create", url.Values{"name": {r.Name}}, spec, nil)
	}
	err := create()
	var status statusError
	if errors.As(err, &status) && status.code == http.StatusNotFound {
		if err := e.pull(ctx, r.Image); err != nil {
			return fmt.Errorf("creating container %s: %w", r.Name, err)
		}
		err = create()
	}
	if err != nil {
		return fmt.Errorf("creating container %s: %w", r.Name, err)
	}
	if hook != nil {
		err = e.do(ctx, http.MethodPut, "/containers/"+r.Name+"/archive", url.Values{"path": {"/"}}, bytes.NewReader(hook), nil)
	}
	if err == nil {
		err = e.do(ctx, http.MethodPost, "/containers/"+r.Name+"/start", nil, nil, nil)
	}
	if err != nil {
		// A created container that never started isn't auto-removed, so clean
		// it up even when ctx was canceled by shutdown.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return errors.Join(fmt.Errorf("starting container %s: %w", r.Name, err), e.Remove(cleanup, r.Name))
	}
	return nil
}

// Remove force-removes one of this agent's runner containers. Already gone or
// being removed counts as done. Names come from the control plane, so any
// other container, such as BuildKit next to the runners, is refused.
func (e *Engine) Remove(ctx context.Context, name string) error {
	if !protocol.RunnerName.MatchString(name) {
		return fmt.Errorf("refusing to remove %q: not a runner name", name)
	}
	var info struct {
		Config struct{ Labels map[string]string }
	}
	err := e.do(ctx, http.MethodGet, "/containers/"+name+"/json", nil, nil, func(body io.Reader) error {
		return json.NewDecoder(body).Decode(&info)
	})
	var status statusError
	if errors.As(err, &status) && status.code == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspecting container %s: %w", name, err)
	}
	if info.Config.Labels[agentLabel] != e.cfg.Agent {
		return fmt.Errorf("refusing to remove %s: it isn't this agent's runner", name)
	}
	err = e.do(ctx, http.MethodDelete, "/containers/"+name, url.Values{"force": {"true"}}, nil, nil)
	if errors.As(err, &status) && (status.code == http.StatusNotFound || status.code == http.StatusConflict) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("removing container %s: %w", name, err)
	}
	return nil
}

// List returns every container of this agent, running or not.
func (e *Engine) List(ctx context.Context) ([]engine.Container, error) {
	filters, err := json.Marshal(map[string][]string{"label": {agentLabel + "=" + e.cfg.Agent}})
	if err != nil {
		return nil, fmt.Errorf("encoding filters: %w", err)
	}
	var containers []struct {
		Names           []string
		Labels          map[string]string
		NetworkSettings struct {
			Networks map[string]struct{ IPAddress string }
		}
	}
	err = e.do(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"true"}, "filters": {string(filters)}}, nil, func(body io.Reader) error {
		return json.NewDecoder(body).Decode(&containers)
	})
	if err != nil {
		return nil, fmt.Errorf("listing containers: %w", err)
	}
	out := make([]engine.Container, 0, len(containers))
	for _, c := range containers {
		if len(c.Names) == 0 {
			continue
		}
		out = append(out, engine.Container{
			Name: strings.TrimPrefix(c.Names[0], "/"),
			Pool: c.Labels[poolLabel],
			Addr: c.NetworkSettings.Networks[e.network()].IPAddress,
		})
	}
	return out, nil
}

// network is the name Docker lists the runners' network under.
func (e *Engine) network() string {
	if e.cfg.Network == "" {
		return "bridge"
	}
	return e.cfg.Network
}

type statusError struct {
	code    int
	message string
}

func (e statusError) Error() string {
	return fmt.Sprintf("docker engine: %d %s", e.code, e.message)
}

// do sends a request, passes a successful response body to read (when set), and
// turns any status of 300 or more into a statusError. A body that is an
// io.Reader goes as a tar archive; any other is encoded as JSON.
func (e *Engine) do(ctx context.Context, method, path string, query url.Values, body any, read func(io.Reader) error) error {
	reader, isTar := body.(io.Reader)
	contentType := "application/x-tar"
	if body != nil && !isTar {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding request: %w", err)
		}
		reader, contentType = bytes.NewReader(encoded), "application/json"
	}
	target := e.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusMultipleChoices {
		var payload struct{ Message string }
		// The message only adds detail; the status code alone is still an error.
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&payload)
		return statusError{code: resp.StatusCode, message: payload.Message}
	}
	if read == nil {
		return nil
	}
	return read(resp.Body)
}
