package main

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/actions/scaleset"
)

// appJWT returns a signer for GitHub App JWTs. GitHub accepts the App ID as the issuer.
func appJWT(appID, pemKey string) (*scaleset.SignerJWTProvider, error) {
	block, _ := pem.Decode([]byte(pemKey))
	if block == nil {
		return nil, errors.New("FREELANE_APP_KEY is not a PEM private key")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		parsed, pkcs8Err := x509.ParsePKCS8PrivateKey(block.Bytes)
		rsaKey, ok := parsed.(*rsa.PrivateKey)
		if pkcs8Err != nil || !ok {
			return nil, fmt.Errorf("FREELANE_APP_KEY is not an RSA private key: %w", err)
		}
		key = rsaKey
	}
	return &scaleset.SignerJWTProvider{ClientID: appID, Signer: key}, nil
}

// installationID finds the App's installation for an org or repository, so
// self-hosters configure the same variables as the JIT broker.
func installationID(ctx context.Context, client *http.Client, apiURL string, signer scaleset.JWTProvider, path string) (int64, error) {
	jwt, err := signer.Token(ctx)
	if err != nil {
		return 0, fmt.Errorf("signing App JWT: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL+"/"+path, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+jwt)
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("finding App installation: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return 0, fmt.Errorf("finding App installation: GitHub App is not installed on %s", path)
	}
	if resp.StatusCode != http.StatusOK {
		var failure struct{ Message string }
		// The message only adds detail; the status alone is still an error.
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&failure)
		return 0, fmt.Errorf("finding App installation: GitHub answered %s: %s", resp.Status, failure.Message)
	}
	var installation struct{ ID int64 }
	if err := json.NewDecoder(resp.Body).Decode(&installation); err != nil {
		return 0, fmt.Errorf("decoding App installation: %w", err)
	}
	if installation.ID == 0 {
		return 0, errors.New("finding App installation: response has no id")
	}
	return installation.ID, nil
}
