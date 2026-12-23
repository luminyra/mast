import assert from "node:assert/strict";
import { test } from "node:test";

import type { Flag } from "./doc.ts";
import { codeDefault, setPercent, shiftOf, valueKey, valueSlots, waysOf } from "./flag-flow.ts";

const flag = (f: Partial<Flag>): Flag => ({ default: "off", ...f });

test("a flag without rules sends everyone the default", () => {
  assert.deepEqual(waysOf(flag({})), [{ id: "", percent: 100, shares: [{ variant: "off", value: false, share: 1 }] }]);
});

test("a killed flag leaves it to the code", () => {
  const ways = waysOf(flag({ killed: true, rules: [{ id: "a", serve: "on" }] }));
  assert.equal(ways.length, 1);
  assert.equal(ways[0].shares[0].value, codeDefault);
});

test("what is left is known only when every rule is for everyone", () => {
  assert.equal(waysOf(flag({ rules: [{ id: "a", percent: 40, serve: "on" }] })).at(-1)!.percent, 60);
  assert.equal(waysOf(flag({ rules: [{ id: "a", roles: ["staff"], serve: "on" }] })).at(-1)!.percent, undefined);
  assert.equal(waysOf(flag({ requires: [{ flag: "b" }], rules: [{ id: "a", percent: 40, serve: "on" }] })).at(-1)!.percent, undefined);
});

test("two rollouts to everyone share their buckets", () => {
  const rules = [{ id: "a", percent: 20, serve: "on" }, { id: "b", percent: 50, serve: "off" }];
  assert.equal(waysOf(flag({ rules })).at(-1)!.percent, 50);
});

test("a rule after one that takes everyone is never reached, nor is the default", () => {
  const ways = waysOf(flag({ rules: [{ id: "a", serve: "on" }, { id: "b", roles: ["x"], serve: "off" }] }));
  assert.deepEqual(ways.map((w) => [w.id, w.idle]), [["a", undefined], ["b", "shadowed"]]);
});

test("rules that let nobody in or are out of their time are idle", () => {
  assert.equal(waysOf(flag({ rules: [{ id: "a", percent: 0, serve: "on" }] }))[0].idle, "closed");
  const ways = waysOf(flag({ after: "2030-01-01T00:00:00Z", rules: [{ id: "a", serve: "on" }] }), Date.parse("2026-01-01"));
  assert.equal(ways[0].idle, "inactive");
  assert.equal(ways[1].percent, 100);
});

test("a split is shared by weight, without what weighs nothing", () => {
  const f = flag({ type: "string", default: "a", variants: { a: "A", b: "B", c: "C" }, rules: [{ id: "s", percent: 40, split: [{ variant: "a", weight: 1 }, { variant: "b", weight: 3 }, { variant: "c", weight: 0 }] }] });
  assert.deepEqual(waysOf(f)[0].shares, [{ variant: "a", value: "A", share: 0.25 }, { variant: "b", value: "B", share: 0.75 }]);
});

test("values keep their colors whatever document they are in", () => {
  const f = flag({ type: "string", default: "x", variants: { x: "x", y: "y" } });
  const slots = valueSlots({ flags: { b: flag({}), a: f } });
  assert.equal(slots.get(valueKey(true)), 0);
  assert.equal(slots.get(valueKey(false)), -1);
  assert.deepEqual([slots.get(valueKey("x")), slots.get(valueKey("y"))], [1, 2]);
});

test("a rollout that grows changes its own way and what is left", () => {
  const at = (percent: number) => flag({ rules: [{ id: "staff", roles: ["staff"], serve: "on" }, { id: "all", percent, serve: "on" }] });
  const s = shiftOf("f", at(40), at(60));
  assert.deepEqual(s.shifts.map((x) => [x.id, x.changed]), [["staff", false], ["all", true], ["", false]]);
  assert.equal(s.silent, false);
});

test("a rule that comes, goes or asks for others is a change", () => {
  const one = flag({ rules: [{ id: "a", roles: ["x"], serve: "on" }] });
  const other = flag({ rules: [{ id: "a", roles: ["y"], serve: "on" }] });
  assert.equal(shiftOf("f", one, other).shifts[0].asked, true);
  const gone = shiftOf("f", one, flag({})).shifts[0];
  assert.equal(gone.after.absent, true);
  assert.equal(gone.changed, true);
  assert.equal(shiftOf("f", undefined, one).shifts[0].before.shares[0].value, codeDefault);
});

test("another order is told from a change that no caller sees", () => {
  const a = { id: "a", roles: ["x"], serve: "on" };
  const b = { id: "b", roles: ["y"], serve: "on" };
  assert.equal(shiftOf("f", flag({ rules: [a, b] }), flag({ rules: [b, a] })).reordered, true);
  assert.equal(shiftOf("f", flag({}), flag({ description: "more" })).silent, true);
  assert.equal(shiftOf("f", flag({}), flag({ salt: "s" })).silent, false);
});

test("a percentage is set on one rule, and 100 is written as none", () => {
  const doc = { flags: { f: flag({ rules: [{ id: "a", percent: 5, serve: "on" }, { id: "b", serve: "on" }] }) } };
  assert.equal(setPercent(doc, "f", "a", 25).flags.f.rules![0].percent, 25);
  assert.equal("percent" in setPercent(doc, "f", "a", 100).flags.f.rules![0], false);
  assert.equal(doc.flags.f.rules![0].percent, 5);
  assert.equal(setPercent(doc, "f", "zz", 25), doc);
});
