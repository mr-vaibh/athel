# ADR 045: Athel installs a repo's locked dependencies in its own worktree

Status: Accepted (2026-12-06; M5.5 task 6; owner's M5.5-plan Q1: "Yes, both")

## Context
Athel's worktrees are fresh checkouts. A Go build fetches its modules by itself, but a
TypeScript or Python repo's own tools (ESLint, Prettier, `tsc`, Jest, pytest, ruff, mypy) live in
`node_modules` or a virtual environment that a checkout does not have, so none of its gates
could run. Installing reads the package registry, which the gates were never allowed to do
(ADR 023), and an install can run arbitrary install scripts.

## Decision
1. **An install step before the gates.** `gate baseline` and `gate run` first give the worktree
   the repo's dependencies, from the language table's `install` entries (ADR 043): the first
   entry whose lockfile exists gives the steps.
   - Node: `npm ci --ignore-scripts --no-audit --no-fund`, `pnpm install --frozen-lockfile
     --ignore-scripts`, `yarn install --frozen-lockfile --ignore-scripts`.
   - Python: `uv sync --frozen`, `poetry install --no-root --sync`, or a `.venv` and
     `pip install -r requirements-dev.txt` (or `requirements.txt`).
   Only the lockfile's versions are installed, install scripts do not run where the manager
   allows turning them off, and everything lands in the worktree: Python environments go to
   `.venv` (`UV_PROJECT_ENVIRONMENT`, `POETRY_VIRTUALENVS_IN_PROJECT`).
2. **Once per lockfile.** A marker in the worktree holds a hash of the lockfile and the steps;
   the install runs again only when either changes (a task that adds a dependency).
3. **One narrow network exception.** Each step passes the policy check, which lets only a package
   manager read the registry, and only in this step. A gate command, a configured step that is
   not a package manager, or an agent's own install is still refused or asks the human (ADR 042,
   ADR 044).
4. **Visible and audited.** Each step's output goes to `artifacts/gates/T-NN/install.log`, and
   each step is an audit record (`tool: install`, its command, R1, its duration and result). A
   step that fails stops the gates with `E-TOOL-INSTALL` and the reason: no gate of that repo
   could run anyway.
5. **Git never sees it.** `node_modules/`, `.venv/` and the marker join the worktrees' ignored
   files, so no agent commits them and they never hold a baseline.

## Alternatives rejected
- **Copy the developer's `node_modules`:** local clones are read-only and may not match the
  lockfile.
- **Let agents install:** an install is a network read and can run scripts; it stays the
  human's call (rule 11).
- **Install without a lockfile:** versions would float; with none, the gates that need tools are
  unavailable and say so.

## Consequences
- The first gate run of a TypeScript or Python task takes the install's time.
- A repo whose packages need install scripts (native builds) may fail a gate; the log says why,
  and its gates.yaml can name its own install steps (still policy-checked).

## Spec references
Doc 06 gates and "gate tool not installed locally"; doc 04 rules 10, 11; ADR 023, ADR 042,
ADR 043, ADR 044; M5.5-plan G7, G8, Q1.
