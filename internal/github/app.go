// Package github talks to GitHub as the control plane's GitHub App: scale
// sets and runner registrations, organization membership for sign-in, and the
// identity of users and workflows.
package github

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/actions/scaleset"
)

// DefaultAPIURL is GitHub's REST API on github.com.
const DefaultAPIURL = "https://api.github.com"

// ErrNotFound is GitHub answering 404.
var ErrNotFound = errors.New("not found on GitHub")

// ErrForbidden is GitHub answering 403, usually a permission the App lacks.
var ErrForbidden = errors.New("forbidden by GitHub")

var systemInfo = scaleset.SystemInfo{System: "freelane", Subsystem: "freelane-server"}

// App is the GitHub App. It caches installations, tokens and scale set
// clients per scope, an org login or owner/name.
type App struct {
	signer *scaleset.SignerJWTProvider
	client *http.Client
	apiURL string
	now    func() time.Time

	mu       sync.Mutex
	installs map[string]int64
	tokens   map[int64]token
	clients  map[string]*scaleset.Client
}

type token struct {
	value   string
	expires time.Time
}

// NewApp parses the App's PEM private key. Secret stores often flatten
// newlines, so a literal \n counts as one.
func NewApp(appID, pemKey string, client *http.Client, apiURL string, now func() time.Time) (*App, error) {
	block, _ := pem.Decode([]byte(strings.ReplaceAll(pemKey, `\n`, "\n")))
	if block == nil {
		return nil, errors.New("the GitHub App key is not a PEM private key")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		parsed, pkcs8Err := x509.ParsePKCS8PrivateKey(block.Bytes)
		rsaKey, ok := parsed.(*rsa.PrivateKey)
		if pkcs8Err != nil || !ok {
			return nil, fmt.Errorf("the GitHub App key is not an RSA private key: %w", err)
		}
		key = rsaKey
	}
	return &App{
		// GitHub accepts the App ID as the JWT issuer.
		signer:   &scaleset.SignerJWTProvider{ClientID: appID, Signer: key},
		client:   client,
		apiURL:   strings.TrimSuffix(apiURL, "/"),
		now:      now,
		installs: map[string]int64{},
		tokens:   map[int64]token{},
		clients:  map[string]*scaleset.Client{},
	}, nil
}

// installationPath is the API path that finds the App's installation for a scope.
func installationPath(scope string) string {
	if strings.Contains(scope, "/") {
		return "repos/" + scope + "/installation"
	}
	return "orgs/" + scope + "/installation"
}

func (a *App) installation(ctx context.Context, scope string) (int64, error) {
	a.mu.Lock()
	id, ok := a.installs[scope]
	a.mu.Unlock()
	if ok {
		return id, nil
	}
	jwt, err := a.signer.Token(ctx)
	if err != nil {
		return 0, fmt.Errorf("signing App JWT: %w", err)
	}
	var found struct{ ID int64 }
	err = a.do(ctx, http.MethodGet, installationPath(scope), jwt, nil, &found)
	if errors.Is(err, ErrNotFound) {
		return 0, fmt.Errorf("the GitHub App is not installed on %s", scope)
	}
	if err != nil {
		return 0, fmt.Errorf("finding the App's installation on %s: %w", scope, err)
	}
	if found.ID == 0 {
		return 0, fmt.Errorf("finding the App's installation on %s: response has no id", scope)
	}
	a.mu.Lock()
	a.installs[scope] = found.ID
	a.mu.Unlock()
	return found.ID, nil
}

// installationToken returns a token for the installation on scope, renewed
// well before it expires.
func (a *App) installationToken(ctx context.Context, scope string) (string, error) {
	id, err := a.installation(ctx, scope)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	cached, ok := a.tokens[id]
	a.mu.Unlock()
	if ok && a.now().Before(cached.expires.Add(-5*time.Minute)) {
		return cached.value, nil
	}
	jwt, err := a.signer.Token(ctx)
	if err != nil {
		return "", fmt.Errorf("signing App JWT: %w", err)
	}
	var created struct {
		Token     string
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := a.do(ctx, http.MethodPost, fmt.Sprintf("app/installations/%d/access_tokens", id), jwt, nil, &created); err != nil {
		return "", fmt.Errorf("creating installation token for %s: %w", scope, err)
	}
	a.mu.Lock()
	a.tokens[id] = token{value: created.Token, expires: created.ExpiresAt}
	a.mu.Unlock()
	return created.Token, nil
}

// ScaleSets returns the scale set client for scope.
func (a *App) ScaleSets(ctx context.Context, scope string) (*scaleset.Client, error) {
	a.mu.Lock()
	client, ok := a.clients[scope]
	a.mu.Unlock()
	if ok {
		return client, nil
	}
	id, err := a.installation(ctx, scope)
	if err != nil {
		return nil, err
	}
	client, err = scaleset.NewClientWithJWTProvider(scaleset.ClientWithJWTProviderConfig{
		GitHubConfigURL: "https://github.com/" + scope,
		InstallationID:  id,
		SystemInfo:      systemInfo,
	}, a.signer)
	if err != nil {
		return nil, fmt.Errorf("creating scale set client for %s: %w", scope, err)
	}
	a.mu.Lock()
	a.clients[scope] = client
	a.mu.Unlock()
	return client, nil
}

// JITConfig registers a single-use runner and returns its encoded config and ID.
func (a *App) JITConfig(ctx context.Context, scope string, scaleSetID int64, name string) (string, int64, error) {
	client, err := a.ScaleSets(ctx, scope)
	if err != nil {
		return "", 0, err
	}
	jit, err := client.GenerateJitRunnerConfig(ctx, &scaleset.RunnerScaleSetJitRunnerSetting{Name: name}, int(scaleSetID))
	if err != nil {
		return "", 0, fmt.Errorf("generating JIT config for %s: %w", name, err)
	}
	if jit.Runner == nil || jit.EncodedJITConfig == "" {
		return "", 0, fmt.Errorf("generating JIT config for %s: response has no runner", name)
	}
	return jit.EncodedJITConfig, int64(jit.Runner.ID), nil
}

// RemoveRunner deletes a runner registration. GitHub refuses while the
// runner runs a job.
func (a *App) RemoveRunner(ctx context.Context, scope string, runnerID int64) error {
	client, err := a.ScaleSets(ctx, scope)
	if err != nil {
		return err
	}
	if err := client.RemoveRunner(ctx, runnerID); err != nil {
		return fmt.Errorf("removing runner %d: %w", runnerID, err)
	}
	return nil
}

// EnsureScaleSet finds the scale set named name in the runner group, or
// creates it, and returns its ID. Reusing it across restarts keeps queued
// jobs on target.
func (a *App) EnsureScaleSet(ctx context.Context, scope string, runnerGroupID int, name string) (int64, error) {
	client, err := a.ScaleSets(ctx, scope)
	if err != nil {
		return 0, err
	}
	existing, err := client.GetRunnerScaleSet(ctx, runnerGroupID, name)
	if err != nil {
		return 0, fmt.Errorf("looking up scale set %s: %w", name, err)
	}
	if existing != nil {
		return int64(existing.ID), nil
	}
	created, err := client.CreateRunnerScaleSet(ctx, &scaleset.RunnerScaleSet{
		Name:          name,
		RunnerGroupID: runnerGroupID,
		// Runner images are pinned and rebuilt by Renovate, so runners never self-update.
		RunnerSetting: scaleset.RunnerSetting{DisableUpdate: true},
	})
	if err != nil {
		return 0, fmt.Errorf("creating scale set %s: %w", name, err)
	}
	return int64(created.ID), nil
}

// DeleteScaleSet deletes a scale set no pool uses any more. One already gone
// counts as deleted.
func (a *App) DeleteScaleSet(ctx context.Context, scope string, id int64) error {
	client, err := a.ScaleSets(ctx, scope)
	if err != nil {
		return err
	}
	if err := client.DeleteRunnerScaleSet(ctx, int(id)); err != nil && !errors.Is(err, scaleset.NotFoundError) {
		return fmt.Errorf("deleting scale set %d: %w", id, err)
	}
	return nil
}

// IsMember reports whether login belongs to org, or to team in org when team
// is set. It asks as the App's installation on org, which needs the App's
// organization Members permission.
func (a *App) IsMember(ctx context.Context, org, team, login string) (bool, error) {
	tok, err := a.installationToken(ctx, org)
	if err != nil {
		return false, err
	}
	if team == "" {
		err = a.do(ctx, http.MethodGet, "orgs/"+org+"/members/"+login, tok, nil, nil)
	} else {
		var membership struct{ State string }
		err = a.do(ctx, http.MethodGet, "orgs/"+org+"/teams/"+team+"/memberships/"+login, tok, nil, &membership)
		if err == nil && membership.State != "active" {
			return false, nil
		}
	}
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking %s's membership of %s: %w", login, org, err)
	}
	return true, nil
}

// do sends a REST request with a bearer token and decodes a JSON answer into
// out, when set. A 404 is ErrNotFound; other failures carry GitHub's message.
func (a *App) do(ctx context.Context, method, path, bearer string, body, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.apiURL+"/"+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return send(a.client, req, out)
}

func send(client *http.Client, req *http.Request, out any) error {
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode >= http.StatusMultipleChoices {
		var failure struct{ Message string }
		// The message only adds detail; the status alone is still an error.
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&failure)
		if resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("%w: %s", ErrForbidden, failure.Message)
		}
		return fmt.Errorf("GitHub answered %s: %s", resp.Status, failure.Message)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decoding GitHub's answer: %w", err)
	}
	return nil
}
