import assert from "node:assert/strict";
import { test } from "node:test";

import { bucketLabel, count, formatIn, goDuration, percent, pValue, relative, shortSHA, signed, when } from "./format.ts";

test("relative says how long ago", () => {
  const now = Date.parse("2026-03-01T12:00:00Z");
  assert.match(relative("2026-03-01T11:58:00Z", now), /2/);
  assert.equal(relative(undefined, now), "—");
});

test("when leaves out today's date", () => {
  const now = new Date("2026-03-01T12:00:00");
  assert.doesNotMatch(when("2026-03-01T09:30:00", now), /Mar|3\/1/);
  assert.equal(when("not a time", now), "not a time");
});

test("shortSHA keeps twelve characters", () => {
  assert.equal(shortSHA("6c47829b63d677962f14b432db311bebe9e287198ab5f44821b0b837f187723f"), "6c47829b63d6");
  assert.equal(shortSHA(""), "—");
});

test("numbers are written briefly", () => {
  assert.equal(count(1_250_000), "1.3M");
  assert.equal(count(32_000), "32k");
  assert.equal(percent(0.1234), "12.34%");
  assert.equal(signed(-0.5, (v) => percent(v)), "−50%");
  assert.equal(signed(0, (v) => percent(v)), "0%");
  assert.equal(pValue(0.0002), "< 0.001");
  assert.equal(pValue(0.04), "0.040");
});

test("goDuration drops the empty parts", () => {
  assert.equal(goDuration("2h0m0s"), "2h");
  assert.equal(goDuration("1m0s"), "1m");
  assert.equal(goDuration("1h30m0s"), "1h30m");
  assert.equal(goDuration("10s"), "10s");
  assert.equal(goDuration("720h0m0s"), "720h");
});

test("a day's bucket is the UTC day", () => {
  assert.match(bucketLabel("2026-03-01T00:00:00Z", "day"), /1/);
  assert.equal(bucketLabel("nonsense", "day"), "nonsense");
});

test("dates follow the console's language and keep the browser's region", () => {
  const now = new Date("2026-03-20T12:00:00");
  formatIn("zh", "en-US");
  assert.match(when("2026-03-01T09:30:00", now), /3月1日/);
  assert.match(relative("2026-03-20T11:58:00", now.getTime()), /分钟/);
  formatIn("en", "en-GB");
  assert.match(when("2026-03-01T09:30:00", now), /1 Mar/);
  formatIn("en", "en-US");
  assert.match(when("2026-03-01T09:30:00", now), /Mar 1/);
});
