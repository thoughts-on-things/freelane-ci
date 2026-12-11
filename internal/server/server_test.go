package server

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/auth"
	"github.com/thoughts-on-things/freelane-ci/internal/console"
	"github.com/thoughts-on-things/freelane-ci/internal/dispatch"
	"github.com/thoughts-on-things/freelane-ci/internal/github"
	"github.com/thoughts-on-things/freelane-ci/internal/store/storetest"
)

type noGitHub struct{}

func (noGitHub) JITConfig(context.Context, string, int64, string) (string, int64, error) {
	return "", 0, nil
}
func (noGitHub) RemoveRunner(context.Context, string, int64) error { return nil }

func TestHandlerGuardsTheDashboardAPI(t *testing.T) {
	db := storetest.New(t)
	logger := slog.New(slog.DiscardHandler)
	public, _ := url.Parse("https://ci.example.com")
	guard := auth.New(auth.Config{PublicURL: public}, db, time.Now, logger)
	services := console.New(db, noGitHub{}, github.NewOIDC(github.ActionsIssuer, public.String(), http.DefaultClient, time.Now), guard, time.Now, logger)
	server := httptest.NewServer(Handler(db, dispatch.New(db, noGitHub{}, nil, time.Now, logger), services, guard))
	defer server.Close()

	post := func(path string) int {
		resp, err := http.Post(server.URL+path, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	for path, want := range map[string]int{
		"/freelane.v1.FleetService/GetJob":         http.StatusUnauthorized,
		"/freelane.v1.SessionService/GetSession":   http.StatusUnauthorized,
		"/freelane.v1.AgentsService/RevokeAgent":   http.StatusUnauthorized,
		"/freelane.v1.AgentService/Report":         http.StatusUnauthorized,
		"/freelane.v1.CapacityService/GetCapacity": http.StatusUnauthorized,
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
		if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
}
