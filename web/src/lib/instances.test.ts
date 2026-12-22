import assert from "node:assert/strict";
import { test } from "node:test";

import { instanceState } from "./instances.ts";

test("an instance is current, behind or refused the release", () => {
  assert.equal(instanceState({ appliedVersion: "4", rejectedVersion: "0" }, 4), "current");
  assert.equal(instanceState({ appliedVersion: "3", rejectedVersion: "0" }, 4), "behind");
  assert.equal(instanceState({ appliedVersion: "3", rejectedVersion: "4" }, 4), "failing");
  assert.equal(instanceState({ appliedVersion: "4", rejectedVersion: "3" }, 4), "current");
});
