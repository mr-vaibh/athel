# Refunds in payments

## Why
Support refunds orders by hand today. Payments should refund a charge itself.

## What
- `POST /refund` with a JSON body `{"order_id": "<id>", "amount_cents": <n>}` refunds that amount
  of the order's charge and answers `200` with `{"status": "refunded", "order_id": "<id>"}`.
- A body that is not JSON, has no `order_id`, or whose `amount_cents` is not a whole number above
  zero answers `400` with `{"error": "<what is wrong>"}`.
- Nothing else changes: `POST /charge` keeps working as today, and any other path answers `404`.

## Out of scope
Partial refund tracking, refund limits, and calls to other services.
