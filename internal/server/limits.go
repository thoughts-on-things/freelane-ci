package server

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/limit"
)

// Limits are the rates each replica allows, documented in
// docs/security-model.md. Zero Limits let everything through.
type Limits struct {
	// SignIn: GitHub sign-in steps per client address. Each callback calls
	// GitHub with the App's client secret.
	SignIn *limit.Limiter
	// Client and User: dashboard API calls per client address, before the
	// session is read, and per signed-in user.
	Client, User *limit.Limiter
	// Capacity: the router's capacity reads per client address, before the
	// OIDC token is checked, and per repository after.
	Capacity, CapacityRepo *limit.Limiter
	// Enroll: agent enrollments and workstation logins per address, which
	// carry no credential.
	Enroll *limit.Limiter
	// DevicePoll: a waiting workstation asking whether it was approved, per address.
	DevicePoll *limit.Limiter
	// Download: agent binaries and install scripts per address.
	Download *limit.Limiter
}

func newLimits(now func() time.Time) Limits {
	return Limits{
		SignIn:       limit.New(limit.Rate{Burst: 10, Every: 6 * time.Second}, now),
		Client:       limit.New(limit.Rate{Burst: 120, Every: 200 * time.Millisecond}, now),
		User:         limit.New(limit.Rate{Burst: 60, Every: 500 * time.Millisecond}, now),
		Capacity:     limit.New(limit.Rate{Burst: 60, Every: time.Second}, now),
		CapacityRepo: limit.New(limit.Rate{Burst: 60, Every: time.Second}, now),
		Enroll:       limit.New(limit.Rate{Burst: 10, Every: 6 * time.Second}, now),
		DevicePoll:   limit.New(limit.Rate{Burst: 20, Every: 2 * time.Second}, now),
		Download:     limit.New(limit.Rate{Burst: 20, Every: 3 * time.Second}, now),
	}
}

const (
	// maxRequestBytes caps every request body. The largest are agent
	// reports, which name an agent's runners.
	maxRequestBytes = 1 << 20
	// maxConsoleMessage caps a dashboard or capacity request message, after
	// decompression; they carry a few IDs at most.
	maxConsoleMessage = 64 << 10
)

// timeouts bound how long a connection may take to send a request and
// receive its answer, so slow clients can't hold connections open.
type timeouts struct {
	ReadHeader, Read, Write, Idle time.Duration
}

var defaultTimeouts = timeouts{ReadHeader: 10 * time.Second, Read: 30 * time.Second, Write: 60 * time.Second, Idle: 2 * time.Minute}

// streams are the server streams, which stay open for hours: the
// dashboard's fleet and each agent's commands.
var streams = map[string]bool{
	freelanev1connect.FleetServiceWatchProcedure:   true,
	freelanev1connect.AgentServiceConnectProcedure: true,
}

// newHTTPServer serves h with t's timeouts. A stream's read deadline ends
// once it starts answering, as its request has been read by then, and each
// write gets t.Write, so only a stalled stream is cut.
func newHTTPServer(ctx context.Context, h http.Handler, t timeouts) *http.Server {
	return &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if streams[r.URL.Path] {
				w = &streamWriter{ResponseWriter: w, rc: http.NewResponseController(w), timeout: t.Write}
			}
			h.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: t.ReadHeader,
		ReadTimeout:       t.Read,
		WriteTimeout:      t.Write,
		IdleTimeout:       t.Idle,
		MaxHeaderBytes:    64 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
}

type streamWriter struct {
	http.ResponseWriter
	rc      *http.ResponseController
	timeout time.Duration
	started bool
}

func (w *streamWriter) extend() {
	if !w.started {
		w.started = true
		_ = w.rc.SetReadDeadline(time.Time{})
	}
	_ = w.rc.SetWriteDeadline(time.Now().Add(w.timeout))
}

func (w *streamWriter) WriteHeader(status int) {
	w.extend()
	w.ResponseWriter.WriteHeader(status)
}

func (w *streamWriter) Write(p []byte) (int, error) {
	w.extend()
	return w.ResponseWriter.Write(p)
}

func (w *streamWriter) Flush() {
	w.extend()
	_ = w.rc.Flush()
}

func (w *streamWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
