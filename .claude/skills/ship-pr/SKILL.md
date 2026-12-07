---
name: ship-pr
description: Final gate before opening a pull request in this public repository. Use whenever a change is ready to become a PR.
---

# Ship a PR

The repository is public. A PR is read by strangers the moment it opens, so it
must already be the final version. Work through every step; stop and fix
anything that fails.

1. **Scope.** `git diff origin/main --stat`. One focused change. Move unrelated
   edits to their own branch.
2. **Tests first.** Every behavior change has a test that failed before it and
   passes now. No skipped, loosened or deleted tests.
3. **Checks.** Run the check for each area you touched (see the Stack table in
   `AGENTS.md`). For `src/` changes, `npm run check` rebuilds `dist/`; commit it.
4. **Self-review.** Read the full diff as a reviewer would:
   - Is there a simpler version? Delete code that isn't needed.
   - Any duplicated fact that should live in one place?
   - Any secret, hostname, personal name, org or machine detail? Use neutral
     examples (`my-org`, `homelab`, `example.com`).
   - Errors carry context; nothing swallowed.
5. **Docs.** Behavior or config changed: update `docs/`, the JSON schema and
   examples in the same PR. Provider data changed: link the source.
6. **Title.** Conventional Commit (`feat:`, `fix:`, `docs:`, `refactor:`,
   `chore:`, `ci:`). Add `!` for a breaking change. release-please builds the
   changelog from it.
7. **Body.** Fill in `.github/PULL_REQUEST_TEMPLATE.md`: what changed and why,
   in a few lines. Name any new dependency and why it earns its place.

Open the PR only when all seven hold.
