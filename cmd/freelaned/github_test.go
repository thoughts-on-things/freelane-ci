package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testKey(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

func TestInstallationIDAsksGitHubWithAnAppJWT(t *testing.T) {
	var gotPath, gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"id":42}`))
	}))
	defer server.Close()

	signer, err := appJWT("123", testKey(t))
	if err != nil {
		t.Fatal(err)
	}
	id, err := installationID(t.Context(), server.Client(), server.URL, signer, "orgs/my-org/installation")
	if err != nil {
		t.Fatal(err)
	}
	if id != 42 || gotPath != "/orgs/my-org/installation" {
		t.Fatalf("id = %d path = %q", id, gotPath)
	}
	if !strings.HasPrefix(gotAuth, "Bearer ey") {
		t.Fatalf("authorization = %q, want a bearer JWT", gotAuth)
	}
}

func TestInstallationIDExplainsAMissingInstallation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	}))
	defer server.Close()

	signer, err := appJWT("123", testKey(t))
	if err != nil {
		t.Fatal(err)
	}
	_, err = installationID(t.Context(), server.Client(), server.URL, signer, "orgs/my-org/installation")
	if err == nil || !strings.Contains(err.Error(), "installed") {
		t.Fatalf("err = %v, want a hint to install the App", err)
	}
}

func TestAppJWTRejectsBadKeys(t *testing.T) {
	if _, err := appJWT("123", "not a key"); err == nil {
		t.Fatal("want error")
	}
}
