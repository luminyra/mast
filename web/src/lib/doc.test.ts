import assert from "node:assert/strict";
import { test } from "node:test";

import { changes, type Doc, docText, flagText, keepKilled, killedFlags, parseDoc, rebase, referrers, sameFlag, validKey, variantsOf } from "./doc.ts";

const doc = (flags: Doc["flags"]): Doc => ({ flags });

test("a flag reads the same whatever order its keys came in", () => {
  const a = { default: "off", rules: [{ serve: "on", id: "staff", roles: ["staff"] }], killed: false };
  const b = { rules: [{ id: "staff", roles: ["staff"], orgs: [], serve: "on" }], default: "off" };
  assert.ok(sameFlag(a, b));
  assert.match(flagText(a), /"id": "staff",\n\s+"roles"/);
});

test("a percentage of zero is kept", () => {
  assert.match(flagText({ default: "off", rules: [{ id: "r", percent: 0, serve: "on" }] }), /"percent": 0/);
});

test("a variant's value of false is kept", () => {
  assert.match(flagText({ default: "a", variants: { a: false, b: "" } }), /"a": false,\n\s+"b": ""/);
});

test("changes names what was added, changed and removed", () => {
  const from = doc({ a: { default: "off" }, b: { default: "off" }, c: { default: "off" } });
  const to = doc({ a: { default: "off" }, b: { default: "on" }, d: { default: "off" } });
  assert.deepEqual(changes(from, to), { b: "modified", c: "removed", d: "added" });
});

test("a kill after the draft was started survives the draft", () => {
  const base = doc({ x: { default: "off" }, y: { default: "off" } });
  const draft = doc({ x: { default: "off", description: "new words" }, y: { default: "off" } });
  const active = doc({ x: { default: "off", killed: true }, y: { default: "off", killed: true } });
  const got = rebase(base, draft, active);
  assert.deepEqual(got.conflicts, []);
  assert.deepEqual(got.doc.flags.x, { description: "new words", default: "off", killed: true });
  assert.equal(got.doc.flags.y.killed, true);
});

test("a document does not take a kill switch back", () => {
  const live = doc({ x: { default: "off", killed: true }, gone: { default: "off", killed: true }, y: { default: "off" } });
  const got = keepKilled(live, doc({ x: { default: "on", killed: false }, y: { default: "on" }, z: { default: "on", killed: true } }));
  assert.deepEqual(got.flags, { x: { default: "on", killed: true }, y: { default: "on" }, z: { default: "on", killed: true } });
  assert.deepEqual(killedFlags(got), ["x", "z"]);
});

test("rebase keeps the draft's side of a conflict and names the flag", () => {
  const base = doc({ x: { default: "off" }, gone: { default: "off" } });
  const got = rebase(base, doc({ x: { default: "on" } }), doc({ x: { default: "off", description: "a" }, gone: { default: "on" }, z: { default: "off" } }));
  assert.deepEqual(got.conflicts, ["gone"]);
  assert.deepEqual(Object.keys(got.doc.flags), ["x", "z"]);
  assert.equal(got.doc.flags.x.default, "on");
  assert.deepEqual(rebase(base, doc({ x: { default: "on" }, gone: { default: "off" } }), doc({ x: { default: "other" }, gone: { default: "off" } })).conflicts, ["x"]);
});

test("an empty document has no flags", () => {
  assert.deepEqual(parseDoc(undefined), { flags: {} });
  assert.deepEqual(parseDoc('{"flags":null}'), { flags: {} });
  assert.equal(docText({ flags: {} }), '{\n  "flags": {}\n}\n');
});

test("boolean flags have off and on without saying so", () => {
  assert.deepEqual(variantsOf({ default: "off" }), { off: false, on: true });
  assert.deepEqual(variantsOf({ default: "a", type: "string" }), {});
});

test("keys and referrers", () => {
  assert.ok(validKey("checkout.new-flow:v2"));
  assert.ok(!validKey("a b") && !validKey(""));
  assert.deepEqual(referrers(doc({ a: { default: "off" }, b: { default: "off", requires: [{ flag: "a" }] } }), "a"), ["b"]);
});
