# Actions cache

`freelaned` can serve the GitHub Actions cache next to its runners.
`actions/cache` and the caching built into `setup-node`, `setup-go`,
`setup-python` and similar actions then save to and restore from your disk or
bucket instead of GitHub's cloud. Workflows don't change.

It only serves the autoscaled pool, and only GitHub.com (including
`ghe.com`). On GitHub Enterprise Server the actions toolkit uses an older cache
protocol that this cache doesn't serve.

## Turn it on

Set `FREELANE_CACHE_URL` to the address where runners reach `freelaned`, and put
`freelaned` on the runners' network.
[`examples/self-hosted/autoscaler.yml`](../examples/self-hosted/autoscaler.yml)
does both and keeps archives in a volume:

```yaml
services:
  freelaned:
    environment:
      FREELANE_RUNNER_NETWORK: freelane-runners
      FREELANE_CACHE_URL: http://freelaned:8080
    networks: [runners]
    volumes:
      - cache:/var/lib/freelane/cache
```

`freelaned` listens on the URL's port. Don't publish it: only runners with a
running job get answers. The [dashboard](dashboard.md) refuses requests from
runners, which now share a network with it.

| Variable | Default | Meaning |
| --- | --- | --- |
| `FREELANE_CACHE_URL` | off | `http://` address runners use to reach `freelaned`, such as `http://freelaned:8080` |
| `FREELANE_CACHE_MAX_SIZE` | `10g` | Total size of all archives. The least recently used go first. |
| `FREELANE_CACHE_DIR` | `/var/lib/freelane/cache` | Archives (without S3) and uploads in progress |
| `FREELANE_CACHE_UPSTREAM` | `https://results-receiver.actions.githubusercontent.com/` | GitHub's results service, for artifacts and token checks. Change it only for `ghe.com`. |

Caches nobody restored for 7 days are dropped, as on GitHub.

## Store archives in a bucket

AWS S3, Cloudflare R2, MinIO and other S3-compatible services that accept
path-style URLs work. `freelaned` streams archives to and from the bucket, so runners never
need its credentials or a route to it.

| Variable | Default | Meaning |
| --- | --- | --- |
| `FREELANE_CACHE_S3_ENDPOINT` | | Service URL, such as `https://s3.us-east-1.amazonaws.com`, `https://<account>.r2.cloudflarestorage.com` or `http://minio:9000` |
| `FREELANE_CACHE_S3_BUCKET` | | Bucket name |
| `FREELANE_CACHE_S3_ACCESS_KEY_ID` | | Key with read, write and delete on the bucket |
| `FREELANE_CACHE_S3_SECRET_ACCESS_KEY` | | Its secret |
| `FREELANE_CACHE_S3_REGION` | `us-east-1` | Bucket region. R2 accepts the default. |
| `FREELANE_CACHE_S3_PREFIX` | `<org or owner/repo>/<scale set>/` | Key prefix. Each `freelaned` needs its own, because it owns the index stored there. |

The index (`index.json`) lives next to the archives, so a new `freelaned`
container with the same bucket and prefix keeps every cache.

## What a job can reach

GitHub scopes caches to a repository and a branch, and this cache does the
same:

- **Repository.** `freelaned` learns which repository each runner is working
  for from the scale set, which GitHub controls, and maps it to the runner
  container's address. Runner containers have no raw sockets, so a job can't
  borrow another runner's address. A request from any other address is
  refused.
- **Branch.** A job saves to its own ref and restores from its own ref first,
  then its pull request base and the default branch. The scopes come from the
  job's runtime token, which `freelaned` checks with GitHub once per job, so a
  forged token can't write to another branch.

A job only gets its own repository's caches, never another repository's, even
when one pool serves a whole organization.

## How it works

The runner hands every job GitHub's results service as `ACTIONS_RESULTS_URL`.
When `FREELANE_CACHE_URL` is set, `freelaned` gives runner containers
`ACTIONS_RESULTS_URL` pointing at itself, and the runner image's entrypoint
renames the variable the runner writes, so the container's value reaches the
job. The image refuses to start if a runner update ever stops the rename from
applying, instead of quietly skipping the cache.

`freelaned` answers the cache calls itself and forwards every other results
call, such as `actions/upload-artifact`, to GitHub unchanged. Uploads use the
same block protocol as GitHub's storage, so large archives upload in parallel
and downloads support ranges.

## Limits

- Docker layer caching works best with the shared BuildKit service (see
  [Docker builds](self-hosted-runners.md#docker-builds)), whose own cache
  persists. `cache-to: type=gha` from that service isn't served, because the
  request comes from BuildKit rather than a job's runner.
- Fixed pools don't get the cache: it relies on `freelaned` knowing each
  runner's job.
- Caches saved on GitHub aren't copied over. The first run of each key on the
  pool saves it again.
