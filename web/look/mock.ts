import type { ServerResponse } from "node:http";
import type { Connect, Plugin } from "vite";

// mock answers as mast does, with made-up data, for looking at the console
// without a mast. A saved draft is kept until the server stops; other changes are accepted and
// forgotten. The cookie "look" shows the console's other states: empty, error,
// slow, viewer, denied or fresh (nothing published, nothing connected).

const hour = 3_600_000;
const day = 24 * hour;
const at = (days: number, hours = 0) => new Date(Date.now() - days * day - hours * hour).toISOString();
const uid = (n: number) => `01a2a202-8db2-72e1-b280-${(0x2527dc3780 + n * 7919).toString(16).padStart(12, "0")}`;
// ward's word on its apps: the first has an icon, and that of the second
// cannot be had.
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const desk = "01a2a202-8d5f-7be0-8d1c-5f0e9a7b3c21"; // whose events alone are taken
const notes = "01a2a202-8d51-76f5-a2d8-edf9261bb394";
const wardApps = (url: URL) => ({ apps: [{ app_id: shop, name: "山隅书店" }, { app_id: notes, name: "Fieldnotes" }].filter((a) => url.searchParams.getAll("app_id").includes(a.app_id)).map((a) => ({ ...a, icon_url: `${url.origin}/oauth2/apps/${a.app_id}/icon/look/128.png` })) });
const wardIcon = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#0f766e"/><path d="M12 20l18 5v24l-18-5zM52 20l-18 5v24l18-5z" fill="#fff"/></svg>';

const me = { subject: uid(99), name: "林夏", role: "publisher", via: "ward", apps: [shop, notes, desk], settings: true };

type Doc = { flags: Record<string, Record<string, unknown>> };
const live: Doc = {
  flags: {
    "checkout.one-page": { description: "单页结账，稳定后移除旧流程", variants: { classic: "classic", "one-page": "one-page" }, type: "string", default: "classic", rules: [{ id: "staff", roles: ["staff"], serve: "one-page" }, { id: "rollout", platforms: ["web"], percent: 40, split: [{ variant: "classic", weight: 1 }, { variant: "one-page", weight: 1 }] }] },
    "search.semantic": { description: "按意思搜索书目", default: "off", rules: [{ id: "beta", roles: ["beta-reader"], serve: "on" }, { id: "gradual", percent: 25, serve: "on" }] },
    "reader.night-mode": { description: "夜间阅读配色", default: "on" },
    "recommend.model": { description: "推荐模型", type: "string", variants: { baseline: "baseline", graph: "graph-v3", llm: "rerank-large" }, default: "baseline", rules: [{ id: "abc", percent: 60, split: [{ variant: "baseline", weight: 50 }, { variant: "graph", weight: 30 }, { variant: "llm", weight: 20 }] }] },
    "payments.apple-pay": { description: "Apple Pay 支付入口", default: "off", rules: [{ id: "ios", platforms: ["ios"], version: ">=2.4.0", serve: "on" }] },
    "shipping.free-threshold": { description: "包邮门槛（元）", type: "int", variants: { standard: 99, member: 49 }, default: "standard", rules: [{ id: "members", attributes: { plan: ["plus", "family"] }, serve: "member" }] },
    "gift-cards": { description: "礼品卡购买入口", default: "on", killed: true, rules: [{ id: "cn", attributes: { region: ["cn"] }, serve: "on" }] },
    "catalog.cache-ttl": { description: "书目缓存时间（秒）", type: "int", variants: { short: 30, long: 600 }, default: "long", server_only: true },
  },
};
const draft: Doc = structuredClone(live);
(draft.flags["search.semantic"].rules as { percent?: number }[])[1].percent = 50;
draft.flags["recommend.model"].default = "graph";
(draft.flags["payments.apple-pay"].rules as object[]).push({ id: "mac", platforms: ["macos"], percent: 10, serve: "on" });
draft.flags["reviews.photos"] = { description: "书评可以附照片", default: "off", rules: [{ id: "beta", roles: ["beta-reader"], serve: "on" }] };
delete draft.flags["reader.night-mode"];

// The releases before the live one differ from it in what their notes say.
const back = (change: (d: Doc) => void, from: Doc) => {
  const d = structuredClone(from);
  change(d);
  return d;
};
const rule = (d: Doc, flag: string, n: number) => (d.flags[flag].rules as { percent?: number }[])[n];
const steps: [comment: string, days: number, by: number, undo: (d: Doc) => void][] = [
  ["关停礼品卡：支付回调报错", 0.4, 99, (d) => delete d.flags["gift-cards"].killed],
  ["语义搜索放量到 25%", 2.1, 99, (d) => (rule(d, "search.semantic", 1).percent = 10)],
  ["推荐模型三组实验", 5.3, 3, (d) => delete d.flags["recommend.model"].rules],
  ["单页结账放量到 40%", 6.2, 99, (d) => (rule(d, "checkout.one-page", 1).percent = 20)],
  ["回滚到 v36", 9.1, 3, (d) => (rule(d, "checkout.one-page", 1).percent = 100)],
  ["单页结账全量", 9.3, 3, (d) => (rule(d, "checkout.one-page", 1).percent = 20)],
  ["书目缓存延长到 10 分钟", 12.5, 2, (d) => (d.flags["catalog.cache-ttl"].default = "short")],
  ["", 16.2, 99, (d) => delete d.flags["shipping.free-threshold"].rules],
  ["语义搜索放量到 10%", 19.4, 99, (d) => (rule(d, "search.semantic", 1).percent = 1)],
  ["iOS 2.4 起开放 Apple Pay", 23.8, 2, (d) => delete d.flags["payments.apple-pay"]],
  ["单页结账放量到 20%", 27.7, 3, (d) => (rule(d, "checkout.one-page", 1).percent = 5)],
  ["包邮门槛", 33.6, 2, (d) => delete d.flags["shipping.free-threshold"]],
];
const top = 41;
const releases: { version: string; documentJson: string; sha256: string; comment: string; publishedBy: string; publishedAt: string }[] = [];
{
  let d = live;
  steps.forEach(([comment, days, by, undo], i) => {
    const v = top - i;
    releases.push({ version: String(v), documentJson: JSON.stringify(d), sha256: (v * 7_919_993).toString(16).padEnd(64, "a9c3e71f"), comment, publishedBy: uid(by), publishedAt: at(days) });
    d = back(undo, d);
  });
}
let saved: { documentJson: string; revision: number } | null = { documentJson: JSON.stringify(draft), revision: 7 };

const instance = (service: string, n: number, applied: number, hours: number, rejected = 0, reason = "") => ({ instanceId: `${service}-7d9f8c6b5-${["x2kqp", "m8wzt", "4hvnr"][n]}`, service, appliedVersion: String(applied), rejectedVersion: String(rejected), rejectReason: reason, sdkVersion: "0.3.0", takesKills: service !== "worker", lastSeenAt: at(0, hours) });
const instances = [
  instance("checkout", 0, 41, 0.002), instance("checkout", 1, 41, 0.003), instance("checkout", 2, 40, 0.01),
  instance("catalog", 0, 41, 0.001), instance("catalog", 1, 41, 0.004),
  instance("recommend", 0, 39, 0.02, 41, "vane: invalid document: flags.recommend.model.rules[0].split[2].variant: is not a variant"),
  instance("worker", 0, 41, 0.006),
];

const metric = (name: string, eventName: string, kind = "CONVERSION", guardrail = false, hours = 72) => ({ name, eventName, kind: `METRIC_KIND_${kind}`, guardrail, windowSeconds: String(hours * 3600) });
const experiment = (id: string, name: string, flagKey: string, state: string, weights: [string, number][], started: number | null, primary: object, rest: object = {}) => ({
  id, name, hypothesis: "", flagKey, controlVariant: weights[0][0], expectedWeights: weights.map(([variant, weight]) => ({ variant, weight })), primaryMetric: primary, guardrailMetrics: [], state: `EXPERIMENT_STATE_${state}`, winningVariant: "", conclusion: "", startedAt: started === null ? null : at(started), endedAt: null, createdAt: at((started ?? 0.5) + 0.3), ...rest,
});
const experiments = [
  experiment("exp_checkout", "单页结账", "checkout.one-page", "RUNNING", [["classic", 1], ["one-page", 1]], 6.1, metric("付费订单", "order.paid"), { hypothesis: "减少步骤可使付费订单提升 5%。", guardrailMetrics: [metric("退款", "order.refunded", "CONVERSION", true)] }),
  experiment("exp_recommend", "推荐模型三选一", "recommend.model", "RUNNING", [["baseline", 50], ["graph", 30], ["llm", 20]], 5.2, metric("加入书架", "shelf.added"), { hypothesis: "更懂内容的模型能让更多人把书加入书架。" }),
  experiment("exp_shipping", "会员包邮门槛", "shipping.free-threshold", "PAUSED", [["standard", 1], ["member", 1]], 14, metric("客单价", "order.paid", "MEAN")),
  experiment("exp_search", "语义搜索", "search.semantic", "DRAFT", [["off", 1], ["on", 1]], null, metric("搜索后打开图书", "book.opened")),
  experiment("exp_night", "夜间模式默认开启", "reader.night-mode", "CONCLUDED", [["off", 1], ["on", 1]], 48, metric("阅读时长", "reading.ended", "MEAN"), { winningVariant: "on", conclusion: "阅读时长人均增加 6 分钟，没有增加投诉，已设为默认。", endedAt: at(30) }),
];
const stats = (variant: string, exposures: number, conversions: number, lift = 0, ci = 0, base = 0, mean = conversions / exposures) => ({ variant, exposures: String(exposures), conversions: String(conversions), mean, variance: mean * (1 - mean), lift, relativeLift: base ? lift / base : 0, ciLow: lift - ci, ciHigh: lift + ci, pValue: ci === 0 ? 1 : Math.exp(-2.2 * (Math.abs(lift) / ci) ** 2 * 1.4), significant: ci > 0 && Math.abs(lift) > ci });
const results: Record<string, object> = {
  exp_checkout: { srm: { chiSquare: 0.31, pValue: 0.577, mismatch: false, totalExposures: "18432" }, primary: { metric: experiments[0].primaryMetric, variants: [stats("classic", 9180, 762), stats("one-page", 9252, 879, 0.012, 0.0081, 0.083)] }, guardrails: [{ metric: experiments[0].guardrailMetrics[0], variants: [stats("classic", 9180, 74), stats("one-page", 9252, 81, 0.0007, 0.0026, 0.0081)] }], computedAt: at(0, 0.01) },
  exp_recommend: { srm: { chiSquare: 21.4, pValue: 0.0001, mismatch: true, totalExposures: "9640" }, primary: { metric: experiments[1].primaryMetric, variants: [stats("baseline", 5060, 607), stats("graph", 2890, 379, 0.011, 0.015, 0.12), stats("llm", 1690, 179, -0.014, 0.017, 0.12)] }, guardrails: [], computedAt: at(0, 0.02) },
  exp_shipping: { srm: { chiSquare: 0.8, pValue: 0.371, mismatch: false, totalExposures: "4210" }, primary: { metric: experiments[2].primaryMetric, variants: [stats("standard", 2098, 611, 0, 0, 0, 86.4), stats("member", 2112, 640, 3.1, 5.2, 86.4, 89.5)] }, guardrails: [], computedAt: at(1) },
  exp_night: { srm: { chiSquare: 0.2, pValue: 0.65, mismatch: false, totalExposures: "26110" }, primary: { metric: experiments[4].primaryMetric, variants: [stats("off", 13020, 9120, 0, 0, 0, 31.2), stats("on", 13090, 9480, 6.1, 2.3, 31.2, 37.3)] }, guardrails: [], computedAt: at(30) },
};

const kinds: [string, string, number][] = [["book.opened", "client:web", 0], ["order.paid", "checkout", 88], ["shelf.added", "client:ios", 0], ["book.opened", "client:ios", 0], ["$mast.exposure", "sdk", 0], ["reading.ended", "client:ios", 27], ["book.opened", "client:web", 0], ["till.refund.succeeded", "platform:till", 46], ["till.payment.succeeded", "checkout", 88]];
const events = Array.from({ length: 100 }, (_, i) => {
  const [name, source, value] = kinds[(i * 7 + (i % 4)) % kinds.length];
  return { eventId: `${source === "platform:till" ? "till:" : source.startsWith("client") ? "client:" : ""}evt_${(7_919_993 + i * 104_729).toString(36)}`, env: "prod", name, subjectId: i % 7 === 3 ? "" : uid((i * 13) % 24), anonymousId: i % 7 === 3 ? `anon-${(i * 7919).toString(36)}` : "", orgId: "", source, value: value ? value + (i % 9) * 3 : 0, hasValue: value > 0, propertiesJson: JSON.stringify(name.startsWith("order") ? { currency: "CNY", items: 1 + (i % 4) } : { book: `b-${1000 + i * 17}` }), occurredAt: at(0, i * 0.07), receivedAt: at(0, i * 0.07) };
});
const volume: Record<string, number> = { "book.opened": 420, "order.paid": 38, "shelf.added": 96, "$mast.exposure": 610, "reading.ended": 210, "till.refund.succeeded": 3, "till.payment.succeeded": 9 };
const series = (name: string, granularity: string, from: string) => {
  const step = granularity === "hour" ? hour : day;
  const scale = (volume[name] ?? 0) * (granularity === "hour" ? 1 : 24);
  const out = [];
  for (let x = Math.ceil(Date.parse(from) / step) * step, i = 0; x <= Date.now() && scale; x += step, i++) {
    const h = new Date(x).getUTCHours();
    const swing = granularity === "hour" ? 0.55 + 0.45 * Math.sin(((h - 5) / 24) * 2 * Math.PI) : 0.85 + 0.2 * Math.sin((i / 7) * 2 * Math.PI) + i * 0.004;
    const count = Math.round(scale * swing * (0.94 + ((i * 7) % 11) / 90));
    out.push({ bucket: new Date(x).toISOString(), count: String(count), uniqueSubjects: String(Math.round(count * 0.71)), valueSum: name === "order.paid" ? count * 88 : 0 });
  }
  return out;
};
const field = (name: string, type = "STRING", required = true, enumValues: string[] = []) => ({ name, type: `SCHEMA_FIELD_TYPE_${type}`, required, enumValues });
const schemas = [
  { name: "order.paid", description: "订单完成付款", strict: true, fields: [field("currency", "STRING", true, ["CNY", "USD"]), field("items", "NUMBER"), field("coupon", "STRING", false)], updatedAt: at(20) },
  { name: "order.refunded", description: "", strict: false, fields: [field("currency"), field("reason", "STRING", false)], updatedAt: at(20) },
  { name: "shelf.added", description: "把书加入书架", strict: false, fields: [field("book")], updatedAt: at(44) },
];
const refusals: [string, string][] = [["order.paid", 'properties.currency value "RMB" not in allowed enum'], ["order.paid", "properties.items must be a number"], ["order.paid", 'properties.debug is not allowed by strict schema "order.paid"'], ["shelf.added", "properties.book is required"], ["order.paid", 'properties.currency value "RMB" not in allowed enum'], ["", "either subject_id or anonymous_id is required"]];
const errors = Array.from({ length: 23 }, (_, i) => ({ id: String(900 - i), eventId: `evt_x${i}`, eventName: refusals[(i * i) % 6][0], reason: refusals[(i * i) % 6][1], payloadJson: JSON.stringify({ currency: "RMB", items: "2" }), occurredAt: at(0, 0.4 + i * 2.3) }));

const audited = (id: number, action: string, resourceType: string, resourceId: string, days: number, who: number, attrs: object, reason = "") => ({ id: String(id), actorKind: "user", actorId: uid(who), action, resourceType, resourceId, outcome: "success", reason, attrsJson: JSON.stringify({ env: "prod", ...attrs }), occurredAt: at(days) });
const audit = [
  audited(90, "app.webhook.secret_rotated", "webhook", shop, 0.02, 99, { env: undefined, overlap_hours: 24 }),
  audited(89, "app.webhook.saved", "webhook", shop, 0.021, 99, { env: undefined, fields: "url, secret", enabled: true }),
  audited(88, "app.key.created", "app_key", "k1", 0.03, 99, { name: "checkout", kind: "read" }),
  audited(80, "flag.draft.updated", "env", "prod", 0.05, 99, { base_version: 41, flag_count: 8 }),
  audited(79, "experiment.started", "experiment", "exp_recommend", 5.2, 3, { name: "推荐模型三选一", flag_key: "recommend.model" }),
  audited(78, "schema.registered", "schema", "order.paid", 20, 2, { env: undefined, field_count: 3 }),
  ...releases.map((r, i) => {
    const v = Number(r.version);
    const days = steps[i][1];
    const who = steps[i][2];
    return i === 0
      ? audited(v, "flag.killed", "flag", "gift-cards", days, who, { version: v, flag_key: "gift-cards", killed: true }, r.comment)
      : r.comment.startsWith("回滚")
        ? audited(v, "flag.release.rollback", "env", "prod", days, who, { version: v, target_version: 36 }, r.comment)
        : audited(v, "flag.release.published", "env", "prod", days, who, { version: v, flag_count: 8 }, r.comment);
  }),
  audited(12, "flag.release.published", "env", "staging", 3, 2, { env: "staging", version: 88, flag_count: 9 }, "预发布验证"),
].sort((a, b) => b.occurredAt.localeCompare(a.occurredAt));

const settings = {
  envs: ["dev", "staging", "prod"],
  stream: { enabled: true, name: "MAST", subjectPrefix: "mast" },
  platforms: [{ name: "till", stream: "TILL", subjectPrefix: "till", env: "prod" }],
  archive: { enabled: true, kind: "bucket", location: "s3://bookshop-events", every: "24h0m0s", hotMaxAge: "720h0m0s" },
  rollup: { every: "1m0s", dayEvery: "10m0s" },
  limits: { ingestPerWindow: 50000, usersPerWindow: 50000, visitorsPerWindow: 20000, clientPerWindow: 1000, window: "1m0s" },
};

const keys = [
  { keyId: "k1", name: "checkout", kind: "APP_KEY_KIND_READ", env: "prod", hint: "••••m2Vf", createTime: at(31), createdBy: uid(2) },
  { keyId: "k2", name: "read_keys.staging[0]", kind: "APP_KEY_KIND_READ", env: "staging", hint: "••••0-aK", createTime: at(60), createdBy: "import" },
  { keyId: "k3", name: "发布脚本", kind: "APP_KEY_KIND_PUBLISH", env: "", hint: "••••Qx7d", createTime: at(12), createdBy: uid(3) },
];
const apps = [
  { appId: shop, enabled: true, staleFlags: [{ env: "staging", since: at(0, 0.4), versionInUse: "40", unreadableVersion: "41" }], keyCount: 3, webhook: { enabled: true, urlHint: "https://api.bookshop.example.com/••••mast", eventTypes: ["flag.killed", "flag.release.published"], secretHint: "••••pQ8=", previousSecretUntil: at(-0.6), revision: "31", updateTime: at(2) }, wardKeyHint: "••••w9Kd", revision: "31", createTime: at(60), updateTime: at(2) },
  { appId: notes, enabled: false, console: true, keyCount: 0, webhook: { enabled: true, urlHint: "https://fieldnotes.example.com/••••", secretHint: "••••Zk1=", revision: "20", problem: "The stored secret cannot be opened: the key that sealed it is gone, or what is beside it was changed in the database.", updateTime: at(9) }, wardKeyProblem: "The stored secret cannot be opened.", wardKeyHint: "••••1aBc", revision: "20", createTime: at(50), updateTime: at(9) },
  { appId: desk, enabled: true, eventsOnly: true, revision: "33", createTime: at(5), updateTime: at(5) },
];

interface Asked {
  url?: string;
  appId?: string;
  name?: string;
  documentJson?: string;
  expectedRevision?: string;
  flagKey?: string;
  useDraft?: boolean;
}

function answer(method: string, url: URL, body: Asked, fresh: boolean): unknown {
  const p = decodeURIComponent(url.pathname).replace(/^\/v1/, "");
  if (p === "/me") return me;
  if (p === "/admin/deletedApps") return { apps: fresh ? [] : [{ appId: "01a2a202-0000-7000-8000-000000000001", deleteTime: at(3), deletedBy: uid(2) }] };
  const [, id, more = ""] = /^\/admin\/apps(?:\/([^/:]+))?(.*)$/.exec(p) ?? [];
  if (p.startsWith("/admin/")) {
    if (method === "GET" && !id) return { apps };
    if (more === "/keys") return method === "GET" ? { keys: id === shop ? keys : [] } : { key: keys[0], secret: "mr_look" };
    if (more.startsWith("/webhook") && method !== "DELETE") return { webhook: apps[0].webhook, ...(body.url !== "" && { secret: "whsec_look" }) };
    return method === "GET" ? apps.find((a) => a.appId === id) : {};
  }
  const rest = /^\/apps\/[^/]+(\/.*)$/.exec(p)?.[1] ?? "";
  if (rest === "/settings") return settings;
  const q = url.searchParams;
  if (rest === "/audit") return { entries: fresh ? [] : audit.filter((e) => !q.get("action") || e.action === q.get("action")), nextPageToken: "" };
  if (rest === "/events") return { events: fresh ? [] : events.filter((e) => (!q.get("name") || e.name === q.get("name")) && (!q.get("subjectId") || q.get("subjectId") === (e.subjectId || `anon:${e.anonymousId}`))), nextPageToken: "" };
  if (rest === "/events:errors") return { errors: fresh ? [] : errors, nextPageToken: "" };
  if (rest === "/metrics:series") return { points: fresh ? [] : series(q.get("eventName") ?? "", q.get("granularity") ?? "day", q.get("startTime") ?? "") };
  if (rest === "/schemas") return { schemas: fresh ? [] : schemas };
  const env = /^\/envs\/[^/]+(.*)$/.exec(rest)?.[1] ?? "";
  if (env === "/draft" && method === "PUT") {
    saved = { documentJson: body.documentJson ?? "", revision: (saved?.revision ?? 0) + 1 };
    return {};
  }
  if (env === "/draft" && method === "DELETE") {
    if (!rest.startsWith("/envs/dev/")) saved = null;
    return {};
  }
  const none = { version: "0", documentJson: '{"flags":{}}', sha256: "", comment: "", publishedBy: "", publishedAt: null };
  if (rest.endsWith("/envs/dev/draft") && method === "GET" && !fresh) return { documentJson: "", baseVersion: String(top), revision: "9", updatedBy: uid(2), updatedAt: at(0, 3), unreadable: true };
  if (env === "/draft") return fresh || !saved ? { documentJson: fresh ? none.documentJson : releases[0].documentJson, baseVersion: fresh ? "0" : String(top), revision: "0", updatedBy: "", updatedAt: null } : { documentJson: saved.documentJson, baseVersion: String(top), revision: String(saved.revision), updatedBy: me.subject, updatedAt: at(0, 1.2) };
  if (/\/envs\/staging\//.test(rest) && !fresh) { // whose latest release cannot be read
    if (env === "/releases") return { releases: [{ ...releases[0], documentJson: "", unreadable: true }, ...releases.slice(1)].slice(0, Number(q.get("limit")) || 100), nextPageToken: "" };
    if (env === "/releases/0") return releases[1];
    if (env === `/releases/${top}`) return { ...releases[0], documentJson: "", unreadable: true, flags: [{ key: "checkout.one-page", killed: false }, { key: "checkout.wallet", killed: false }, { key: "gift-card", killed: true }] };
  }
  if (/\/envs\/dev\//.test(rest) && !fresh) { // with a kill that is in no release, and a draft that cannot be read
    const doc = JSON.parse(releases[0].documentJson) as { flags: Record<string, object> };
    doc.flags["checkout.one-page"] = { ...doc.flags["checkout.one-page"], killed: true };
    if (env === "/releases/0") return { ...releases[0], documentJson: JSON.stringify(doc), killedBeside: ["checkout.one-page"] };
  }
  if (env === "/releases") return method === "GET" ? { releases: fresh ? [] : releases, nextPageToken: "" } : { ...releases[0], version: String(top) };
  const v = /^\/releases\/(\d+)$/.exec(env)?.[1];
  if (v) return fresh ? none : v === "0" ? releases[0] : releases.find((r) => r.version === v);
  if (env === "/instances") return { instances: fresh ? [] : instances };
  if (env === "/experiments") return method === "GET" ? { experiments: fresh ? [] : experiments } : experiments[3];
  const e = /^\/experiments\/([^/:]+)(\/results)?$/.exec(env);
  if (e) return e[2] ? results[e[1]] : experiments.find((x) => x.id === e[1]);
  if (env === ":evaluate") return { key: body.flagKey, valueJson: "true", variant: "on", reason: "rule", rule: "gradual", bucket: 1873, releaseVersion: String(top) };
  if (env === ":snapshot") return { releaseVersion: String(top), etag: "look", flags: { "reader.night-mode": { valueJson: "true", variant: "on" }, "search.semantic": { valueJson: "false", variant: "off" } } };
  return method === "GET" ? undefined : {};
}

// empty takes everything out of an answer's lists.
const empty = (v: unknown) => (v && typeof v === "object" ? Object.fromEntries(Object.entries(v).map(([k, x]) => [k, Array.isArray(x) && k !== "envs" && k !== "apps" ? [] : x])) : v);

const b64 = (v: object) => Buffer.from(JSON.stringify(v)).toString("base64url");

const json = (res: ServerResponse, v: unknown, status = 200) => {
  res.statusCode = status;
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify(v));
};

// api is mast's API alone. A state other than the usual is in the address, as
// /look-error/v1/me. bridge's preview has it too.
export const api: Connect.NextHandleFunction = async (req, res, next) => {
  const url = new URL(req.url ?? "/", "http://look");
  const [, state, rest] = /^(?:\/look-(\w+))?(\/v1\/.*)$/.exec(url.pathname) ?? [];
  if (!rest) return next();
  url.pathname = rest;
  let text = "";
  for await (const chunk of req) text += chunk;
  if (rest === "/v1/login") return json(res, { ward: { issuer: `http://${req.headers.host}`, clientId: "look" } });
  if (state === "denied") return json(res, { title: "Forbidden", status: 403, detail: "no role in mast" }, 403);
  const starts = /^\/v1\/(me|apps\/[^/]+\/settings)$/.test(rest);
  if (state === "slow" && !starts) return;
  if (state === "error" && !starts) return json(res, { title: "Service Unavailable", status: 503, detail: "database: connection refused" }, 503);
  const found = answer(req.method ?? "GET", url, text ? JSON.parse(text) : {}, state === "fresh" || state === "empty");
  if (found === undefined) return json(res, { title: "Not Found", status: 404, detail: "release not found" }, 404);
  if (state === "viewer" && rest === "/v1/me") return json(res, { ...me, role: "viewer", settings: false });
  if (state === "none" && rest === "/v1/me") return json(res, { ...me, apps: [] });
  json(res, state === "empty" ? empty(found) : found);
};

export function mock(): Plugin {
  const handle: Connect.NextHandleFunction = async (req, res, next) => {
    const url = new URL(req.url ?? "/", `http://${req.headers.host}`);
    // The API's requests carry no cookies: the state goes in their address.
    const picked = /(?:^|; )look=(\w+)/.exec(req.headers.cookie ?? "")?.[1];
    if (url.pathname === "/oauth2/apps") return json(res, wardApps(url));
    if (url.pathname.startsWith(`/oauth2/apps/${shop}/icon/`)) return void res.writeHead(200, { "Content-Type": "image/svg+xml" }).end(wardIcon);
    if (url.pathname.startsWith("/oauth2/apps/")) return void res.writeHead(404).end();
    if (url.pathname === "/config.json") return json(res, { server: picked ? `/look-${picked}/` : "/" });
    // A ward that lets everyone in at once: the nonce comes back in the code.
    const there = (p: string) => `${url.origin}/oauth2/${p}`;
    if (url.pathname === "/.well-known/openid-configuration") return json(res, { issuer: url.origin, authorization_endpoint: there("authorize"), token_endpoint: there("token"), end_session_endpoint: there("logout") });
    if (url.pathname === "/oauth2/token") {
      let form = "";
      for await (const chunk of req) form += chunk;
      const nonce = Buffer.from(new URLSearchParams(form).get("code") ?? "", "base64url").toString();
      return json(res, { access_token: "look", token_type: "Bearer", expires_in: 86_400, id_token: `${b64({ alg: "none" })}.${b64({ iss: url.origin, aud: "look", nonce, sub: "look", exp: Math.floor(Date.now() / 1000) + 86_400 })}.` });
    }
    if (url.pathname === "/oauth2/authorize" || url.pathname === "/oauth2/logout") {
      const to = new URL(url.searchParams.get("redirect_uri") ?? url.searchParams.get("post_logout_redirect_uri") ?? "/", url.origin);
      if (url.searchParams.has("nonce")) to.searchParams.set("code", Buffer.from(url.searchParams.get("nonce")!).toString("base64url"));
      if (url.searchParams.has("state")) to.searchParams.set("state", url.searchParams.get("state")!);
      return void res.writeHead(302, { Location: to.href }).end();
    }
    api(req, res, next);
  };
  return {
    name: "mast-mock",
    configureServer: (server) => void server.middlewares.use(handle),
    configurePreviewServer: (server) => void server.middlewares.use(handle),
  };
}
