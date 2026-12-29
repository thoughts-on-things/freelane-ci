# Providers

Freelane's first provider model is GitHub Actions compatible runner labels.
Built-in labels follow each provider's public runner documentation.

List supported adapters:

```bash
freelane providers list
```

## OS versions

Without `os_version`, a job gets each provider's latest image (the labels
below). Set `os_version` on a job when it needs a specific image, for example
Xcode 27 on macOS 27:

```yaml
jobs:
  ios:
    os: macos
    os_version: "27"
    providers: [blacksmith, github]
```

Freelane then picks only providers that offer that version, so `paid` and
fallback rules still apply. A provider without it is skipped, and the job fails
to route when none has it.

| `os_version` | GitHub | Blacksmith | Ubicloud | WarpBuild | Namespace | Zipline |
| --- | --- | --- | --- | --- | --- | --- |
| macOS `15` | `macos-15`, `macos-15-intel` | `macos-15` | | `macos-15` | `macos-sequoia` |
| macOS `26` | `macos-26`, `macos-26-intel` | `macos-26` | | `macos-26` | `macos-tahoe` |
| macOS `27` | `xcode-27` | `macos-27` | | | |
| Ubuntu `22.04` | yes | yes | yes | x64 only | yes |
| Ubuntu `24.04` | yes | yes | yes | yes | yes | yes |
| Ubuntu `26.04` | yes | yes | yes | yes | yes | yes |
| Windows `2022` | yes | | | yes | yes |
| Windows `2025` | yes | yes | | yes | |

macOS jobs default to `arch: arm64`. Only GitHub has Intel Macs (`arch: x64`).

## GitHub

Default labels:

- `ubuntu-latest`
- `ubuntu-24.04-arm`
- `windows-latest`
- `macos-latest`
- `macos-26-intel` (`arch: x64`)

GitHub names its macOS 27 image after Xcode: `os_version: "27"` routes to
`xcode-27`.

Sources: [GitHub-hosted runners reference](https://docs.github.com/en/actions/reference/runners/github-hosted-runners),
[Xcode 27 image](https://github.blog/changelog/2026-10-16-xcode-27-runner-image-generally-available/)

Standard runners are free in public repositories. Private repositories include
2,000 minutes per month on Free, 3,000 on Pro and Team, and 50,000 on
Enterprise Cloud; `setup --github-plan` uses these values. Overage is billed
per minute by SKU, for example $0.006 for Linux 2-core x64. GitHub's docs no
longer publish minute multipliers, so Freelane still uses the last documented
values against the included quota: 2x for Windows and 10x for macOS.

Sources: [GitHub Actions billing](https://docs.github.com/en/billing/concepts/product-billing/github-actions),
[Actions runner pricing](https://docs.github.com/en/billing/reference/actions-runner-pricing)

## Blacksmith

Generated labels include:

- `blacksmith-2vcpu-ubuntu-2404`
- `blacksmith-4vcpu-ubuntu-2404-arm`
- `blacksmith-4vcpu-windows-2025`
- `blacksmith-6vcpu-macos-latest`
- `blacksmith-12vcpu-macos-27` (`os_version: "27"`)

Source: [Blacksmith instance types](https://docs.blacksmith.sh/blacksmith-runners/overview)

Blacksmith's 3,000-minute free tier is measured in normalized x64 2-vCPU
minutes. Freelane applies Blacksmith's documented ratios when planning and when
syncing usage: ARM is 0.625x and Windows is 2x before vCPU scaling; a 6-vCPU
macOS minute consumes 20 normalized minutes.

When Blacksmith is configured with `free_credit_usd_per_month`, Freelane uses
$0.004 per minute for 2-vCPU Linux x64, $0.0025 for ARM, $0.008 for Windows,
and $0.08 for 6-vCPU macOS. Larger runners scale linearly by vCPU.

Source: [Blacksmith pricing](https://www.blacksmith.sh/pricing)

## Ubicloud

Generated labels include:

- `ubicloud-standard-2`
- `ubicloud-standard-8`
- `ubicloud-standard-4-arm`

Ubicloud is Linux-only in the current adapter.

Ubicloud includes $2.50 of free credit per month. Standard runners cost
$0.00125 per minute per 2 vCPU on both x64 and ARM (effective 2026-09-01).
Premium runners cost $0.002 per minute per 2 vCPU and are enabled by default
for new accounts. If premium is enabled, Freelane's burn estimates for Ubicloud
are 1.6x too low; disable premium or lower `free_credit_usd_per_month`
accordingly.

Sources: [Ubicloud runner types](https://www.ubicloud.com/docs/github-actions-integration/runner-types),
[Ubicloud pricing](https://www.ubicloud.com/docs/about/pricing)

## WarpBuild

Generated labels include:

- `warp-ubuntu-latest-x64-2x`
- `warp-ubuntu-latest-arm64-4x`
- `warp-windows-latest-x64-4x`
- `warp-macos-latest-arm64-6x`

WarpBuild's $10 free credit is a one-time signup grant, not a monthly
allowance, so the starter config sets `free_credit_usd_per_month: 0`. Pricing
is $0.004 per minute for 2x Linux x64, $0.003 for 2x ARM, $0.016 for 4x
Windows (the smallest Windows size), and $0.08 for 6x macOS. Larger runners
scale linearly by vCPU.

Sources: [WarpBuild cloud runners](https://www.warpbuild.com/docs/ci/cloud-runners),
[WarpBuild pricing](https://www.warpbuild.com/pricing)

## Namespace

Generated labels include:

- `nscloud-ubuntu-24.04-amd64-4x8`
- `nscloud-ubuntu-24.04-arm64-4x8`
- `nscloud-windows-2022-amd64-4x8`
- `nscloud-macos-sequoia-arm64-6x14`

Namespace names macOS images: Sequoia is `os_version: "15"`, Tahoe `"26"`.

One Namespace unit minute is 1 vCPU with 2 GB of RAM for one minute. Windows
consumes units at 2x and macOS at 10x. Built-in labels use 2 GB per vCPU on
Linux and Windows.

Sources: [Namespace runner configuration](https://namespace.so/docs/reference/github-actions/runner-configuration),
[Namespace billing](https://namespace.so/docs/workspaces/billing-and-limits)

You can also use a profile:

```yaml
providers:
  namespace:
    enabled: true
    profile: default
```

## Zipline

Generated labels include:

- `zipline-2vcpu`
- `zipline-8vcpu`
- `zipline-4vcpu-ubuntu-2604` (`os_version: "26.04"`)

Zipline is Linux x64 only, from 2 to 64 vCPU. Labels without a version run
Ubuntu 24.04; there is no 22.04 image.

One Zipline unit minute is 1 vCPU for one minute, memory included. Each month
includes 12,000 of them on any size, so set `unit_minutes_per_month: 12000`.
After that a vCPU-minute costs $0.001, so 2 vCPU is $0.002 per minute.

Sources: [Zipline runner sizes](https://zipline.fast/docs/sizes),
[Zipline pricing](https://zipline.fast/pricing)

## Self-hosted

Any provider with `kind: self_hosted` routes to your own runners. Freelane picks
it only while the pool has a free runner. Otherwise the job falls through to
the next provider in the job's list, so a typical chain is
`[pool, blacksmith, github]`: your runners first, free credits next,
GitHub-hosted last.

```yaml
providers:
  pool:
    kind: self_hosted
    labels: [self-hosted, linux, x64, freelane-pool]
    os: linux
    arch: x64
    os_version: "24.04" # optional; jobs that set os_version need a match
    vcpu: 2
    scope: org        # org runners; omit for repository runners
    owner: my-org     # defaults to the repository owner
    max_concurrency: 1
    max_queue: 0
```

`labels` become the job's `runs-on` array, so workflows read the
`<alias>_runs_on` output with `fromJSON(...)`. `migrate` and `setup` do this
automatically when a job lists a self-hosted provider.

The pool is skipped when:

- the repository is public, unless `allow_public: true`
- the event is a pull request from a fork
- the job sets `needs_docker: true`
- the job's os, arch or `min_vcpu` doesn't fit the pool
- the job sets `os_version` and the pool doesn't set the same one
- no slot is free

Freelane works out free slots when the action runs:

| Mode | Input | Free slots |
| --- | --- | --- |
| Freelane pool | `freelane_url` | the control plane's count: the pool's room to start runners, less jobs already waiting for one, across every repository |
| Live runners | `runners_token` | idle online runners with every label, minus this repository's queued jobs for those labels |
| Token only | `token` | `max_concurrency` minus this repository's queued and running jobs for those labels |
| No token (CLI preview) | none | `max_concurrency`, default 1 |

Set `require_runner_state: true` to use a pool only when `runners_token` is
available. Without it, Freelane can't tell an offline or not-yet-created pool
from a busy one, and jobs could wait for a runner that never comes.

`max_queue` lets that many extra jobs wait for a busy runner instead of
falling through. A batch plan uses one slot per job, so set `max_queue` when
sequential jobs (`needs:`) should share one runner.

`runners_token` must list self-hosted runners: a GitHub App installation token
with Self-hosted runners read (organization) or Administration read
(repository), usually from `actions/create-github-app-token`. If the runner API
fails, Freelane skips self-hosted providers for that run rather than send jobs
to a pool it can't see. Token-only mode can't see other repositories or
offline runners. Use live runners mode when several repositories share a pool.

Set `freelane_url` for a pool that Freelane's own [control plane](self-hosted-runners.md)
runs. It starts runners on demand, so an idle pool has no runners online and
the runner API can't tell its room; the router asks the control plane instead,
with the workflow's GitHub OIDC token, so the routing job needs
`permissions: id-token: write` and no `runners_token`. `pool` names the pool
and defaults to the provider's single label. The control plane refuses public
repositories even with `allow_public`. See
[Route jobs to a pool](self-hosted-runners.md#6-route-jobs-to-a-pool).

```yaml
providers:
  homelab:
    kind: self_hosted
    labels: [linux-arm]   # the pool's name, its only label
    os: linux
    arch: arm64
    freelane_url: https://ci.example.com
```

For runners you manage yourself, see [Self-hosted runners](self-hosted-runners.md)
for the runner image.

Set `workstations: true` with `freelane_url`, and no labels, os or arch, to
route to the [workstations](workstations.md) of the person who started the
run: each job goes to one of their computers that runs its OS, version and
architecture while it has a free slot. Re-runs by someone else skip it.

```yaml
providers:
  workstations:
    kind: self_hosted
    workstations: true
    freelane_url: https://ci.example.com
```

Macs you manage yourself work like any pool, with runners you register: give
the provider `os: macos`, `arch: arm64` and the `os_version` the Macs run, and
pass `runners_token` so Freelane sees which are idle.

Example: [examples/freelane-self-hosted.yml](../examples/freelane-self-hosted.yml)
and [the routed workflow](../examples/github-actions/freelane-self-hosted.yml).
