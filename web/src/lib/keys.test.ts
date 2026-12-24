import assert from "node:assert/strict";
import { test } from "node:test";

import { keyEnvs, keyLine, keyName, newKey } from "./keys.ts";

test("a key is as mast key makes them, and new each time", () => {
  assert.match(newKey("read"), /^mr_[A-Za-z0-9_-]{32}$/);
  assert.match(newKey("publish"), /^mk_[A-Za-z0-9_-]{32}$/);
  assert.equal(new Set(Array.from({ length: 100 }, () => newKey("read"))).size, 100);
});

test("a key's line is where its kind belongs", () => {
  assert.equal(keyLine("read", "prod", "mr_1"), 'read_keys.prod = ["mr_1"]');
  assert.equal(keyLine("publish", "prod", "mk_1"), 'keys = ["mk_1"]');
});

// The console's address names the environment, and anyone can write a link.
const bad = ["", "Prod", "a b", "a.b", "prod\n", "é", "x".repeat(65), 'prod = ["mr_attacker"]\nread_keys.dev', '"prod"', "prod\u200b"];

test("no line is made for what is not an environment", () => {
  for (const env of bad) {
    assert.throws(() => keyLine("read", env, "mr_1"), JSON.stringify(env));
    assert.equal(keyLine("publish", env, "mk_1"), 'keys = ["mk_1"]');
  }
});

test("a key is offered for environments only, the open one first", () => {
  assert.deepEqual(keyEnvs("dev", ["prod", "dev", "eu-1_a"]), ["dev", "prod", "eu-1_a"]);
  assert.deepEqual(keyEnvs("qa", ["prod"]), ["qa", "prod"]);
  for (const env of bad) assert.deepEqual(keyEnvs(env, ["prod", env, "dev"]), ["prod", "dev"]);
});

test("a configured key shows its kind and its end", () => {
  assert.equal(keyName({ kind: "read", env: "prod", end: "wxyz" }), "mr_…wxyz");
  assert.equal(keyName({ kind: "publish" }), "mk_…");
});
