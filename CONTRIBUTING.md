# Contributing

Freelane CI is built in the open for anyone who runs their own CI. Contributions
from people and coding agents follow the same rules, written in
[`AGENTS.md`](AGENTS.md). Read it first.

## Setup

You need Node 22+ (see `.node-version`) and Docker for the runner images.

```bash
git clone https://github.com/<you>/freelane-ci && cd freelane-ci
npm ci
npm run check   # typecheck, tests, build
```

## Layout

| Path | What lives there |
| --- | --- |
| `src/` | Router GitHub Action and `freelane` CLI (TypeScript) |
| `test/` | Vitest tests, one file per module |
| `dist/` | Committed build of `src/` that the Action runs; rebuild with `npm run check` |
| `schemas/` | JSON schema for `.freelane.yml`, the single source for config shape |
| `docker/` | Ephemeral runner and JIT broker images |
| `docs/` | User docs; `docs/adr/` holds architecture decisions |
| `examples/` | Config, workflow and Compose examples |
| `.claude/skills/` | Step-by-step guides for recurring tasks, used by agents and handy for people |

The Go control plane (`cmd/`, `internal/`), dashboard (`web/`) and API contract
(`proto/`) arrive as described in [ADR 0001](docs/adr/0001-tech-stack.md).

## Workflow

1. Open an issue or comment on one before large changes, so the design is
   agreed before code.
2. Write the failing test, make it pass, refactor.
3. Run the checks for what you touched.
4. Go through [`ship-pr`](.claude/skills/ship-pr/SKILL.md) before opening the
   PR. Every PR should be ready to merge as opened.

## Try it on your own pool

Point a fork at your own runners to test end to end:

1. Create a GitHub App and run the pool from
   [`examples/self-hosted/compose.yml`](examples/self-hosted/compose.yml)
   ([guide](docs/self-hosted-runners.md)).
2. Add a `self_hosted` provider to your fork's `.freelane.yml` with the same
   labels.
3. Push a branch and watch the route in the `runner` job.

Keep anything specific to your setup (org names, hosts, labels, secrets) in
your fork or `.env`, never in a PR.

## Skills

Skills in `.claude/skills/` cover recurring tasks: `ship-pr`, `write-adr`,
`add-provider`. When a PR introduces a new repeatable pattern, such as a runner
backend interface or a dashboard component, it adds the skill for extending it
in the same PR.
