import { type Flag, type FlagType, type ListCondition, listConditions, type Rule, tidyFlag, variantsOf } from "./doc.ts";

// The flag form's values: a flag as fields of text and lists, so that a
// field may be empty or half written while it is edited. toForm and
// toFlag go between the two, and `pnpm test` holds them to a round trip.

// Condition is one thing a rule asks of a caller: a built-in list, or
// the free attribute name.
export interface Condition {
  attr: ListCondition | "attribute";
  name: string;
  values: string[];
}

export interface RuleForm {
  id: string;
  conditions: Condition[];
  version: string;
  percent: string;
  mode: "serve" | "split";
  serve: string;
  split: { variant: string; weight: string }[];
}

export interface FlagForm {
  description: string;
  type: FlagType;
  variants: { name: string; value: string }[];
  default: string;
  serverOnly: boolean;
  salt: string;
  bucketBy: string;
  after: string;
  before: string;
  requires: { flag: string; variants: string[] }[];
  rules: RuleForm[];
  killed: boolean;
}

// writeValue is a variant's value as its field shows it: text as it is,
// anything else as JSON.
export function writeValue(type: FlagType, v: unknown): string {
  return type === "string" ? String(v ?? "") : type === "json" ? JSON.stringify(v, null, 2) : JSON.stringify(v);
}

// readValue reads the field back; it throws when the text is no value of
// the type.
export function readValue(type: FlagType, text: string): unknown {
  if (type === "string") return text;
  const v: unknown = JSON.parse(text);
  if (type === "bool" && typeof v !== "boolean") throw new Error("not a boolean");
  if (type === "int" && !Number.isSafeInteger(v)) throw new Error("not an integer");
  if (type === "float" && typeof v !== "number") throw new Error("not a number");
  return v;
}

export const goodValue = (type: FlagType, text: string) => {
  try {
    readValue(type, text);
    return true;
  } catch {
    return false;
  }
};

// Times are written in the document in UTC and edited in the browser's
// zone, to the minute.
export function toLocal(iso: string | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

export const fromLocal = (local: string) => (local ? new Date(local).toISOString().replace(".000Z", "Z") : undefined);

export function ruleForm(r: Rule): RuleForm {
  const conditions: Condition[] = [];
  for (const attr of listConditions) if (r[attr]?.length) conditions.push({ attr, name: "", values: r[attr] });
  for (const [name, values] of Object.entries(r.attributes ?? {})) conditions.push({ attr: "attribute", name, values });
  return {
    id: r.id,
    conditions,
    version: r.version ?? "",
    percent: r.percent === undefined ? "" : String(r.percent),
    mode: r.split?.length ? "split" : "serve",
    serve: r.serve ?? "",
    split: (r.split ?? []).map((w) => ({ variant: w.variant, weight: String(w.weight) })),
  };
}

function rule(f: RuleForm): Rule {
  const r: Rule = { id: f.id.trim() };
  for (const c of f.conditions) {
    if (c.values.length === 0) continue;
    if (c.attr === "attribute") r.attributes = { ...r.attributes, [c.name.trim()]: [...(r.attributes?.[c.name.trim()] ?? []), ...c.values] };
    else r[c.attr] = [...(r[c.attr] ?? []), ...c.values];
  }
  if (f.version.trim()) r.version = f.version.trim();
  if (f.percent.trim() !== "") r.percent = Number(f.percent);
  if (f.mode === "split") r.split = f.split.map((w) => ({ variant: w.variant, weight: Number(w.weight) }));
  else r.serve = f.serve;
  return r;
}

export function toForm(flag: Flag): FlagForm {
  const type = flag.type ?? "bool";
  return {
    description: flag.description ?? "",
    type,
    variants: Object.entries(variantsOf(flag)).map(([name, v]) => ({ name, value: writeValue(type, v) })),
    default: flag.default,
    serverOnly: flag.server_only ?? false,
    salt: flag.salt ?? "",
    bucketBy: flag.bucket_by ?? "",
    after: toLocal(flag.after),
    before: toLocal(flag.before),
    requires: (flag.requires ?? []).map((p) => ({ flag: p.flag, variants: p.variants ?? [] })),
    rules: (flag.rules ?? []).map(ruleForm),
    killed: flag.killed ?? false,
  };
}

// toFlag writes the form as a flag. was is the flag the form was filled
// from: a time that was not touched keeps its seconds, and the off and on
// of a boolean flag stay unwritten unless they were written.
export function toFlag(f: FlagForm, was?: Flag): Flag {
  const variants = Object.fromEntries(f.variants.map((v) => [v.name.trim(), readValue(f.type, v.value)]));
  const plain = f.type === "bool" && Object.keys(variants).length === 2 && variants.off === false && variants.on === true && !Object.keys(was?.variants ?? {}).length;
  const time = (local: string, before?: string) => (local === toLocal(before) ? before : fromLocal(local));
  return tidyFlag({
    description: f.description.trim(),
    type: f.type === "bool" && !was?.type ? undefined : f.type,
    variants: plain ? undefined : variants,
    default: f.default,
    killed: f.killed,
    server_only: f.serverOnly,
    salt: f.salt.trim(),
    bucket_by: f.bucketBy.trim(),
    requires: f.requires.map((p) => ({ flag: p.flag, variants: p.variants })),
    after: time(f.after, was?.after),
    before: time(f.before, was?.before),
    rules: f.rules.map(rule),
  });
}

export const blankRule = (n: number, variant: string): RuleForm => ({ id: `rule-${n}`, conditions: [], version: "", percent: "", mode: "serve", serve: variant, split: [] });

// startingVariants are the variants a new flag of a type begins with.
export function startingVariants(type: FlagType): FlagForm["variants"] {
  switch (type) {
    case "bool":
      return [
        { name: "off", value: "false" },
        { name: "on", value: "true" },
      ];
    case "string":
      return [
        { name: "control", value: "" },
        { name: "treatment", value: "" },
      ];
    case "json":
      return [{ name: "default", value: "{}" }];
    default:
      return [{ name: "default", value: "0" }];
  }
}
