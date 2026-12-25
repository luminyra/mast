import assert from "node:assert/strict";
import { test } from "node:test";

import { origin } from "./events.ts";

test("a platform event is known by its source, not its name", () => {
  assert.equal(origin({ name: "till.payment.succeeded", source: "platform:till" }), "platform");
  assert.equal(origin({ name: "till.payment.succeeded", source: "sdk" }), "app");
  assert.equal(origin({ name: "murmur.post.created", source: "sdk" }), "app");
  assert.equal(origin({ name: "tillage.done", source: "platform" }), undefined);
  assert.equal(origin({ name: "order.paid", source: "" }), undefined);
});
