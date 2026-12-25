import assert from "node:assert/strict";
import { test } from "node:test";

import { keyEnvs } from "./keys.ts";

test("a key is for an environment that mast takes, the open one first", () => {
  assert.deepEqual(keyEnvs("staging", ["dev", "staging", "prod"]), ["staging", "dev", "prod"]);
  for (const env of ["", "Prod", "a b", "a.b", "prod\n", "é", "x".repeat(65), '"prod"', "prod\u200b"]) assert.deepEqual(keyEnvs(env, ["prod"]), ["prod"], JSON.stringify(env));
});
