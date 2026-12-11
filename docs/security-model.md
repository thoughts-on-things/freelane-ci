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
  Routing to a Freelane pool also needs `id-token: write`, for the OIDC token
  the control plane checks.

## Self-Hosted Runners

Self-hosted runners run untrusted code from whoever can trigger a workflow.
Freelane adds two guards on top of GitHub's own runner group settings:

- It never routes a public repository's jobs to a `self_hosted` provider unless
  the provider sets `allow_public: true`. Visibility comes from the event
  payload, and anything but an explicit private repository counts as public.
  A Freelane pool (`freelane_url`) refuses public repositories even then.
- It never routes pull requests from forks to a `self_hosted` provider.

Keep the runner group's "Allow public repositories" setting off as well.
Freelane only chooses labels, so a workflow that hardcodes self-hosted labels
bypasses it. `runners_token` only needs to read runners; the router never
registers or removes them.

### Control plane and agents

Each part holds only what it needs:

| Part | Holds | Never holds |
| --- | --- | --- |
| `freelane-server` | The GitHub App key, the database, the cache bucket keys | The Docker socket |
| `freelane-agent` | One machine's Docker socket and its own credential | The App key, bucket keys, other machines' runners |
| `freelane-web` | Nothing secret | Sessions are checked by the server |
| Runner container | One single-use JIT config, removed from the environment before the job starts | The socket, any credential, `NET_RAW` |

An agent enrolls with a single-use token that expires after an hour and gets
its own credential; the server stores only hashes of both. Agents dial out to
the server, so machines need no open ports. A JIT config is minted when a
runner is placed and never stored. Revoking an agent stops its credential at
once and removes its idle runners from GitHub. Agents only talk to the server
over TLS, and only start or remove containers with runner names that carry
their own label, so a command can't touch BuildKit or anything else on the
host.

The agent controls its host through the Docker socket, and runners run
untrusted code next to it, so run agents only on machines meant for CI.

### Dashboard and API

Every dashboard screen and API call needs a [signed-in user](dashboard.md#sign-in):
an org member checked through GitHub, or a user named by your authenticating
proxy. Sessions are random tokens stored as hashes and last 12 hours. Calls
that change something must come from the dashboard's origin. The web service
drops the proxy's user header from untrusted peers, sends a strict Content
Security Policy, and only links to GitHub runs whose repository and run ID it
can validate, since job fields come from GitHub payloads.

The router reads a pool's free slots with the workflow's GitHub OIDC token.
The server checks its signature, issuer and audience, answers only workflows
of repositories the pool serves, and refuses public repositories.

### Actions cache

With the [Actions cache](cache.md) on, the agent maps each request to the
runner that sent it, by address, and the server scopes it to the repository of
that runner's job, never to anything the agent or job claims. Branch scopes
come from the job's runtime token, which the agent checks with GitHub, and
the token must name the job running on that runner, so a token taken from
another repository's job can't write here. Runners drop `NET_RAW` so a job
can't take another runner's address. Uploads are staged on the agent within
the archive limit, block by block, before anything is written. Uploads and
downloads use short-lived presigned URLs for one object, so neither agents nor
runners hold bucket keys.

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
