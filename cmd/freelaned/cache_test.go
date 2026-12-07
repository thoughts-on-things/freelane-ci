package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/thoughts-on-things/freelane-ci/internal/cache"
)

func TestDashboardRefusesRunners(t *testing.T) {
	jobs := cache.NewJobs()
	jobs.Set(map[string]string{"172.20.0.3": ""})
	handler := refuseRunners(jobs, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for addr, want := range map[string]int{"172.20.0.3:5123": http.StatusForbidden, "172.20.0.1:5123": http.StatusOK} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: status = %d, want %d", addr, rec.Code, want)
		}
	}
}
