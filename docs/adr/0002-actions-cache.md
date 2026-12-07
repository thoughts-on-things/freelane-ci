# ADR 0002: Built-in Actions cache

Status: proposed · 2026-12-07

## Context

Jobs on a self-hosted pool still save and restore `actions/cache` archives
through GitHub's cloud, which is slow from a home server and capped at 10 GB per
repository. RunsOn and Blacksmith serve the cache next to their runners without
workflow changes, so that is the bar.

The actions toolkit sends cache calls to `ACTIONS_RESULTS_URL` (cache service
v2: three Twirp calls, Azure Blob uploads, plain downloads). The runner sets
that variable for every step from the job message, so a value in the
container's environment is overwritten. Whatever serves the cache must also
know which repository and branch a call comes from, as GitHub's scoping is a
security boundary: a branch must not poison its default branch's cache.

## Options

How jobs reach the cache:

| | Zero workflow changes | Cost |
| --- | --- | --- |
| Drop-in action (`my-org/cache` instead of `actions/cache`) | No; setup-* actions keep using GitHub | Every workflow changes |
| Intercept TLS to GitHub's host | Yes | A trusted CA in every runner and tool; breaks pinning; intercepts artifacts too |
| **Rename the variable the runner writes** | Yes | A one-string patch to `Runner.Worker.dll`, checked at start |
| Fork and build the runner | Yes | A fork to maintain for every release |

Where the cache runs:

| | Deploys as | Scoping | Storage |
| --- | --- | --- | --- |
| [falcondev cache server](https://github.com/falcondev-oss/github-actions-cache-server) sidecar | Another Node service and database | None per repository or branch | Disk, S3, GCS |
| **In `freelaned`** | Nothing new | Knows each runner's job from the scale set | Disk or S3-compatible |

How a call is tied to a repository and branch:

| | Trust |
| --- | --- |
| Claims in `ACTIONS_RUNTIME_TOKEN` alone | Forgeable: GitHub doesn't publish the signing keys, and the token names no repository |
| **Runner address → scale set `JobStarted` for the repository; token claims for the branch, verified with GitHub once per token** | Repository from GitHub via the scale set; branch scopes only from tokens GitHub accepts |

## Decision

- `freelaned` serves cache service v2 itself (`internal/cache`) when
  `FREELANE_CACHE_URL` is set, and gives runners `ACTIONS_RESULTS_URL`
  pointing at it.
- The runner entrypoint renames `ACTIONS_RESULTS_URL` to
  `ACTIONS_RESULTS_ORL` in `Runner.Worker.dll` (the patch falcondev documents),
  only when that variable is set, and exits if the patch didn't apply.
- Other results calls (artifacts) are forwarded to GitHub unchanged.
- Repository from the runner's address, branch scopes from the verified token,
  matching GitHub's rules: save to the job's ref; restore from its ref, then its
  base and default branch; exact key, then prefix matches, newest first.
- Archives go to a `Store`: a local directory, or any S3-compatible bucket
  through a hand-written Signature V4 client (no SDK). The index is a JSON
  document in the same store, so a bucket alone carries the cache across hosts.
- Runner containers drop `NET_RAW`, so a job can't spoof another runner's address.

## Why

- Unchanged workflows, including the setup-* actions' built-in caching.
- One binary still: no extra service, database or runtime to run.
- The scale set already tells `freelaned` which repository every runner serves,
  which a separate server can't know.

## Costs

- The runner patch depends on a string inside GitHub's binary. Runner images are
  pinned and updated by Renovate, and a failed patch stops the runner loudly.
- Artifact calls go through `freelaned`; a stopped daemon stops artifacts as
  well as the cache for running jobs.
- One `freelaned` per bucket prefix, because the index has a single writer.
- Requests from other containers (a shared BuildKit's `type=gha`) can't be
  attributed to a job and are refused.
- GitHub Enterprise Server isn't served: the toolkit uses cache service v1 there.
