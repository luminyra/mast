import assert from "node:assert/strict";
import { test } from "node:test";

import { instanceState, rejectedFlag, worst } from "./instances.ts";

test("an instance is current, behind or refused the release", () => {
  assert.equal(instanceState({ appliedVersion: "4", rejectedVersion: "0" }, 4), "current");
  assert.equal(instanceState({ appliedVersion: "3", rejectedVersion: "0" }, 4), "behind");
  assert.equal(instanceState({ appliedVersion: "3", rejectedVersion: "4" }, 4), "failing");
  assert.equal(instanceState({ appliedVersion: "4", rejectedVersion: "3" }, 4), "current");
});

test("a service stands as its worst instance does", () => {
  assert.equal(worst(["current", "behind"]), "behind");
  assert.equal(worst(["behind", "failing", "current"]), "failing");
  assert.equal(worst([]), "current");
});

test("the flag a refusal is about is read from the reason", () => {
  assert.equal(rejectedFlag("vane: invalid document: flags.search.semantic.rules[0]: no such variant"), "search.semantic");
  assert.equal(rejectedFlag("vane: invalid document: flags.a-b: no default"), "a-b");
  assert.equal(rejectedFlag("context deadline exceeded"), undefined);
});
