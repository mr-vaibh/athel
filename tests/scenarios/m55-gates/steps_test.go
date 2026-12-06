package m55gates

import "fmt"

var repos = []string{"payments", "notifications", "loyalty"}

const prd = "# Refunds, deletions and birthdays\n\nPayments refunds a charge; notifications forgets a deleted user's phone; loyalty doubles points on a birthday.\n"

const review = `schema: athel/prd-review@1
change: CHG-001
version: v1
checklist:
  goal: {status: present, prd: [PRD-1]}
  actors: {status: missing, prd: []}
  scope: {status: missing, prd: []}
  out_of_scope: {status: missing, prd: []}
  functional_requirements: {status: present, prd: [PRD-1]}
  acceptance_criteria: {status: missing, prd: []}
  non_functional: {status: missing, prd: []}
  constraints: {status: missing, prd: []}
  dependencies: {status: missing, prd: []}
ambiguities: []
contradictions: []
assumptions: []
`

func spec(service, req, ac, text, given, when, then string) string {
	return fmt.Sprintf(`schema: athel/spec@1
change: CHG-001
service: %s
repo: github.com/acme/%s
requirements:
  - id: %s
    prd: [PRD-1]
    text: %s
    decisions: []
interfaces_changed: []
data_changes: []
design_notes: []
acceptance_criteria:
  - {id: %s, req: [%s], given: %s, when: %s, then: %s}
out_of_scope: []
assumptions: []
`, service, service, req, text, ac, req, given, when, then)
}

const blastReport = `schema: athel/blast@1
change: CHG-001
mode: planned
proposal: Three independent internal changes in payments, notifications and loyalty
services_changed: [payments, notifications, loyalty]
direct:
  - {item: refund handling, kind: code, change: internal, service: payments, evidence: [{kind: spec, ref: REQ-1}]}
  - {item: users.deleted.v1, kind: event, change: additive, service: notifications, evidence: [{kind: spec, ref: REQ-2}]}
  - {item: birthday bonus, kind: code, change: internal, service: loyalty, evidence: [{kind: spec, ref: REQ-3}]}
consumers: []
data: []
infra: []
people: []
runtime: []
flags: {touches_auth_payments_pii: false, security_review_task: false, retry_timeout_or_idempotency_change: false}
not_affected: [{item: users, why: no change reads or writes users, evidence: [{kind: code, ref: users/}]}]
gaps: []
risk: LOW
rules_fired: []
`

const planDoc = `schema: athel/plan@2
change: CHG-001
hash: null
tasks:
  - {id: T-01, title: Refund a charge, repo: payments, kind: internal, paths: ["src/**", "test/**"], verbs: [edit, create, test, commit, push], covers: [AC-1], depends_on: [], size: S, gates: [], rollback: revert the commit}
  - {id: T-02, title: Forget a deleted user's phone, repo: notifications, kind: internal, paths: ["src/**", "test/**"], verbs: [edit, create, test, commit, push], covers: [AC-2], depends_on: [], size: S, gates: [], rollback: revert the commit}
  - {id: T-03, title: Double points on a birthday, repo: loyalty, kind: internal, paths: ["loyalty/**", "tests/**"], verbs: [edit, create, test, commit, push], covers: [AC-3], depends_on: [], size: S, gates: [], rollback: revert the commit}
`

// specify is the start, spec and plan steps up to the developer's approval.
func (r *run) specify() {
	r.t.Helper()
	if _, err := r.sb.Athel("", "--json", "change", "new", "--title", "Refunds, deletions and birthdays", "--prd-text", prd); err != nil {
		r.t.Fatal(err)
	}
	r.to("investigating", "athel")
	r.athel(review, "prd", "review", "save", change, "-")
	for _, name := range repos {
		r.athel("", "repos", "cache", name)
		r.athel("", "repos", "survey", name)
		r.athel("conventions: |\n  # Conventions\n  Small modules, one test file per behaviour.\nmap: |\n  # Map\n  One service.\n",
			"conventions", "save", "github.com/acme/"+name, "-")
	}
	r.athel(spec("payments", "REQ-1", "AC-1", "When a client sends POST /refund, the payments service shall answer 200 with status refunded.",
		"the payments service", "POST /refund is called", "the answer is 200 with status refunded"), "spec", "save", change, "-")
	r.athel(spec("notifications", "REQ-2", "AC-2", "When a user is deleted, the notifications service shall drop the cached phone.",
		"a cached phone for u-1", "u-1 is deleted", "the phone of u-1 is dropped"), "spec", "save", change, "-")
	r.athel(spec("loyalty", "REQ-3", "AC-3", "When an order is placed on the customer's birthday, the loyalty service shall double its points.",
		"an order of 12.99 EUR", "it is placed on the customer's birthday", "it earns 240 points"), "spec", "save", change, "-")
	r.athel(blastReport, "blast", "save", "--change", change, "-")
	r.to("specified", "athel")
	r.to("awaiting_decisions", "athel")
	r.athel(planDoc, "plan", "set", change, "-")
	r.athel("", "trace", change)
	r.to("planned", "athel")
	r.prompt("/athel:approve " + change)
	r.to("plan_approved", "human")
}

// The three tasks' changes, written as the developer agent would: in each repo's style and
// formatting, with a test naming the criterion.
var paymentsRefund = map[string]string{
	"src/charge.ts": `// payments: charges orders. Reached only through the gateway at /payments/*.
export interface Reply {
  status: number;
  body: string;
}

export function handle(method: string, url: string): Reply {
  if (method === "POST" && url === "/charge") {
    return { status: 200, body: JSON.stringify({ status: "charged" }) };
  }
  if (method === "POST" && url === "/refund") {
    return { status: 200, body: JSON.stringify({ status: "refunded" }) };
  }
  return { status: 404, body: "" };
}
`,
	// The old test said a refund was not found; the developer updates it with the behaviour.
	"test/charge.test.ts": `import { test } from "node:test";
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
  assert.equal(handle("POST", "/void").status, 404);
});
`,
	"test/refund.test.ts": `import { test } from "node:test";
import assert from "node:assert/strict";
import { handle } from "../src/charge.ts";

// AC-1: POST /refund answers 200 with status refunded.
test("POST /refund refunds the charge", () => {
  assert.deepEqual(handle("POST", "/refund"), {
    status: 200,
    body: '{"status":"refunded"}',
  });
});
`,
}

var notificationsDeleted = map[string]string{
	"src/consumers/userDeleted.ts": `// Drops the cached phone of a deleted user: users owns the number; this is a cache.
export const DELETED_TOPIC = "users.deleted.v1";

export function onUserDeleted(event: { id: string }): string {
  return ` + "`drop phone for ${event.id}`" + `;
}
`,
	"test/userDeleted.test.ts": `import { DELETED_TOPIC, onUserDeleted } from "../src/consumers/userDeleted";

// AC-2: the phone of a deleted user is dropped.
describe("users.deleted.v1", () => {
  test("listens on the deleted topic", () => {
    expect(DELETED_TOPIC).toBe("users.deleted.v1");
  });

  test("drops the phone of the deleted user", () => {
    expect(onUserDeleted({ id: "u-1" })).toBe("drop phone for u-1");
  });
});
`,
}

var loyaltyBonus = map[string]string{
	"loyalty/bonus.py": `"""Bonus points on special days."""

from loyalty.points import points_for

BIRTHDAY_MULTIPLIER = 2


def points_with_bonus(amount_cents: int, birthday: bool) -> int:
    """Points for an order, doubled on the customer's birthday."""
    points = points_for(amount_cents)
    if birthday:
        return points * BIRTHDAY_MULTIPLIER
    return points
`,
	"tests/test_bonus.py": `"""AC-3: an order placed on the customer's birthday earns double points."""

from loyalty.bonus import points_with_bonus


def test_birthday_doubles_the_points() -> None:
    assert points_with_bonus(1299, birthday=True) == 240


def test_other_days_earn_the_usual_points() -> None:
    assert points_with_bonus(1299, birthday=False) == 120
`,
}
