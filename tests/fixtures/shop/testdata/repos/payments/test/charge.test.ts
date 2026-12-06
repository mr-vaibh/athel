import { test } from "node:test";
import assert from "node:assert/strict";
import { handle } from "../src/charge.ts";

test("POST /charge charges the order", () => {
  assert.deepEqual(handle("POST", "/charge"), {
    status: 200,
    body: '{"status":"charged"}',
  });
});

test("anything else is not found", () => {
  assert.equal(handle("GET", "/charge").status, 404);
  assert.equal(handle("POST", "/refund").status, 404);
});
