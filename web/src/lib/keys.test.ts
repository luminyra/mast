import assert from "node:assert/strict";
import { test } from "node:test";

import { keyLine, keyName, newKey } from "./keys.ts";

test("a key is as mast key makes them, and new each time", () => {
  assert.match(newKey("read"), /^mr_[A-Za-z0-9_-]{32}$/);
  assert.match(newKey("publish"), /^mk_[A-Za-z0-9_-]{32}$/);
  assert.equal(new Set(Array.from({ length: 100 }, () => newKey("read"))).size, 100);
});

test("a key's line is where its kind belongs", () => {
  assert.equal(keyLine("read", "prod", "mr_1"), 'read_keys.prod = ["mr_1"]');
  assert.equal(keyLine("publish", "prod", "mk_1"), 'keys = ["mk_1"]');
});

test("a configured key shows its kind and its end", () => {
  assert.equal(keyName({ kind: "read", env: "prod", end: "wxyz" }), "mr_…wxyz");
  assert.equal(keyName({ kind: "publish" }), "mk_…");
});
