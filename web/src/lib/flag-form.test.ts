import assert from "node:assert/strict";
import { test } from "node:test";

import { type Flag, sameFlag } from "./doc.ts";
import { goodValue, toFlag, toForm } from "./flag-form.ts";

const round = (f: Flag) => assert.ok(sameFlag(toFlag(toForm(f), f), f), JSON.stringify(toFlag(toForm(f), f)));

test("a flag survives the form", () => {
  round({ default: "off" });
  round({ default: "off", type: "bool", variants: { off: false, on: true } });
  round({
    description: "The new checkout",
    type: "string",
    variants: { a: "one", b: "two words", c: "" },
    default: "a",
    killed: true,
    server_only: true,
    salt: "s",
    bucket_by: "org",
    requires: [{ flag: "x" }, { flag: "y", variants: ["on"] }],
    after: "2026-03-01T12:30:45Z",
    before: "2026-04-01T00:00:00+08:00",
    rules: [
      { id: "staff", roles: ["staff"], attributes: { city: ["New York", "Paris"] }, version: ">=2.3.0", serve: "b" },
      { id: "half", percent: 0, platforms: ["ios"], split: [{ variant: "a", weight: 1 }, { variant: "b", weight: 3 }] },
    ],
  });
  round({ type: "json", variants: { x: { deep: [1, null, "é"] } }, default: "x" });
  round({ type: "float", variants: { x: 0.5, y: 3 }, default: "y" });
});

test("values are held to the flag's type", () => {
  assert.ok(goodValue("int", "3") && !goodValue("int", "3.5") && !goodValue("int", "9007199254740993"));
  assert.ok(goodValue("bool", "true") && !goodValue("bool", '"true"'));
  assert.ok(goodValue("json", '{"a":1}') && !goodValue("json", "{a:1}"));
  assert.ok(goodValue("string", ""));
});
