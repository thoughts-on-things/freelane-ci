# Self-hosted runners

Freelane runs ephemeral self-hosted runners: every job gets a fresh container
that registers with a single-use just-in-time (JIT) config, runs that one job
and exits. There are two ways to run a pool:

| Pool | How it works | Use it when |
| --- | --- | --- |
| [Autoscaled](#3a-run-an-autoscaled-pool) | `freelaned` starts a runner container for each job GitHub assigns to the pool and removes it afterwards | You have a Docker host |
| [Fixed](#3b-run-a-fixed-pool) | A set number of runner replicas restart after every job | Your platform gives you no Docker socket, such as a PaaS |

| Image | What it does |
| --- | --- |
| `ghcr.io/thoughts-on-things/freelane-daemon` | `freelaned`, the autoscaler. Holds the GitHub App key and starts runner containers. |
| `ghcr.io/thoughts-on-things/freelane-broker` | Fixed pools: holds the GitHub App key and hands each runner a JIT config. |
| `ghcr.io/thoughts-on-things/freelane-runner` | The official `actions-runner` image plus an entrypoint that gets one JIT config, runs one job and exits. |

Every image is published for `linux/amd64` and `linux/arm64`, so Docker pulls the
one that matches the host. On an arm64 host, set the provider's `arch` to
`arm64`.

Pair the pool with a [`self_hosted` provider](providers.md#self-hosted) so
workflows use it only while it has a free runner and fall back to hosted
providers otherwise.

The pool only makes outbound HTTPS calls to GitHub. It needs no published ports,
domains or inbound access. An autoscaled pool can also serve `actions/cache`
next to the runners ([Actions cache](cache.md)).

## 1. Create the GitHub App

Create an App owned by your organization with these permissions:

- **Organization: Self-hosted runners** read and write. Write registers JIT
  runners and the autoscaler's scale set. Read lets the router see live runner
  state.
- **Repository: Actions** read, for usage history in the router.
- **Repository: Metadata** read (always on).

It needs no webhook, callback URL or events. Install it on the private
repositories that should use the pool, then generate a private key.

For repository runners instead of org runners, use Repository: Administration
read and write, and set `FREELANE_REPO` instead of `FREELANE_ORG`. Personal
accounts can only use repository runners.

## 2. Keep public repositories out

In Organization settings, Actions, Runner groups, keep **Allow public
repositories** off for the group the pool joins (Default, ID 1, unless you set
`FREELANE_RUNNER_GROUP_ID`). This is GitHub's default. Freelane also refuses
to route public repositories and fork pull requests to a `self_hosted`
provider, but the runner group setting is what stops a workflow that hardcodes
the labels.

## 3a. Run an autoscaled pool

`freelaned` registers a [runner scale set](https://github.com/actions/scaleset)
named `FREELANE_SCALE_SET` and long-polls GitHub for the jobs assigned to it.
For each job it starts a runner container with a fresh JIT config, up to
`FREELANE_MAX_RUNNERS`, and removes the container when the job completes. It
removes spare idle runners when jobs are cancelled and replaces runners that
exit before taking a job. Nothing runs while the pool is idle unless you set
`FREELANE_MIN_RUNNERS`.

[`examples/self-hosted/autoscaler.yml`](../examples/self-hosted/autoscaler.yml)
runs `freelaned` and a BuildKit daemon that the runners share.

| Variable | Required | Meaning |
| --- | --- | --- |
| `FREELANE_APP_ID` | yes | App ID |
| `FREELANE_APP_KEY` | yes | App private key (PEM). Literal `\n` sequences are accepted. |
| `FREELANE_ORG` or `FREELANE_REPO` | one | Organization login, or `owner/name` |
| `FREELANE_SCALE_SET` | yes | Scale set name, which is also the only label its runners have, for example `freelane-pool` |
| `FREELANE_MAX_RUNNERS` | no | Most runners at once, default 1 |
| `FREELANE_MIN_RUNNERS` | no | Idle runners kept warm, default 0 |
| `FREELANE_RUNNER_GROUP_ID` | no | Runner group, default 1 |
| `FREELANE_RUNNER_IMAGE` | no | Runner image, default `ghcr.io/thoughts-on-things/freelane-runner:latest` |
| `FREELANE_RUNNER_NETWORK` | no | Docker network the runners join, for example one shared with BuildKit |
| `FREELANE_RUNNER_CPUS` | no | CPU cap per runner, for example `2` |
| `FREELANE_RUNNER_MEMORY` | no | Memory cap per runner, for example `3g` |
| `DOCKER_HOST` | no | Engine socket, default `unix:///var/run/docker.sock` |
| `FREELANE_DASHBOARD_ADDR` | no | Where the [dashboard](dashboard.md) listens, default `127.0.0.1:7878` (`:7878` in the image) |
| `FREELANE_CACHE_URL` | no | Serve `actions/cache` to the runners from `freelaned`, at this address. See [Actions cache](cache.md). |

Workflows target a scale set by its name alone, so the provider's `labels` are
just that name. Mark the provider `autoscaled` and match `max_concurrency` to
`FREELANE_MAX_RUNNERS`:

```yaml
providers:
  pool:
    kind: self_hosted
    labels: [freelane-pool]
    os: linux
    arch: x64
    vcpu: 2
    scope: org
    autoscaled: true
    max_concurrency: 2   # FREELANE_MAX_RUNNERS
```

With `runners_token`, the router counts free slots as `max_concurrency` minus
the pool's busy runners across every repository, minus this repository's
queued jobs for it.

`freelaned` also serves a [dashboard](dashboard.md) for the pool.

When `freelaned` stops, it keeps the scale set so queued jobs keep waiting for
it, and lets running runners finish their jobs. On the next start it adopts the
runners that are still running.

`freelaned` needs the host's Docker socket, which gives it control of the host.
The runners never get the socket or the App key. Each one only receives its own
JIT config, which the entrypoint removes from the environment before the job
starts.

## 3b. Run a fixed pool

A fixed pool's runners get their JIT config in one of two ways:

- **Direct:** give the runner `FREELANE_APP_ID`, `FREELANE_APP_KEY`,
  `FREELANE_ORG` (or `FREELANE_REPO`) and `FREELANE_LABELS`. The entrypoint
  signs an App JWT, asks GitHub for a JIT config, then unsets the key and
  `exec`s the runner. The key is gone from the process before the job starts,
  so sudo inside the job can't recover it. Use this when runners can't reach a
  broker, for example runners deployed as their own app on a platform that
  gives every app a separate network.
- **Broker:** run `freelane-broker` next to the runners and give them only
  `FREELANE_BROKER_URL` and `FREELANE_BROKER_TOKEN`. The key never enters a
  runner container at all. This suits Compose and other hosts where services
  share a network, including a multi-service app on a self-hosted PaaS such as
  Levelrail.

Either way, the worst a job can do is register more runners for the same pool.

[`examples/self-hosted/compose.yml`](../examples/self-hosted/compose.yml) runs a
broker, one runner and a BuildKit daemon with CPU and memory caps.

Broker environment (the runner uses the same App variables in direct mode):

| Variable | Required | Meaning |
| --- | --- | --- |
| `FREELANE_APP_ID` | yes | App ID |
| `FREELANE_APP_KEY` | yes | App private key (PEM). Literal `\n` sequences are accepted. |
| `FREELANE_BROKER_TOKEN` | yes | Shared secret runners send as a bearer token |
| `FREELANE_ORG` or `FREELANE_REPO` | one | Organization login, or `owner/name` |
| `FREELANE_LABELS` | yes | Comma-separated pool labels. GitHub adds `self-hosted`, os and arch itself, so at least one custom label is required. |
| `FREELANE_RUNNER_GROUP_ID` | no | Runner group, default 1 |
| `FREELANE_RUNNER_PREFIX` | no | Runner name prefix, default `freelane` |
| `PORT` | no | Listen port, default 8080 |

Runner environment in broker mode: `FREELANE_BROKER_URL` (for example
`http://jit-broker:8080`) and `FREELANE_BROKER_TOKEN`. In direct mode, give
the runner the broker's App variables instead: `FREELANE_APP_ID`,
`FREELANE_APP_KEY`, `FREELANE_ORG` or `FREELANE_REPO`, `FREELANE_LABELS`, and
optionally `FREELANE_RUNNER_GROUP_ID` and `FREELANE_RUNNER_PREFIX`. Run it with `restart: always`, because every exit
means one finished job. Scale with more replicas.

Match the provider's `labels` to `FREELANE_LABELS`. For example,
`[self-hosted, linux, x64, freelane-pool]` on both sides.

## Docker builds

Don't mount the host's Docker socket into runners. Any job could then control
every container on the host. Run BuildKit next to the runner instead and point
buildx at it. For a job routed under the alias `build`:

```yaml
- uses: docker/setup-buildx-action@v4
  if: needs.freelane.outputs.build_provider == 'pool'
  with:
    driver: remote
    endpoint: tcp://buildkitd:1234
- uses: docker/setup-buildx-action@v4
  if: needs.freelane.outputs.build_provider != 'pool'
```

The BuildKit cache volume persists between jobs, which is where most of the
speed-up comes from. Rootless BuildKit needs relaxed seccomp and AppArmor
profiles (see the compose files).

Jobs that need a Docker daemon (`services:`, `container:`, `docker run`) can't
run on either pool. Mark them `needs_docker: true` so Freelane routes them
elsewhere.

## Limits

- Jobs can use sudo inside the runner container. The container is
  unprivileged, so this doesn't give host root, but don't add privileged mode
  or host mounts.
- A job queued for the pool stays queued if the pool dies. Freelane's live
  runner state routes new jobs away from an offline fixed pool, but it can't
  move a job that's already waiting. An autoscaled pool has no runners while
  idle, so the router can't tell a stopped `freelaned` from an idle one; keep
  it running with `restart: always`.
