package dashboard

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"connectrpc.com/connect"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
)

type fakeSource struct {
	mu      sync.Mutex
	waiting int32
	changed chan struct{}
}

func (f *fakeSource) Snapshot() *freelanev1.Fleet {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &freelanev1.Fleet{Waiting: f.waiting}
}

func (f *fakeSource) Changed() <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.changed
}

func (f *fakeSource) change(waiting int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waiting = waiting
	close(f.changed)
	f.changed = make(chan struct{})
}

var assets = fstest.MapFS{
	"index.html":       {Data: []byte("<!doctype html><title>freelane</title>")},
	"assets/app-1a.js": {Data: []byte("console.log(1)")},
}

func TestWatchSendsTheFleetThenEachChange(t *testing.T) {
	source := &fakeSource{waiting: 1, changed: make(chan struct{})}
	server := httptest.NewServer(Handler(source, assets))
	defer server.Close()

	client := freelanev1connect.NewFleetServiceClient(server.Client(), server.URL)
	stream, err := client.Watch(t.Context(), connect.NewRequest(&freelanev1.WatchRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()

	if !stream.Receive() || stream.Msg().GetFleet().GetWaiting() != 1 {
		t.Fatalf("first message = %v, err %v; want waiting 1", stream.Msg(), stream.Err())
	}
	source.change(2)
	if !stream.Receive() || stream.Msg().GetFleet().GetWaiting() != 2 {
		t.Fatalf("second message = %v, err %v; want waiting 2", stream.Msg(), stream.Err())
	}
}

func TestHandlerServesTheDashboard(t *testing.T) {
	handler := Handler(&fakeSource{changed: make(chan struct{})}, assets)
	tests := []struct {
		path      string
		wantCode  int
		wantBody  string
		wantCache string
	}{
		{"/", http.StatusOK, "<title>freelane</title>", "no-cache"},
		{"/jobs/42", http.StatusOK, "<title>freelane</title>", "no-cache"},
		{"/assets/app-1a.js", http.StatusOK, "console.log(1)", "public, max-age=31536000, immutable"},
		{"/assets/missing.js", http.StatusNotFound, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			if !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Fatalf("body = %q, want it to contain %q", rec.Body.String(), tt.wantBody)
			}
			if got := rec.Header().Get("Cache-Control"); tt.wantCache != "" && got != tt.wantCache {
				t.Fatalf("Cache-Control = %q, want %q", got, tt.wantCache)
			}
			for _, header := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy"} {
				if rec.Header().Get(header) == "" {
					t.Fatalf("missing %s", header)
				}
			}
		})
	}
}

func TestHandlerGzipsAssetsForClientsThatAcceptIt(t *testing.T) {
	handler := Handler(&fakeSource{changed: make(chan struct{})}, assets)
	req := httptest.NewRequest(http.MethodGet, "/assets/app-1a.js", nil)
	req.Header.Set("Accept-Encoding", "gzip, br")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Header().Get("Content-Encoding") != "gzip" || rec.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("headers = %v, want gzip encoding that varies on Accept-Encoding", rec.Header())
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/javascript") {
		t.Fatalf("Content-Type = %q, want JavaScript", got)
	}
	body, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if plain, _ := io.ReadAll(body); string(plain) != "console.log(1)" {
		t.Fatalf("decompressed = %q", plain)
	}
}
