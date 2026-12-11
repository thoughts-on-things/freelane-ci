package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// DefaultWebURL is where users sign in to github.com.
const DefaultWebURL = "https://github.com"

// OAuth signs users in with the App's client ID and secret.
type OAuth struct {
	ClientID     string
	ClientSecret string
	WebURL       string
	APIURL       string
	Client       *http.Client
}

// AuthorizeURL is where the browser goes to sign in. challenge is the PKCE
// S256 challenge of the verifier Login later sends.
func (o OAuth) AuthorizeURL(redirect, state, challenge string) string {
	return strings.TrimSuffix(o.WebURL, "/") + "/login/oauth/authorize?" + url.Values{
		"client_id":             {o.ClientID},
		"redirect_uri":          {redirect},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"allow_signup":          {"false"},
	}.Encode()
}

// Login trades the code GitHub sent back for a user token and returns the
// user's login. The token is used once and dropped.
func (o OAuth) Login(ctx context.Context, code, verifier, redirect string) (string, error) {
	form := url.Values{
		"client_id":     {o.ClientID},
		"client_secret": {o.ClientSecret},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {redirect},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(o.WebURL, "/")+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var exchanged struct {
		AccessToken      string `json:"access_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := send(o.Client, req, &exchanged); err != nil {
		return "", fmt.Errorf("exchanging the sign-in code: %w", err)
	}
	// GitHub answers 200 with an error field when the code is bad.
	if exchanged.AccessToken == "" {
		return "", fmt.Errorf("exchanging the sign-in code: %s %s", exchanged.Error, exchanged.ErrorDescription)
	}

	req, err = http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(o.APIURL, "/")+"/user", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+exchanged.AccessToken)
	var user struct{ Login string }
	if err := send(o.Client, req, &user); err != nil {
		return "", fmt.Errorf("reading the signed-in user: %w", err)
	}
	if user.Login == "" {
		return "", fmt.Errorf("reading the signed-in user: response has no login")
	}
	return user.Login, nil
}
