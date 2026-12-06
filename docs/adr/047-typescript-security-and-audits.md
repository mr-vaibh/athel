# ADR 047: TypeScript security: eslint-plugin-security, and a dependency audit per language

Status: Accepted (2026-12-06; M5.5 task 8; owner's M5.5-plan Q1 and Q2)

## Context
Doc 06's security gate asks for no new high or critical SAST finding, no secret and no new
vulnerable dependency. For Go these are gosec and govulncheck (ADR 040). The owner chose the
repo's own ESLint with `eslint-plugin-security` for TypeScript SAST (Q2) and allowed the package
registries' advisories (Q1).

## Decision
1. **SAST is the repo's ESLint with the security rules on**, when the repo has
   `eslint-plugin-security`. Its config loads the plugin; Athel turns on the rules that point at
   a real flaw (eval with an expression, child_process, non-literal require and RegExp, unsafe
   regex, buffer misuse, pseudo-random bytes, disabled escaping, CSRF order, timing attacks,
   bidi characters) and ignores inline disables. `detect-object-injection` and
   `detect-non-literal-fs-filename` flag most dynamic code; they stay with the repo's own config,
   not the security gate. Only findings new against the baseline count; other ESLint rules are
   the lint gate's. Without the plugin there is no SAST command: the secret scan still runs, and
   the gate needs the security owner (task 5).
2. **A dependency audit per language** in the language table: govulncheck for Go, `npm audit
   --json` for Node with a `package-lock.json` (pip-audit for Python, task 11). The audit runs
   when the task changes a manifest or lockfile; advisories already on base are named and do not
   fail (ADR 040), new ones are named with their package and the version that fixes them. An
   unreadable audit (a network error, an npm error object) is never a clean one.
3. **Audits are the only gate commands that read the network**: govulncheck, a package manager's
   `audit`, and pip-audit.

## Consequences
- pnpm and Yarn repos have no built-in audit yet (their JSON differs): a dependency change there
  leaves the gate unavailable and says why; a team can name its own audit in gates.yaml if it
  prints npm's format.

## Spec references
Doc 06 security-scan gate; ADR 023, ADR 040, ADR 043, ADR 046; M5.5-plan task 8, Q1, Q2.
