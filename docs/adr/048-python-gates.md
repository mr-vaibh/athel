# ADR 048: Python gates

Status: Accepted (2026-12-06; M5.5 tasks 10 and 11; owner added Python to M5.5)

## Context
With the language table (ADR 043), the shared readers (task 4), the install step (ADR 045) and
the Python classifier (ADR 044), Python's gates are table entries. Doc 06 names no Python tool.

## Decision
1. **Every gate from the worktree's `.venv`**, which the install step makes:
   - format: `ruff format --check --quiet`; lint: `ruff check --output-format concise` (already
     lint lines);
   - build: `python -m compileall -q`, which fails on a syntax error (Python has no compile step,
     and doc 06's build gate is never waivable);
   - types: `mypy`, its errors read as lint lines and compared with the baseline: only **new**
     type errors fail, doc 06's "zero new type errors" (a repo not yet clean under mypy is not
     blocked by what it already had). Any language's type checker may use this format;
   - unit: `pytest --junitxml`, through the shared JUnit reader;
   - coverage: pytest-cov's lcov (when `coverage` is installed);
   - complexity: ruff's `C901` at 15 and `PLR0915` at 80. Ruff has no lines-per-function rule, so
     a function's **statements** stand in for doc 06's 80 lines: a function can be a little longer
     in lines than the limit says, never more complex;
   - security: ruff's `S` rules (Bandit's checks, built into ruff, no extra tool) as SAST, new
     against the baseline; `pip-audit --format json` as the dependency audit when a requirement,
     `pyproject.toml` or lockfile changes, new advisories only, each named with its fix.
2. **A tool the repo does not install is a gate it cannot run**: unavailable, and the gate says so
   (doc 06); the plan or the repo's dev requirements add it.

## Consequences
- A Python repo needs ruff, pytest (with pytest-cov), mypy and pip-audit in its dev requirements
  for every gate to run; the conventions survey reports what is missing (task 13).

## Spec references
Doc 06 gate table; ADR 040, ADR 043, ADR 044, ADR 045, ADR 047; M5.5-plan tasks 10 and 11.
