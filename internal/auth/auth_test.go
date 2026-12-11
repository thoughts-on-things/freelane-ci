package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/store/storetest"
)

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// fakeGitHub plays GitHub's sign-in: the code "good-<login>" signs in as login.
type fakeGitHub struct {
	server    string
	members   map[string]bool
	challenge string
}

func (f *fakeGitHub) AuthorizeURL(redirect, state, challenge string) string {
	f.challenge = challenge
	return f.server + "/fake-github?" + url.Values{"redirect": {redirect}, "state": {state}}.Encode()
}

func (f *fakeGitHub) Login(_ context.Context, code, verifier, _ string) (string, error) {
	sum := sha256.Sum256([]byte(verifier))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != f.challenge {
		return "", errors.New("verifier does not match the challenge")
	}
	login, ok := strings.CutPrefix(code, "good-")
	if !ok {
		return "", errors.New("bad code")
	}
	return login, nil
}

func (f *fakeGitHub) IsMember(_ context.Context, org, team, login string) (bool, error) {
	return org == "my-org" && team == "" && f.members[login], nil
}

func whoami() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(Login(r.Context()))) })
}

// githubSite serves the auth routes and a guarded /api, with GitHub faked on the same server.
func githubSite(t *testing.T) (*httptest.Server, *http.Client) {
	t.Helper()
	gh := &fakeGitHub{members: map[string]bool{"octocat": true}}
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	gh.server = server.URL
	public, _ := url.Parse(server.URL)
	a := New(Config{PublicURL: public, GitHub: gh, Org: "my-org"}, storetest.New(t), func() time.Time { return t0 }, slog.New(slog.DiscardHandler))
	a.Routes(mux)
	mux.Handle("/api", a.Require(whoami()))
	// GitHub sends the browser back with a code; the login in ?as= picks who signs in.
	mux.HandleFunc("/fake-github", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		http.Redirect(w, r, q.Get("redirect")+"?"+url.Values{"state": {q.Get("state")}, "code": {"good-" + r.Header.Get("X-As")}}.Encode(), http.StatusFound)
	})
	jar, _ := cookiejar.New(nil)
	return server, &http.Client{Jar: jar}
}

func get(t *testing.T, client *http.Client, target, as string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("X-As", as)
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		next.Header.Set("X-As", as)
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestGitHubSignIn(t *testing.T) {
	server, client := githubSite(t)
	if status, _ := get(t, client, server.URL+"/api", ""); status != http.StatusUnauthorized {
		t.Fatalf("before sign-in: %d, want 401", status)
	}
	if status, body := get(t, client, server.URL+"/auth/login", "stranger"); status != http.StatusForbidden || !strings.Contains(body, "stranger is not a member of my-org") {
		t.Fatalf("non-member: %d %q", status, body)
	}
	if status, _ := get(t, client, server.URL+"/api", ""); status != http.StatusUnauthorized {
		t.Fatalf("after a refused sign-in: %d, want 401", status)
	}
	get(t, client, server.URL+"/auth/login", "octocat")
	if status, body := get(t, client, server.URL+"/api", ""); status != http.StatusOK || body != "octocat" {
		t.Fatalf("after sign-in: %d %q", status, body)
	}

	noFollow := *client
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	logout := func(origin string) int {
		req, _ := http.NewRequest(http.MethodPost, server.URL+LogoutPath, nil)
		req.Header.Set("Origin", origin)
		resp, err := noFollow.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if status := logout("https://evil.example.com"); status != http.StatusForbidden {
		t.Fatalf("cross-origin logout: %d, want 403", status)
	}
	if status := logout(server.URL); status != http.StatusSeeOther {
		t.Fatalf("logout: %d, want a redirect to the dashboard", status)
	}
	if status, _ := get(t, client, server.URL+"/api", ""); status != http.StatusUnauthorized {
		t.Fatalf("after logout: %d, want 401", status)
	}
}

func TestCallbackChecksState(t *testing.T) {
	server, client := githubSite(t)
	status, body := get(t, client, server.URL+"/auth/callback?state=forged&code=good-octocat", "")
	if status != http.StatusBadRequest || !strings.Contains(body, "expired") {
		t.Fatalf("forged state: %d %q", status, body)
	}
}

func TestRequireRefusesCrossOriginPosts(t *testing.T) {
	server, client := githubSite(t)
	get(t, client, server.URL+"/auth/login", "octocat")
	post := func(origin, site string) int {
		req, _ := http.NewRequest(http.MethodPost, server.URL+"/api", strings.NewReader("{}"))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := post(server.URL, ""); got != http.StatusOK {
		t.Fatalf("same origin: %d", got)
	}
	if got := post("https://evil.example.com", "cross-site"); got != http.StatusForbidden {
		t.Fatalf("other origin: %d, want 403", got)
	}
	if got := post("", "cross-site"); got != http.StatusForbidden {
		t.Fatalf("cross-site without Origin: %d, want 403", got)
	}
}

func TestTrustedProxy(t *testing.T) {
	public, _ := url.Parse("https://ci.example.com")
	a := New(Config{
		PublicURL:      public,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
	}, nil, time.Now, slog.New(slog.DiscardHandler))
	if a.SignOutPath() != "" {
		t.Fatal("a proxy signs users out, not the dashboard")
	}
	handler := a.Require(whoami())
	call := func(remote, user string) (int, string) {
		req := httptest.NewRequest(http.MethodGet, "/api", nil)
		req.RemoteAddr = remote
		if user != "" {
			req.Header.Set(ProxyUserHeader, user)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, body := call("10.1.2.3:5000", "alice@example.com"); code != http.StatusOK || body != "alice@example.com" {
		t.Fatalf("trusted proxy: %d %q", code, body)
	}
	if code, _ := call("[::ffff:10.1.2.3]:5000", "alice@example.com"); code != http.StatusOK {
		t.Fatalf("IPv4-mapped trusted proxy: %d", code)
	}
	if code, _ := call("192.168.1.5:5000", "alice@example.com"); code != http.StatusUnauthorized {
		t.Fatalf("untrusted address: %d, want 401", code)
	}
	if code, _ := call("10.1.2.3:5000", ""); code != http.StatusUnauthorized {
		t.Fatalf("no user header: %d, want 401", code)
	}

	mux := http.NewServeMux()
	a.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "FREELANE_PROXY_USER_HEADER") {
		t.Fatalf("sign-in page: %d %q, want it to say where the proxy's header is set", rec.Code, rec.Body.String())
	}
}
