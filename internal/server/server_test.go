package server

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/auth"
	"github.com/thoughts-on-things/freelane-ci/internal/console"
	"github.com/thoughts-on-things/freelane-ci/internal/dispatch"
	"github.com/thoughts-on-things/freelane-ci/internal/github"
	"github.com/thoughts-on-things/freelane-ci/internal/limit"
	"github.com/thoughts-on-things/freelane-ci/internal/store/storetest"
)

type noGitHub struct{}

func (noGitHub) JITConfig(context.Context, string, int64, string) (string, int64, error) {
	return "", 0, nil
}
func (noGitHub) RemoveRunner(context.Context, string, int64) error { return nil }

// newServer serves the control plane with a sign-in proxy that has no address.
func newServer(t *testing.T, limits Limits) *httptest.Server {
	t.Helper()
	db := storetest.New(t)
	logger := slog.New(slog.DiscardHandler)
	public, _ := url.Parse("https://ci.example.com")
	guard := auth.New(auth.Config{PublicURL: public}, db, time.Now, logger)
	services := console.New(db, noGitHub{}, github.NewOIDC(github.ActionsIssuer, public.String(), http.DefaultClient, time.Now), guard, console.AgentSetup{}, nil, time.Now, logger)
	agents := dispatch.New(db, noGitHub{}, dispatch.Config{PublicURL: public.String()}, time.Now, logger)
	server := httptest.NewServer(Handler(db, agents, services, guard, limits, newDownloads(console.AgentSetup{})))
	t.Cleanup(server.Close)
	return server
}

func TestHandlerGuardsTheDashboardAPI(t *testing.T) {
	server := newServer(t, Limits{})

	post := func(path string) int {
		resp, err := http.Post(server.URL+path, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	for path, want := range map[string]int{
		"/freelane.v1.FleetService/GetJob":          http.StatusUnauthorized,
		"/freelane.v1.SessionService/GetSession":    http.StatusUnauthorized,
		"/freelane.v1.AgentsService/RevokeAgent":    http.StatusUnauthorized,
		"/freelane.v1.AuditService/ListAuditEvents": http.StatusUnauthorized,
		"/freelane.v1.AgentService/Report":          http.StatusUnauthorized,
		"/freelane.v1.CapacityService/GetCapacity":  http.StatusUnauthorized,
	} {
		if got := post(path); got != want {
			t.Errorf("%s: %d, want %d", path, got, want)
		}
	}
	for _, path := range []string{"/healthz", "/readyz"} {
		resp, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Strict-Transport-Security") == "" {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
}

func TestHandlerCapsRequestBodies(t *testing.T) {
	server := newServer(t, Limits{})
	resp, err := http.Post(server.URL+"/freelane.v1.AgentService/Enroll", "application/json", strings.NewReader(`{"token":"`+strings.Repeat("a", maxRequestBytes)+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body), "exceeded 1048576 byte") {
		t.Fatalf("an oversized enrollment: %d %s, want it refused at the cap", resp.StatusCode, body)
	}
}

func TestHandlerThrottlesEnrollment(t *testing.T) {
	limits := Limits{Enroll: limit.New(limit.Rate{Burst: 1, Every: time.Minute}, time.Now)}
	server := newServer(t, limits)
	enroll := func() int {
		resp, err := http.Post(server.URL+"/freelane.v1.AgentService/Enroll", "application/json", strings.NewReader(`{"token":"unknown"}`))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := enroll(); got != http.StatusForbidden {
		t.Fatalf("an unknown token: %d, want 403", got)
	}
	if got := enroll(); got != http.StatusTooManyRequests {
		t.Fatalf("a second try: %d, want 429", got)
	}
}

func TestTimeoutsCutStalledClientsButNotStreams(t *testing.T) {
	short := timeouts{ReadHeader: 100 * time.Millisecond, Read: 100 * time.Millisecond, Write: 200 * time.Millisecond, Idle: time.Second}
	mux := http.NewServeMux()
	// A stream that writes every 50ms for well past the write timeout.
	mux.HandleFunc(freelanev1connect.FleetServiceWatchProcedure, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		for i := range 12 {
			if _, err := fmt.Fprintf(w, "%d\n", i); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			http.Error(w, err.Error(), http.StatusRequestTimeout)
		}
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := newHTTPServer(t.Context(), mux, short)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	base := "http://" + listener.Addr().String()

	resp, err := http.Post(base+freelanev1connect.FleetServiceWatchProcedure, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if lines := strings.Count(string(body), "\n"); lines != 12 {
		t.Fatalf("the stream sent %d of 12 lines, want it to outlive the timeouts", lines)
	}

	// A client that trickles its body past the read timeout is cut off.
	slow, writer := io.Pipe()
	go func() {
		for range 10 {
			if _, err := writer.Write([]byte("x")); err != nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		_ = writer.Close()
	}()
	resp, err = http.Post(base+"/slow", "text/plain", slow)
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("a body trickled over 500ms was read in full, want the 100ms read timeout to cut it")
		}
	}
}
