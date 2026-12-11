// Package githubtest fakes the GitHub Actions OIDC issuer for tests.
package githubtest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Issuer serves a key set at /.well-known/jwks and signs tokens with its key.
type Issuer struct {
	Server *httptest.Server
	Key    *rsa.PrivateKey
	// Fetches counts key set requests.
	Fetches atomic.Int32
}

// Kid is the ID of the issuer's one key.
const Kid = "k1"

func NewIssuer(t testing.TB) *Issuer {
	t.Helper()
	is := &Issuer{Key: NewKey(t)}
	is.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/jwks" {
			http.NotFound(w, r)
			return
		}
		is.Fetches.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": Kid,
			"n": base64.RawURLEncoding.EncodeToString(is.Key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(is.Key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(is.Server.Close)
	return is
}

// NewKey makes an RSA key for signing in tests.
func NewKey(t testing.TB) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// Sign makes an RS256 JWT with claims, under kid, signed by key.
func Sign(t testing.TB, kid string, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(data)
	}
	signed := enc(map[string]string{"alg": "RS256", "kid": kid}) + "." + enc(claims)
	digest := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}
