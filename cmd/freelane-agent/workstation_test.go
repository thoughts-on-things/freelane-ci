package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/thoughts-on-things/freelane-ci/internal/agent"
	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/presence"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
)

func TestServerURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://ci.example.com/":  "https://ci.example.com",
		"ci.example.com":           "https://ci.example.com",
		"http://localhost:8080":    "http://localhost:8080",
		"http://ci.example.com":    "",
		"https://ci.example.com/x": "",
		"ftp://ci.example.com":     "",
	} {
		got, err := serverURL(raw)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("serverURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
}

func TestDockerHosts(t *testing.T) {
	mac := dockerHosts("darwin", "/Users/octo", "")
	if mac[0] != "unix:///Users/octo/.orbstack/run/docker.sock" || mac[len(mac)-1] != "unix:///var/run/docker.sock" {
		t.Errorf("macOS hosts %v", mac)
	}
	if got := dockerHosts("windows", `C:\Users\octo`, ""); !slices.Equal(got, []string{"npipe:////./pipe/docker_engine"}) {
		t.Errorf("Windows hosts %v", got)
	}
	if got := dockerHosts("linux", "/home/octo", "/run/user/1000"); !slices.Equal(got, []string{"unix:///var/run/docker.sock", "unix:///run/user/1000/docker.sock"}) {
		t.Errorf("Linux hosts %v", got)
	}
	if _, ok := findDocker(t.Context(), []string{"unix://" + filepath.Join(t.TempDir(), "none.sock")}); ok {
		t.Error("found Docker at a missing socket")
	}
}

func TestWorkstationSettings(t *testing.T) {
	dir := t.TempDir()
	w := newWorkstation("https://ci.example.com")
	w.Linux = &linuxGuests{DockerHost: "unix:///var/run/docker.sock", Slots: 2}
	w.MacOS = &macGuests{Image: defaultMacImage, Slots: 1} // not checked yet: no version
	w.Windows = &windowsGuests{Version: "2025", Slots: 1, Password: "secret"}
	if err := w.save(dir); err != nil {
		t.Fatal(err)
	}
	got, err := loadWorkstation(dir)
	if err != nil || got.Windows.Password != "secret" || got.IdleMinutes != 10 || !got.RunWhileInUse || got.RunOnBattery {
		t.Fatalf("loaded %+v, %v", got, err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(filepath.Join(dir, configFile)); info.Mode().Perm() != 0o600 {
			t.Fatalf("settings are %v, want readable only by their owner", info.Mode().Perm())
		}
	}
	var offered []string
	for _, p := range got.platforms() {
		offered = append(offered, p.Os+p.OsVersion)
	}
	if !slices.Equal(offered, []string{"linux", "windows2025"}) || got.slots() != 3 {
		t.Fatalf("offers %v with %d slots", offered, got.slots())
	}
	if _, _, err := connected(t.TempDir()); err == nil || !strings.Contains(err.Error(), "freelane-agent up") {
		t.Fatalf("not set up: %v", err)
	}
}

func TestServiceFiles(t *testing.T) {
	args := serviceArgs("/Users/o&o/Library/Application Support/Freelane", "/tmp/agent.log")
	plist := launchdPlist("/usr/local/bin/freelane-agent", args)
	for _, want := range []string{
		"<string>/usr/local/bin/freelane-agent</string>",
		"<string>run</string>",
		"<string>/Users/o&amp;o/Library/Application Support/Freelane</string>",
		"<string>--log</string>",
		"<key>Label</key><string>dev.freelane.agent</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist lacks %q:\n%s", want, plist)
		}
	}
	unit := systemdUnit("/home/octo/.local/bin/freelane-agent", serviceArgs(`/home/octo/my "ci" 100%`, ""))
	if !strings.Contains(unit, `ExecStart="/home/octo/.local/bin/freelane-agent" "run" "--dir" "/home/octo/my \"ci\" 100%%"`+"\n") {
		t.Errorf("unit:\n%s", unit)
	}
}

func TestPrintStatus(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	w := newWorkstation("https://ci.example.com")
	w.MacOS = &macGuests{Version: "26", Slots: 1}
	base := &freelanev1.GetSelfResponse{Name: "octobook", Owner: "octocat", Online: true, Pools: []string{"octocat-macos26-arm64"}}
	cases := map[string]struct {
		edit func(*freelanev1.GetSelfResponse)
		want string
	}{
		"ready":      {func(*freelanev1.GetSelfResponse) {}, "Takes jobs now."},
		"offline":    {func(s *freelanev1.GetSelfResponse) { s.Online = false }, "Offline"},
		"on battery": {func(s *freelanev1.GetSelfResponse) { s.Away = freelanev1.Away_AWAY_ON_BATTERY }, "on battery. Plug in"},
		"paused":     {func(s *freelanev1.GetSelfResponse) { s.PausedUntil = timestamppb.New(now.Add(time.Hour)) }, "Paused until"},
		"paused until resumed": {func(s *freelanev1.GetSelfResponse) {
			s.PausedUntil = timestamppb.New(now.Add(pauseIndefinitely))
		}, "Paused until you run freelane-agent resume"},
	}
	for name, c := range cases {
		self := proto.CloneOf(base)
		c.edit(self)
		out := statusText(w, self, presence.State{}, now)
		if !strings.Contains(out, c.want) || !strings.Contains(out, "runs-on: octocat-macos26-arm64") ||
			!strings.Contains(out, "macOS 26 VMs, one at a time") {
			t.Errorf("%s:\n%s\nwant %q", name, out, c.want)
		}
	}
}

// fakeLogin approves the device on its second poll.
type fakeLogin struct {
	freelanev1connect.UnimplementedAgentServiceHandler
	mu    sync.Mutex
	polls int
}

func (f *fakeLogin) StartDeviceLogin(_ context.Context, req *connect.Request[freelanev1.StartDeviceLoginRequest]) (*connect.Response[freelanev1.StartDeviceLoginResponse], error) {
	if req.Msg.Os != runtime.GOOS || req.Msg.Arch != runtime.GOARCH || req.Msg.Host == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, nil)
	}
	return connect.NewResponse(&freelanev1.StartDeviceLoginResponse{
		DeviceCode: "fldevice_x", UserCode: "BCDF-GHJK", VerifyUrl: "https://ci.example.com/device", PollEvery: durationpb.New(time.Millisecond),
	}), nil
}

func (f *fakeLogin) FinishDeviceLogin(_ context.Context, req *connect.Request[freelanev1.FinishDeviceLoginRequest]) (*connect.Response[freelanev1.FinishDeviceLoginResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.polls++
	if f.polls < 2 {
		return connect.NewResponse(&freelanev1.FinishDeviceLoginResponse{Pending: true}), nil
	}
	return connect.NewResponse(&freelanev1.FinishDeviceLoginResponse{AgentId: "a1", Name: "octobook", Credential: "flagent_x", Owner: "octocat"}), nil
}

func TestDeviceLogin(t *testing.T) {
	browse = func(string) error { return nil }
	t.Cleanup(func() { browse = openBrowser })
	path, handler := freelanev1connect.NewAgentServiceHandler(&fakeLogin{})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	id, owner, err := deviceLogin(t.Context(), freelanev1connect.NewAgentServiceClient(server.Client(), server.URL))
	if err != nil || owner != "octocat" || id.AgentID != "a1" || id.Credential != "flagent_x" {
		t.Fatalf("login = %+v, %q, %v", id, owner, err)
	}
}

func TestHostName(t *testing.T) {
	cases := map[string]string{
		"octobook.local":        "octobook.local",
		"Mona's MacBook Pro":    "Monas-MacBook-Pro",
		"DESKTOP_42":            "DESKTOP-42",
		"..héllo":               "hllo",
		"":                      "computer",
		strings.Repeat("a", 80): strings.Repeat("a", 63),
	}
	for name, want := range cases {
		got := hostName(name)
		if got != want || !protocol.Host.MatchString(got) {
			t.Errorf("hostName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestPrivateDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Freelane")
	if err := privateDir(dir); err != nil {
		t.Fatal(err)
	}
	// Running up again keeps it private.
	if err := privateDir(dir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("stat = %v, %v", info, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("mode = %v, want 0700", info.Mode().Perm())
	}
}

// fakeSelf knows only the credential flagent_kept.
type fakeSelf struct {
	freelanev1connect.UnimplementedAgentServiceHandler
}

func (fakeSelf) GetSelf(_ context.Context, req *connect.Request[freelanev1.GetSelfRequest]) (*connect.Response[freelanev1.GetSelfResponse], error) {
	if req.Header().Get("Authorization") != "Bearer flagent_kept" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("unknown or revoked agent credential"))
	}
	return connect.NewResponse(&freelanev1.GetSelfResponse{}), nil
}

func TestRemoved(t *testing.T) {
	path, handler := freelanev1connect.NewAgentServiceHandler(fakeSelf{})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	if removed(t.Context(), agent.NewClient(server.Client(), server.URL, "flagent_kept")) {
		t.Error("a known credential counts as removed")
	}
	if !removed(t.Context(), agent.NewClient(server.Client(), server.URL, "flagent_gone")) {
		t.Error("a revoked credential doesn't count as removed")
	}
}
