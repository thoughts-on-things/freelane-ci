# Agent instructions

Freelane CI is an open-source, self-hosted GitHub Actions runner platform. These
rules apply to every change, by a person or an agent.

## Principles

- **Small and plain.** Write the least code that solves the problem clearly. No
  speculative abstractions, options or layers. Three similar lines beat a
  premature helper; a fourth means extract one.
- **DRY at the source.** Each fact lives in one place: config shape in the JSON
  schema, API shape in the protobuf, provider data in one table. Generate the
  rest; never hand-copy types across languages.
- **Explicit over clever.** Clear names, early returns, no magic. A comment says
  why, never what. Delete dead code instead of commenting it out.
- **Inject the outside world.** Pass clocks, HTTP clients, randomness and
  filesystems in (see `fetchImpl` in `src/self-hosted.ts` and `Now` in
  `internal/cache`). Core logic stays pure and testable without mocks of
  globals.
- **Fail loudly and early.** Validate input at the boundary, return errors with
  context, and never swallow one. No silent fallbacks that hide misconfiguration.
- **Secure by default.** Runner hosts execute untrusted code. Keep secrets out of
  job environments, logs and errors. Never route public repositories or fork PRs
  to self-hosted capacity. Treat every GitHub payload as untrusted input.
- **Few dependencies.** Prefer the standard library. Add a dependency only when it
  removes real complexity, and say why in the PR.
- **Built for every self-hoster.** Nothing in the repository belongs to one
  person's setup. Org names, hosts, domains, labels and secrets come from config
  or `.env`; examples use neutral values (`my-org`, `homelab`, `example.com`).

## Test-driven development

1. Write a failing test that states the behavior.
2. Make it pass with the simplest code.
3. Refactor with the test green.

Test behavior through public functions, not internals. Use fakes at the edges
(GitHub API, Docker, clouds) and keep them tiny. A bug fix starts with a test that
reproduces it. Don't skip, loosen or delete a test to get green.

## Stack

| Area | Tooling | Check |
| --- | --- | --- |
| Router action and `freelane` CLI (`src/`) | TypeScript, Node 22+, tsup, Vitest | `npm run check` |
| Control plane and agent (`cmd/`, `internal/`) | Go, standard library first, Postgres | `go test -race ./... && golangci-lint run` |
| Dashboard and web service (`web/`) | TypeScript, React, Vite, Vitest, Playwright; Node with no dependencies for `web/server` | `npm run check` in `web/` |
| API contract (`proto/`) | Protobuf + Connect, generated with `buf` | `buf lint && buf generate` |

`dist/` is committed for the GitHub Action. Rebuild it in the same commit as any
`src/` change; CI fails on a diff.

### TypeScript

- `strict` stays on. No `any`, no non-null `!` without a comment saying why.
- Named exports, small modules, plain functions; a class only when it owns state.
- Match the existing style: 2 spaces, double quotes, semicolons.

### Go

- `gofmt`, standard project layout: binaries in `cmd/`, code in `internal/`.
- Accept interfaces, return structs. Define an interface where it is consumed,
  only once there are two implementations or a test needs a fake.
- Wrap errors with `fmt.Errorf("doing x: %w", err)`. Pass `context.Context`
  first. No global state, no `init()` side effects.
- Table-driven tests with the standard `testing` package.

## Decisions

Record a choice that is costly to reverse (technology, protocol, data model) in
`docs/decisions.md`: a short section with the decision, why, and its cost. Keep
it current: change the section in the same PR as the code, and delete what no
longer holds.

## Pull requests

The repository is public, so a PR is a finished change, not a draft of one.

- Open it only when it is correct, tested, documented and passes every check
  locally.
- Review the full diff as a stranger would: cut what isn't needed, merge
  duplicated facts, and remove any personal or machine-specific detail.
- One focused change per PR. Unrelated cleanups go in their own PR.
- Conventional Commit titles (`feat:`, `fix:`, `docs:`, ...); release-please
  builds the changelog from them. Use `!` for breaking changes.
- Update `docs/` and the JSON schema in the same PR when behavior or config
  changes. Link sources when changing provider pricing or labels.
- Fill in `.github/PULL_REQUEST_TEMPLATE.md`. Keep the description short: what
  changed and why.
