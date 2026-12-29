package github

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/github/githubtest"
)

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func testKey(t *testing.T) *rsa.PrivateKey { return githubtest.NewKey(t) }

func pemKey(key *rsa.PrivateKey) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

// fakeGitHub answers the App endpoints and counts calls per path.
func fakeGitHub(t *testing.T, routes map[string]func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, map[string]int) {
	t.Helper()
	calls := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		calls[key]++
		route, ok := routes[key]
		if !ok {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		route(w, r)
	}))
	t.Cleanup(server.Close)
	return server, calls
}

func write(body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
}

func TestNewAppAcceptsFlattenedNewlines(t *testing.T) {
	flat := strings.ReplaceAll(pemKey(testKey(t)), "\n", `\n`)
	if _, err := NewApp("1", flat, http.DefaultClient, DefaultAPIURL, time.Now); err != nil {
		t.Fatal(err)
	}
	if _, err := NewApp("1", "not a key", http.DefaultClient, DefaultAPIURL, time.Now); err == nil {
		t.Fatal("want an error for a bad key")
	}
}

func TestInstallationUsesAnAppJWTAndExplainsAMissingInstall(t *testing.T) {
	var auth string
	server, calls := fakeGitHub(t, map[string]func(http.ResponseWriter, *http.Request){
		"GET /repos/my-org/app/installation": func(w http.ResponseWriter, r *http.Request) {
			auth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"id":42}`))
		},
	})
	app, err := NewApp("1", pemKey(testKey(t)), server.Client(), server.URL, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		id, err := app.installation(t.Context(), "my-org/app")
		if err != nil || id != 42 {
			t.Fatalf("installation = %d, %v", id, err)
		}
	}
	if calls["GET /repos/my-org/app/installation"] != 1 || !strings.HasPrefix(auth, "Bearer ey") {
		t.Fatalf("calls = %v auth = %q, want one JWT-signed lookup", calls, auth)
	}
	if _, err := app.installation(t.Context(), "other-org"); err == nil || !strings.Contains(err.Error(), "not installed on other-org") {
		t.Fatalf("err = %v, want a hint to install the App", err)
	}
}

func TestIsMember(t *testing.T) {
	server, calls := fakeGitHub(t, map[string]func(http.ResponseWriter, *http.Request){
		"GET /orgs/my-org/installation":                  write(`{"id":7}`),
		"POST /app/installations/7/access_tokens":        write(`{"token":"inst","expires_at":"2026-12-10T13:00:00Z"}`),
		"GET /orgs/my-org/members/octocat":               func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"GET /orgs/my-org/teams/ops/memberships/octocat": write(`{"state":"active"}`),
		"GET /orgs/my-org/teams/ops/memberships/newbie":  write(`{"state":"pending"}`),
	})
	app, err := NewApp("1", pemKey(testKey(t)), server.Client(), server.URL, func() time.Time { return t0 })
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		team, login string
		want        bool
	}{
		{"", "octocat", true},
		{"", "stranger", false},
		{"ops", "octocat", true},
		{"ops", "newbie", false},
		{"ops", "stranger", false},
	}
	for _, c := range cases {
		got, err := app.IsMember(t.Context(), "my-org", c.team, c.login)
		if err != nil || got != c.want {
			t.Errorf("IsMember(team %q, %s) = %v, %v; want %v", c.team, c.login, got, err, c.want)
		}
	}
	if calls["POST /app/installations/7/access_tokens"] != 1 {
		t.Fatalf("token requests = %d, want the token reused", calls["POST /app/installations/7/access_tokens"])
	}
}

func TestOAuthLogin(t *testing.T) {
	var form string
	server, _ := fakeGitHub(t, map[string]func(http.ResponseWriter, *http.Request){
		"POST /login/oauth/access_token": func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			form = r.Form.Encode()
			if r.Form.Get("code") != "good" {
				_, _ = w.Write([]byte(`{"error":"bad_verification_code"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"user-token"}`))
		},
		"GET /user": func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer user-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"login":"octocat"}`))
		},
	})
	o := OAuth{ClientID: "id", ClientSecret: "secret", WebURL: server.URL, APIURL: server.URL, Client: server.Client()}
	login, err := o.Login(t.Context(), "good", "verifier", "https://ci.example.com/auth/callback")
	if err != nil || login != "octocat" {
		t.Fatalf("Login = %q, %v", login, err)
	}
	if !strings.Contains(form, "code_verifier=verifier") || !strings.Contains(form, "client_secret=secret") {
		t.Fatalf("form = %s, want the verifier and secret", form)
	}
	if _, err := o.Login(t.Context(), "bad", "verifier", "x"); err == nil || !strings.Contains(err.Error(), "bad_verification_code") {
		t.Fatalf("err = %v, want GitHub's error", err)
	}
	authorize := o.AuthorizeURL("https://ci.example.com/auth/callback", "st", "ch")
	if !strings.Contains(authorize, "code_challenge=ch") || !strings.Contains(authorize, "code_challenge_method=S256") || !strings.Contains(authorize, "state=st") {
		t.Fatalf("authorize URL = %s", authorize)
	}
}

func TestOIDCVerify(t *testing.T) {
	is := githubtest.NewIssuer(t)
	o := NewOIDC(is.Server.URL, "https://ci.example.com", is.Server.Client(), func() time.Time { return t0 })
	claims := func(change func(map[string]any)) map[string]any {
		c := map[string]any{
			"iss": is.Server.URL, "aud": "https://ci.example.com", "exp": t0.Add(5 * time.Minute).Unix(), "nbf": t0.Add(-time.Minute).Unix(),
			"repository": "my-org/app", "repository_owner": "my-org", "repository_visibility": "private",
		}
		if change != nil {
			change(c)
		}
		return c
	}

	got, err := o.Verify(t.Context(), githubtest.Sign(t, "k1", is.Key, claims(nil)))
	if err != nil || got != (Workflow{Repository: "my-org/app", RepositoryOwner: "my-org", RepositoryVisibility: "private"}) {
		t.Fatalf("Verify = %+v, %v", got, err)
	}
	listed := claims(func(c map[string]any) { c["aud"] = []string{"other", "https://ci.example.com"} })
	if _, err := o.Verify(t.Context(), githubtest.Sign(t, "k1", is.Key, listed)); err != nil {
		t.Fatalf("audience list: %v", err)
	}

	bad := map[string]string{
		"wrong audience": githubtest.Sign(t, "k1", is.Key, claims(func(c map[string]any) { c["aud"] = "https://evil.example.com" })),
		"wrong issuer":   githubtest.Sign(t, "k1", is.Key, claims(func(c map[string]any) { c["iss"] = "https://evil.example.com" })),
		"expired":        githubtest.Sign(t, "k1", is.Key, claims(func(c map[string]any) { c["exp"] = t0.Add(-5 * time.Minute).Unix() })),
		"not yet valid":  githubtest.Sign(t, "k1", is.Key, claims(func(c map[string]any) { c["nbf"] = t0.Add(5 * time.Minute).Unix() })),
		"forged":         githubtest.Sign(t, "k1", testKey(t), claims(nil)),
		"unknown key":    githubtest.Sign(t, "k2", is.Key, claims(nil)),
		"not a jwt":      "abc",
	}
	for name, token := range bad {
		if _, err := o.Verify(t.Context(), token); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%s: err = %v, want ErrInvalidToken", name, err)
		}
	}
	if is.Fetches.Load() != 1 {
		t.Fatalf("key set fetched %d times, want once: unknown keys refetch at most once a minute", is.Fetches.Load())
	}
}

func TestWorkflowRun(t *testing.T) {
	server, _ := fakeGitHub(t, map[string]func(http.ResponseWriter, *http.Request){
		"GET /orgs/my-org/installation":           write(`{"id":7}`),
		"POST /app/installations/7/access_tokens": write(`{"token":"inst","expires_at":"2026-12-10T13:00:00Z"}`),
		"GET /repos/my-org/api/actions/runs/5": write(`{"event":"pull_request","actor":{"login":"octocat"},"triggering_actor":{"login":"octocat"},
			"repository":{"full_name":"my-org/api","private":true},"head_repository":{"full_name":"my-org/api"},"pull_requests":[{"number":3}]}`),
		"GET /repos/my-org/api/actions/runs/8": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"message":"Resource not accessible by integration"}`, http.StatusForbidden)
		},
		"GET /repos/my-org/api/pulls/3": write(`{"user":{"login":"mona"},"head":{"repo":{"full_name":"my-org/api"}}}`),
		"GET /repos/my-org/api/actions/runs/6": write(`{"event":"pull_request","actor":{"login":"octocat"},"triggering_actor":{"login":"octocat"},
			"repository":{"full_name":"my-org/api","private":true},"head_repository":{"full_name":"mona/api"},"pull_requests":[]}`),
	})
	app, err := NewApp("1", pemKey(testKey(t)), server.Client(), server.URL, func() time.Time { return t0 })
	if err != nil {
		t.Fatal(err)
	}
	run, err := app.WorkflowRun(t.Context(), "my-org", "my-org/api", 5)
	want := Run{Event: "pull_request", Actor: "octocat", TriggeringActor: "octocat", Private: true, PullRequestAuthors: []string{"mona"}}
	if err != nil || !reflect.DeepEqual(run, want) {
		t.Fatalf("run = %+v, %v; want %+v", run, err, want)
	}
	if run, err := app.WorkflowRun(t.Context(), "my-org", "my-org/api", 6); err != nil || !run.Fork {
		t.Fatalf("fork run = %+v, %v; want Fork", run, err)
	}
	if _, err := app.WorkflowRun(t.Context(), "my-org", "my-org/api", 7); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing run err = %v, want ErrNotFound", err)
	}
	if _, err := app.WorkflowRun(t.Context(), "my-org", "my-org/api", 8); !errors.Is(err, ErrForbidden) {
		t.Fatalf("forbidden run err = %v, want ErrForbidden", err)
	}
}
