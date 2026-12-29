// Package auth signs dashboard users in, with GitHub or through a trusted
// proxy, gives them a role, and guards and throttles the API they use.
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
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/thoughts-on-things/freelane-ci/internal/limit"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/token"
)

const (
	// SessionTTL is how long a sign-in lasts at most.
	SessionTTL = 12 * time.Hour
	// MembershipCheckEvery is how often GitHub confirms a signed-in user's
	// membership and role again. Someone removed from the org or team is
	// signed out by their next request after that.
	MembershipCheckEvery = 15 * time.Minute
	// LogoutPath signs a GitHub user out with a POST.
	LogoutPath = "/auth/logout"
	// ProxyUserHeader carries the user a sign-in proxy named. The web
	// service sets it from the proxy's own header and drops it from anyone
	// else (userHeader in web/server/proxy.ts).
	ProxyUserHeader = "Freelane-User"
	// ClientIPHeader carries the client's address as the web service worked
	// it out (clientIPHeader in web/server/proxy.ts). Like ProxyUserHeader,
	// it is read only from TrustedProxies.
	ClientIPHeader = "Freelane-Client-IP"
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
	// AdminTeam's members in Org are admins, with GitHub sign-in.
	AdminTeam string
	// Admins are the logins, or proxy user names, of more admins.
	Admins []string
	// TrustedProxies are the web services' addresses, the only ones
	// ProxyUserHeader and ClientIPHeader are read from.
	TrustedProxies []netip.Prefix
	// SignInLimit throttles sign-in per client address; ClientLimit and
	// UserLimit throttle API calls per client address and per user. Nil
	// limiters let everything through.
	SignInLimit, ClientLimit, UserLimit *limit.Limiter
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

// User is who signed in. Admins may change things; everyone else only views.
type User struct {
	Login string
	Admin bool
}

// caller is what Require learned about a request.
type caller struct {
	user User
	ip   netip.Addr
	// session is the hash of the GitHub session token, for Recheck.
	session []byte
}

type callerKey struct{}

func callerOf(ctx context.Context) caller {
	c, _ := ctx.Value(callerKey{}).(caller)
	return c
}

// Login returns who signed in, inside a handler Require wraps.
func Login(ctx context.Context) string { return callerOf(ctx).user.Login }

// ClientAddr is the signed-in user's address, or empty when unknown.
func ClientAddr(ctx context.Context) string {
	if ip := callerOf(ctx).ip; ip.IsValid() {
		return ip.String()
	}
	return ""
}

// IsAdmin reports whether the signed-in user is an admin.
func IsAdmin(ctx context.Context) bool { return callerOf(ctx).user.Admin }

// WithUser is for tests of handlers that Require wraps.
func WithUser(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, callerKey{}, caller{user: u})
}

// SignOutPath is where the dashboard signs out, or empty when a proxy signs users in.
func (a *Auth) SignOutPath() string {
	if a.cfg.GitHub == nil {
		return ""
	}
	return LogoutPath
}

// Routes adds the sign-in endpoints, throttled per client address. When a
// proxy signs users in, sign-in only explains that.
func (a *Auth) Routes(mux *http.ServeMux) {
	route := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if ok, retry := a.cfg.SignInLimit.Allow(limit.AddrKey(a.ClientIP(r))); !ok {
				w.Header().Set("Retry-After", retryAfter(retry))
				a.page(w, http.StatusTooManyRequests, "Too many sign-in attempts. Wait a minute and try again.")
				return
			}
			h(w, r)
		})
	}
	if a.cfg.GitHub == nil {
		route("GET /auth/login", func(w http.ResponseWriter, _ *http.Request) {
			a.page(w, http.StatusUnauthorized, "This dashboard signs you in through a proxy. Open it through the proxy, and check that the web service's FREELANE_PROXY_USER_HEADER names the header it sends.")
		})
		return
	}
	route("GET /auth/login", a.login)
	route("GET /auth/callback", a.callback)
	route("POST "+LogoutPath, a.logout)
}

// Require lets only signed-in users through, throttled per client address
// before sign-in is checked and per user after. API calls change state with
// POST, so it also refuses requests from other origins.
func (a *Auth) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !a.sameOrigin(r) {
			WriteError(w, connect.NewError(connect.CodePermissionDenied, errors.New("cross-origin request refused")))
			return
		}
		ip := a.ClientIP(r)
		if !allow(w, a.cfg.ClientLimit, limit.AddrKey(ip)) {
			return
		}
		c, err := a.authenticate(r, ip)
		if err != nil {
			WriteError(w, err)
			return
		}
		if !allow(w, a.cfg.UserLimit, c.user.Login) {
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, c)))
	})
}

// Limit throttles next per client address.
func (a *Auth) Limit(l *limit.Limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if allow(w, l, limit.AddrKey(a.ClientIP(r))) {
			next.ServeHTTP(w, r)
		}
	})
}

// allow takes a token for key, or answers 429 and returns false.
func allow(w http.ResponseWriter, l *limit.Limiter, key string) bool {
	ok, retry := l.Allow(key)
	if !ok {
		TooMany(w, retry, "too many requests; slow down")
	}
	return ok
}

// TooMany answers 429, saying when to try again.
func TooMany(w http.ResponseWriter, retry time.Duration, message string) {
	w.Header().Set("Retry-After", retryAfter(retry))
	WriteError(w, connect.NewError(connect.CodeResourceExhausted, errors.New(message)))
}

func retryAfter(d time.Duration) string {
	return strconv.Itoa(int(max(1, (d+time.Second-1)/time.Second)))
}

// ClientIP is the address a request came from: the one the web service
// names when it comes through one, else the peer's.
func (a *Auth) ClientIP(r *http.Request) netip.Addr {
	peer := remoteAddr(r)
	if a.trusted(peer) {
		if named, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get(ClientIPHeader))); err == nil {
			return named.Unmap()
		}
	}
	return peer
}

func remoteAddr(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, _ := netip.ParseAddr(host)
	return addr.Unmap()
}

func (a *Auth) trusted(addr netip.Addr) bool {
	return addr.IsValid() && slices.ContainsFunc(a.cfg.TrustedProxies, func(p netip.Prefix) bool { return p.Contains(addr) })
}

func (a *Auth) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return origin == "" && r.Header.Get("Sec-Fetch-Site") != "cross-site" ||
		origin == a.cfg.PublicURL.Scheme+"://"+a.cfg.PublicURL.Host
}

func (a *Auth) authenticate(r *http.Request, ip netip.Addr) (caller, *connect.Error) {
	if a.cfg.GitHub == nil {
		return a.fromProxy(r, ip)
	}
	cookie, err := r.Cookie(a.cookie("session"))
	if err != nil {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in first"))
	}
	c := caller{ip: ip, session: token.Hash(cookie.Value)}
	user, cerr := a.session(r.Context(), c.session, ip)
	if cerr != nil {
		return caller{}, cerr
	}
	c.user = user
	return c, nil
}

// session reads a GitHub session, and confirms the user's membership and
// role with GitHub again when MembershipCheckEvery has passed. A user who
// left ends the session.
func (a *Auth) session(ctx context.Context, hash []byte, ip netip.Addr) (User, *connect.Error) {
	now := a.now()
	sess, err := a.store.GetSession(ctx, hash, now)
	if errors.Is(err, store.ErrNotFound) {
		return User{}, connect.NewError(connect.CodeUnauthenticated, errors.New("the session ended; sign in again"))
	}
	if err != nil {
		a.logger.Error("reading session", "error", err)
		return User{}, connect.NewError(connect.CodeInternal, errors.New("could not read the session"))
	}
	user := User{Login: sess.Login, Admin: sess.Admin}
	if now.Sub(sess.CheckedAt) < MembershipCheckEvery {
		return user, nil
	}
	member, admin, err := a.access(ctx, sess.Login)
	if err != nil {
		// The session stays, so the next request tries again.
		a.logger.Error("confirming membership", "login", sess.Login, "error", err)
		return User{}, connect.NewError(connect.CodeUnavailable, errors.New("could not confirm your membership with GitHub; try again"))
	}
	if !member {
		if err := a.store.DeleteSession(ctx, hash); err != nil {
			a.logger.Error("deleting session", "error", err)
		}
		a.audit(ctx, sess.Login, store.AuditMembershipLost, a.members(), ip)
		return User{}, connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("%s is no longer a member of %s; sign-in ended", sess.Login, a.members()))
	}
	if err := a.store.RecheckedSession(ctx, hash, admin, now); err != nil {
		a.logger.Error("updating session", "error", err)
		return User{}, connect.NewError(connect.CodeInternal, errors.New("could not update the session"))
	}
	user.Admin = admin
	return user, nil
}

// Recheck confirms that the user Require let in still may be, for streams
// that outlive a request. Proxy sign-in is checked by the proxy, per request.
func (a *Auth) Recheck(ctx context.Context) error {
	c := callerOf(ctx)
	if a.cfg.GitHub == nil {
		return nil
	}
	if _, err := a.session(ctx, c.session, c.ip); err != nil {
		return err
	}
	return nil
}

// access asks GitHub whether login may sign in, and whether as an admin.
func (a *Auth) access(ctx context.Context, login string) (member, admin bool, err error) {
	member, err = a.cfg.GitHub.IsMember(ctx, a.cfg.Org, a.cfg.Team, login)
	if err != nil || !member {
		return false, false, err
	}
	if a.listed(login) {
		return true, true, nil
	}
	if a.cfg.AdminTeam != "" {
		admin, err = a.cfg.GitHub.IsMember(ctx, a.cfg.Org, a.cfg.AdminTeam, login)
	}
	return member, admin, err
}

func (a *Auth) listed(login string) bool {
	return slices.ContainsFunc(a.cfg.Admins, func(admin string) bool { return strings.EqualFold(admin, login) })
}

// members names who may sign in with GitHub.
func (a *Auth) members() string {
	if a.cfg.Team != "" {
		return a.cfg.Org + "/" + a.cfg.Team
	}
	return a.cfg.Org
}

func (a *Auth) fromProxy(r *http.Request, ip netip.Addr) (caller, *connect.Error) {
	if !a.trusted(remoteAddr(r)) {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, errors.New("requests must come through the web service"))
	}
	login := strings.TrimSpace(r.Header.Get(ProxyUserHeader))
	if login == "" {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, errors.New("the sign-in proxy named no user; open the dashboard through it"))
	}
	return caller{user: User{Login: login, Admin: a.listed(login)}, ip: ip}, nil
}

// EndAllSessions signs every GitHub user out.
func (a *Auth) EndAllSessions(ctx context.Context) (int64, error) {
	if a.cfg.GitHub == nil {
		return 0, connect.NewError(connect.CodeFailedPrecondition, errors.New("your sign-in proxy keeps the sessions; sign users out there"))
	}
	ended, err := a.store.DeleteSessions(ctx)
	if err != nil {
		return 0, err
	}
	a.Audit(ctx, store.AuditSignedOutEveryone, strconv.FormatInt(ended, 10)+" sessions")
	return ended, nil
}

// Audit records that the signed-in user did action to subject.
func (a *Auth) Audit(ctx context.Context, action, subject string) {
	c := callerOf(ctx)
	a.audit(ctx, c.user.Login, action, subject, c.ip)
}

func (a *Auth) audit(ctx context.Context, actor, action, subject string, ip netip.Addr) {
	a.logger.Info("audit", "actor", actor, "action", action, "subject", subject, "ip", ip)
	e := store.AuditEvent{At: a.now(), Actor: actor, Action: action, Subject: subject}
	if ip.IsValid() {
		e.IP = ip.String()
	}
	if err := a.store.AddAuditEvent(ctx, e); err != nil {
		a.logger.Error("recording audit event", "action", action, "error", err)
	}
}

func (a *Auth) redirectURL() string {
	return a.cfg.PublicURL.JoinPath("auth", "callback").String()
}

func (a *Auth) secure() bool { return a.cfg.PublicURL.Scheme == "https" }

// cookie names a cookie. Over https it carries the __Host- prefix, so the
// browser keeps it to this exact host, https and path /; browsers refuse the
// prefix over plain http, which only localhost may use.
func (a *Auth) cookie(name string) string {
	if a.secure() {
		return "__Host-" + name
	}
	return name
}

func (a *Auth) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: a.cookie(name), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: a.secure(), SameSite: http.SameSiteLaxMode,
	})
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	state, verifier := token.New(""), token.New("")
	a.setCookie(w, "oauth", state+"."+verifier, 600)
	challenge := sha256.Sum256([]byte(verifier))
	http.Redirect(w, r, a.cfg.GitHub.AuthorizeURL(a.redirectURL(), state, base64.RawURLEncoding.EncodeToString(challenge[:])), http.StatusFound)
}

func (a *Auth) callback(w http.ResponseWriter, r *http.Request) {
	var state, verifier string
	if cookie, err := r.Cookie(a.cookie("oauth")); err == nil {
		state, verifier, _ = strings.Cut(cookie.Value, ".")
	}
	a.setCookie(w, "oauth", "", -1)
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
	ip := a.ClientIP(r)
	member, admin, err := a.access(r.Context(), login)
	if err != nil {
		a.logger.Error("checking membership", "login", login, "error", err)
		a.page(w, http.StatusBadGateway, "Could not check your membership on GitHub. Try again.")
		return
	}
	if !member {
		a.audit(r.Context(), login, store.AuditSignInRefused, a.members(), ip)
		a.page(w, http.StatusForbidden, login+" is not a member of "+a.members()+".")
		return
	}
	session := token.New(token.Session)
	now := a.now()
	if err := a.store.CreateSession(r.Context(), token.Hash(session), store.Session{Login: login, Admin: admin, CheckedAt: now}, now.Add(SessionTTL)); err != nil {
		a.logger.Error("saving session", "error", err)
		a.page(w, http.StatusInternalServerError, "Could not sign you in. Try again.")
		return
	}
	role := "viewer"
	if admin {
		role = "admin"
	}
	a.audit(r.Context(), login, store.AuditSignedIn, role, ip)
	a.setCookie(w, "session", session, int(SessionTTL.Seconds()))
	http.Redirect(w, r, "/", http.StatusFound)
}

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	if !a.sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if cookie, err := r.Cookie(a.cookie("session")); err == nil {
		hash := token.Hash(cookie.Value)
		sess, err := a.store.GetSession(r.Context(), hash, a.now())
		if err == nil {
			a.audit(r.Context(), sess.Login, store.AuditSignedOut, "", a.ClientIP(r))
		}
		if err := a.store.DeleteSession(r.Context(), hash); err != nil {
			a.logger.Error("deleting session", "error", err)
		}
	}
	a.setCookie(w, "session", "", -1)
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

var statuses = map[connect.Code]int{
	connect.CodeUnauthenticated:   http.StatusUnauthorized,
	connect.CodePermissionDenied:  http.StatusForbidden,
	connect.CodeResourceExhausted: http.StatusTooManyRequests,
	connect.CodeUnavailable:       http.StatusServiceUnavailable,
}

// writeConnectError answers in Connect's error format, which the dashboard's client reads.
func WriteError(w http.ResponseWriter, err *connect.Error) {
	status, ok := statuses[err.Code()]
	if !ok {
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"code":%q,"message":%q}`, err.Code().String(), err.Message())
}
