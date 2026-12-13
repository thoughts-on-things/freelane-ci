package pool

import (
	"testing"

	"github.com/thoughts-on-things/freelane-ci/internal/github"
)

func TestOwnerRefusal(t *testing.T) {
	push := github.Run{Event: "push", Actor: "octocat", TriggeringActor: "octocat", Private: true}
	pull := github.Run{Event: "pull_request", Actor: "Octocat", TriggeringActor: "octocat", Private: true, PullRequestAuthors: []string{"OctoCat"}}
	cases := map[string]struct {
		run  github.Run
		want string
	}{
		"own push":                {push, ""},
		"own pull request":        {pull, ""},
		"public":                  {github.Run{Event: "push", Actor: "octocat", TriggeringActor: "octocat"}, "the repository isn't private"},
		"someone's push":          {github.Run{Event: "push", Actor: "mona", TriggeringActor: "mona", Private: true}, "mona started it"},
		"re-run by someone else":  {github.Run{Event: "push", Actor: "octocat", TriggeringActor: "mona", Private: true}, "mona re-ran it"},
		"labeling someone's PR":   {github.Run{Event: "pull_request", Actor: "octocat", TriggeringActor: "octocat", Private: true, PullRequestAuthors: []string{"mona"}}, "the pull request is mona's"},
		"pull request with no PR": {github.Run{Event: "pull_request", Actor: "octocat", TriggeringActor: "octocat", Private: true}, "GitHub names no pull request for it"},
		"fork":                    {github.Run{Event: "pull_request", Actor: "octocat", TriggeringActor: "octocat", Private: true, Fork: true, PullRequestAuthors: []string{"octocat"}}, "its code comes from a fork"},
		"schedule":                {github.Run{Event: "schedule", Actor: "octocat", TriggeringActor: "octocat", Private: true}, "schedule runs can carry other people's work; workstations take pushes and pull requests"},
		"workflow_dispatch":       {github.Run{Event: "workflow_dispatch", Actor: "octocat", TriggeringActor: "octocat", Private: true}, "workflow_dispatch runs can carry other people's work; workstations take pushes and pull requests"},
		"pull_request_target":     {github.Run{Event: "pull_request_target", Actor: "octocat", TriggeringActor: "octocat", Private: true}, "pull_request_target runs can carry other people's work; workstations take pushes and pull requests"},
		"no run details":          {github.Run{}, "the repository isn't private"},
	}
	for name, c := range cases {
		if got := ownerRefusal("octocat", c.run); got != c.want {
			t.Errorf("%s: refusal = %q, want %q", name, got, c.want)
		}
	}
}
