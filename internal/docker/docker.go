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
	"strconv"
	"strings"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/autoscaler"
)

const (
	ownerLabel    = "dev.freelane.owner"
	runnerIDLabel = "dev.freelane.runner-id"
)

// Config describes the runner containers.
type Config struct {
	Image string
	// Owner labels containers so List only sees this pool's runners. It must be
	// unique per scale set across every daemon sharing the Docker host.
	Owner string
	// Network the runners join, for example one shared with a BuildKit daemon. Empty means Docker's default.
	Network string
	// NanoCPUs and Memory cap each runner. Zero means no limit.
	NanoCPUs int64
	Memory   int64
	// Env adds KEY=value variables to every runner, such as the cache's ACTIONS_RESULTS_URL.
	Env []string
}

// Backend implements autoscaler.Backend.
type Backend struct {
	client *http.Client
	base   string
	cfg    Config
}

var _ autoscaler.Backend = (*Backend)(nil)

// New returns a Backend that sends Engine API requests to base through client.
func New(client *http.Client, base string, cfg Config) *Backend {
	return &Backend{client: client, base: strings.TrimSuffix(base, "/"), cfg: cfg}
}

// UnixClient returns an HTTP client that dials the Engine's unix socket. Pair it with base "http://docker".
func UnixClient(socket string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
}

// Pull fetches the runner image so the first job doesn't wait for it.
func (b *Backend) Pull(ctx context.Context) error {
	err := b.do(ctx, http.MethodPost, "/images/create", url.Values{"fromImage": {b.cfg.Image}}, nil, func(body io.Reader) error {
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
		return fmt.Errorf("pulling %s: %w", b.cfg.Image, err)
	}
	return nil
}

// Start creates and starts an unprivileged container that removes itself on exit.
func (b *Backend) Start(ctx context.Context, r autoscaler.Runner) error {
	spec := map[string]any{
		"Image": b.cfg.Image,
		// The entrypoint unsets the JIT config before the job starts.
		"Env": append([]string{"FREELANE_JIT_CONFIG=" + r.JITConfig}, b.cfg.Env...),
		"Labels": map[string]string{
			ownerLabel:    b.cfg.Owner,
			runnerIDLabel: strconv.Itoa(r.ID),
		},
		"HostConfig": map[string]any{
			"AutoRemove":  true,
			"NetworkMode": b.cfg.Network,
			"NanoCpus":    b.cfg.NanoCPUs,
			"Memory":      b.cfg.Memory,
			// Without raw sockets a job can't spoof another runner's address,
			// which the cache uses to tell jobs apart. Ping still works.
			"CapDrop": []string{"NET_RAW"},
		},
	}
	if err := b.do(ctx, http.MethodPost, "/containers/create", url.Values{"name": {r.Name}}, spec, nil); err != nil {
		return fmt.Errorf("creating container %s: %w", r.Name, err)
	}
	if err := b.do(ctx, http.MethodPost, "/containers/"+r.Name+"/start", nil, nil, nil); err != nil {
		// A created container that never started isn't auto-removed or listed, so
		// clean it up even when ctx was canceled by shutdown.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return errors.Join(fmt.Errorf("starting container %s: %w", r.Name, err), b.Remove(cleanup, r.Name))
	}
	return nil
}

// Remove force-removes a container. Already gone or being removed counts as done.
func (b *Backend) Remove(ctx context.Context, name string) error {
	err := b.do(ctx, http.MethodDelete, "/containers/"+name, url.Values{"force": {"true"}}, nil, nil)
	var status statusError
	if errors.As(err, &status) && (status.code == http.StatusNotFound || status.code == http.StatusConflict) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("removing container %s: %w", name, err)
	}
	return nil
}

// List returns the running containers labelled with this owner.
func (b *Backend) List(ctx context.Context) ([]autoscaler.Runner, error) {
	filters, err := json.Marshal(map[string][]string{"label": {ownerLabel + "=" + b.cfg.Owner}})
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
	err = b.do(ctx, http.MethodGet, "/containers/json", url.Values{"filters": {string(filters)}}, nil, func(body io.Reader) error {
		return json.NewDecoder(body).Decode(&containers)
	})
	if err != nil {
		return nil, fmt.Errorf("listing containers: %w", err)
	}
	runners := make([]autoscaler.Runner, 0, len(containers))
	for _, c := range containers {
		if len(c.Names) == 0 {
			continue
		}
		id, _ := strconv.Atoi(c.Labels[runnerIDLabel]) // 0 just skips deregistering
		runners = append(runners, autoscaler.Runner{
			Name: strings.TrimPrefix(c.Names[0], "/"),
			ID:   id,
			Addr: c.NetworkSettings.Networks[b.network()].IPAddress,
		})
	}
	return runners, nil
}

// network is the name Docker lists the runners' network under.
func (b *Backend) network() string {
	if b.cfg.Network == "" {
		return "bridge"
	}
	return b.cfg.Network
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
func (b *Backend) do(ctx context.Context, method, path string, query url.Values, body any, read func(io.Reader) error) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}
	target := b.base + path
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
	resp, err := b.client.Do(req)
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
