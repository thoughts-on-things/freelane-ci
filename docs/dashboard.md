# Dashboard

`freelane-web` serves the dashboard for your [self-hosted pools](self-hosted-runners.md).
It answers the questions GitHub's own pages don't: does anything need me, are
the pools keeping up, and did a job wait on a pool or on itself.

| Screen | Question it answers |
| --- | --- |
| Now (`1`) | Does anything need me? Problems with their one action, jobs in progress, each pool's share of its capacity. |
| Machines (`2`) | Is there enough capacity? Pools, agents and their runners. Admins enroll (`e`) and revoke agents here. |
| Job | Did this job wait on the pool or on itself? Its time split into queued, waiting for a runner and running, with a link to its run on GitHub. |
| Access (`3`, admins) | Who signed in, and who changed which machines run jobs? The audit log, and signing everyone out (`x`). |

It flags these problems:

| Problem | What to do |
| --- | --- |
| **Pool is full:** jobs wait while the pool runs `max_runners` runners. | Raise `max_runners`, and slots on its agents. |
| **No agent has room:** jobs wait and no online agent serving the pool has a free slot. | Enroll another agent for the pool, or raise `FREELANE_SLOTS`. |
| **Runners are slow to start:** a job has waited two minutes with room in the pool. | Usually an image pull or an overloaded Docker host; check the agent's machine. |
| **Agent is offline:** an agent stopped reporting. | Check the machine, or revoke the agent if it's gone. |
| **Pool isn't listening:** no control plane replica holds the pool's listener. | Check that a server is running, and its logs for why the listener failed. |

Everything works from the keyboard: `1` and `2` switch screens, `j` and `k`
step through rows, `↵` opens one, `⌘K` (or `Ctrl K`) finds any job or command,
and each problem's action has its own key.

## What it knows

The control plane keeps every pool, agent, runner and job in Postgres, so the
dashboard survives restarts and shows the same thing from any replica. Finished
jobs are kept for `FREELANE_JOB_RETENTION_DAYS` (90 by default). Logs stay on
GitHub, one click away.

## Sign in

Every screen and API call needs a signed-in user, set by `FREELANE_AUTH` on
the server.

| Mode | Who gets in | Admins | Set |
| --- | --- | --- | --- |
| `github` | Members of `FREELANE_GITHUB_ORG`, or of `FREELANE_GITHUB_TEAM` in it, through the GitHub App's OAuth flow | Members of `FREELANE_GITHUB_ADMIN_TEAM`, and the logins in `FREELANE_ADMINS` | `FREELANE_GITHUB_CLIENT_ID`, `FREELANE_GITHUB_CLIENT_SECRET`, `FREELANE_GITHUB_ORG`, and an admin team or list |
| `proxy` | Whoever your authenticating proxy (oauth2-proxy, Authelia, Tailscale Serve, ...) names in a header | The user names in `FREELANE_ADMINS` | On web, `FREELANE_PROXY_USER_HEADER`; `FREELANE_ADMINS` on the server |

Both need `FREELANE_TRUSTED_PROXIES` on the server, set to web's addresses
([reverse proxies](security-model.md#behind-a-reverse-proxy)).

Everyone signed in can view everything. Only admins enroll and revoke agents,
read the audit log and sign everyone out, because an enrolled machine receives
the org's jobs and their secrets.

A GitHub sign-in lasts 12 hours. Every 15 minutes GitHub confirms the user's
membership and role again, so someone removed from the org or team is signed
out by their next request, live views included, and a changed role applies
then. To end every sign-in at once, an admin presses `x` on Access. Turn on
GitHub's "Require two-factor authentication" for the org to require 2FA:
GitHub then removes members without it, and the next check signs them out.

In proxy mode, `freelane-web` takes the header only from the addresses in
`FREELANE_TRUSTED_PROXIES` and passes the user on in its own `Freelane-User`
header, which it always drops from clients. The server reads that header only
from the web service. Put nothing between users and
the proxy that could set the header.

Requests that change something (enroll, revoke, sign out) must come from the
dashboard's own origin.

## Audit log

The control plane records every sign-in, refused sign-in, sign-out, lost
membership, enrollment token, enrollment and revocation, with who did it and
from which address. Admins read it on Access or through `AuditService`. It is
kept as long as jobs (`FREELANE_JOB_RETENTION_DAYS`), and each event is also
logged as an `audit` line.

## The web service

`freelane-web` serves the built app and forwards the API, sign-in and the
router's capacity reads to the server on the same origin, so the browser never
talks to the server directly and needs no CORS or cross-site cookies. It is
the deployment's one public address: put it behind TLS, and keep the server's
port 8080 on a private network, behind its own TLS proxy for agents. It is
stateless; run as many as you like.

For development, `npm run dev` in `web/` starts Vite with the same proxy to
`FREELANE_SERVER_URL` (default `http://127.0.0.1:8080`).

## API

The dashboard uses Connect services defined in [`proto/freelane/v1`](../proto/freelane/v1),
so any client that speaks Connect, gRPC or gRPC-Web can use them with a
session cookie:

| Service | What it does |
| --- | --- |
| `FleetService` | `Watch` streams the whole fleet now and after every change; `ListJobs` and `GetJob` read job history |
| `AgentsService` | Creates enrollment tokens and revokes agents (admins) |
| `SessionService` | Says who is signed in and whether they are an admin; `SignOutEveryone` ends every GitHub sign-in (admins) |
| `AuditService` | Reads the audit log (admins) |
| `CapacityService` | A pool's free slots, for the router; authenticated by a GitHub Actions OIDC token instead of a session |
