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

### Workstations

A [workstation](workstations.md) is a person's own computer, so it runs only
its owner's own work, and no one else's job or secrets ever reach it:

- It connects through a device login: the owner types the code their
  terminal shows into the dashboard, signed in, and approves it. The verify
  link carries no code, so a link alone can't make anyone approve a stranger's
  computer. Host names are plain names, never free text.
- The control plane reads every job's workflow run from GitHub before
  accepting it for a workstation pool, and accepts only a `push` by the owner
  or a `pull_request` the owner wrote, to a private repository, started by
  the owner and re-run by no one else, with no code from a fork. Anything
  else, including errors reading the run, is never accepted, so GitHub never
  assigns it to the owner's runners.
- The agent starts only runners for its own owner, and a job-started hook in
  every guest fails the job unless the event is `push` or `pull_request` and
  `GITHUB_ACTOR` and `GITHUB_TRIGGERING_ACTOR` both equal the owner. Workflow
  `env:` can't override these variables.
- The router offers workstations only for the actor's own pushes and pull
  requests.
- Jobs run in a container (Linux) or a VM cloned per job (macOS on Tart,
  Windows on Hyper-V) with no access to the owner's files, and the guest is
  deleted after the job.
- On Windows the agent is a service installed under Program Files, with its
  settings and credential readable only by SYSTEM and administrators.

A workstation sees the secrets of its owner's jobs, which its owner can read
anyway. Code the owner pushes, including merged branches and dependencies,
runs there as theirs.

### Dashboard and API

Every dashboard screen and API call needs a [signed-in user](dashboard.md#sign-in):
an org member checked through GitHub, or a user named by your authenticating
proxy. Viewers see everything; only admins enroll or revoke agents, read the
audit log and sign everyone out. Sessions are random tokens stored as hashes,
in a `__Host-` cookie, and last 12 hours, with membership and role confirmed
with GitHub every 15 minutes. Calls that change something must come from the
dashboard's origin. Both services send HSTS, and the web service a strict
Content Security Policy. The web service drops the user and client address
headers from untrusted peers, and only links to GitHub runs whose repository
and run ID it can validate, since job fields come from GitHub payloads.

The router reads a pool's free slots with the workflow's GitHub OIDC token.
The server checks its signature, issuer and audience before reading the
request, answers only workflows of repositories the pool serves, and refuses
public repositories.

Each control plane replica limits, in memory:

| What | Limit |
| --- | --- |
| Sign-in steps (`/auth/*`), per client address | 10, then 1 every 6 s |
| Dashboard API calls, per client address | 120, then 5 a second |
| Dashboard API calls, per user | 60, then 2 a second |
| Capacity reads, per client address and per repository | 60, then 1 a second |
| Agent enrollments, per address | 10, then 1 every 6 s |

IPv6 clients count per /64. Requests are capped at 1 MiB (dashboard and
capacity messages at 64 KiB), headers must arrive within 10 seconds, the whole
request within 30, and an answer within 60; streams only time out when a write
stalls.

### Threat model

| Who | Can | Guarded by |
| --- | --- | --- |
| Anyone on the internet | Reach the web service | Sign-in on every API call, rate limits, request limits, no agent API on the public address |
| Any GitHub workflow | Mint an OIDC token for your audience | Pool scope check, public repositories refused, per-repository limits; the answer is only a slot count |
| A signed-in viewer | Read pools, agents, runners and job history | Viewer role: no enrollment, revocation or audit log |
| An admin | Enroll machines that receive the org's jobs and secrets | Admin team or list you choose, audit log, membership rechecked |
| A removed org member | Keep a session | Signed out within 15 minutes, or at once with sign-out-everyone |
| A job on a runner | Run any code next to the agent | Single-use JIT config, no credentials or socket in the container, no `NET_RAW`, cache scoped to its job |
| A member's workstation | Run that member's own jobs | Typed device code approved by the owner, each run checked on GitHub before it is accepted, an owner check in the agent and in every guest, a fresh guest per job |
| A stolen agent credential | Take that agent's runners and the jobs routed to them | Revoke the agent; credentials are stored only as hashes |

Out of scope: a compromised control plane host or database (it holds the App
key), and a machine you enrolled turning hostile (it sees its jobs' secrets;
enroll only machines you control).

### Behind a reverse proxy

Put TLS in front of `freelane-web` and keep `freelane-server` on a private
network. Each hop only trusts the one in front of it:

1. Your reverse proxy (Caddy, nginx, Traefik, a load balancer) sets
   `X-Forwarded-For`. Configure it to overwrite or append to the header, never
   to pass a client's value through alone.
2. `freelane-web` reads `X-Forwarded-For` only from the addresses in its
   `FREELANE_TRUSTED_PROXIES`, walking it from the right and skipping trusted
   hops, so the first untrusted address is the client. It logs a warning when
   an untrusted peer sends the header. Without it, every user shares the
   proxy's rate limit.
3. It passes the client on in its own `Freelane-Client-IP` header, dropped from
   everyone else, and `freelane-server` reads it only from the addresses in its
   `FREELANE_TRUSTED_PROXIES`. List the web services alone, not a network that
   the agents' TLS proxy shares, or anyone who reaches that proxy could name
   any address.

Agents reach the server directly, through their own TLS proxy, so enrollment
limits count that proxy's address. Keep that address private.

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
