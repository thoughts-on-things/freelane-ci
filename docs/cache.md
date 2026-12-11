# Actions cache

Freelane can serve the GitHub Actions cache to your runners. `actions/cache`
and the caching built into `setup-node`, `setup-go`, `setup-python` and similar
actions then save to and restore from your own bucket instead of GitHub's
cloud. Workflows don't change.

It serves GitHub.com (including `ghe.com`). On GitHub Enterprise Server the
actions toolkit uses an older cache protocol that this cache doesn't serve.

## Turn it on

The cache has two halves ([Decisions](decisions.md#actions-cache)):

- **The control plane** keeps the index and signs short-lived bucket URLs. Give
  `freelane-server` an S3-compatible bucket.
- **Each agent** answers its runners' cache calls. Set `FREELANE_CACHE_URL` to
  the address where its runners reach it, on the runners' network.

[`examples/self-hosted/control-plane.yml`](../examples/self-hosted/control-plane.yml)
and [`examples/self-hosted/agent.yml`](../examples/self-hosted/agent.yml) do
both.

`freelane-server`:

| Variable | Default | Meaning |
| --- | --- | --- |
| `FREELANE_CACHE_S3_ENDPOINT` | | Service URL, such as `https://s3.us-east-1.amazonaws.com` or `https://<account>.r2.cloudflarestorage.com` |
| `FREELANE_CACHE_S3_BUCKET` | | Bucket name. Leave it unset to run without a cache. |
| `FREELANE_CACHE_S3_ACCESS_KEY_ID` | | Key with read, write and delete on the bucket |
| `FREELANE_CACHE_S3_SECRET_ACCESS_KEY` | | Its secret |
| `FREELANE_CACHE_S3_REGION` | `auto` | Bucket region |
| `FREELANE_CACHE_S3_PREFIX` | `freelane/` | Key prefix |
| `FREELANE_CACHE_MAX_SIZE` | `10g` | Total size of all archives. The least recently used go first. |

AWS S3, Cloudflare R2, MinIO and other services that accept path-style URLs
work. Caches nobody restored for 7 days are dropped, as on GitHub.

`freelane-agent`:

| Variable | Default | Meaning |
| --- | --- | --- |
| `FREELANE_CACHE_URL` | off | Address runners use to reach the agent, such as `http://agent:8081`. Needs `FREELANE_RUNNER_NETWORK`. |
| `FREELANE_CACHE_LISTEN` | `:8081` | Where the agent listens for it. Don't publish this port. |
| `FREELANE_CACHE_UPSTREAM` | `https://results-receiver.actions.githubusercontent.com/` | GitHub's results service, for artifacts and token checks. Change it only for `ghe.com`. |

An agent with the cache on only connects to a control plane that has a bucket,
so a half-configured cache fails at start instead of during jobs.

## What a job can reach

GitHub scopes caches to a repository and a branch, and this cache does the
same:

- **Repository.** The agent knows which runner container sent a call from its
  address; runner containers have no raw sockets, so a job can't borrow another
  runner's address. The control plane takes that runner's repository from the
  job GitHub assigned to it, never from the agent. Calls from any other address
  are refused.
- **Branch.** A job saves to its own ref and restores from its own ref first,
  then its pull request base and the default branch. The scopes come from the
  job's runtime token, which the agent checks with GitHub once per job, so a
  forged token can't write to another branch. The token must also name the job
  GitHub assigned to that runner, so a token copied from another repository's
  job is refused.

A job only gets its own repository's caches, even when one pool serves a whole
organization. Machines never hold the bucket's keys: uploads and downloads use
URLs the control plane signs for one archive and a few hours.

## How it works

The runner hands every job GitHub's results service as `ACTIONS_RESULTS_URL`.
With the cache on, the agent gives runner containers `ACTIONS_RESULTS_URL`
pointing at itself, and the runner image's entrypoint renames the variable the
runner writes, so the container's value reaches the job. The image refuses to
start if a runner update ever stops the rename from applying, instead of
quietly skipping the cache.

The agent answers the cache calls and forwards every other results call, such
as `actions/upload-artifact`, to GitHub unchanged. Uploads arrive in the same
block protocol as GitHub's storage; the agent assembles them and PUTs the
archive to the bucket. Restores download straight from the bucket.

## Limits

- An archive is one upload to the bucket, so it can be at most 5 GiB. Blocks
  are at most 256 MiB each and need a `Content-Length`, as the toolkit sends.
- A save that never finishes, such as one in a cancelled job, holds its key
  until its job ends; the next job to save that key then takes it over.
- When the control plane is unreachable, jobs miss the cache but still run.
- Docker layer caching works best with the shared BuildKit service (see
  [Docker builds](self-hosted-runners.md#docker-builds)), whose own cache
  persists. `cache-to: type=gha` from that service isn't served, because the
  request comes from BuildKit rather than a job's runner.
- Caches saved on GitHub aren't copied over. The first run of each key on the
  pool saves it again.
