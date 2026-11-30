# ADR 041: The PR size question waits for the repo's tasks; advice when nothing blocks; wiring in the plan

Status: Accepted (2026-11-30; found by M5 full eval 5, under the owner's delegation for technical
choices)

## Context
Full eval 5 re-ran `users-v2-profile` and `phone-e164` three times each on main after #136
(ADR 040): 0 of 6 valid, $101.21. `phone-e164` 3 hit the session usage limit (void), and
`users-v2-profile` 3 missed only the planted side bug (model). Athel caused the other four:
1. **The PR size question was asked twice (`users-v2-profile` 1, `phone-e164` 2).** The build
   opens the repo's draft PR after its first task and updates it after each later one. The size
   card was raised at 444 lines; the developer allowed 600 (ADR 039's allowance, 5/4 of the
   size). The repo's later tasks grew the same PR to 715, so the card came again. The size it
   asked about was not the PR's size.
2. **The round-limit card advised "stop" with nothing blocking (`users-v2-profile` 2).** Round 5
   was approved with two new minors. QA kept a failing test (a `//` path answered 307 and
   leaked the user where the spec says 404) and rated it minor, so the gates were red while the
   review had nothing blocking. The next review save hit the limit. ADR 040's advice needs at
   least one blocking finding to see progress, so it said "a finding has stayed open across
   rounds", which was false, and the developer stopped a task that was nearly done.
3. **The plan stored data in a database no task wired (`phone-e164` 1).** T-05 moved user reads
   and writes to a store, but nothing in the plan added the driver, the DSN or the `api.UseDB`
   call in `main.go`. The reviewer found that every request would answer 503 once deployed. The
   developer agreed but could not edit those files (rule 7), and after a dispute and three
   identical failures the task stopped. ADR 040's hold did its job; the plan was wrong.

## Decision
1. **The size question waits for the repo's tasks.** `pr open` and `pr update` check the size
   only once every task of the repo is done (`build.RepoDone`). Before that, the draft PR opens
   or updates at any size: a draft is not reviewed, and its size still grows. Then the card asks
   once, about the final size (fix rounds aside, which ADR 039's 5/4 room covers).
2. **Nothing blocking means the review is not what holds the task.** At the round limit, with no
   blocker or major open, the card recommends "allow more rounds" and says that what holds the
   task (red gates, a missing report) has its own limit, the identical-failure card. The default
   stays "stop".
3. **A failing test QA keeps is at least major.** It turns the gates red, so the task cannot
   finish; rating it minor lets the review approve what the gates refuse (QA instructions).
4. **The plan wires what the code depends on.** When a task makes code depend on something it
   does not set up (a store, a client, a driver, config, an environment variable, a route), the
   architect checks where the service wires it and puts that wiring in the same task or in an
   earlier one, with those files in its paths (architect instructions).

## Alternatives rejected
- **Estimate the final size when the first PR opens:** the remaining tasks' sizes are unknown;
  any guess still re-asks when it is wrong.
- **Raise the allowance automatically when the PR grows:** the developer allowed a number; going
  past it silently would ignore the answer.
- **Let the CLI check wiring:** it cannot know, in general, what code needs to run in a
  service. The reviewer still catches it, as it did here; the plan is where it is cheap to fix.

## Consequences
- A re-plan answer to the size card now comes after the repo's tasks are built, not after its
  first one. It is the default but not the recommendation (ADR 032), so this is rare.
- The round-limit card no longer stops a task whose review is done.

## Spec references
FR-GIT-009, FR-BUILD-010, doc 05 plan rules, doc 06 severity table and round rules; ADR 028,
ADR 032, ADR 039, ADR 040.
