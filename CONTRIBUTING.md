# Contributing

Freelane CI is built in the open for anyone who runs their own CI. Contributions
from people and coding agents follow the same rules, written in
[`AGENTS.md`](AGENTS.md). Read it first.

## Setup

You need Node 22+ (see `.node-version`), Go (see `go.mod`), Postgres 16+ for
the Go tests, and Docker for the images.

```bash
git clone https://github.com/<you>/freelane-ci && cd freelane-ci
npm ci
npm run check                       # TypeScript: typecheck, tests, build
docker run -d -p 5432:5432 -e POSTGRES_PASSWORD=postgres postgres:16-alpine
export FREELANE_TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5432/postgres
go test -race ./... && golangci-lint run  # Go
cd web && npm ci && npm run check   # Dashboard: lint, tests, build
npx playwright install chromium && npm run e2e  # Dashboard in a browser
```

Run the dashboard against a local `freelane-server` with `npm run dev` in
`web/`. Each Go test that needs Postgres creates and drops its own database, so
tests run in parallel against one server.
After changing `proto/`, run `npm run generate` in `web/`.

## Layout

| Path | What lives there |
| --- | --- |
| `src/` | Router GitHub Action and `freelane` CLI (TypeScript) |
| `test/` | Vitest tests, one file per module |
| `dist/` | Committed build of `src/` that the Action runs; rebuild with `npm run check` |
| `schemas/` | JSON schema for `.freelane.yml`, the single source for config shape |
| `cmd/freelane-server/` | Control plane: config and wiring (Go) |
| `cmd/freelane-agent/` | Node agent: config, enrollment and wiring (Go) |
| `internal/` | Go packages: `store` (Postgres and migrations), `pool` (scale set listeners under leases), `dispatch` (agent streams, runner placement), `console` (dashboard API and fleet view), `auth` (sign-in), `agent` and `docker` (the agent's loop and Docker Engine client), `cache` (the agent's Actions cache proxy), `archives` (cache index), `github`, `s3`, `token`, `janitor`, `server` (wiring), `api` (generated from `proto/`) |
| `proto/` | API contract; `buf` generates Go into `internal/api` and TypeScript into `web/src/gen` |
| `web/` | Dashboard (React) in `src/`, and the `freelane-web` service that serves it and proxies the API in `server/` |
| `docker/` | Server, agent, web and runner images |
| `docs/` | User docs; `docs/decisions.md` records the decisions that are costly to reverse |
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

1. Create a GitHub App, run the control plane and an agent from
   [`examples/self-hosted/`](examples/self-hosted/)
   ([guide](docs/self-hosted-runners.md)).
2. Add a `self_hosted` provider with the pool's name and `freelane_url` to that
   repository's `.freelane.yml`.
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
