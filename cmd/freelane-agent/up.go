package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"

	"github.com/thoughts-on-things/freelane-ci/internal/agent"
	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/docker"
	"github.com/thoughts-on-things/freelane-ci/internal/tart"
)

// defaultMacImage is the macOS guest image `up` pulls: Cirrus Labs' with
// Xcode and the Tart guest agent, which the engine needs.
const defaultMacImage = "ghcr.io/cirruslabs/macos-tahoe-xcode:latest"

// up connects this computer, sets up its guests and starts the service. It
// is safe to run again: it keeps what is set up and refreshes the rest.
func up(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("up", flag.ContinueOnError)
	linuxSlots := flags.Int("linux-slots", 0, "Linux jobs at once (default 2, or 1 on small machines)")
	macSlots := flags.Int("macos-slots", 0, "macOS jobs at once, 1 or 2 (default 1)")
	windowsSlots := flags.Int("windows-slots", 0, "Windows jobs at once (default 1)")
	macImage := flags.String("macos-image", "", "Tart image macOS jobs run in (default "+defaultMacImage+")")
	onBattery := flags.Bool("run-on-battery", false, "take jobs on battery too")
	whileInUse := flags.Bool("run-while-in-use", true, "take jobs while you use the computer (macOS can tell)")
	idle := flags.Int("idle-minutes", 0, "with -run-while-in-use=false, minutes without input before jobs run (default 10)")
	noService := flags.Bool("no-service", false, "don't install the background service; serve with freelane-agent run")
	if err := flags.Parse(args); err != nil {
		return errUsage
	}
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })

	dir, err := dataDir()
	if err != nil {
		return err
	}
	if err := privateDir(dir); err != nil {
		return err
	}
	w, err := loadWorkstation(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if flags.NArg() != 1 {
			return errors.New("give the address shown under Add machine, This computer, in your Freelane dashboard: freelane-agent up https://agents.example.com")
		}
		w = newWorkstation("")
	case err != nil:
		return err
	}
	if flags.NArg() > 1 {
		return errUsage
	}
	if flags.NArg() == 1 {
		server, err := serverURL(flags.Arg(0))
		if err != nil {
			return err
		}
		if w.Server != "" && w.Server != server {
			return fmt.Errorf("this computer is %s's workstation at %s; run freelane-agent uninstall first to move it", w.Owner, w.Server)
		}
		w.Server = server
	}
	if set["run-on-battery"] {
		w.RunOnBattery = *onBattery
	}
	if set["run-while-in-use"] {
		w.RunWhileInUse = *whileInUse
	}
	if set["idle-minutes"] {
		w.IdleMinutes = *idle
	}

	client := &http.Client{}
	id, err := agent.LoadIdentity(dir)
	if err == nil && removed(ctx, agent.NewClient(client, w.Server, id.Credential)) {
		fmt.Println("This computer was removed from Freelane, so it connects again.")
		err = fs.ErrNotExist
	}
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Printf("Connecting this computer to %s\n\n", w.Server)
		if id, w.Owner, err = deviceLogin(ctx, freelanev1connect.NewAgentServiceClient(client, w.Server)); err != nil {
			return err
		}
		if err := agent.SaveIdentity(dir, id); err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	if err := w.save(dir); err != nil {
		return err
	}

	fmt.Println("\nSetting up what this computer can run")
	w.Linux = setUpLinux(ctx, w.Linux, *linuxSlots)
	if w.MacOS, err = setUpMac(ctx, w.MacOS, dir, *macImage, *macSlots); err != nil {
		return err
	}
	if *windowsSlots > 0 {
		if w.Windows == nil {
			return errors.New("-windows-slots needs a Windows image: run freelane-agent image import first")
		}
		w.Windows.Slots = *windowsSlots
	}
	describeWindows(w.Windows)
	if len(w.platforms()) == 0 {
		return errors.New("nothing to run jobs in yet: set up one of the above, then run freelane-agent up again")
	}
	if err := w.save(dir); err != nil {
		return err
	}
	if _, err := w.engines(ctx, dir, id.AgentID, client); err != nil {
		return err
	}
	if w.MacOS != nil || w.Windows != nil {
		fmt.Println("  ✓ GitHub Actions runner for VMs downloaded and verified")
	}

	if *noService {
		fmt.Println("\nSet up. Serve jobs with: freelane-agent run")
		return nil
	}
	if err := installService(dir); err != nil {
		return fmt.Errorf("installing the background service: %w", err)
	}
	fmt.Printf("\n✓ Installed the background service; %s.\n", serviceStarts)
	return waitOnline(ctx, agent.NewClient(client, w.Server, id.Credential))
}

// serverURL checks a control plane address the way the agent dials it.
func serverURL(raw string) (string, error) {
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(strings.TrimSuffix(raw, "/"))
	if err != nil || u.Host == "" || u.Path != "" || !secure(u) {
		return "", fmt.Errorf("%q isn't your Freelane's https address, such as https://ci.example.com", raw)
	}
	return u.String(), nil
}

// removed reports whether the control plane no longer knows this computer's
// credential, as after someone removed it on Machines.
func removed(ctx context.Context, client freelanev1connect.AgentServiceClient) bool {
	_, err := client.GetSelf(ctx, connect.NewRequest(&freelanev1.GetSelfRequest{}))
	return connect.CodeOf(err) == connect.CodeUnauthenticated
}

// hostName turns a computer's name into one the control plane accepts, such as
// "Mona's MacBook" into "Monas-MacBook".
func hostName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == ' ' || r == '_':
			b.WriteByte('-')
		case r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-'):
			b.WriteRune(r)
		}
	}
	host := strings.TrimLeft(b.String(), ".-")
	if len(host) > 63 {
		host = host[:63]
	}
	return cmp.Or(host, "computer")
}

// deviceLogin asks the owner to approve this computer in the dashboard.
func deviceLogin(ctx context.Context, client freelanev1connect.AgentServiceClient) (agent.Identity, string, error) {
	name, _ := os.Hostname()
	start, err := client.StartDeviceLogin(ctx, connect.NewRequest(&freelanev1.StartDeviceLoginRequest{Host: hostName(name), Os: runtime.GOOS, Arch: runtime.GOARCH}))
	if err != nil {
		return agent.Identity{}, "", fmt.Errorf("starting to connect: %w", err)
	}
	m := start.Msg
	fmt.Printf("  Open %s\n  and enter the code %s\n", m.VerifyUrl, m.UserCode)
	if browse(m.VerifyUrl) == nil {
		fmt.Println("  (Opened it in your browser.)")
	}
	fmt.Print("\n  Waiting for you to approve it…")
	every := max(m.PollEvery.AsDuration(), time.Second)
	for {
		select {
		case <-ctx.Done():
			fmt.Println()
			return agent.Identity{}, "", ctx.Err()
		case <-time.After(every):
		}
		done, err := client.FinishDeviceLogin(ctx, connect.NewRequest(&freelanev1.FinishDeviceLoginRequest{DeviceCode: m.DeviceCode}))
		if err != nil {
			fmt.Println()
			return agent.Identity{}, "", fmt.Errorf("connecting: %w", err)
		}
		if !done.Msg.Pending {
			fmt.Printf(" approved.\n\n✓ Connected as %s's workstation %q.\n", done.Msg.Owner, done.Msg.Name)
			return agent.Identity{AgentID: done.Msg.AgentId, Name: done.Msg.Name, Credential: done.Msg.Credential}, done.Msg.Owner, nil
		}
	}
}

// browse opens a page in the user's browser; tests replace it.
var browse = openBrowser

func openBrowser(target string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", target).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no desktop")
	}
	return exec.Command("xdg-open", target).Start()
}

// dockerHosts are where Docker Desktop, OrbStack, Colima and Docker Engine
// listen, most specific first.
func dockerHosts(goos, home, runtimeDir string) []string {
	switch goos {
	case "windows":
		return []string{"npipe:////./pipe/docker_engine"}
	case "darwin":
		return []string{
			"unix://" + home + "/.orbstack/run/docker.sock",
			"unix://" + home + "/.docker/run/docker.sock",
			"unix://" + home + "/.colima/default/docker.sock",
			"unix:///var/run/docker.sock",
		}
	}
	hosts := []string{"unix:///var/run/docker.sock"}
	if runtimeDir != "" {
		hosts = append(hosts, "unix://"+runtimeDir+"/docker.sock")
	}
	return hosts
}

// findDocker returns the first Docker host that answers.
func findDocker(ctx context.Context, candidates []string) (string, bool) {
	for _, host := range candidates {
		client, err := docker.Client(host)
		if err != nil {
			continue
		}
		ping, cancel := context.WithTimeout(ctx, 3*time.Second)
		err = docker.New(client, "http://docker", docker.Config{}).Ping(ping)
		cancel()
		if err == nil {
			return host, true
		}
	}
	return "", false
}

func setUpLinux(ctx context.Context, g *linuxGuests, slots int) *linuxGuests {
	home, _ := os.UserHomeDir()
	candidates := dockerHosts(runtime.GOOS, home, os.Getenv("XDG_RUNTIME_DIR"))
	if host := os.Getenv("DOCKER_HOST"); host != "" {
		candidates = []string{host}
	}
	host, ok := findDocker(ctx, candidates)
	if !ok {
		fmt.Println("  – Linux jobs need Docker: install Docker Desktop, OrbStack or Colima, start it, and run up again")
		return nil
	}
	if g == nil {
		g = &linuxGuests{Slots: min(2, max(1, runtime.NumCPU()/4))}
	}
	g.DockerHost = host
	if slots > 0 {
		g.Slots = slots
	}
	fmt.Printf("  ✓ Linux jobs in containers, %s at a time, with Docker at %s\n", plural(g.Slots), host)
	return g
}

func setUpMac(ctx context.Context, g *macGuests, dir, image string, slots int) (*macGuests, error) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		if runtime.GOOS == "darwin" {
			fmt.Println("  – macOS jobs need an Apple silicon Mac")
		}
		return nil, nil
	}
	path, err := exec.LookPath("tart")
	if err != nil {
		path = "/opt/homebrew/bin/tart"
		if _, statErr := os.Stat(path); statErr != nil {
			fmt.Println("  – macOS jobs need Tart: brew install cirruslabs/cli/tart, then run up again")
			return nil, nil
		}
	}
	if g == nil {
		g = &macGuests{Image: defaultMacImage, Slots: 1}
	}
	if slots > 0 {
		// macOS allows two VMs at once on a Mac.
		g.Slots = min(slots, 2)
	}
	g.Tart = path
	if image != "" && image != g.Image {
		g.Image, g.Version = image, ""
	}
	cli := tart.CLI{Path: path}
	fmt.Printf("  … pulling %s (Xcode images are large; this happens once)\n", g.Image)
	if err := cli.Run(ctx, nil, os.Stdout, "pull", g.Image); err != nil {
		return nil, fmt.Errorf("pulling %s: %w", g.Image, err)
	}
	if g.Version == "" {
		fmt.Println("  … booting it once to check it")
		version, err := tart.New(cli, tart.Config{Image: g.Image, Work: filepath.Join(dir, "jobs")}).Probe(ctx)
		if err != nil {
			return nil, fmt.Errorf("checking %s: %w", g.Image, err)
		}
		g.Version = version
	}
	fmt.Printf("  ✓ macOS %s jobs in fresh VMs, %s at a time\n", g.Version, plural(g.Slots))
	return g, nil
}

func describeWindows(g *windowsGuests) {
	switch {
	case g != nil:
		fmt.Printf("  ✓ Windows %s jobs in fresh Hyper-V VMs, %s at a time\n", g.Version, plural(g.Slots))
	case runtime.GOOS == "windows":
		fmt.Println("  – Windows jobs: make a Windows VM in Hyper-V, then run freelane-agent image import <its .vhdx>")
	}
}

func plural(n int) string {
	if n == 1 {
		return "one"
	}
	return fmt.Sprint(n)
}

// waitOnline waits for the service to connect, then shows the labels.
func waitOnline(ctx context.Context, client freelanev1connect.AgentServiceClient) error {
	fmt.Print("  Waiting for it to come online…")
	deadline := time.Now().Add(90 * time.Second)
	for {
		self, err := client.GetSelf(ctx, connect.NewRequest(&freelanev1.GetSelfRequest{}))
		if err == nil && self.Msg.Online {
			fmt.Println(" online.")
			fmt.Print(labelsText(self.Msg.Pools))
			fmt.Println("\nPause it any time with freelane-agent pause, and check on it with freelane-agent status.")
			return nil
		}
		if connect.CodeOf(err) == connect.CodeUnauthenticated {
			fmt.Println()
			return err
		}
		if time.Now().After(deadline) {
			fmt.Println()
			return fmt.Errorf("it didn't come online within 90s; see %s", logHint)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func labelsText(pools []string) string {
	out := &strings.Builder{}
	fmt.Fprintln(out, "\nYour jobs run here when they target one of these labels:")
	for _, p := range pools {
		fmt.Fprintf(out, "  runs-on: %s\n", p)
	}
	fmt.Fprintln(out, "With a workstations provider in freelane.yml, the router sends your jobs here once free minutes run out.")
	return out.String()
}
