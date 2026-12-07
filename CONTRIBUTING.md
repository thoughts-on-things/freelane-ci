# Contributing

Freelane CI is built in the open for anyone who runs their own CI. Contributions
from people and coding agents follow the same rules, written in
[`AGENTS.md`](AGENTS.md). Read it first.

## Setup

You need Node 22+ (see `.node-version`), Go (see `go.mod`) and Docker for the
images.

```bash
git clone https://github.com/<you>/freelane-ci && cd freelane-ci
npm ci
npm run check                       # TypeScript: typecheck, tests, build
go test ./... && golangci-lint run  # Go
cd web && npm ci && npm run check   # Dashboard: lint, tests, build
npx playwright install chromium && npm run e2e  # Dashboard in a browser
```

Run the dashboard against a local `freelaned` with `npm run dev` in `web/`.
After changing `proto/`, run `npm run generate` in `web/`.

## Layout

| Path | What lives there |
| --- | --- |
| `src/` | Router GitHub Action and `freelane` CLI (TypeScript) |
| `test/` | Vitest tests, one file per module |
| `dist/` | Committed build of `src/` that the Action runs; rebuild with `npm run check` |
| `schemas/` | JSON schema for `.freelane.yml`, the single source for config shape |
| `cmd/freelaned/` | Autoscaler daemon: config, GitHub App auth, wiring (Go) |
| `internal/` | Go packages: `autoscaler` (scaling logic, backend interface), `docker` (Docker backend), `fleet` (what the dashboard shows), `dashboard` (HTTP API and files), `cache` (Actions cache server and stores), `api` (generated from `proto/`) |
| `proto/` | API contract; `buf` generates Go into `internal/api` and TypeScript into `web/src/gen` |
| `web/` | Dashboard (React); `web/dist/` is its committed build, embedded in `freelaned` |
| `docker/` | Runner, JIT broker and daemon images |
| `docs/` | User docs; `docs/adr/` holds architecture decisions |
| `examples/` | Config, workflow and Compose examples |

## Workflow

1. Open an issue or comment on one before large changes, so the design is
   agreed before code.
2. Write the failing test, make it pass, refactor.
3. Run the checks for what you touched.
4. Review your own diff against the PR rules in `AGENTS.md`. Every PR should be
   ready to merge as opened.

## Try it on your own pool

Freelane never routes public repositories to self-hosted runners, so test end
to end from a private repository you own:

1. Create a GitHub App and run the pool from
   [`examples/self-hosted/compose.yml`](examples/self-hosted/compose.yml)
   ([guide](docs/self-hosted-runners.md)).
2. Add a `self_hosted` provider with the pool's labels to that repository's
   `.freelane.yml`.
3. Point its workflow at your branch (`uses: <you>/freelane-ci@<branch>`) and
   check the route the Action reports.

Keep anything specific to your setup (org names, hosts, labels, secrets) out of
PRs.

## Adding a hosted provider

Collect labels, sizes, prices and free allowances from the provider's docs, with
a link for each. Write tests first, then update:

- `src/providers.ts`: runner factory, base prices, quota burn
- `src/provider-list.ts`: row for `freelane providers list`
- `src/github-usage.ts`: `inferProvider` pattern for usage history
- `docs/providers.md`: labels, pricing and source links

Return `undefined` for an unsupported OS or arch rather than guessing a label.
Self-hosted capacity is a `kind: self_hosted` provider in config, not a new
built-in provider.
