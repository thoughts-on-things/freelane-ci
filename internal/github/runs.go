package github

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
)

// Run is what a workflow run says about who started it and whose code it runs.
type Run struct {
	Event           string
	Actor           string
	TriggeringActor string
	Private         bool
	// Fork is set when the run's code, or a pull request it is for, comes from
	// another repository.
	Fork bool
	// PullRequestAuthors are the authors of the pull requests the run is for.
	PullRequestAuthors []string
}

type login struct {
	Login string `json:"login"`
}

type repository struct {
	FullName string `json:"full_name"`
	Private  bool   `json:"private"`
}

// WorkflowRun reads run id of repo (owner/name) as the App's installation on
// scope, which needs the App's repository Actions and Pull requests read
// permissions.
func (a *App) WorkflowRun(ctx context.Context, scope, repo string, id int64) (Run, error) {
	tok, err := a.installationToken(ctx, scope)
	if err != nil {
		return Run{}, err
	}
	var run struct {
		Event           string      `json:"event"`
		Actor           login       `json:"actor"`
		TriggeringActor login       `json:"triggering_actor"`
		Repository      repository  `json:"repository"`
		HeadRepository  *repository `json:"head_repository"`
		PullRequests    []struct {
			Number int `json:"number"`
		} `json:"pull_requests"`
	}
	if err := a.do(ctx, http.MethodGet, "repos/"+repo+"/actions/runs/"+strconv.FormatInt(id, 10), tok, nil, &run); err != nil {
		return Run{}, fmt.Errorf("reading run %d of %s: %w", id, repo, err)
	}
	r := Run{
		Event:           run.Event,
		Actor:           run.Actor.Login,
		TriggeringActor: run.TriggeringActor.Login,
		Private:         run.Repository.Private,
		Fork:            run.HeadRepository == nil || run.HeadRepository.FullName != run.Repository.FullName,
	}
	for _, p := range run.PullRequests {
		var pull struct {
			User login `json:"user"`
			Head struct {
				Repo *repository `json:"repo"`
			} `json:"head"`
		}
		if err := a.do(ctx, http.MethodGet, "repos/"+repo+"/pulls/"+strconv.Itoa(p.Number), tok, nil, &pull); err != nil {
			return Run{}, fmt.Errorf("reading pull request %d of %s: %w", p.Number, repo, err)
		}
		r.PullRequestAuthors = append(r.PullRequestAuthors, pull.User.Login)
		if pull.Head.Repo == nil || pull.Head.Repo.FullName != run.Repository.FullName {
			r.Fork = true
		}
	}
	return r, nil
}
