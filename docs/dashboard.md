# Dashboard

`freelane-web` serves the dashboard for your [self-hosted pools](self-hosted-runners.md).
It answers the questions GitHub's own pages don't: does anything need me, is
there enough room, and did a job wait on Freelane or on itself.

It uses four words throughout: a **label** is what a workflow asks for in
`runs-on` (a pool in `pools.yaml`), a **machine** runs the Freelane agent, a
**slot** is room for one job on a machine, and a **job container** is the
runner a slot starts for one job.

| Screen | Question it answers |
| --- | --- |
| Now | Does anything need me? See problems and fixes, inspect the live fleet, follow jobs by label and check the slot timeline over 30 minutes, 6 hours or 24 hours. Before the first job, Now shows the remaining setup steps. |
| Machines | Is there enough room? Each label with its limits, each machine with its slots and how busy it was. Admins add and remove machines here, and members add their own computers as [workstations](workstations.md), then pause or resume them. |
| Job | Did this job wait on Freelane or on itself? Its time split into queued on GitHub, waiting for a machine and running, with a link to its run on GitHub. |
| Access (admins) | Who signed in, and who changed which machines run jobs? The audit log, and signing everyone out. |

In **Rack**, pick a machine to see its slots. Each layer represents one slot.
Lime means busy, mint means ready, and amber means the container is starting
or being removed. Choose **Expand slots** to open a running job directly from
its layer. The rack draws the first six slots per machine. The panel lists
every slot on the selected online machine. **List** keeps the same selection
in a compact view.

Select the machine name in the panel or on a job to open its entry in
**Machines**. Select a label to see the machines configured for it, including
offline machines. Both filters are part of the URL, so you can share the
view. Choose **Show all machines** to clear the filter. The bars beside each
machine show the share of its slots in use each hour over the last day.

Below the fleet, the timeline shows when jobs waited for a machine (hatched)
and when they ran. Open any bar for the job's timing and GitHub link.
When GitHub omits the assignment time, the job shows one combined queue
duration. History reads cover up to 5,000 jobs plus the live fleet.

During setup, pick a workflow label to preview its `runs-on` line and check
for an online machine with the required architecture.
**Add a machine** starts with that label selected.

**Add machine** creates a single-use token and writes the whole `docker run`
command for the new machine, with the labels and slots picked, then waits for
it to connect. The command names the agent image of the control plane's
version and the address in `FREELANE_AGENT_URL`; without them it leaves
placeholders to fill in. Under **This computer**, it gives a member the one
command that installs `freelane-agent` and connects their computer as a
[workstation](workstations.md); they type the code the terminal shows on the
Connect page (`/device`) and approve it. A job a workstation turned down as
not its owner's own shows as **Refused**.

## Problems

| Problem | What to do |
| --- | --- |
| **A label is at its limit:** jobs wait while the label runs `max_runners` jobs. | Raise `max_runners`, with enough machine slots to match. |
| **No machine can run a label's jobs:** no online machine of its architecture serves it. | Add a machine for the label. |
| **Machines for a label are full:** jobs wait and every slot serving it is busy. | Add a machine, or raise `FREELANE_SLOTS` on one. |
| **A job is slow to start:** it has waited two minutes with room for it. | Usually an image pull or an overloaded Docker host; check the machine. |
| **A machine is offline**, or hasn't connected since it was added. | Check the machine, or remove it if it's gone. Workstations sleep and travel, so this never shows for them. |
| **A workstation is away:** its owner's jobs wait while it's asleep, paused, on battery or in use. | Wait for it, or cancel and re-run the jobs to send them elsewhere. |
| **GitHub isn't sending a label's jobs:** no control plane replica holds its listener. | Check that a server is running, and its logs for why the listener failed. |

Everything works from the keyboard. `?` lists the shortcuts: `g n`, `g m` and
`g a` switch screens, `j` and `k` step through jobs, `↵` opens one, `f` opens
the top problem's fix, `a` adds a machine, and `⌘K` (or `Ctrl K`) finds any
job, label, machine or command.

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

Everyone signed in can view everything. Only admins add and remove machines,
read the audit log and sign everyone out, because an enrolled machine receives
the org's jobs and their secrets.

A GitHub sign-in lasts 12 hours. Every 15 minutes GitHub confirms the user's
membership and role again, so someone removed from the org or team is signed
out by their next request, live views included, and a changed role applies
then. To end every sign-in at once, an admin signs everyone out on Access. Turn on
GitHub's "Require two-factor authentication" for the org to require 2FA:
GitHub then removes members without it, and the next check signs them out.

In proxy mode, `freelane-web` takes the header only from the addresses in
`FREELANE_TRUSTED_PROXIES` and passes the user on in its own `Freelane-User`
header, which it always drops from clients. The server reads that header only
from the web service. Put nothing between users and
the proxy that could set the header.

Requests that change something (add or remove a machine, sign out) must come from the
dashboard's own origin.

## Audit log

The control plane records every sign-in, refused sign-in, sign-out, lost
membership, enrollment token, enrollment and revocation, with who did it and
from which address. Admins read it on Access or through `AuditService`.
Search by actor, event, machine name or IP address. The filters, search
and count of refusals today apply to loaded events. Choose **Load older**
to include earlier events.

The audit log is kept as long as jobs (`FREELANE_JOB_RETENTION_DAYS`), and each event is also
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
| `FleetService` | `Watch` streams the whole fleet now and after every change; `ListJobs` (optionally only jobs active since a time) and `GetJob` read job history |
| `AgentsService` | Creates enrollment tokens, with the agent address and image to put in the command, and revokes agents (admins) |
| `SessionService` | Says who is signed in and whether they are an admin; `SignOutEveryone` ends every GitHub sign-in (admins) |
| `AuditService` | Reads the audit log (admins) |
| `CapacityService` | A pool's free slots, for the router; authenticated by a GitHub Actions OIDC token instead of a session |
