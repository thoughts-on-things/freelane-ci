# Security Model

Freelane changes where jobs execute. That can affect code, secrets, artifacts,
network access, and logs.

## Current Design

- The action reads repository config and completed Actions job metadata.
- The action emits a `runs-on` value.
- The routed job runs on the selected provider.
- No provider credentials are required for the first router implementation.

## User Responsibilities

- Install third-party runner apps only for repositories they should access.
- Scope secrets carefully.
- Use GitHub environments for sensitive deploy credentials.
- Review provider terms, data location, and isolation guarantees.
- Prefer pinned runner labels for sensitive workloads.
- Give the router token Actions read permission only. Generated workflows pass
  the scoped `${{ github.token }}` and do not require a stored secret.

## Self-Hosted Runners

Self-hosted runners run untrusted code from whoever can trigger a workflow.
Freelane adds two guards on top of GitHub's own runner group settings:

- It never routes a public repository's jobs to a `self_hosted` provider unless
  the provider sets `allow_public: true`. Visibility comes from the event
  payload, and anything but an explicit private repository counts as public.
- It never routes pull requests from forks to a `self_hosted` provider.

Keep the runner group's "Allow public repositories" setting off as well.
Freelane only chooses labels, so a workflow that hardcodes self-hosted labels
bypasses it. `runners_token` only needs to read runners; the router never
registers or removes them.

`freelaned`, the autoscaler, holds the GitHub App key and the host's Docker
socket, so run it only on a host you trust with both. The runner containers it
starts are unprivileged and get neither: each receives a single-use JIT config,
which the entrypoint removes from the environment before the job starts.

Its [dashboard](dashboard.md) is read-only and never shows the App key, but it
has no login and lists repository and job names. It listens on loopback by
default; reach it from elsewhere only through a proxy or VPN that authenticates
you. It sends a strict Content Security Policy, and only links to GitHub runs
whose repository and run ID it can validate, since job fields come from GitHub
payloads.

With the [Actions cache](cache.md) on, `freelaned` scopes each cache call to the
repository GitHub's scale set says the runner is working for, and to the branch
scopes in the job's runtime token, which it checks with GitHub. Runner
containers drop `NET_RAW` so a job can't take another runner's address. The
cache puts runners on a network with `freelaned`, so the dashboard refuses
requests from runner addresses.

## Non-Goals

Freelane does not create provider accounts, bypass quotas, or hide usage from CI
providers.

## GitHub Usage Sync

`freelane usage sync-github` reads workflow run and job history through the
GitHub REST API. Public repositories can be read without a token. Private
repositories need a token with Actions read permission.

Minimum workflow permissions:

```yaml
permissions:
  contents: read
  actions: read
```
