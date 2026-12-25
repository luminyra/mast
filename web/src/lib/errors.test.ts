import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { reasonOf, statusReason } from "./errors.ts";

const zh = JSON.parse(readFileSync(new URL("../locales/zh.json", import.meta.url), "utf8")).errors as Record<string, string>;

test("mast's sentences are known, with the names in them", () => {
  const cases: [string, string, Record<string, string>][] = [
    ["the latest release is now v42; reload it and try again", "releaseChanged", { version: "42" }],
    ["release v7 cannot be read by this mast, so nothing can be published after it: roll back to v5, with over_unreadable_version 7, or run a mast that can read v7", "unreadableRoll", { version: "7", name: "5" }],
    ['flag "a.b" not found', "flagNotFound", { name: "a.b" }],
    ['cannot pause experiment in state "draft"', "experimentState", {}],
    ['properties.plan value "gold" not in allowed enum', "propertyValue", { name: "plan", value: "gold" }],
    ['properties.x is not allowed by strict schema "order.paid"', "propertyExtra", { name: "x" }],
    ['event_id must not start with "till:", which is reserved for events of the platform', "platformID", { name: "till:" }],
    ['source must not start with "platform:", which is reserved for events of the platform', "platformSource", { name: "platform:" }],
    ['name must not start with "till.", which only the platform and the app\'s backend may report', "platformName", { name: "till." }],
    ['event_id must not start with "client:", which is reserved for events of browsers and apps', "clientID", { name: "client:" }],
    ["subject_id must be a user, not an anonymous ID", "notAUser", {}],
    ["subject_id needs the access token of the user it is about", "unproven", { name: "subject_id" }],
    ["org_id must be that of the access token, or left out", "anothers", { name: "org_id" }],
    ["vane: invalid document: flags.search.semantic.rules[0]: unknown operator", "badDocument", { at: "flags.search.semantic.rules[0]" }],
    ["invalid vane document: unexpected end of JSON input", "badDocument", { at: "" }],
  ];
  for (const [raw, key, vars] of cases) {
    assert.deepEqual(reasonOf(raw), { key, vars }, raw);
    assert.ok(zh[key], key);
  }
  assert.equal(reasonOf("something new"), undefined);
});

test("every kind of failure has words of its own", () => {
  for (const status of [0, 400, 401, 403, 404, 409, 422, 429, 500, 503]) assert.ok(zh[statusReason(status)], String(status));
});
