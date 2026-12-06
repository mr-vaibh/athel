# Birthday bonus in loyalty

## Why
Marketing wants customers to earn more on their birthday.

## What
- `GET /v1/points?amount=<cents>&birthday=true` answers the points of an order placed on the
  customer's birthday: double the usual points, and the doubled amount is still capped at 5000.
- Without `birthday`, or with `birthday=false`, the answer is the usual points, as today.
- Any other value of `birthday` answers `400`.

## Out of scope
Knowing customers' birthdays: the caller says whether it is one. Other services do not change.
