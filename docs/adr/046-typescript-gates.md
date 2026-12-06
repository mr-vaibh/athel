# ADR 046: TypeScript and JavaScript gates

Status: Accepted (2026-12-06; M5.5 task 7; owner: Jest, Vitest and `node:test`)

## Context
With the language table (ADR 043), the shared readers (task 4) and the install step (ADR 045), a
Node repo's gates can run its own tools and be judged like Go's. Doc 06 asks for the same checks
in every language; no spec text names Node tools.

## Decision
1. **The repo's own tools first, its scripts after.** For each gate the first option the repo can
   run is used:
   - format: Prettier `--list-different` (prints nothing when clean), else `npm run format:check`;
   - lint: ESLint `--format json` (read into lint lines, so new findings are compared with the
     baseline as for any linter), else `npm run lint`;
   - build: `npm run build`, else `tsc --noEmit` with a tsconfig; types: `npm run typecheck`,
     else the same `tsc`;
   - unit: Jest `--json --outputFile`, Vitest's JUnit reporter, or `node --test` with its JUnit
     reporter when the test script runs `node --test`, else `npm run test` by exit code;
   - coverage: lcov from Jest, from Vitest when `@vitest/coverage-v8` is installed, or from
     `node --test --experimental-test-coverage` (checked on Node 26);
   - complexity: ESLint's core `complexity` (15) and `max-lines-per-function` (80) rules, doc 06's
     limits, with inline disables ignored; only findings new against the baseline fail.
2. **Tools run from the worktree's `node_modules/.bin`.** The gate runner finds a command with a
   path in the worktree. The parser no longer reads `node_modules/.bin` (or `.venv/bin`) files as
   the repo's scripts: pnpm writes shell wrappers there, which would make every gate unreadable.
   The classifier trusts only the tools it knows there (ADR 042).
3. **No flaky re-run for these runners yet.** Go's re-runs a regressed test on a base checkout;
   for Node that checkout would need its own install. Until then a regressed test simply counts,
   the strict side. Backlog.

## Consequences
- A repo using another runner (Mocha, AVA) gets its test script judged by exit code, and no
  coverage command: the coverage gate is unavailable and says so.
- A plain JavaScript repo with no build script and no tsconfig has no build command: the gate is
  unavailable (doc 06: never waivable), and the plan must add one.

## Spec references
Doc 06 gate table; FR-BUILD-009; ADR 025, ADR 042, ADR 043, ADR 045; M5.5-plan task 7.
