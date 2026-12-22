import assert from "node:assert/strict";
import { test } from "node:test";

import { diffLines } from "./diff.ts";

test("equal texts have no hunks", () => {
  assert.deepEqual(diffLines("a\nb\n", "a\nb\n"), { hunks: [], added: 0, removed: 0 });
});

test("a changed line is a removal and an addition with its numbers", () => {
  const d = diffLines("a\nb\nc\n", "a\nB\nc\n");
  assert.equal(d.hunks.length, 1);
  assert.equal(d.hunks[0].header, "@@ -1,3 +1,3 @@");
  assert.deepEqual(d.hunks[0].lines.map((l) => `${l.kind} ${l.old ?? "-"} ${l.new ?? "-"} ${l.text}`), ["same 1 1 a", "del 2 - b", "add - 2 B", "same 3 3 c"]);
});

test("a text from nothing is all added", () => {
  const d = diffLines("", "a\nb\n");
  assert.deepEqual([d.added, d.removed, d.hunks[0].header], [2, 0, "@@ -0,0 +1,2 @@"]);
});

test("far apart changes are hunks of their own", () => {
  const lines = Array.from({ length: 30 }, (_, i) => `l${i}`);
  const d = diffLines(lines.join("\n"), lines.map((l, i) => (i === 2 || i === 25 ? l + "!" : l)).join("\n"));
  assert.equal(d.hunks.length, 2);
  assert.equal(d.hunks[1].header, "@@ -23,7 +23,7 @@");
});
