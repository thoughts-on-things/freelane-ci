---
name: write-adr
description: Record an architecture decision in docs/adr. Use when choosing a technology, protocol, data model or other hard-to-reverse design.
---

# Write an ADR

An ADR records one decision so later contributors know what was chosen and why.
Write one when a choice is costly to reverse or will shape other code. Skip it
for anything a PR description covers.

1. Number it after the highest file in `docs/adr/`: `NNNN-short-title.md`.
2. Use this shape and keep it to a page:

   ```markdown
   # ADR NNNN: Title

   Status: proposed · YYYY-MM-DD

   ## Context
   The problem and the constraints that matter. Facts, with links.

   ## Options
   A table comparing two to four real options on the criteria that decide it.

   ## Decision
   What we chose, in a few bullets.

   ### Why
   ### Costs
   ```

3. Link primary sources for every external claim.
4. Open it as `proposed`. Flip to `accepted` once maintainers agree. To change a
   decision later, write a new ADR and mark the old one
   `superseded by NNNN`; never rewrite history in place.
