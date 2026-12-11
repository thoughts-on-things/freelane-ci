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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/limit"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/store/storetest"
)

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// fakeGitHub plays GitHub's sign-in: the code "good-<login>" signs in as
// login. Members of the team "admins" are admins.
type fakeGitHub struct {
	server    string
	mu        sync.Mutex
	members   map[string]bool
	admins    map[string]bool
	down      bool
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
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return false, errors.New("GitHub is down")
	}
	switch team {
	case "":
		return org == "my-org" && f.members[login], nil
	case "admins":
		return org == "my-org" && f.admins[login], nil
	}
	return false, nil
}

func (f *fakeGitHub) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// whoami answers with the signed-in login, and " (admin)" for admins.
func whoami() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who := Login(r.Context())
		if IsAdmin(r.Context()) {
			who += " (admin)"
		}
		_, _ = w.Write([]byte(who))
	})
}

type site struct {
	server *httptest.Server
	client *http.Client
	github *fakeGitHub
	auth   *Auth
	store  *store.Store
	clock  *clock
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// githubSite serves the auth routes and a guarded /api, with GitHub faked on
// the same server. alice is an admin by the list, root by the admin team.
func githubSite(t *testing.T) (*httptest.Server, *http.Client) {
	t.Helper()
	s := newSite(t, nil)
	return s.server, s.client
}

func newSite(t *testing.T, edit func(*Config)) *site {
	t.Helper()
	gh := &fakeGitHub{members: map[string]bool{"octocat": true, "alice": true, "root": true}, admins: map[string]bool{"root": true}}
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	gh.server = server.URL
	public, _ := url.Parse(server.URL)
	cfg := Config{PublicURL: public, GitHub: gh, Org: "my-org", AdminTeam: "admins", Admins: []string{"Alice"}}
	if edit != nil {
		edit(&cfg)
	}
	c := &clock{now: t0}
	db := storetest.New(t)
	a := New(cfg, db, c.Now, slog.New(slog.DiscardHandler))
	a.Routes(mux)
	mux.Handle("/api", a.Require(whoami()))
	// GitHub sends the browser back with a code; the login in ?as= picks who signs in.
	mux.HandleFunc("/fake-github", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		http.Redirect(w, r, q.Get("redirect")+"?"+url.Values{"state": {q.Get("state")}, "code": {"good-" + r.Header.Get("X-As")}}.Encode(), http.StatusFound)
	})
	jar, _ := cookiejar.New(nil)
	return &site{server: server, client: &http.Client{Jar: jar}, github: gh, auth: a, store: db, clock: c}
}

func (s *site) get(t *testing.T, path, as string) (int, string) {
	t.Helper()
	return get(t, s.client, s.server.URL+path, as)
}

func (s *site) audit(t *testing.T) []string {
	t.Helper()
	events, err := s.store.ListAuditEvents(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range slices.Backward(events) {
		got = append(got, e.Actor+" "+e.Action+" "+e.Subject)
	}
	return got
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
	s := newSite(t, nil)
	server, client := s.server, s.client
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
	if got, want := s.audit(t), []string{"stranger sign_in_refused my-org", "octocat signed_in viewer", "octocat signed_out "}; !slices.Equal(got, want) {
		t.Fatalf("audit = %q, want %q", got, want)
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
		Admins:         []string{"root@example.com"},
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
	if code, body := call("10.1.2.3:5000", "root@example.com"); code != http.StatusOK || body != "root@example.com (admin)" {
		t.Fatalf("listed admin: %d %q", code, body)
	}
	if err := a.Recheck(context.Background()); err != nil {
		t.Fatalf("Recheck with proxy sign-in: %v, want nil: the proxy checks every request", err)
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

func TestRoles(t *testing.T) {
	s := newSite(t, nil)
	for login, want := range map[string]string{
		"octocat": "octocat",
		"alice":   "alice (admin)", // listed, in another case
		"root":    "root (admin)",  // in the admin team
	} {
		s.client.Jar, _ = cookiejar.New(nil)
		s.get(t, "/auth/login", login)
		if status, body := s.get(t, "/api", ""); status != http.StatusOK || body != want {
			t.Errorf("%s: %d %q, want %q", login, status, body, want)
		}
	}
	got := s.audit(t)
	slices.Sort(got)
	if want := []string{"alice signed_in admin", "octocat signed_in viewer", "root signed_in admin"}; !slices.Equal(got, want) {
		t.Fatalf("audit = %q, want %q", got, want)
	}
}

func TestMembershipIsRechecked(t *testing.T) {
	s := newSite(t, nil)
	s.get(t, "/auth/login", "root")

	// Within the interval, GitHub isn't asked again.
	s.github.set(func() { s.github.down = true })
	s.clock.Add(MembershipCheckEvery - time.Second)
	if status, body := s.get(t, "/api", ""); status != http.StatusOK || body != "root (admin)" {
		t.Fatalf("before the recheck: %d %q", status, body)
	}
	// When it's due and GitHub can't answer, the request fails but the session stays.
	s.clock.Add(time.Second)
	if status, body := s.get(t, "/api", ""); status != http.StatusServiceUnavailable || !strings.Contains(body, "confirm your membership") {
		t.Fatalf("GitHub down: %d %q, want 503", status, body)
	}
	// A role taken away applies at the recheck.
	s.github.set(func() { s.github.down, s.github.admins = false, nil })
	if status, body := s.get(t, "/api", ""); status != http.StatusOK || body != "root" {
		t.Fatalf("after losing admin: %d %q, want a viewer", status, body)
	}
	// Leaving the org ends the session at the next recheck.
	s.github.set(func() { s.github.members["root"] = false })
	s.clock.Add(MembershipCheckEvery)
	if status, body := s.get(t, "/api", ""); status != http.StatusUnauthorized || !strings.Contains(body, "no longer a member of my-org") {
		t.Fatalf("after leaving: %d %q, want 401", status, body)
	}
	s.github.set(func() { s.github.members["root"] = true })
	if status, _ := s.get(t, "/api", ""); status != http.StatusUnauthorized {
		t.Fatalf("rejoining doesn't revive the session: %d, want 401", status)
	}
	if got := s.audit(t); !slices.Equal(got, []string{"root signed_in admin", "root membership_lost my-org"}) {
		t.Fatalf("audit = %q", got)
	}
}

func TestRecheckEndsStreamsOfSignedOutUsers(t *testing.T) {
	s := newSite(t, nil)
	s.get(t, "/auth/login", "octocat")
	var ctx context.Context
	capture := s.auth.Require(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { ctx = r.Context() }))
	req := httptest.NewRequest(http.MethodGet, "/api", nil)
	u, _ := url.Parse(s.server.URL)
	for _, c := range s.client.Jar.Cookies(u) {
		req.AddCookie(c)
	}
	capture.ServeHTTP(httptest.NewRecorder(), req)
	if ctx == nil || s.auth.Recheck(ctx) != nil {
		t.Fatal("a signed-in stream failed its recheck")
	}
	ended, err := s.auth.EndAllSessions(ctx)
	if err != nil || ended != 1 {
		t.Fatalf("EndAllSessions = %d, %v; want the one session", ended, err)
	}
	if err := s.auth.Recheck(ctx); err == nil {
		t.Fatal("a stream outlived signing everyone out")
	}
	if got := s.audit(t); !slices.Equal(got, []string{"octocat signed_in viewer", "octocat signed_out_everyone 1 sessions"}) {
		t.Fatalf("audit = %q", got)
	}
}

func TestSignInIsThrottled(t *testing.T) {
	s := newSite(t, func(c *Config) {
		c.SignInLimit = limit.New(limit.Rate{Burst: 2, Every: time.Minute}, func() time.Time { return t0 })
	})
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	try := func(path string) *http.Response {
		resp, err := noFollow.Get(s.server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp
	}
	for i := range 2 {
		if resp := try("/auth/login"); resp.StatusCode != http.StatusFound {
			t.Fatalf("attempt %d: %d, want a redirect to GitHub", i+1, resp.StatusCode)
		}
	}
	if resp := try("/auth/callback"); resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "60" {
		t.Fatalf("third attempt: %d, Retry-After %q; want 429 for a minute", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
}

func TestRequireThrottlesClientsAndUsers(t *testing.T) {
	now := func() time.Time { return t0 }
	s := newSite(t, func(c *Config) {
		c.ClientLimit = limit.New(limit.Rate{Burst: 3, Every: time.Minute}, now)
		c.UserLimit = limit.New(limit.Rate{Burst: 1, Every: time.Minute}, now)
	})
	if status, _ := s.get(t, "/api", ""); status != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", status)
	}
	s.get(t, "/auth/login", "octocat")
	if status, _ := s.get(t, "/api", ""); status != http.StatusOK {
		t.Fatalf("first call: %d", status)
	}
	if status, body := s.get(t, "/api", ""); status != http.StatusTooManyRequests || !strings.Contains(body, "resource_exhausted") {
		t.Fatalf("over the user's rate: %d %q", status, body)
	}
	if status, _ := s.get(t, "/api", ""); status != http.StatusTooManyRequests {
		t.Fatalf("over the client's rate: %d", status)
	}
}

func TestClientIP(t *testing.T) {
	public, _ := url.Parse("https://ci.example.com")
	a := New(Config{PublicURL: public, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}, nil, time.Now, slog.New(slog.DiscardHandler))
	for _, c := range []struct{ remote, named, want string }{
		{"10.0.0.2:4000", "203.0.113.9", "203.0.113.9"},
		{"10.0.0.2:4000", "::ffff:203.0.113.9", "203.0.113.9"},
		{"10.0.0.2:4000", "", "10.0.0.2"},
		{"10.0.0.2:4000", "not an address", "10.0.0.2"},
		{"198.51.100.1:4000", "203.0.113.9", "198.51.100.1"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = c.remote
		if c.named != "" {
			req.Header.Set(ClientIPHeader, c.named)
		}
		if got := a.ClientIP(req).String(); got != c.want {
			t.Errorf("from %s naming %q: %s, want %s", c.remote, c.named, got, c.want)
		}
	}
}

func TestCookiesAreHostOnlyOverHTTPS(t *testing.T) {
	public, _ := url.Parse("https://ci.example.com")
	a := New(Config{PublicURL: public, GitHub: &fakeGitHub{}, Org: "my-org"}, nil, time.Now, slog.New(slog.DiscardHandler))
	mux := http.NewServeMux()
	a.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "__Host-oauth" || !cookies[0].Secure || cookies[0].Path != "/" || cookies[0].Domain != "" {
		t.Fatalf("cookies = %+v, want one __Host- cookie", cookies)
	}
}
