package hyperv

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// WindowsPowerShell runs scripts in powershell.exe, which has the Hyper-V module.
type WindowsPowerShell struct{}

func (WindowsPowerShell) Run(ctx context.Context, script string, stdout io.Writer) error {
	// Read the whole script, then run it as one: -Command - alone would run
	// stdin line by line and trip over multi-line blocks.
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
		"& ([scriptblock]::Create([Console]::In.ReadToEnd()))")
	cmd.Stdin, cmd.Stdout = strings.NewReader(script), stdout
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
