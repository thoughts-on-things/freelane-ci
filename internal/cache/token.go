package cache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	permissionRead  = 1
	permissionWrite = 2
	// maxTokenTrust caps how long a verified token is remembered.
	maxTokenTrust = 24 * time.Hour
)

var errInvalidToken = errors.New("invalid runtime token")

// token holds the cache scopes GitHub granted a job, from the "ac" claim of
// its ACTIONS_RUNTIME_TOKEN: the job's own ref, plus the base and default
// branches it may read from. job is GitHub's ID of that job, from the
// "Actions.Results:<run>:<job>" entry of its "scp" claim, which the actions
// toolkit reads the same way.
type token struct {
	raw     string
	job     string
	reads   []string
	write   string
	expires time.Time
}

// parseToken reads the claims without checking the signature, whose keys
// GitHub doesn't publish; verifier checks the token with GitHub instead.
func parseToken(header string) (token, error) {
	raw, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		return token{}, errors.New("missing bearer token")
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return token{}, errors.New("runtime token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return token{}, fmt.Errorf("decoding runtime token: %w", err)
	}
	var claims struct {
		AC  string `json:"ac"`
		Scp string `json:"scp"`
		Exp int64  `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return token{}, fmt.Errorf("decoding runtime token claims: %w", err)
	}
	var scopes []struct {
		Scope      string
		Permission int
	}
	if claims.AC != "" {
		if err := json.Unmarshal([]byte(claims.AC), &scopes); err != nil {
			return token{}, fmt.Errorf("decoding runtime token cache scopes: %w", err)
		}
	}
	t := token{raw: raw, expires: time.Unix(claims.Exp, 0)}
	for _, scope := range strings.Fields(claims.Scp) {
		if ids, ok := strings.CutPrefix(scope, "Actions.Results:"); ok {
			if _, job, ok := strings.Cut(ids, ":"); ok {
				t.job = job
			}
		}
	}
	if t.job == "" {
		return token{}, errors.New("runtime token names no job")
	}
	for _, s := range scopes {
		if s.Permission&permissionRead != 0 {
			t.reads = append(t.reads, s.Scope)
		}
		if s.Permission&permissionWrite != 0 && t.write == "" {
			t.write = s.Scope
		}
	}
	return t, nil
}

// verifier asks GitHub's own cache service whether a token is genuine, once
// per token, so its scopes can be trusted.
type verifier struct {
	check  string
	client *http.Client
	now    func() time.Time

	mu    sync.Mutex
	until map[[32]byte]time.Time
}

func newVerifier(upstream *url.URL, client *http.Client, now func() time.Time) *verifier {
	return &verifier{
		check:  upstream.JoinPath("twirp", cacheService, "GetCacheEntryDownloadURL").String(),
		client: client,
		now:    now,
		until:  map[[32]byte]time.Time{},
	}
}

func (v *verifier) verify(ctx context.Context, t token) error {
	now := v.now()
	if !t.expires.After(now) {
		return fmt.Errorf("%w: it expired", errInvalidToken)
	}
	sum := sha256.Sum256([]byte(t.raw))
	v.mu.Lock()
	until, ok := v.until[sum]
	v.mu.Unlock()
	if ok && until.After(now) {
		return nil
	}

	// A lookup that can't match anything: GitHub answers a miss for a genuine
	// token and 401 for a forged or expired one.
	body := []byte(`{"key":"freelane-token-check","version":"` + strings.Repeat("0", 64) + `"}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.check, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.raw)
	resp, err := v.client.Do(req)
	if err != nil {
		return fmt.Errorf("verifying runtime token with GitHub: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16)) // lets the connection be reused
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: GitHub rejected it", errInvalidToken)
	case resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound:
		return fmt.Errorf("verifying runtime token with GitHub: status %d", resp.StatusCode)
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	for key, until := range v.until {
		if !until.After(now) {
			delete(v.until, key)
		}
	}
	until = now.Add(maxTokenTrust)
	if t.expires.Before(until) {
		until = t.expires
	}
	v.until[sum] = until
	return nil
}
