// Package dashboard serves the fleet API and the web dashboard from one handler.
package dashboard

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
)

// Source is what the dashboard shows. fleet.Fleet implements it.
type Source interface {
	Snapshot() *freelanev1.Fleet
	// Changed returns a channel that closes at the next change.
	Changed() <-chan struct{}
}

// refresh resends the fleet without a change, so problems that come from time
// passing show up, and proxies don't close an idle stream.
const refresh = 15 * time.Second

// The dashboard loads nothing from other origins and is never framed.
const contentSecurityPolicy = "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// Handler serves the FleetService API and, for every other path, the built
// dashboard in assets. Paths without a file get index.html, so client-side
// routes load the app.
func Handler(source Source, assets fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(freelanev1connect.NewFleetServiceHandler(service{source}))
	mux.Handle("/", app(assets))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
}

func app(assets fs.FS) http.Handler {
	files := http.FileServerFS(assets)
	zipped := &gzipped{assets: assets, files: map[string][]byte{}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if strings.HasPrefix(name, "assets/") {
			// Vite puts a content hash in every asset name.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			if compressible(name) && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				if data, err := zipped.get(name); err == nil {
					w.Header().Set("Content-Encoding", "gzip")
					w.Header().Set("Vary", "Accept-Encoding")
					http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
					return
				}
			}
			files.ServeHTTP(w, r)
			return
		}
		if _, err := fs.Stat(assets, name); name == "" || errors.Is(err, fs.ErrNotExist) {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, assets, "index.html")
			return
		}
		files.ServeHTTP(w, r)
	})
}

// compressible names text assets; fonts and images are compressed already.
func compressible(name string) bool {
	switch path.Ext(name) {
	case ".js", ".css", ".svg":
		return true
	}
	return false
}

// gzipped compresses each asset once. Embedded assets never change while the
// daemon runs, so the cache never goes stale.
type gzipped struct {
	assets fs.FS
	mu     sync.Mutex
	files  map[string][]byte
}

func (g *gzipped) get(name string) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if data, ok := g.files[name]; ok {
		return data, nil
	}
	plain, err := fs.ReadFile(g.assets, name)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(plain); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	g.files[name] = buf.Bytes()
	return g.files[name], nil
}

type service struct {
	source Source
}

func (s service) Watch(ctx context.Context, _ *connect.Request[freelanev1.WatchRequest], stream *connect.ServerStream[freelanev1.WatchResponse]) error {
	ticker := time.NewTicker(refresh)
	defer ticker.Stop()
	for {
		// Take the channel before the snapshot so no change falls in between.
		changed := s.source.Changed()
		if err := stream.Send(&freelanev1.WatchResponse{Fleet: s.source.Snapshot()}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		case <-ticker.C:
		}
	}
}
