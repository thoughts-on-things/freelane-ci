# Dashboard

`freelaned` serves a dashboard for its runner pool at `http://127.0.0.1:7878`.
It answers the questions GitHub's own pages don't: does anything need me, is
the pool keeping up, and did a job wait on the pool or on itself.

| Screen | Question it answers |
| --- | --- |
| Now (`1`) | Does anything need me? Problems with their one action, jobs in progress, busy runners over the last hour. |
| Machines (`2`) | Is there enough capacity? Each runner and its job, and the variables that configure the pool. |
| Job | Did this job wait on the pool or on itself? Its time split into queued, waiting for a runner and running, with a link to its run on GitHub. |

It flags two problems:

- **Pool is full:** jobs wait while every runner the pool may start is busy.
  Raise `FREELANE_MAX_RUNNERS`.
- **Runners are slow to start:** a job has waited two minutes with room in the
  pool, usually an image pull or an overloaded Docker host.

Everything works from the keyboard: `1` and `2` switch screens, `j` and `k`
step through rows, `↵` opens one, `⌘K` (or `Ctrl K`) finds any job, and each
problem's action has its own key.

## What it knows

The dashboard shows what `freelaned` has seen since it started. It keeps state
in memory only: live jobs, the last 100 finished ones and an hour of load. Logs
and full history stay on GitHub, one click away.

## Reach it

| Variable | Default | Meaning |
| --- | --- | --- |
| `FREELANE_DASHBOARD_ADDR` | `127.0.0.1:7878`, or `:7878` in the image | Where the dashboard and its API listen |

The dashboard has no login. It is read-only, but it shows repository and job
names, so keep it private:

- On the host itself, the default is enough.
- In Docker, publish the port to the host's loopback only, as
  [`examples/self-hosted/autoscaler.yml`](../examples/self-hosted/autoscaler.yml)
  does (`127.0.0.1:7878:7878`).
- From elsewhere, put it behind a reverse proxy or VPN that authenticates you.
  Never publish it to the internet as is.

## API

The dashboard reads one Connect server stream, `freelane.v1.FleetService/Watch`,
defined in [`proto/freelane/v1/fleet.proto`](../proto/freelane/v1/fleet.proto).
It sends the whole fleet at once and again after every change, so any client
that speaks Connect, gRPC or gRPC-Web can follow the pool:

```bash
curl -sN -X POST http://127.0.0.1:7878/freelane.v1.FleetService/Watch \
  -H 'Content-Type: application/connect+json' \
  --data-binary @<(printf '\x00\x00\x00\x00\x02{}')
```
