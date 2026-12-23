// The flag document, as vane reads it: what a release publishes and a
// draft edits. These are its shapes and the pure functions over it, which
// `pnpm test` covers.

export type FlagType = "bool" | "string" | "int" | "float" | "json";
export const flagTypes: FlagType[] = ["bool", "string", "int", "float", "json"];

export interface Weight {
  variant: string;
  weight: number;
}

export interface Prerequisite {
  flag: string;
  variants?: string[];
}

// The conditions of a rule that are lists of names; free attributes are
// in attributes, by name.
export const listConditions = ["subjects", "apps", "orgs", "roles", "org_roles", "platforms", "auth_methods"] as const;
export type ListCondition = (typeof listConditions)[number];

export type Rule = { id: string; version?: string; attributes?: Record<string, string[]>; percent?: number; serve?: string; split?: Weight[] } & Partial<Record<ListCondition, string[]>>;

export interface Flag {
  description?: string;
  type?: FlagType;
  variants?: Record<string, unknown>;
  default: string;
  killed?: boolean;
  server_only?: boolean;
  salt?: string;
  bucket_by?: string;
  requires?: Prerequisite[];
  after?: string;
  before?: string;
  rules?: Rule[];
}

export interface Doc {
  flags: Record<string, Flag>;
}

export function parseDoc(json: string | undefined): Doc {
  const doc = json ? (JSON.parse(json) as Partial<Doc>) : {};
  return { flags: doc.flags ?? {} };
}

// variantsOf names a flag's variants; a boolean flag without any has off
// and on.
export function variantsOf(flag: Flag): Record<string, unknown> {
  if (flag.variants && Object.keys(flag.variants).length > 0) return flag.variants;
  return (flag.type ?? "bool") === "bool" ? { off: false, on: true } : {};
}

// The order a flag is written in, the one of vane's documentation. The
// database keeps no order of its own.
const flagOrder = ["description", "type", "variants", "default", "killed", "server_only", "salt", "bucket_by", "requires", "after", "before", "rules"];
const ruleOrder = ["id", ...listConditions, "version", "attributes", "percent", "serve", "split"];
const smallOrder = ["flag", "variant", "variants", "weight"];

function sorted(o: Record<string, unknown>, order: string[]): [string, unknown][] {
  const rank = (k: string) => (order.includes(k) ? order.indexOf(k) : order.length);
  return Object.entries(o).sort(([a], [b]) => rank(a) - rank(b) || (a < b ? -1 : a > b ? 1 : 0));
}

const absent = (v: unknown) => v === undefined || v === null || v === false || v === "" || (Array.isArray(v) && v.length === 0) || (typeof v === "object" && Object.keys(v as object).length === 0);

// tidyFlag writes a flag in one way whatever order its keys came in, and
// leaves out what only says the default, so that two flags that mean the
// same read the same.
export function tidyFlag(flag: Flag): Flag {
  const out: Record<string, unknown> = {};
  for (const [k, v] of sorted(flag as unknown as Record<string, unknown>, flagOrder)) {
    if (k === "default") out[k] = v;
    else if (absent(v)) continue;
    else if (k === "variants") out[k] = Object.fromEntries(sorted(v as Record<string, unknown>, []));
    else if (k === "rules") out[k] = (v as Rule[]).map(tidyRule);
    else if (k === "requires") out[k] = (v as Prerequisite[]).map((p) => tidy(p as unknown as Record<string, unknown>, smallOrder));
    else out[k] = v;
  }
  return out as unknown as Flag;
}

function tidyRule(rule: Rule): Rule {
  const out: Record<string, unknown> = {};
  for (const [k, v] of sorted(rule as unknown as Record<string, unknown>, ruleOrder)) {
    // A percentage of zero admits nobody, which is not the same as none.
    if (k !== "id" && k !== "percent" && absent(v)) continue;
    if (v === undefined || v === null) continue;
    if (k === "attributes") out[k] = Object.fromEntries(sorted(v as Record<string, unknown>, []));
    else if (k === "split") out[k] = (v as Weight[]).map((w) => tidy(w as unknown as Record<string, unknown>, smallOrder));
    else out[k] = v;
  }
  return out as unknown as Rule;
}

function tidy(o: Record<string, unknown>, order: string[]): Record<string, unknown> {
  return Object.fromEntries(sorted(o, order).filter(([, v]) => !absent(v)));
}

export function tidyDoc(doc: Doc): Doc {
  return { flags: Object.fromEntries(Object.keys(doc.flags).sort().map((k) => [k, tidyFlag(doc.flags[k])])) };
}

export const flagText = (flag: Flag | undefined) => (flag ? JSON.stringify(tidyFlag(flag), null, 2) + "\n" : "");
export const docText = (doc: Doc) => JSON.stringify(tidyDoc(doc), null, 2) + "\n";

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
export const sameFlag = (a: Flag | undefined, b: Flag | undefined) => flagText(a) === flagText(b);
export const sameDoc = (a: Doc, b: Doc) => docText(a) === docText(b);

export type Change = "added" | "modified" | "removed";

// changes lists the flags that differ between two documents, by key.
export function changes(from: Doc, to: Doc): Record<string, Change> {
  const out: Record<string, Change> = {};
  for (const k of [...new Set([...Object.keys(from.flags), ...Object.keys(to.flags)])].sort()) {
    if (!has(from, k)) out[k] = "added";
    else if (!has(to, k)) out[k] = "removed";
    else if (!sameFlag(from.flags[k], to.flags[k])) out[k] = "modified";
  }
  return out;
}

const has = (doc: Doc, key: string) => Object.hasOwn(doc.flags, key);
const flagOf = (doc: Doc, key: string): Flag | undefined => (has(doc, key) ? doc.flags[key] : undefined);

// rebase carries a draft made on base over to a later release: what the
// draft changed is kept, and everything else is as the later release has
// it, field by field. A kill switch thrown after the draft was started so
// stays thrown. conflicts are the flags both sides changed the same field
// of, where the draft's value was kept.
export function rebase(base: Doc, draft: Doc, active: Doc): { doc: Doc; conflicts: string[] } {
  const flags: Record<string, Flag> = {};
  const conflicts: string[] = [];
  for (const k of new Set([...Object.keys(active.flags), ...Object.keys(draft.flags)])) {
    const b = flagOf(base, k);
    const d = flagOf(draft, k);
    const a = flagOf(active, k);
    if (sameFlag(d, b)) {
      if (a) flags[k] = a;
      continue;
    }
    if (!d) {
      if (!sameFlag(a, b)) conflicts.push(k);
      continue;
    }
    if (!a || !b) {
      if (!sameFlag(a, b) && !sameFlag(a, d)) conflicts.push(k);
      flags[k] = d;
      continue;
    }
    const [tb, td, ta] = [b, d, a].map((f) => tidyFlag(f) as unknown as Record<string, unknown>);
    const merged: Record<string, unknown> = {};
    let clash = false;
    for (const field of new Set([...Object.keys(ta), ...Object.keys(td)])) {
      const changed = !same(td[field], tb[field]);
      if (changed && !same(ta[field], tb[field]) && !same(ta[field], td[field])) clash = true;
      const v = changed ? td[field] : ta[field];
      if (v !== undefined) merged[field] = v;
    }
    if (clash) conflicts.push(k);
    flags[k] = tidyFlag(merged as unknown as Flag);
  }
  return { doc: tidyDoc({ flags }), conflicts: conflicts.sort() };
}

// killedFlags are the flags of doc whose kill switch is on.
export const killedFlags = (doc: Doc): string[] =>
  Object.keys(doc.flags)
    .filter((k) => doc.flags[k].killed)
    .sort();

// keepKilled is doc with every flag killed that is so live, as mast saves
// and publishes it: a kill switch is taken back by restoring the flag alone.
export function keepKilled(live: Doc, doc: Doc): Doc {
  const flags = { ...doc.flags };
  for (const k of killedFlags(live)) if (has(doc, k)) flags[k] = { ...flags[k], killed: true };
  return { flags };
}

// A key is 1 to 128 ASCII letters, digits, '-', '_', '.' and ':'.
export const validKey = (key: string) => /^[A-Za-z0-9\-_.:]{1,128}$/.test(key);

// referrers are the flags that require the one at key.
export function referrers(doc: Doc, key: string): string[] {
  return Object.entries(doc.flags)
    .filter(([, f]) => f.requires?.some((p) => p.flag === key))
    .map(([k]) => k)
    .sort();
}
