// Package docker runs ephemeral runners as containers through the Docker Engine API.
//
// It speaks the few endpoints it needs over plain HTTP instead of pulling in the
// Docker SDK and its dependency tree.
package docker

import (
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

// Runner is a container to start.
type Runner struct {
	Name      string
	Pool      string
	Image     string
	JITConfig string
	// NanoCPUs and Memory cap the runner. Zero means no limit.
	NanoCPUs int64
	Memory   int64
}

// Container is a runner container that exists on the node.
type Container struct {
	Name string
	Pool string
	// Addr is the container's IP on the runners' network, empty until it runs.
	Addr string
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

// UnixClient returns an HTTP client that dials the Engine's unix socket. Pair it with base "http://docker".
func UnixClient(socket string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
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
func (e *Engine) Start(ctx context.Context, r Runner) error {
	if !protocol.RunnerName.MatchString(r.Name) {
		return fmt.Errorf("refusing to start %q: not a runner name", r.Name)
	}
	spec := map[string]any{
		"Image": r.Image,
		// The entrypoint unsets the JIT config before the job starts.
		"Env": append([]string{"FREELANE_JIT_CONFIG=" + r.JITConfig}, e.cfg.Env...),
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
	if err := e.do(ctx, http.MethodPost, "/containers/"+r.Name+"/start", nil, nil, nil); err != nil {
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
func (e *Engine) List(ctx context.Context) ([]Container, error) {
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
	out := make([]Container, 0, len(containers))
	for _, c := range containers {
		if len(c.Names) == 0 {
			continue
		}
		out = append(out, Container{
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
// turns any status of 300 or more into a statusError.
func (e *Engine) do(ctx context.Context, method, path string, query url.Values, body any, read func(io.Reader) error) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding request: %w", err)
		}
		reader = bytes.NewReader(encoded)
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
		req.Header.Set("Content-Type", "application/json")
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
