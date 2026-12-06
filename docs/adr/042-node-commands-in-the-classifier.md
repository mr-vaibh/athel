# ADR 042: Node commands in the classifier

Status: Accepted (2026-12-06; M5.5 task 2, under the approved M5.5 plan, G9)

## Context
M5.5 makes the quality gates work in TypeScript repos. Every gate command and every agent
command passes the classifier (ADR 023), which knew almost nothing about Node:
- `npm run <script>` was local (W0) whatever the script did. A Makefile target or a local
  script is expanded into the commands it runs; a package.json script was not, so
  `npm run deploy` could hide `kubectl delete`.
- `npm install`, `npm ci` and `npm audit` were local, though they read the npm registry.
- `node --test`, ESLint, Prettier, `tsc`, Jest and Vitest were unknown commands, so a gate
  could not run them and QA could not run `node --test`.

## Decision
1. **Scripts are judged by their body.** `npm run x`, `npm test` and `npm start` (and the other
   run verbs), and `pnpm x` and `yarn x` for a script name, expand into the script's commands
   from `package.json`, with its pre and post scripts. `--prefix`, `-C`, `--cwd` and `--dir`
   name the folder. Arguments after `--` join the script. A script that cannot be read (no
   `package.json`, no such script, a computed name) stays the bare call, which is
   **unresolved** and asks the human, like an unknown make target.
2. **Registry access is remote (R1).** Installs (`install`, `ci`, `add`, `update` …), `audit`,
   `outdated` and `view` read the npm registry. An agent's install now asks the human (rule 11).
   A gate may run only the frozen install and the audit the M5.5 plan approves (task 3).
3. **`exec`, `dlx`, `x`, `create` and `init` run an arbitrary package**: unknown, as `npx` is.
4. **The repo's own Node tools are local (W0):** `node`, `eslint`, `prettier`, `tsc`, `jest` and
   `vitest`, run by name or from `node_modules/.bin`. They run the repo's code and config, as
   `go test` does. A file elsewhere with the same name (`./tools/eslint`) is not trusted.
   `node --test`, Jest and Vitest count as test runs, so QA may run them (ADR 024).

## Alternatives rejected
- **Keep `npm run` local:** a script can do anything, and gates run `npm run`.
- **Refuse every Node package install:** a fresh worktree then cannot run any of the repo's
  tools (the owner approved the frozen install, M5.5-plan Q1).
- **Trust any executable named like a Node tool:** a repo could ship `./bin/eslint` that deletes
  a deployment.

## Consequences
- An agent running `npm install` now asks the human; a gate's own install is task 3's exception.
- A script calling a tool Athel does not know (`playwright`, `ts-node`) asks the human.

## Spec references
Doc 04 tiers and rules 7, 10, 11; doc 06 gates; ADR 023, ADR 024; M5.5-plan G9.
