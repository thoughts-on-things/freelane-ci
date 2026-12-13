package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const serviceStarts = "it starts with Windows"

var logHint = `%ProgramData%\Freelane\agent.log`

// connectManager opens the service manager, which takes an administrator.
func connectManager() (*mgr.Mgr, error) {
	m, err := mgr.Connect()
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, errors.New("the background service is a Windows service: run this from PowerShell opened with Run as administrator")
	}
	return m, err
}

func installService(dir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m, err := connectManager()
	if err != nil {
		return err
	}
	defer func() { _ = m.Disconnect() }()
	args := serviceArgs(dir, filepath.Join(dir, "agent.log"))
	s, err := m.OpenService(serviceName)
	if err == nil {
		stop(s)
		cfg, err := s.Config()
		if err != nil {
			return err
		}
		quoted := []string{syscall.EscapeArg(exe)}
		for _, arg := range args {
			quoted = append(quoted, syscall.EscapeArg(arg))
		}
		cfg.BinaryPathName = strings.Join(quoted, " ")
		if err := s.UpdateConfig(cfg); err != nil {
			return err
		}
	} else {
		s, err = m.CreateService(serviceName, exe, mgr.Config{
			DisplayName: serviceTitle, Description: "Runs your own GitHub Actions jobs for Freelane.",
			StartType: mgr.StartAutomatic, DelayedAutoStart: true,
		}, args...)
		if err != nil {
			return err
		}
	}
	defer func() { _ = s.Close() }()
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 10 * time.Second}}, 24*60*60); err != nil {
		return err
	}
	// The agent exits with an error, not a crash, when it can't go on.
	if err := s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
		return err
	}
	return s.Start()
}

// stop stops a running service and waits for it, briefly.
func stop(s *mgr.Service) {
	status, err := s.Control(svc.Stop)
	for deadline := time.Now().Add(30 * time.Second); err == nil && status.State != svc.Stopped && time.Now().Before(deadline); {
		time.Sleep(500 * time.Millisecond)
		status, err = s.Query()
	}
}

func uninstallService() error {
	m, err := connectManager()
	if err != nil {
		return err
	}
	defer func() { _ = m.Disconnect() }()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return nil // not installed
	}
	defer func() { _ = s.Close() }()
	stop(s)
	return s.Delete()
}

// runAsService serves under the service manager when it started the agent.
func runAsService(ctx context.Context, serve func(context.Context) error) error {
	if isService, err := svc.IsWindowsService(); err != nil || !isService {
		return serve(ctx)
	}
	h := &handler{ctx: ctx, serve: serve}
	if err := svc.Run(serviceName, h); err != nil {
		return fmt.Errorf("running as a service: %w", err)
	}
	return h.err
}

type handler struct {
	ctx   context.Context
	serve func(context.Context) error
	err   error
}

func (h *handler) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.serve(ctx) }()
	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case h.err = <-done:
			if h.err != nil {
				return false, 1
			}
			return false, 0
		case r := <-requests:
			switch r.Cmd {
			case svc.Interrogate:
				changes <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				cancel()
				h.err = <-done
				return false, 0
			}
		}
	}
}
