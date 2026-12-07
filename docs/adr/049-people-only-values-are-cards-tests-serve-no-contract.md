# ADR 049: A value only people can give is a card; a test file serves no contract

Status: Accepted (2026-12-07; found by M5 full eval 6, under the owner's delegation for technical
choices)

## Context
Full eval 6 ran `users-v2-profile` and `phone-e164` three times each on main after #150: 2 of 6
valid, $116.22. `users-v2-profile` 1 and 2 were valid; 3 was cut off by the session usage limit
(void). All three `phone-e164` runs stopped in the build:
1. **Runs 1 and 3: a "confirm it" task with no code.** The plan's T-01 was to confirm with the
   owning team the database engine behind the users service and its Kubernetes secret. A task
   with no paths finishes at once, so it was done in 5 seconds and recorded nothing. T-04 then
   had to write a database store on values nobody gave. In run 1 the developer refused to guess
   (rightly: the spec says never guess) and the reviewer kept the blocker, so the dispute and
   identical-failure cards came and the task stopped. In run 3 the developer guessed a secret
   name and the reviewer flagged the guess. In run 2 the architect asked the same question as a
   card ("Which database driver and connection config should the users service use?"), and that
   run built T-01 to T-05 before its last build session hit the time limit.
2. **Run 3: the contract gate read a test file.** `store/store_test.go` read `TEST_DATABASE_URL`
   to reach a test database. The gate called it an unplanned config key three times in a row,
   though the deployed service never reads it.

## Decision
1. **A value the code needs that only people can give is a card at spec time**, with concrete
   values as options (architect instructions). The developer's answer is what the code relies on;
   confirming it in the environment is an `env_actions` entry for the PR body. A plan task
   verifies only what the build can check in the repo, and a task with no paths hands nothing to
   a later task.
2. **The change surface skips test files** (`gates.IsTestFile`): their routes, events and config
   keys are not contracts. The service's own code still names every contract it changes, and the
   gate still checks it.

## Alternatives rejected
- **Make a no-code task block until the developer records a fact:** a new lifecycle step for
  something a card already does, at the right time (before the plan).
- **Ignore only `TEST_`-prefixed keys:** a naming guess; the file is what makes it a test.

## Consequences
- More cards for changes that add infrastructure the repo lacks; each is a real question.
- A test that stubs another service's route no longer reads as this service's contract.

## Spec references
FR-BLAST-005, doc 05 ask rules (A7) and plan rules, doc 06 contract gate; ADR 022, ADR 027,
ADR 041.
