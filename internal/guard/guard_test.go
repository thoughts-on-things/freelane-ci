package guard

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Each hook runs in its shell with the variables the runner gives jobs.
func TestHooks(t *testing.T) {
	cases := []struct {
		name, event, actor, triggering string
		ok                             bool
	}{
		{"the owner's push", "push", "octocat", "octocat", true},
		{"the owner's pull request", "pull_request", "octocat", "octocat", true},
		{"any case", "push", "OctoCat", "octocat", true},
		{"someone else", "push", "mallory", "mallory", false},
		{"a re-run by someone else", "push", "octocat", "mallory", false},
		{"no triggering actor", "push", "octocat", "", false},
		{"no actor", "push", "", "octocat", false},
		{"a prefix of the owner", "push", "octo", "octo", false},
		{"a schedule", "schedule", "octocat", "octocat", false},
		{"a workflow_run", "workflow_run", "octocat", "octocat", false},
		{"pull_request_target", "pull_request_target", "octocat", "octocat", false},
		{"an event in another case", "Push", "octocat", "octocat", false},
		{"no event", "", "octocat", "octocat", false},
	}
	shells := map[string][]string{"linux": {"sh"}, "windows": {"pwsh", "-NoProfile", "-NonInteractive", "-File"}}
	for guest, shell := range shells {
		if _, err := exec.LookPath(shell[0]); err != nil {
			t.Logf("skipping the %s hook: no %s", guest, shell[0])
			continue
		}
		name, body, err := Hook(guest, "octocat")
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, body, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, c := range cases {
			cmd := exec.Command(shell[0], append(shell[1:], path)...)
			cmd.Env = append(os.Environ(), "GITHUB_EVENT_NAME="+c.event, "GITHUB_ACTOR="+c.actor, "GITHUB_TRIGGERING_ACTOR="+c.triggering)
			out, err := cmd.CombinedOutput()
			if (err == nil) != c.ok {
				t.Errorf("%s hook, %s: err %v, want ok %v: %s", guest, c.name, err, c.ok, out)
			}
			if !c.ok && !strings.Contains(string(out), "::error::This runner is octocat's workstation") {
				t.Errorf("%s hook, %s: output %q lacks the reason", guest, c.name, out)
			}
		}
	}
}

func TestHookRefusesBadOwners(t *testing.T) {
	for _, owner := range []string{"", "o'brien", "a b", "-x", "alice@example.com"} {
		if _, _, err := Hook("linux", owner); err == nil {
			t.Errorf("Hook accepted owner %q", owner)
		}
	}
}
