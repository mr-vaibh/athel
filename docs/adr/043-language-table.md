# ADR 043: The language table: how each gate is run, per language, as data

Status: Accepted (2026-12-06; M5.5 task 3, owner: "plan for everything … priority is Python,
TypeScript and Go … rest of the languages we'll do them")

## Context
Doc 06's gates are language-neutral: the same pass criteria for every repo. Until now the CLI
held Go's commands in one map, Node's package.json script names in another, and judged per-test
results only when the repo was Go (`g.lang == gates.Go`). Adding TypeScript and Python that way
would mean more branches on the language in the code, and every later language more again.

## Decision
1. **A language is data.** `gates.Language`: the top-level files that mark it, and for each gate
   an ordered list of options. An option is a command, the **format** its output comes in
   (`exit`, `go-test-json`, `go-cover`, `lint-lines`, `gosec`; later tasks add `junit`,
   `jest-json`, `lcov`, `eslint-json`), and an optional condition (a package.json script, a
   dependency, or an executable in `node_modules/.bin`). The first option whose condition holds
   is used; none makes the gate unavailable, as before.
2. **The judge reads the format, not the language.** Per-test comparison runs for any gate whose
   format carries per-test results; the baseline records the same way.
3. **Doc 06 stays out of the table.** Pass criteria, stages and waiver rules are not in it, so a
   language can only say how to measure, never how strictly. Each pass criterion accepts only
   the formats it can judge (coverage needs a coverage file, not an exit code).
4. **Teams extend it by configuration.** `.athel/config/gates.yaml` gains `languages:`. A known
   language gets the named gates' options replaced; a new language is tried before Athel's own.
   Commands still pass the policy check before they run (ADR 023, ADR 042), and only gates that
   run a command can be given one; Athel's own analysis (complexity, mutation and performance for
   Go) cannot be configured.
5. **Go and Node move into the built-in table unchanged** (`TestLanguageTable`).

## Alternatives rejected
- **A branch per language in the judge:** every language would touch the judging code.
- **Let configuration set pass criteria:** an override could loosen a gate (doc 06).
- **A plugin mechanism (executables per language):** more moving parts than a table of commands
  and formats, and each plugin would itself need the policy check.

## Consequences
- TypeScript and Python (M5.5 tasks 7–11) are table entries plus shared readers.
- Other languages (backlog) need a table entry and, at most, one more reader.

## Spec references
Doc 06 gates table and "gates and thresholds set per repo in one file"; FR-BUILD-009; ADR 023,
ADR 025, ADR 042; M5.5-plan §6 task 3.
