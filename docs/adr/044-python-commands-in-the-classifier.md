# ADR 044: Python commands in the classifier

Status: Accepted (2026-12-06; M5.5 task 9, owner added Python to M5.5)

## Context
ADR 042 taught the classifier Node. Python needs the same: its package managers read PyPI, its
checkers and test runner run the repo's code, and two common habits hide the real command:
`python -m tool` and `uv run …`/`poetry run …`. Before this, `pip install` was local (W0),
`pytest`, `ruff` and `mypy` were unknown (a gate could not run them), and `uv run kubectl delete`
was judged as `uv run`.

## Decision
1. **Registry access is remote (R1):** `pip install|download|wheel`, `uv sync|add|lock|pip|venv`,
   `poetry install|add|update|lock`, `pipenv install|sync`, and `pip-audit` (PyPI and OSV
   advisories, owner's M5.5-plan Q1). `uv run` also syncs first unless `--offline` or
   `--no-sync`. `uv tool` and `uv x` run an arbitrary package: unknown.
2. **The repo's own tools are local (W0):** `python`, `pytest`, `ruff`, `mypy`, `coverage`, by
   name or from the worktree's `.venv/bin` or `venv/bin` (as `node_modules/.bin` in ADR 042);
   pytest runs count as test runs (QA, ADR 024).
3. **`python -m module` is the module's tool** (pip, pytest, mypy, ruff, coverage, pip_audit);
   `-m venv` only makes the environment folder; any other module is unknown.
4. **`uv run`, `poetry run` and `pipenv run` are unwrapped:** the command they run is judged as if
   typed, and the runner itself is recorded.

## Consequences
- An agent's `pip install` now asks the human, as `npm install` does; the gate's own install
  from the lock file is task 6's exception.
- A local script named like a tool is read and judged by its body, or is unresolved.

## Spec references
Doc 04 tiers and rules 7, 10, 11; ADR 023, ADR 024, ADR 042; M5.5-plan task 9.
