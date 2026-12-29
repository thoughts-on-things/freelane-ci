package pool

import (
	"fmt"
	"strings"

	"github.com/thoughts-on-things/freelane-ci/internal/github"
)

// ownerRefusal says why a workstation must not take a job of run, or "" when
// the run is its owner's own work: a push by them, or a pull request they
// wrote, to a private repository, started by them and re-run by no one else,
// with no code from a fork. Anything else fails closed.
func ownerRefusal(owner string, r github.Run) string {
	switch {
	case !r.Private:
		return "the repository isn't private"
	case r.Event != "push" && r.Event != "pull_request":
		return fmt.Sprintf("%s runs can carry other people's work; workstations take pushes and pull requests", r.Event)
	case r.Fork:
		return "its code comes from a fork"
	case !strings.EqualFold(r.Actor, owner):
		return fmt.Sprintf("%s started it", r.Actor)
	case !strings.EqualFold(r.TriggeringActor, owner):
		return fmt.Sprintf("%s re-ran it", r.TriggeringActor)
	case r.Event == "pull_request" && len(r.PullRequestAuthors) == 0:
		return "GitHub names no pull request for it"
	}
	for _, author := range r.PullRequestAuthors {
		if !strings.EqualFold(author, owner) {
			return fmt.Sprintf("the pull request is %s's", author)
		}
	}
	return ""
}
