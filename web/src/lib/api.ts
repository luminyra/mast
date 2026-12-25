import type { Connection } from "@luminyra/console/embed";
import { shareLook } from "@luminyra/console/lib/look";
import { serverURL } from "@luminyra/console/lib/server";
import { SessionOver } from "@luminyra/console/lib/ward";

import { i18n } from "@/lib/text";
import { failureInWords } from "@/lib/words";

// The console is deployed apart from mast. config.json, beside
// index.html, names the mast it talks to; without it, or
// without a server in it, the console calls its own origin, as when one
// reverse proxy serves both. A server with a path, such as
// https://example.com/mast/, prefixes the API's paths.
let root = new URL("/", window.location.href);

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly code?: string,
    // raw is what mast said, where message puts it in other words.
    readonly raw?: string,
  ) {
    super(message);
  }
}

export interface ConsoleConfig {
  server: string;
}

// The bearer token of every request comes from the session, which may
// refresh it first; it is set once someone has signed in.
let bearer: () => Promise<string> = async () => "";
// onRejected hears of a 401, when a token stops working.
let rejected: () => void = () => {};

export function setBearer(get: () => Promise<string>, onRejected: () => void = () => {}) {
  bearer = get;
  rejected = onRejected;
}

// connected is the page that this console is embedded in, and what connects
// it to mast.
let connected: Connection | null = null;

// connect takes the place of config.json and of signing in at ward, in a page
// that this console is embedded in.
export function connect(to: Connection) {
  connected = to;
  root = new URL(to.server);
  setBearer(to.bearer, to.expired);
}

// connection is where the console was connected to.
export function connection(): Connection {
  if (!connected) throw new Error("mast's console is not connected");
  return connected;
}

// config reads config.json and points the API at its server.
export async function config(): Promise<ConsoleConfig> {
  const res = await fetch(new URL("config.json", document.baseURI), { cache: "no-store" });
  // No config.json means the console's own origin. A host that answers
  // every path with index.html, as single-page hosts and the dev server
  // do, says so with an HTML page rather than a 404.
  const json = res.headers.get("content-type")?.includes("json") ?? false;
  if (res.status === 404 || (res.ok && !json)) {
    shareLook();
    return { server: root.href };
  }
  if (!res.ok) throw new ApiError(res.status, res.statusText);
  const cfg: Partial<ConsoleConfig & { look_domain: string }> = await res.json();
  shareLook(cfg.look_domain);
  if (cfg.server) root = serverURL(cfg.server, window.location.href);
  return { server: root.href };
}

type Query = Record<string, string | number | boolean | undefined>;

function url(path: string, query?: Query): URL {
  const u = new URL(path.replace(/^\//, ""), root);
  for (const [k, v] of Object.entries(query ?? {})) {
    if (v !== undefined && v !== "") u.searchParams.set(k, String(v));
  }
  return u;
}

interface Options {
  query?: Query;
  body?: unknown;
  token?: string;
}

export async function request<T>(method: string, path: string, opts: Options = {}): Promise<T> {
  // A ward session that cannot be refreshed is over, as on a 401.
  const token =
    opts.token ??
    (await bearer().catch((e: unknown) => {
      const error = e instanceof SessionOver ? new ApiError(401, e.message) : e;
      if (error instanceof ApiError && error.status === 401) rejected();
      throw error;
    }));
  const headers: Record<string, string> = { "Accept-Language": i18n.resolvedLanguage === "zh" ? "zh-CN" : "en" };
  if (token) headers.Authorization = `Bearer ${token}`;
  if (opts.body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(url(path, opts.query), {
    method,
    headers,
    credentials: "omit",
    body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
  }).catch((e: unknown) => {
    throw told(0, e instanceof Error ? e.message : String(e));
  });
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  if (!res.ok) {
    if (res.status === 401 && opts.token === undefined) rejected();
    throw failure(res.status, text, res.statusText);
  }
  return (text ? JSON.parse(text) : undefined) as T;
}

// mast answers errors as problem details: {title, status, detail, code}.
export function failure(status: number, text: string, fallback: string): ApiError {
  try {
    const v = JSON.parse(text);
    return told(status, String(v?.detail || v?.title || v?.message || fallback), typeof v?.code === "string" ? v.code : undefined);
  } catch {
    return told(status, text.trim() || fallback || String(status));
  }
}

function told(status: number, raw: string, code?: string): ApiError {
  const words = failureInWords(status, raw);
  return new ApiError(status, words, code, words === raw ? undefined : raw);
}

export const api = {
  get: <T>(path: string, query?: Query) => request<T>("GET", path, { query }),
  post: <T>(path: string, body: unknown = {}) => request<T>("POST", path, { body }),
  put: <T>(path: string, body: unknown) => request<T>("PUT", path, { body }),
  del: <T>(path: string, query?: Query) => request<T>("DELETE", path, { query }),
};

// isConflict says that what a change was made from has changed meanwhile.
export const isConflict = (e: unknown): e is ApiError => e instanceof ApiError && e.status === 409;

export const enc = encodeURIComponent;

// Scope is the app and environment a page is about.
export interface Scope {
  app: string;
  env: string;
}

export const appPath = (app: string, rest = "") => `/v1/apps/${enc(app)}${rest}`;
// adminPath is an app's in AdminService, and without one that of all apps.
export const adminPath = (app = "", rest = "") => `/v1/admin/apps${app && `/${enc(app)}`}${rest}`;
export const envPath = ({ app, env }: Scope, rest = "") => `/v1/apps/${enc(app)}/envs/${enc(env)}${rest}`;

// --- shapes of mast's API, as api/proto defines them. 64-bit numbers are
// strings, as protobuf's JSON writes them. ---

export type Role = "viewer" | "editor" | "publisher";
export const roles: Role[] = ["viewer", "editor", "publisher"];

export interface Me {
  subject: string;
  name: string;
  role: Role;
  via: "ward" | "key";
  apps: string[];
  // settings says that they may set up apps.
  settings: boolean;
}

// whoami is who signed in, what they may do, and the apps mast serves.
export const whoami = () => api.get<Me>("/v1/me");

export interface LoginInfo {
  ward: { issuer: string; clientId: string } | null;
}

// App is an app that mast serves, as AdminService has it. What is empty is
// left out of its JSON.
export interface App {
  appId: string;
  enabled?: boolean;
  // eventsOnly says that mast takes the platform's events of the app, and that
  // nothing else can be done with it.
  eventsOnly?: boolean;
  // staleFlags are the environments whose latest release is not served.
  staleFlags?: { env: string; since: string; versionInUse?: string; unreadableVersion?: string }[];
  // console says that mast's operators sign in to this app.
  console?: boolean;
  keyCount?: number;
  webhook?: Webhook;
  wardKeyHint?: string;
  wardKeyProblem?: string;
}

export interface DeletedApp {
  appId: string;
  deleteTime: string;
  deletedBy?: string;
}

export interface AppKey {
  keyId: string;
  name: string;
  kind: "APP_KEY_KIND_READ" | "APP_KEY_KIND_PUBLISH";
  // env is the only one of a read-only key.
  env?: string;
  hint: string;
  createTime: string;
  createdBy?: string;
}

export interface Webhook {
  enabled?: boolean;
  // urlHint is the host of the address, and its end.
  urlHint?: string;
  eventTypes?: string[];
  secretHint?: string;
  previousSecretUntil?: string;
  revision: string;
  // problem is why these settings are not in use.
  problem?: string;
}

export interface Settings {
  envs: string[];
  stream: { enabled: boolean; name: string; subjectPrefix: string };
  platforms: { name: string; stream: string; subjectPrefix: string; env: string }[] | null;
  archive: { enabled: boolean; kind: "dir" | "bucket"; location: string; every: string; hotMaxAge: string };
  rollup: { every: string; dayEvery: string };
  limits: { ingestPerWindow: number; usersPerWindow?: number; visitorsPerWindow?: number; clientPerWindow?: number; window: string };
}

export interface Draft {
  documentJson: string;
  baseVersion: string;
  // revision changes with every save; "0" says no draft is saved.
  revision: string;
  updatedBy: string;
  updatedAt: string | null;
  // unreadable says that mast cannot read the document, which is left out.
  unreadable?: boolean;
}

export interface Release {
  version: string;
  documentJson: string;
  sha256: string;
  comment: string;
  publishedBy: string;
  publishedAt: string | null;
  // unreadable says that mast cannot read the document, which is left out.
  unreadable?: boolean;
  // flags are those of an unreadable release, as far as mast can tell.
  flags?: { key: string; killed: boolean }[];
  // killedBeside are, of the release in use, the flags killed that were not when
  // it was published.
  killedBeside?: string[];
}

export interface Caller {
  subject?: string;
  app?: string;
  org?: string;
  roles?: string[];
  orgRoles?: string[];
  authMethod?: string;
  platform?: string;
  clientVersion?: string;
  attrs?: Record<string, string>;
}

export interface Evaluation {
  key: string;
  valueJson: string;
  variant: string;
  reason: string;
  rule: string;
  bucket: number;
  releaseVersion: string;
}

export interface Snapshot {
  releaseVersion: string;
  etag: string;
  flags: Record<string, { valueJson: string; variant: string }>;
}

export interface Instance {
  instanceId: string;
  service: string;
  appliedVersion: string;
  rejectedVersion: string;
  rejectReason: string;
  sdkVersion: string;
  // takesKills says that it hears of kills that are in no release.
  takesKills: boolean;
  lastSeenAt: string | null;
}

export interface AuditEntry {
  id: string;
  actorKind: string;
  actorId: string;
  action: string;
  resourceType: string;
  resourceId: string;
  outcome: string;
  reason: string;
  attrsJson: string;
  occurredAt: string;
}

export type ExperimentState = "EXPERIMENT_STATE_DRAFT" | "EXPERIMENT_STATE_RUNNING" | "EXPERIMENT_STATE_PAUSED" | "EXPERIMENT_STATE_CONCLUDED";
export type MetricKind = "METRIC_KIND_CONVERSION" | "METRIC_KIND_MEAN";

export interface Metric {
  name: string;
  eventName: string;
  kind: MetricKind;
  guardrail: boolean;
  windowSeconds: string;
}

export interface Experiment {
  id: string;
  name: string;
  hypothesis: string;
  flagKey: string;
  controlVariant: string;
  expectedWeights: { variant: string; weight: number }[];
  primaryMetric: Metric | null;
  guardrailMetrics: Metric[];
  state: ExperimentState;
  winningVariant: string;
  conclusion: string;
  startedAt: string | null;
  endedAt: string | null;
  createdAt: string;
}

export interface VariantStats {
  variant: string;
  exposures: string;
  conversions: string;
  mean: number;
  variance: number;
  lift: number;
  relativeLift: number;
  ciLow: number;
  ciHigh: number;
  pValue: number;
  significant: boolean;
}

export interface MetricResult {
  metric: Metric;
  variants: VariantStats[];
}

export interface Results {
  srm: { chiSquare: number; pValue: number; mismatch: boolean; totalExposures: string } | null;
  primary: MetricResult | null;
  guardrails: MetricResult[];
  computedAt: string;
}

export type FieldType = "SCHEMA_FIELD_TYPE_STRING" | "SCHEMA_FIELD_TYPE_NUMBER" | "SCHEMA_FIELD_TYPE_BOOL";

export interface Schema {
  name: string;
  description: string;
  strict: boolean;
  fields: { name: string; type: FieldType; required: boolean; enumValues: string[] }[];
  updatedAt: string;
}

export interface StoredEvent {
  eventId: string;
  env: string;
  name: string;
  subjectId: string;
  anonymousId: string;
  orgId: string;
  source: string;
  value: number;
  hasValue: boolean;
  propertiesJson: string;
  occurredAt: string;
  receivedAt: string;
}

export interface IngestError {
  id: string;
  eventId: string;
  eventName: string;
  reason: string;
  payloadJson: string;
  occurredAt: string;
}

export interface MetricPoint {
  bucket: string;
  count: string;
  uniqueSubjects: string;
  valueSum: number;
}
