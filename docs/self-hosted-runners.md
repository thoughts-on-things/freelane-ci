# Self-hosted runners

Freelane runs ephemeral self-hosted runners on your own machines: every job gets
a fresh container that registers with a single-use just-in-time (JIT) config,
runs that one job and is removed.

A deployment has one control plane and an agent on each machine:

```text
GitHub ──scale sets──▶ freelane-server ◀──outbound stream── freelane-agent ──▶ runner containers
                        │      ▲                             (one per machine,
                     Postgres  │                              amd64 or arm64)
                               └── freelane-web ◀── you, and the router's capacity reads
```

| Image | What it does |
| --- | --- |
| `ghcr.io/thoughts-on-things/freelane-server` | The control plane. Holds the GitHub App key, listens for every pool's jobs, places runners on agents. |
| `ghcr.io/thoughts-on-things/freelane-agent` | Runs one machine's runner containers. Holds no GitHub credentials. |
| `ghcr.io/thoughts-on-things/freelane-web` | The [dashboard](dashboard.md), and the deployment's one public address. |
| `ghcr.io/thoughts-on-things/freelane-runner` | The official `actions-runner` image plus an entrypoint that runs one job. |

Every image is published for `linux/amd64` and `linux/arm64`, so Docker pulls
the one that matches the host. Pools say which architecture they need, and only
agents on matching machines run them, so one deployment can mix both.

The design and its trade-offs are in [Decisions](decisions.md#control-plane-and-agents).

## 1. Create the GitHub App

Create an App owned by your organization with these permissions:

- **Organization: Self-hosted runners** read and write, to register each pool's
  scale set and its runners.
- **Organization: Members** read, to check that people signing in to the
  dashboard belong to the org.
- **Repository: Metadata** read (always on).
- With [workstations](workstations.md): **Repository: Actions** and
  **Repository: Pull requests** read, to check who started each job before a
  workstation takes it.

Under **Identifying and authorizing users**, set the callback URL to your
dashboard's address plus `/auth/callback`, for example
`https://ci.example.com/auth/callback`, and generate a client secret. It needs
no webhook or events. Install it on the private repositories that should use
the pools, then generate a private key.

For pools scoped to one repository instead of the org, add Repository:
Administration read and write. Personal accounts can only use repository
pools.

## 2. Keep public repositories out

In Organization settings, Actions, Runner groups, keep **Allow public
repositories** off for the group the pools join (Default, ID 1, unless a pool
sets `runner_group_id`). This is GitHub's default. The router also refuses to
route public repositories and fork pull requests to a self-hosted provider, and
the control plane refuses capacity reads from public repositories, but the
runner group setting is what stops a workflow that hardcodes the label.

## 3. Run the control plane

[`examples/self-hosted/control-plane.yml`](../examples/self-hosted/control-plane.yml)
runs Postgres, `freelane-server` and `freelane-web`. Put the web service behind
TLS at your public address. Agents connect to the server's port 8080 over TLS
too, so put a TLS proxy in front of it at a second address, such as
`https://agents.example.com`, reachable only from your machines (a private
network or a tailnet with Tailscale Serve both work).

`freelane-server`:

| Variable | Required | Meaning |
| --- | --- | --- |
| `FREELANE_DATABASE_URL` | yes | Postgres URL |
| `FREELANE_PUBLIC_URL` | yes | The dashboard's address, such as `https://ci.example.com`. `https` unless it's `localhost`. |
| `FREELANE_AGENT_URL` | no | The address agents dial, such as `https://agents.example.com`, so Add machine writes it into the command. `https` unless it's `localhost`. |
| `FREELANE_APP_ID` | yes | App ID |
| `FREELANE_APP_KEY` | yes | App private key (PEM). Literal `\n` sequences are accepted. |
| `FREELANE_AUTH` | yes | `github` or `proxy` ([Dashboard](dashboard.md#sign-in)) |
| `FREELANE_GITHUB_CLIENT_ID`, `FREELANE_GITHUB_CLIENT_SECRET` | with `github` | The App's client ID and secret |
| `FREELANE_GITHUB_ORG` | with `github` | Org whose members may sign in |
| `FREELANE_GITHUB_TEAM` | no | Only members of this team slug may sign in |
| `FREELANE_GITHUB_ADMIN_TEAM` | with `github`, or `FREELANE_ADMINS` | Members of this team slug are admins |
| `FREELANE_ADMINS` | with `proxy`, or `FREELANE_GITHUB_ADMIN_TEAM` | GitHub logins, or proxy user names, of admins, comma-separated |
| `FREELANE_TRUSTED_PROXIES` | yes | Addresses or CIDRs of the web service, the only peers whose user and client address the server takes |
| `FREELANE_POOLS_FILE` | no | Pools file, default `/etc/freelane/pools.yaml` |
| `FREELANE_POOLS_YAML` | no | The pools file's content, instead of a file |
| `FREELANE_LISTEN` | no | Listen address, default `:8080` |
| `FREELANE_JOB_RETENTION_DAYS` | no | Job history kept, default 90 |
| `FREELANE_CACHE_S3_*` | no | The [Actions cache](cache.md) bucket |

`freelane-web`:

| Variable | Required | Meaning |
| --- | --- | --- |
| `FREELANE_SERVER_URL` | yes | Where it reaches the server, such as `http://server:8080` |
| `FREELANE_LISTEN` | no | Listen address, default `:3000` |
| `FREELANE_TRUSTED_PROXIES` | behind a reverse proxy | Addresses or CIDRs of your reverse or sign-in proxy, the only peers whose `X-Forwarded-For` and user header it takes |
| `FREELANE_PROXY_USER_HEADER` | with proxy sign-in | The header your sign-in proxy names the user in. It is dropped from anyone else. |

You can run more than one server replica against the same database. Each pool
is listened to by one replica at a time under a lease, and another takes over
within 30 seconds if it stops.

## 4. Define pools

Each pool is one GitHub [runner scale set](https://github.com/actions/scaleset).
Its name is the only label its runners carry, so workflows target it with
`runs-on: <name>`. See [`examples/self-hosted/pools.yaml`](../examples/self-hosted/pools.yaml)
and the [schema](../schemas/pools.schema.json).

| Field | Required | Meaning |
| --- | --- | --- |
| `scope` | yes | Org login, or `owner/name` for one repository |
| `max_runners` | yes | Most runners at once, across every agent |
| `min_runners` | no | Idle runners kept warm, default 0 |
| `arch` | no | `amd64` (default) or `arm64` |
| `image` | no | Runner image, default the runner built with the server (`freelane-runner:<server version>`). Required when the server is a development build. |
| `cpus`, `memory` | no | Caps per runner, such as `2` and `4g` |
| `runner_group_id` | no | Runner group, default 1 |

The server reads the file at start; restart it to apply a change. A pool
removed from the file stops getting runners, and its scale set is deleted from
GitHub. So is the old one of a pool whose `scope` or `runner_group_id` changes.

Machines pull an image only when they don't have it, so give `image` a fixed
tag: a moving tag such as `:latest` stays at whatever version was pulled first.

## 5. Enroll agents

On each machine, run [`examples/self-hosted/agent.yml`](../examples/self-hosted/agent.yml).
In the dashboard, open Machines and press **Add machine**: pick its labels and
slots, and it writes the `docker run` command with a single-use enrollment
token that expires after an hour. The agent trades it for its own
credential, saved in its state volume, so later restarts need no token.

| Variable | Required | Meaning |
| --- | --- | --- |
| `FREELANE_SERVER_URL` | yes | The server's `https` address. `http` is accepted only for `localhost`. |
| `FREELANE_ENROLLMENT_TOKEN` | first start | The token from the dashboard |
| `FREELANE_POOLS` | yes | Comma-separated pools this machine serves; each must match its architecture |
| `FREELANE_SLOTS` | no | Runners at once on this machine, across its pools, default 1 |
| `FREELANE_RUNNER_NETWORK` | no | Docker network the runners join, for example one shared with BuildKit |
| `FREELANE_RUNNER_ENV_<NAME>` | no | Sets `<NAME>` in every runner, such as `FREELANE_RUNNER_ENV_BUILDKIT_HOST`. Never put secrets here: jobs can read them. |
| `FREELANE_CACHE_URL` | no | Serve the [Actions cache](cache.md) to this machine's runners, at this address on the runners' network |
| `FREELANE_STATE_DIR` | no | Where the credential is kept, default `/var/lib/freelane` |
| `DOCKER_HOST` | no | Engine socket, default `unix:///var/run/docker.sock` |

Runner images are pulled the first time a machine needs them. To retire a
machine, remove it in the dashboard: its credential stops working and its
runners are forgotten. To bring it back, delete its state volume and enroll it
again.

When the agent stops, its runners finish their jobs, and the next agent on the
machine adopts them. If it reconnects with fewer slots or different pools, the
server releases unregistered runners that no longer fit so it can place them
again. Already registered runners keep their slots until they finish or the
server removes them.

The agent needs the host's Docker socket, which gives it
control of the host. Runners never get the socket, the agent's credential or
the App key. Each one only receives its own JIT config, which the entrypoint
removes from the environment before the job starts.

## 6. Route jobs to a pool

Pair each pool with a [`self_hosted` provider](providers.md#self-hosted) so
workflows use it only while it has room and fall back to hosted providers
otherwise. Set `freelane_url` to your public address; the router then asks the
control plane for the pool's free slots, signing in with the workflow's GitHub
OIDC token, so it needs no stored secret:

```yaml
providers:
  homelab:
    kind: self_hosted
    labels: [linux]   # the pool's name
    os: linux
    arch: x64         # x64 for amd64 pools, arm64 for arm64 pools
    vcpu: 2
    freelane_url: https://ci.example.com
```

The routing job needs `permissions: id-token: write`. Free slots are the
pool's room to start runners, less the jobs already waiting for one, across
every repository.

## Docker builds

Don't mount the host's Docker socket into runners. Any job could then control
every container on the host. Run BuildKit next to the runners, as the agent
example does, and point buildx at it. For a job routed under the alias `build`:

```yaml
- uses: docker/setup-buildx-action@v4
  if: needs.freelane.outputs.build_provider == 'homelab'
  with:
    driver: remote
    endpoint: tcp://buildkitd:1234
- uses: docker/setup-buildx-action@v4
  if: needs.freelane.outputs.build_provider != 'homelab'
```

The BuildKit cache volume persists between jobs, which is where most of the
speed-up comes from. Rootless BuildKit needs relaxed seccomp and AppArmor
profiles (see the agent example).

Every job on the machine shares that BuildKit and its cache, with no sign-in.
A job can read layers other jobs built and poison the cache for later builds.
Share one only between repositories that trust each other, such as the pools
of one org, and run a separate machine for anything else.

Jobs that need a Docker daemon (`services:`, `container:`, `docker run`) can't
run on these runners. Mark them `needs_docker: true` so Freelane routes them
elsewhere.

## Limits

- Jobs can use sudo inside the runner container. The container is
  unprivileged, so this doesn't give host root, but don't add privileged mode
  or host mounts.
- Server agents run Linux runner containers only. For macOS and Windows jobs
  on computers people own, use [workstations](workstations.md), which run each
  job in a fresh VM. To route jobs to Macs you manage yourself, register their
  runners and use a `kind: self_hosted` provider with `os: macos` and
  `runners_token` (see [Providers](providers.md#self-hosted)).
- A job queued for a pool waits for it. When no agent serving the pool is
  online, the dashboard says so and the router stops sending new jobs, but it
  can't move a job that's already waiting.
