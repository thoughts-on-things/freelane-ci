package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/term"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/thoughts-on-things/freelane-ci/internal/agent"
	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/hyperv"
	"github.com/thoughts-on-things/freelane-ci/internal/presence"
	"github.com/thoughts-on-things/freelane-ci/internal/runnerkit"
)

// pauseIndefinitely is how far ahead a pause without a duration lasts:
// until the owner resumes, in practice.
const pauseIndefinitely = 100 * 365 * 24 * time.Hour

func pause(ctx context.Context, args []string) error {
	if len(args) > 1 {
		return errUsage
	}
	length := pauseIndefinitely
	if len(args) == 1 {
		d, err := time.ParseDuration(args[0])
		if err != nil || d <= 0 {
			return fmt.Errorf("pause for a length of time such as 30m or 2h, got %q", args[0])
		}
		length = d
	}
	until := time.Now().Add(length)
	if err := setPause(ctx, timestamppb.New(until)); err != nil {
		return err
	}
	if length == pauseIndefinitely {
		fmt.Println("Paused: this computer takes no new jobs until you run freelane-agent resume. Running jobs finish.")
	} else {
		fmt.Printf("Paused until %s. Running jobs finish.\n", until.Format("Mon 15:04"))
	}
	return nil
}

func resume(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return errUsage
	}
	if err := setPause(ctx, nil); err != nil {
		return err
	}
	fmt.Println("Resumed: this computer takes jobs again.")
	return nil
}

func setPause(ctx context.Context, until *timestamppb.Timestamp) error {
	dir, err := dataDir()
	if err != nil {
		return err
	}
	w, id, err := connected(dir)
	if err != nil {
		return err
	}
	_, err = agent.NewClient(&http.Client{}, w.Server, id.Credential).SetPause(ctx, connect.NewRequest(&freelanev1.SetPauseRequest{Until: until}))
	return err
}

func status(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return errUsage
	}
	dir, err := dataDir()
	if err != nil {
		return err
	}
	w, id, err := connected(dir)
	if err != nil {
		return err
	}
	self, err := agent.NewClient(&http.Client{}, w.Server, id.Credential).GetSelf(ctx, connect.NewRequest(&freelanev1.GetSelfRequest{}))
	if err != nil {
		return fmt.Errorf("asking %s: %w", w.Server, err)
	}
	fmt.Print(statusText(w, self.Msg, presence.Read(ctx), time.Now()))
	return nil
}

// statusText says whether the workstation takes jobs now, why not, and what
// it runs.
func statusText(w workstation, self *freelanev1.GetSelfResponse, here presence.State, now time.Time) string {
	out := &strings.Builder{}
	fmt.Fprintf(out, "%s's workstation %q at %s\n\n", self.Owner, self.Name, w.Server)
	paused := self.PausedUntil.AsTime()
	switch {
	case !self.Online:
		fmt.Fprintf(out, "  Offline: the background service isn't connected. See %s\n", logHint)
	case self.PausedUntil != nil && paused.Sub(now) > 365*24*time.Hour:
		fmt.Fprintln(out, "  Paused until you run freelane-agent resume.")
	case self.PausedUntil != nil:
		fmt.Fprintf(out, "  Paused until %s; freelane-agent resume ends it now.\n", paused.Local().Format("Mon 15:04"))
	case self.Away == freelanev1.Away_AWAY_ON_BATTERY:
		fmt.Fprintln(out, "  Waiting: on battery. Plug in, or allow it with freelane-agent up -run-on-battery.")
	case self.Away == freelanev1.Away_AWAY_IN_USE:
		fmt.Fprintf(out, "  Waiting: you're using it. Jobs start after %d minutes without input.\n", w.IdleMinutes)
	default:
		fmt.Fprintln(out, "  Takes jobs now.")
	}
	fmt.Fprintln(out, "\n  Runs:")
	if w.Linux != nil {
		fmt.Fprintf(out, "    Linux containers, %s at a time\n", plural(w.Linux.Slots))
	}
	if w.MacOS != nil && w.MacOS.Version != "" {
		fmt.Fprintf(out, "    macOS %s VMs, %s at a time\n", w.MacOS.Version, plural(w.MacOS.Slots))
	}
	if w.Windows != nil {
		fmt.Fprintf(out, "    Windows %s VMs, %s at a time\n", w.Windows.Version, plural(w.Windows.Slots))
	}
	battery := "not on battery"
	if w.RunOnBattery {
		battery = "on battery too"
	}
	use := "while you use it"
	if !w.RunWhileInUse {
		use = fmt.Sprintf("after %d minutes without input", w.IdleMinutes)
	}
	fmt.Fprintf(out, "  Takes jobs %s, %s.\n", use, battery)
	if here.OnBattery && !w.RunOnBattery && self.Online && self.Away != freelanev1.Away_AWAY_ON_BATTERY {
		fmt.Fprintln(out, "  (It just went on battery; it stops taking jobs at its next report.)")
	}
	out.WriteString(labelsText(self.Pools))
	return out.String()
}

func uninstall(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return errUsage
	}
	dir, err := dataDir()
	if err != nil {
		return err
	}
	w, _ := loadWorkstation(dir)
	if err := uninstallService(); err != nil {
		return fmt.Errorf("removing the background service: %w", err)
	}
	if id, err := agent.LoadIdentity(dir); err == nil {
		if err := w.removeGuests(ctx, dir, id.AgentID); err != nil {
			fmt.Printf("Couldn't remove every job still running: %v\nRemove containers and VMs named freelane-… yourself.\n", err)
		}
	}
	for _, name := range []string{agent.IdentityFile, configFile, "jobs", "runner"} {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	fmt.Println("Stopped and disconnected this computer.")
	if _, err := os.Stat(baseImage(dir)); err == nil {
		fmt.Printf("The Windows image stays at %s; delete it if you don't need it.\n", baseImage(dir))
	}
	if w.Server != "" {
		fmt.Printf("Freelane lists it until you revoke it on the Machines page of %s.\n", w.Server)
	}
	return nil
}

// runCommand serves jobs in the foreground, as the background service does.
func runCommand(ctx context.Context, args []string, logger *slog.Logger) error {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	dirFlag := flags.String("dir", "", "the workstation's data directory")
	logFile := flags.String("log", "", "write logs to this file instead of stderr")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return errUsage
	}
	dir := *dirFlag
	if dir == "" {
		var err error
		if dir, err = dataDir(); err != nil {
			return err
		}
	}
	if *logFile != "" {
		f, err := openLog(*logFile)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		logger = slog.New(slog.NewTextHandler(f, nil))
	}
	return runAsService(ctx, func(ctx context.Context) error { return serveWorkstation(ctx, dir, logger) })
}

// maxLog is how large the log grows before a restart starts it afresh.
const maxLog = 20 << 20

func openLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Stat(path); err == nil && info.Size() > maxLog {
		flags |= os.O_TRUNC
	}
	return os.OpenFile(path, flags, 0o600)
}

// importImage makes a Hyper-V disk the Windows guest image.
func importImage(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("image import", flag.ContinueOnError)
	user := flags.String("user", "", "an administrator account in the image, which jobs run as")
	slots := flags.Int("slots", 1, "Windows jobs at once")
	cpus := flags.Int("cpus", 4, "CPUs per VM")
	memory := flags.Int("memory-mb", 8192, "memory per VM, in MB")
	vswitch := flags.String("switch", "Default Switch", "the Hyper-V switch VMs reach the internet through")
	if err := flags.Parse(args); err != nil || flags.NArg() != 1 || *user == "" {
		return errors.New("usage: freelane-agent image import <disk.vhdx> -user <admin account in it>")
	}
	if runtime.GOOS != "windows" {
		return errors.New("windows jobs run in Hyper-V, so import the image on Windows")
	}
	source := flags.Arg(0)
	if !strings.EqualFold(filepath.Ext(source), ".vhdx") {
		return fmt.Errorf("%s isn't a .vhdx disk; shut the VM down and give its disk", source)
	}
	password, err := guestPassword(*user)
	if err != nil {
		return err
	}
	dir, err := dataDir()
	if err != nil {
		return err
	}
	if err := privateDir(dir); err != nil {
		return err
	}
	w, err := loadWorkstation(dir)
	if err != nil {
		w = newWorkstation("")
	}
	fmt.Println("Copying the disk; jobs only ever read the copy…")
	if err := copyImage(source, baseImage(dir)); err != nil {
		return err
	}
	kit, err := runnerkit.Fetch(ctx, &http.Client{}, runnerkit.DefaultSource, filepath.Join(dir, "runner"), "windows/"+runtime.GOARCH)
	if err != nil {
		return err
	}
	g := windowsGuests{User: *user, Password: password, Switch: *vswitch, Slots: *slots, CPUs: *cpus, MemoryMB: *memory}
	fmt.Println("Booting it once to check the account signs in…")
	version, err := hyperv.New(hyperv.WindowsPowerShell{}, g.config(dir, kit)).Probe(ctx)
	if err != nil {
		return fmt.Errorf("checking the image (is this account in the Hyper-V Administrators group?): %w", err)
	}
	g.Version = version
	w.Windows = &g
	if err := w.save(dir); err != nil {
		return err
	}
	fmt.Printf("✓ Windows %s jobs will run in fresh VMs from this image.\n", version)
	if w.Server == "" {
		fmt.Println("Next: freelane-agent up <your Freelane URL>")
		return nil
	}
	fmt.Println("Restarting the background service to pick it up…")
	return installService(dir)
}

func guestPassword(user string) (string, error) {
	if p := os.Getenv("FREELANE_GUEST_PASSWORD"); p != "" {
		return p, nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New("set FREELANE_GUEST_PASSWORD to the guest account's password")
	}
	fmt.Printf("Password of %s in the image (stored readable only by you): ", user)
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil || len(password) == 0 {
		return "", errors.New("no password given")
	}
	return string(password), nil
}

// copyImage copies the disk and makes the copy read-only, so no job's
// differencing disk can be broken by a change to its parent.
func copyImage(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	_ = os.Chmod(target, 0o600) // a previous import is read-only
	tmp := target + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Close()); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("copying %s: %w", source, err)
	}
	if err := os.Rename(tmp, target); err != nil {
		return err
	}
	return os.Chmod(target, 0o400)
}
