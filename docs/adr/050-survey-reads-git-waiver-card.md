# ADR 050: The survey reads the commit, not the disk; a gate only a waiver passes asks at once

Status: Accepted (2026-12-07; found by the M5.5 trial run, under the owner's delegation for
technical choices)

## Context
The M5.5 trial (`ts-refunds`, `py-birthday`, 1 run each, $23.43) ended 0 of 2 valid:
1. **`py-birthday`: the survey saw no language.** `athel repos survey` planned the gates (M5.5
   task 13) from the files in the cache clone's folder, but the cache clone is bare: its files are
   only in git. Every repo, Go included, was surveyed as "no language, no gate command". The
   architect decided to make the gates runnable with a first task that added ruff rules to
   `pyproject.toml`, and the contract gate then failed four times on a dependency manifest the plan
   did not name. The unit tests used an ordinary folder, so they missed it.
2. **`ts-refunds`: a gate no fix can turn green.** `payments` is CRITICAL, so mutation runs, and
   Node has no mutation tool yet (M5.5 plan: unavailable at HIGH and CRITICAL, human waiver;
   backlog). Every other gate went green, yet the build spent five review rounds and three
   identical full runs on it, then offered only "stop" or "try once more". Only the developer's own
   `/athel:waive` gets past such a gate (FR-BUILD-014), and no card said so.

## Decision
1. **The survey writes the surveyed commit's top level to a temporary folder** (`git ls-tree`,
   `git cat-file`, offline, read-only) and plans the gates from there: the language, the install
   step, the audit and each gate's command come from the same commit as the rest of the survey.
2. **A full run whose only red gates are unavailable and human-waivable raises a card at once**:
   it names the gates and the exact `/athel:waive` command for each, with a 7-day expiry, and
   recommends waiving; the other option stops the task for a plan change that adds the tool. The
   default is to stop. Answering the card waives nothing. When another red gate can be fixed, or a
   gate is never waivable or is the security owner's, the fix loop goes on as before.
3. **The eval developer types the waiver a card recommends**, as it follows every recommendation,
   with a reason saying it does so.

## Alternatives rejected
- **Let a card answer create the waiver:** FR-BUILD-014 requires the developer's own waiver, with
  their reason and expiry; a card answer is a choice among options, not a reason.
- **Raise the card at plan time:** the plan does not know yet that every other gate will be green;
  a waiver asked too early waives a gate that might have mattered.
- **Survey a checkout of the whole tree:** the language table needs only the top level and its
  manifests; a large repo would be written out for nothing.

## Consequences
- A TypeScript or Python task at HIGH or CRITICAL risk stops once, with the waiver command, until
  mutation for those languages is built (backlog).
- The M5 and M5.5 surveys now report the planned gates they were meant to.

## Spec references
Doc 06 gate availability and waivers (FR-BUILD-014), FR-BUILD-010; ADR 043, ADR 045, ADR 048;
M5.5-plan tasks 13 and 14.
