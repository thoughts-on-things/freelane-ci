# ADR 0002: Dashboard API as one live fleet stream

Status: proposed · 2026-12-07

## Context

The dashboard needs the pool's runners, the jobs they run and the problems that
need a person, live. [ADR 0001](0001-tech-stack.md) fixed Connect over
protobuf for the API and React, TanStack Router and Query, Tailwind and Radix
for the UI. It left open the shape of the API and where state lives.

`freelaned` already sees everything the dashboard needs in the scale set
messages it handles: each job's repository, workflow, runner and timestamps,
and GitHub's queue statistics. It has no database yet.

## Options

| | **One `Watch` stream of the whole fleet** | Unary calls per resource, polled | Event stream of changes |
| --- | --- | --- | --- |
| Client code | Replace state on each message | Cache, poll and merge per resource | Rebuild state from events, resync on reconnect |
| Latency | Immediate | One poll interval | Immediate |
| Payload | Whole fleet each time; small (bounded below) | Small per call | Smallest |
| Server code | One snapshot function | One handler per resource | Event log and replay |
| Fits TanStack Query | No: data is pushed | Yes | No |

## Decision

- **One server stream, `FleetService.Watch`.** It sends the whole fleet on
  connect, after every change, and every 15 seconds. The refresh lets problems
  that come from time passing appear, keeps proxies from closing an idle
  stream, and shows the daemon is alive.
- **State in memory, bounded.** Live jobs, the last 100 finished jobs and 60
  minutes of per-minute load. A restart starts empty; GitHub keeps history.
- **Problems are derived in Go**, next to the data, so alerts and a CLI can reuse
  them later. The UI only words verdicts and lays them out.
- **No TanStack Query.** Pushed snapshots go into one store read with
  `useSyncExternalStore`. Radix is used only where accessibility is hard to get
  right by hand, the command palette's dialog.
- **The build is committed** in `web/dist` and embedded with `go:embed`, like
  the Action's `dist/`, so `go install` gives the full dashboard and CI checks
  the build matches the source.

### Why

- A bounded snapshot is a few kilobytes. Sending it whole removes merge and
  resync logic on both ends.
- Persisting history is a data model decision of its own. It waits until there
  is a feature that needs more than the last hour, such as spend over a month.

### Costs

- Each change resends unchanged data. If fleets grow to thousands of runners, a
  diff stream replaces this one in a new ADR.
- Nothing survives a restart, so the dashboard can't answer questions about
  last week yet.
