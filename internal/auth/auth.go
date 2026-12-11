// Package auth signs dashboard users in, with GitHub or through a trusted
// proxy, and guards the API they use.
package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/token"
)

const (
	sessionCookie = "freelane_session"
	oauthCookie   = "freelane_oauth"
	// SessionTTL is how long a sign-in lasts. Membership is checked at sign-in.
	SessionTTL = 12 * time.Hour
	// LogoutPath signs a GitHub user out with a POST.
	LogoutPath = "/auth/logout"
	// ProxyUserHeader carries the user a sign-in proxy named. The web
	// service sets it from the proxy's own header and drops it from anyone
	// else (userHeader in web/server/proxy.ts).
	ProxyUserHeader = "Freelane-User"
)

// GitHub is what GitHub sign-in needs: the OAuth exchange and a membership check.
type GitHub interface {
	AuthorizeURL(redirect, state, challenge string) string
	Login(ctx context.Context, code, verifier, redirect string) (string, error)
	IsMember(ctx context.Context, org, team, login string) (bool, error)
}

// Config picks one way to sign in: GitHub when GitHub is set, else Proxy.
type Config struct {
	// PublicURL is the dashboard's address, where browsers come from.
	PublicURL *url.URL
	GitHub    GitHub
	// Org limits GitHub sign-in to its members, or to Team's when set.
	Org  string
	Team string
	// TrustedProxies are the web services' addresses, the only ones
	// ProxyUserHeader is read from.
	TrustedProxies []netip.Prefix
}

// Auth is safe for concurrent use.
type Auth struct {
	cfg    Config
	store  *store.Store
	now    func() time.Time
	logger *slog.Logger
}

func New(cfg Config, s *store.Store, now func() time.Time, logger *slog.Logger) *Auth {
	return &Auth{cfg: cfg, store: s, now: now, logger: logger}
}

type loginKey struct{}

// Login returns who signed in, inside a handler Require wraps.
func Login(ctx context.Context) string {
	login, _ := ctx.Value(loginKey{}).(string)
	return login
}

// WithLogin is for tests of handlers that Require wraps.
func WithLogin(ctx context.Context, login string) context.Context {
	return context.WithValue(ctx, loginKey{}, login)
}

// SignOutPath is where the dashboard signs out, or empty when a proxy signs users in.
func (a *Auth) SignOutPath() string {
	if a.cfg.GitHub == nil {
		return ""
	}
	return LogoutPath
}

// Routes adds the sign-in endpoints. When a proxy signs users in, sign-in
// only explains that.
func (a *Auth) Routes(mux *http.ServeMux) {
	if a.cfg.GitHub == nil {
		mux.HandleFunc("GET /auth/login", func(w http.ResponseWriter, _ *http.Request) {
			a.page(w, http.StatusUnauthorized, "This dashboard signs you in through a proxy. Open it through the proxy, and check that the web service's FREELANE_PROXY_USER_HEADER names the header it sends.")
		})
		return
	}
	mux.HandleFunc("GET /auth/login", a.login)
	mux.HandleFunc("GET /auth/callback", a.callback)
	mux.HandleFunc("POST "+LogoutPath, a.logout)
}

// Require lets only signed-in users through. API calls change state with
// POST, so it also refuses requests from other origins.
func (a *Auth) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !a.sameOrigin(r) {
			writeConnectError(w, http.StatusForbidden, "permission_denied", "cross-origin request refused")
			return
		}
		login, err := a.authenticate(r)
		if err != nil {
			writeConnectError(w, http.StatusUnauthorized, "unauthenticated", err.Error())
			return
		}
		next.ServeHTTP(w, r.WithContext(WithLogin(r.Context(), login)))
	})
}

func (a *Auth) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return origin == "" && r.Header.Get("Sec-Fetch-Site") != "cross-site" ||
		origin == a.cfg.PublicURL.Scheme+"://"+a.cfg.PublicURL.Host
}

func (a *Auth) authenticate(r *http.Request) (string, error) {
	if a.cfg.GitHub == nil {
		return a.fromProxy(r)
	}
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return "", errors.New("sign in first")
	}
	login, err := a.store.SessionLogin(r.Context(), token.Hash(cookie.Value), a.now())
	if errors.Is(err, store.ErrNotFound) {
		return "", errors.New("the session ended; sign in again")
	}
	if err != nil {
		a.logger.Error("reading session", "error", err)
		return "", errors.New("could not read the session")
	}
	return login, nil
}

func (a *Auth) fromProxy(r *http.Request) (string, error) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !slices.ContainsFunc(a.cfg.TrustedProxies, func(p netip.Prefix) bool { return p.Contains(addr.Unmap()) }) {
		return "", errors.New("requests must come through the web service")
	}
	login := strings.TrimSpace(r.Header.Get(ProxyUserHeader))
	if login == "" {
		return "", errors.New("the sign-in proxy named no user; open the dashboard through it")
	}
	return login, nil
}

func (a *Auth) redirectURL() string {
	return a.cfg.PublicURL.JoinPath("auth", "callback").String()
}

func (a *Auth) secure() bool { return a.cfg.PublicURL.Scheme == "https" }

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	state, verifier := token.New(""), token.New("")
	http.SetCookie(w, &http.Cookie{
		Name: oauthCookie, Value: state + "." + verifier, Path: "/auth", MaxAge: 600,
		HttpOnly: true, Secure: a.secure(), SameSite: http.SameSiteLaxMode,
	})
	challenge := sha256.Sum256([]byte(verifier))
	http.Redirect(w, r, a.cfg.GitHub.AuthorizeURL(a.redirectURL(), state, base64.RawURLEncoding.EncodeToString(challenge[:])), http.StatusFound)
}

func (a *Auth) callback(w http.ResponseWriter, r *http.Request) {
	var state, verifier string
	if cookie, err := r.Cookie(oauthCookie); err == nil {
		state, verifier, _ = strings.Cut(cookie.Value, ".")
	}
	http.SetCookie(w, &http.Cookie{Name: oauthCookie, Path: "/auth", MaxAge: -1, HttpOnly: true, Secure: a.secure()})
	if state == "" || verifier == "" || r.URL.Query().Get("state") != state {
		a.page(w, http.StatusBadRequest, "That sign-in link expired. Try again.")
		return
	}
	login, err := a.cfg.GitHub.Login(r.Context(), r.URL.Query().Get("code"), verifier, a.redirectURL())
	if err != nil {
		a.logger.Warn("GitHub sign-in failed", "error", err)
		a.page(w, http.StatusBadGateway, "GitHub did not confirm the sign-in. Try again.")
		return
	}
	member, err := a.cfg.GitHub.IsMember(r.Context(), a.cfg.Org, a.cfg.Team, login)
	if err != nil {
		a.logger.Error("checking membership", "login", login, "error", err)
		a.page(w, http.StatusBadGateway, "Could not check your membership on GitHub. Try again.")
		return
	}
	if !member {
		a.logger.Warn("refused sign-in", "login", login)
		who := a.cfg.Org
		if a.cfg.Team != "" {
			who = a.cfg.Org + "/" + a.cfg.Team
		}
		a.page(w, http.StatusForbidden, login+" is not a member of "+who+".")
		return
	}
	session := token.New(token.Session)
	if err := a.store.CreateSession(r.Context(), token.Hash(session), login, a.now().Add(SessionTTL)); err != nil {
		a.logger.Error("saving session", "error", err)
		a.page(w, http.StatusInternalServerError, "Could not sign you in. Try again.")
		return
	}
	a.logger.Info("signed in", "login", login)
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: session, Path: "/", MaxAge: int(SessionTTL.Seconds()),
		HttpOnly: true, Secure: a.secure(), SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/", http.StatusFound)
}

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	if !a.sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if err := a.store.DeleteSession(r.Context(), token.Hash(cookie.Value)); err != nil {
			a.logger.Error("deleting session", "error", err)
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.secure(), SameSite: http.SameSiteLaxMode})
	// The dashboard signs out with a form post, so send the browser back to it.
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// page answers a sign-in step with a short message and a way back.
func (a *Auth) page(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>freelane</title>`+
		`<body style="font:15px ui-monospace,monospace;background:#0b0b0c;color:#e6e6e6;padding:3rem">`+
		`<p>%s</p><p><a style="color:#7DB3FF" href="/">back to the dashboard</a></p>`, html.EscapeString(message))
}

// writeConnectError answers in Connect's error format, which the dashboard's client reads.
func writeConnectError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"code":%q,"message":%q}`, code, message)
}
