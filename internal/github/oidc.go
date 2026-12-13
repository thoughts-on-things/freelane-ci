package github

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// ActionsIssuer issues the OIDC tokens of GitHub Actions workflows.
const ActionsIssuer = "https://token.actions.githubusercontent.com"

// ErrInvalidToken is a token that is malformed, forged, expired or not for us.
var ErrInvalidToken = errors.New("invalid OIDC token")

// Workflow is who an Actions OIDC token says is calling.
type Workflow struct {
	// Repository is owner/name.
	Repository      string `json:"repository"`
	RepositoryOwner string `json:"repository_owner"`
	// RepositoryVisibility is public, private or internal.
	RepositoryVisibility string `json:"repository_visibility"`
	// Actor is the GitHub login of whoever started the run.
	Actor string `json:"actor"`
}

// OIDC verifies Actions OIDC tokens against the issuer's published keys.
type OIDC struct {
	issuer   string
	audience string
	client   *http.Client
	now      func() time.Time

	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

// refetchAfter limits how often an unknown key ID refetches the key set.
const refetchAfter = time.Minute

// NewOIDC accepts tokens from issuer whose audience includes audience.
func NewOIDC(issuer, audience string, client *http.Client, now func() time.Time) *OIDC {
	return &OIDC{issuer: strings.TrimSuffix(issuer, "/"), audience: audience, client: client, now: now}
}

// Verify checks a token's signature and claims, and returns its workflow.
func (o *OIDC) Verify(ctx context.Context, raw string) (Workflow, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return Workflow{}, fmt.Errorf("%w: not a JWT", ErrInvalidToken)
	}
	var header struct{ Alg, Kid string }
	if err := decodeSegment(parts[0], &header); err != nil || header.Alg != "RS256" {
		return Workflow{}, fmt.Errorf("%w: want an RS256 header", ErrInvalidToken)
	}
	key, err := o.key(ctx, header.Kid)
	if err != nil {
		return Workflow{}, err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Workflow{}, fmt.Errorf("%w: bad signature encoding", ErrInvalidToken)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) != nil {
		return Workflow{}, fmt.Errorf("%w: bad signature", ErrInvalidToken)
	}

	var claims struct {
		Issuer    string   `json:"iss"`
		Audience  audience `json:"aud"`
		Expires   int64    `json:"exp"`
		NotBefore int64    `json:"nbf"`
		Workflow
	}
	if err := decodeSegment(parts[1], &claims); err != nil {
		return Workflow{}, fmt.Errorf("%w: bad claims", ErrInvalidToken)
	}
	now := o.now().Unix()
	// A minute of leeway covers clock skew between GitHub and us.
	switch {
	case claims.Issuer != o.issuer:
		return Workflow{}, fmt.Errorf("%w: issued by %q", ErrInvalidToken, claims.Issuer)
	case !slices.Contains(claims.Audience, o.audience):
		return Workflow{}, fmt.Errorf("%w: audience is not %q", ErrInvalidToken, o.audience)
	case claims.Expires+60 < now:
		return Workflow{}, fmt.Errorf("%w: expired", ErrInvalidToken)
	case claims.NotBefore-60 > now:
		return Workflow{}, fmt.Errorf("%w: not valid yet", ErrInvalidToken)
	case claims.Repository == "" || claims.RepositoryOwner == "":
		return Workflow{}, fmt.Errorf("%w: no repository", ErrInvalidToken)
	}
	return claims.Workflow, nil
}

func (o *OIDC) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if key, ok := o.keys[kid]; ok {
		return key, nil
	}
	if !o.fetched.IsZero() && o.now().Sub(o.fetched) < refetchAfter {
		return nil, fmt.Errorf("%w: unknown key %q", ErrInvalidToken, kid)
	}
	keys, err := o.fetchKeys(ctx)
	if err != nil {
		return nil, err
	}
	o.keys, o.fetched = keys, o.now()
	if key, ok := keys[kid]; ok {
		return key, nil
	}
	return nil, fmt.Errorf("%w: unknown key %q", ErrInvalidToken, kid)
}

func (o *OIDC) fetchKeys(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.issuer+"/.well-known/jwks", nil)
	if err != nil {
		return nil, err
	}
	var set struct {
		Keys []struct{ Kty, Kid, N, E string }
	}
	if err := send(o.client, req, &set); err != nil {
		return nil, fmt.Errorf("fetching OIDC keys: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		n, nErr := base64.RawURLEncoding.DecodeString(k.N)
		e, eErr := base64.RawURLEncoding.DecodeString(k.E)
		if k.Kty != "RSA" || nErr != nil || eErr != nil || len(e) > 4 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	return keys, nil
}

func decodeSegment(segment string, into any) error {
	data, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

// audience is the aud claim, a string or a list of them.
type audience []string

func (a *audience) UnmarshalJSON(data []byte) error {
	var one string
	if json.Unmarshal(data, &one) == nil {
		*a = []string{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return err
	}
	*a = many
	return nil
}
