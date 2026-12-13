# Workstations

A workstation is your own computer, connected to Freelane to run **your own**
jobs. Point your workflows at GitHub's free minutes first and your computer
next, and CI costs nothing until both are used up. Your laptop takes jobs while
it's awake, plugged in and not paused, and the router stops sending it jobs the
moment it isn't.

Every job runs in a fresh guest that is thrown away afterwards:

| Jobs | Run in | Needs |
| --- | --- | --- |
| Linux | A container, as on a [server](self-hosted-runners.md) | Docker (Docker Desktop, OrbStack, Colima or Docker Engine) on macOS, Linux or Windows |
| macOS | A [Tart](https://tart.run) VM cloned per job | An Apple silicon Mac and `brew install cirruslabs/cli/tart`. macOS allows two VMs at once. |
| Windows | A Hyper-V VM on a throwaway differencing disk | Windows Pro or Enterprise with Hyper-V, and a base VM you prepare once |

## Turn them on

An admin adds a `workstations` block to the [pools file](self-hosted-runners.md#4-define-pools)
and restarts the server. Workstations need:

- GitHub sign-in (`FREELANE_AUTH=github`), so each one's owner is a GitHub login.
- `FREELANE_AGENT_URL`, the address computers connect to.
- Two more read permissions for the GitHub App, **Repository: Actions** and
  **Repository: Pull requests**, so the control plane can check who started
  each job before a workstation takes it (see [Only your jobs](#only-your-jobs)).
  Accept the new permissions on the App's installation.

```yaml
workstations:
  scope: my-org
```

| Field | Required | Meaning |
| --- | --- | --- |
| `scope` | yes | Org login, or `owner/name` for one repository |
| `enroll` | no | Who may connect a computer: `members` (default), or `admins` |
| `max_runners` | no | Most jobs at once on one person's workstations of one platform, default 4 |
| `image` | no | Runner image for Linux jobs, default the one built with the server |
| `runner_group_id` | no | Runner group, default 1. Keep **Allow public repositories** off for it. |

The control plane makes a pool for each person, platform and architecture as
their computers connect, such as `octocat-macos26-arm64`, and deletes it once
none of their computers offers it.

## Connect a computer

In the dashboard, open Machines, press **Add machine** and pick **This
computer**. It shows one command for your system:

```sh
curl -fsSL https://agents.example.com/agent/install.sh | sh     # macOS and Linux
irm https://agents.example.com/agent/install.ps1 | iex          # Windows, as administrator
```

It downloads `freelane-agent` from your control plane, checks its checksum and
runs `freelane-agent up`, which:

1. Shows a code and opens the dashboard's Connect page. Type the code there
   and approve. The computer becomes yours, and runs only your own jobs. No
   link carries the code, so no one can send you a link that makes their
   computer yours; never type a code someone sends you.
2. Finds what it can run: Docker for Linux jobs, Tart for macOS jobs (it pulls
   the image and boots it once to read its version), and an imported image for
   Windows jobs.
3. Installs a background service that starts when you log in, and waits for it
   to come online.

Run `up` again at any time to pick up newly installed Docker or Tart, or to
change a setting. `freelane-agent up -h` lists them:

| Flag | Default |
| --- | --- |
| `-linux-slots`, `-macos-slots`, `-windows-slots` | Jobs of each platform at once: 2 Linux (1 on small machines), 1 macOS, 1 Windows |
| `-macos-image` | `ghcr.io/cirruslabs/macos-tahoe-xcode:latest`. Any Tart image with the runner's dependencies works. |
| `-run-on-battery` | Off: jobs wait until you plug in |
| `-run-while-in-use=false` | Wait until you've been idle for `-idle-minutes` (10). macOS only; Windows and Linux can't tell. |
| `-no-service` | Serve in the foreground with `freelane-agent run` instead |

### Windows jobs

Make a Windows VM in Hyper-V with what your jobs need (Git, PowerShell 7, your
toolchains), an administrator account and PowerShell remoting on, then shut it
down and import its disk:

```powershell
freelane-agent image import C:\VMs\build.vhdx -user builder
```

It asks for the account's password, copies the disk, boots a copy to check it
and installs the service. Each job boots a VM on a differencing disk over that
copy, on the `Default Switch` (`-switch` to change), and deletes it when the job
ends. Import again to update the image.

## Day to day

```sh
freelane-agent status            # whether it takes jobs now, and why not
freelane-agent pause 2h          # take no new jobs for a while; no duration = until resumed
freelane-agent resume
freelane-agent uninstall         # remove its jobs and disconnect it; keeps the macOS and Windows images
```

The owner and admins can pause and resume a workstation on Machines too, which
says why each one is waiting: paused, on battery or in use. A running job
always finishes, and the computer stays awake until it does.

Logs are in `~/Library/Logs/Freelane/agent.log` on macOS,
`journalctl --user -u dev.freelane.agent` on Linux and
`%ProgramData%\Freelane\agent.log` on Windows. On Windows the agent runs as a
service from `%ProgramFiles%\Freelane`, its settings and credential are
readable only by administrators, and its commands run in an administrator
PowerShell. If someone removes the computer on Machines, `up` connects it
again.

## Route jobs to it

Add one `self_hosted` provider with `workstations: true` and list it after
`github`:

```yaml
providers:
  github:
    enabled: true
    free_minutes_per_month: 3000
  workstations:
    kind: self_hosted
    workstations: true
    freelane_url: https://ci.example.com

jobs:
  test:
    os: macos
    os_version: "26"
    providers: [github, workstations]
```

`freelane setup github-actions --workstations https://ci.example.com` writes
this for you. Each job goes to a workstation of **the person whose push or pull
request started the run**, matching its OS, version and architecture, while
one has a free slot. Otherwise the router moves on and says why in the job's
summary: none online, none for this platform, or all busy. The routing job
needs `permissions: id-token: write`, which `setup` adds.

[`examples/freelane-workstations.yml`](../examples/freelane-workstations.yml)
is a complete config.

## Only your jobs

Your computer runs code from your pushes and pull requests, with their secrets,
and it must never run anyone else's. Three locks keep it that way, and each
fails closed:

1. **Before a job is taken.** When GitHub offers a job to one of your pools,
   the control plane reads its workflow run from GitHub and takes the job only
   if it is a `push` you made, or a `pull_request` you wrote, to a private
   repository, started by you and re-run by no one else, with no code from a
   fork. Anything else is never accepted, so it never reaches your computer,
   its runner or its secrets: someone else's push, a re-run by a colleague,
   your label hardcoded in another person's workflow, a schedule,
   `workflow_dispatch`, `workflow_run`, `pull_request_target`, comments and
   labels on someone else's pull request. A refused job shows as **Refused**
   in the dashboard and stays queued on GitHub until someone cancels it.
2. **On your computer.** The agent starts only runners for its owner, and a
   hook in every guest fails the job before its first step unless the event
   is `push` or `pull_request` and both `GITHUB_ACTOR` and
   `GITHUB_TRIGGERING_ACTOR` are you.
3. **When routing.** The router offers your workstations only for your own
   pushes and pull requests, asks only for yours with the run's GitHub OIDC
   token, and never routes public repositories or fork pull requests to
   self-hosted capacity. Keep **Allow public repositories** off for the runner
   group too.

"Your own" means what you pushed: a push that merges a colleague's branch, or
commits a colleague pushed to your pull request before you pushed on top, run
as yours.

Jobs run in a guest with no access to your files, and the guest is destroyed
afterwards. Docker on macOS and Windows runs in its own VM; on Linux the
container shares your kernel, as on any self-hosted runner.

## Limits

- Workstations don't serve the [Actions cache](cache.md); `actions/cache`
  falls back to GitHub's.
- A job already queued for a workstation waits for it. If the computer goes to
  sleep first, the dashboard says so; cancel and re-run to send it elsewhere.
- Windows can't tell when you're using the computer, since the agent runs as a
  service.
- macOS Xcode images are tens of gigabytes; the first `up` takes a while.
