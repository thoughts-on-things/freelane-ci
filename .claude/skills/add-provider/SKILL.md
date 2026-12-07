---
name: add-provider
description: Add or update a hosted runner provider (labels, pricing, quota) in the router. Use for new providers or provider price and label changes.
---

# Add or update a hosted provider

Provider facts come from the provider's public docs. Collect the runner labels,
supported OS, arch and sizes, per-minute prices and any free allowance, with a
link for each, before writing code.

Start with tests (`test/resolve.test.ts`, `test/provider-list.test.ts`,
`test/github-usage.test.ts`), then touch:

| File | What to change |
| --- | --- |
| `src/providers.ts` | Runner factory in `providerFactories`, base prices in `basePriceFor`, quota burn in `unitBurn` if the provider bills in normalized minutes |
| `src/provider-list.ts` | Summary row for `freelane providers list` |
| `src/github-usage.ts` | `inferProvider` pattern so usage history attributes jobs to it |
| `schemas/freelane.schema.json` | Only if the provider needs new config fields |
| `docs/providers.md` | Labels, pricing and source links |

Rules:

- Labels and prices change. Every number in the PR links its source.
- Return `undefined` for unsupported OS or arch; never guess a label.
- Run `npm run check` and commit the rebuilt `dist/`.
- Self-hosted capacity is a `kind: self_hosted` provider in config, not a new
  built-in provider.
