# Self-hosted runners

Freelane ships two images for an ephemeral runner pool that any Docker host can run:

| Image | What it does |
| --- | --- |
| `ghcr.io/thoughts-on-things/freelane-broker` | Holds the GitHub App key. Hands each runner a single-use just-in-time (JIT) config. |
| `ghcr.io/thoughts-on-things/freelane-runner` | The official `actions-runner` image plus an entrypoint that fetches one JIT config, runs one job and exits. |

Pair the pool with a [`self_hosted` provider](providers.md#self-hosted) so
workflows use it only while it has a free runner and fall back to hosted
providers otherwise.

The pool only makes outbound HTTPS calls to GitHub. It needs no published ports,
domains or inbound access.

## Why a broker

Jobs run inside the runner container, and the official image gives the job user
passwordless sudo. A key in that container is a key every job can read. The
broker keeps the App key in its own container. Runners get a one-use JIT config
and a broker token, and the entrypoint unsets the token before the job starts.

The worst a job can do is ask the broker for more registrations for the same
pool.

## 1. Create the GitHub App

Create an App owned by your organization with these permissions:

- **Organization: Self-hosted runners** read and write. Write registers JIT
  runners. Read lets the router see live runner state.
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

## 3. Run the pool

[`examples/self-hosted/compose.yml`](../examples/self-hosted/compose.yml) runs a
broker, one runner and a BuildKit daemon with CPU and memory caps.

Broker environment:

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

Runner environment: `FREELANE_BROKER_URL` (for example `http://jit-broker:8080`)
and `FREELANE_BROKER_TOKEN`. Run it with `restart: always`, because every exit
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
profiles (see the compose file).

Jobs that need a Docker daemon (`services:`, `container:`, `docker run`) can't
run on this pool. Mark them `needs_docker: true` so Freelane routes them
elsewhere.

## Limits

- Jobs can use sudo inside the runner container. The container is
  unprivileged, so this doesn't give host root, but don't add privileged mode
  or host mounts.
- A job queued for the pool stays queued if the pool dies. Freelane's live
  runner state routes new jobs away from an offline pool, but it can't move a
  job that's already waiting.
