// Package guard writes the job-started hook that keeps a workstation to its
// owner's jobs. The router only sends the owner's jobs there, but anyone who
// can edit a workflow can name the label, so the runner checks every job too.
package guard

import (
	"bytes"
	"embed"
	"fmt"
	"text/template"

	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
)

// HookVariable is the runner setting that names the hook to run before each job.
const HookVariable = "ACTIONS_RUNNER_HOOK_JOB_STARTED"

//go:embed owner-check.sh owner-check.ps1
var files embed.FS

var hooks = template.Must(template.ParseFS(files, "owner-check.*"))

// Hook returns the hook's file name and body for a guest OS, failing every
// job that owner didn't both start and trigger.
func Hook(guest, owner string) (string, []byte, error) {
	if !protocol.Login.MatchString(owner) {
		return "", nil, fmt.Errorf("%q is not a GitHub login", owner)
	}
	name := "owner-check.sh"
	if guest == "windows" {
		name = "owner-check.ps1"
	}
	var out bytes.Buffer
	if err := hooks.ExecuteTemplate(&out, name, owner); err != nil {
		return "", nil, fmt.Errorf("writing the owner hook: %w", err)
	}
	return name, out.Bytes(), nil
}
