import { queryOptions } from "@tanstack/react-query";
import i18next from "i18next";

import { api, ApiError, appPath, type Draft, enc, envPath, type Experiment, type IngestError, type Instance, isConflict, type MetricPoint, type Release, type Results, type Schema, type Scope, type Settings, type StoredEvent } from "@/lib/api";
import { type Change, changes, type Doc, docText, parseDoc, rebase, sameDoc } from "@/lib/doc";

// The reads several pages share, cached under one key each. Every
// successful change invalidates the cache (see main.tsx), so they are
// fresh after any edit.

export const settingsQuery = (app: string) =>
  queryOptions({
    queryKey: ["settings", app],
    queryFn: () => api.get<Settings>(appPath(app, "/settings")),
    staleTime: 60_000,
  });

// Workspace is where an environment's flags stand: what is live, and the
// draft of what comes next.
export interface Workspace {
  // active is the latest release; its version is 0 before the first.
  active: { version: number; comment: string; publishedBy: string; publishedAt: string | null };
  live: Doc;
  // doc is the draft carried over to the latest release, or the release
  // itself when there is no draft.
  doc: Doc;
  hasDraft: boolean;
  // revision is the saved draft's, "0" when there is none.
  revision: string;
  // stale says that a release came out after the draft was started, and
  // conflicts are the flags changed by both.
  stale: boolean;
  conflicts: string[];
  base: number;
  updatedBy: string;
  updatedAt: string | null;
  changes: Record<string, Change>;
}

export async function readWorkspace(scope: Scope): Promise<Workspace> {
  const [draft, active] = await Promise.all([api.get<Draft>(envPath(scope, "/draft")), api.get<Release>(envPath(scope, "/releases/0"))]);
  const live = parseDoc(active.documentJson);
  // Without a saved draft mast answers with the latest release.
  const hasDraft = draft.revision !== "0";
  const version = Number(active.version);
  const base = hasDraft ? Number(draft.baseVersion) : version;
  let doc = hasDraft ? parseDoc(draft.documentJson) : live;
  let conflicts: string[] = [];
  if (base !== version) {
    const from = base > 0 ? parseDoc((await api.get<Release>(envPath(scope, `/releases/${base}`))).documentJson) : { flags: {} };
    ({ doc, conflicts } = rebase(from, doc, live));
  }
  return {
    active: { version, comment: active.comment, publishedBy: active.publishedBy, publishedAt: active.publishedAt },
    live,
    doc,
    hasDraft,
    revision: draft.revision,
    stale: base !== version,
    conflicts,
    base,
    updatedBy: draft.updatedBy,
    updatedAt: draft.updatedAt,
    changes: changes(live, doc),
  };
}

export const workspaceQuery = (scope: Scope) =>
  queryOptions({
    queryKey: ["workspace", scope.app, scope.env],
    queryFn: () => readWorkspace(scope),
    refetchInterval: 20_000,
  });

// mast refuses a write made from a draft or release that is no longer the
// current one; checked puts that in the console's words.
async function checked<T>(write: Promise<T>): Promise<T> {
  return write.catch((e: unknown) => {
    throw isConflict(e) ? new ApiError(e.status, i18next.t("draft.changedMeanwhile"), e.code) : e;
  });
}

// saveDraft writes doc over the draft of w; one that says what is live is
// no draft.
export async function saveDraft(scope: Scope, w: Workspace, doc: Doc): Promise<void> {
  if (!sameDoc(doc, w.live)) {
    await checked(api.put(envPath(scope, "/draft"), { documentJson: docText(doc), expectedBaseVersion: String(w.active.version), expectedRevision: w.revision }));
  } else if (w.hasDraft) await discardDraft(scope, w);
}

export const discardDraft = (scope: Scope, w: Workspace) => checked(api.del(envPath(scope, "/draft"), { expectedRevision: w.revision }));

// publishDraft makes w's draft the next release, as the page shows it:
// carried over to the release that is live.
export const publishDraft = (scope: Scope, w: Workspace, comment: string) =>
  checked(api.post<Release>(envPath(scope, "/releases"), { comment, documentJson: docText(w.doc), expectedBaseVersion: String(w.active.version), expectedDraftRevision: w.revision }));

// editDraft changes the draft as it is now rather than as the page read
// it, so that somebody else's change to another flag is kept; it starts
// over when one is saved in between.
export async function editDraft(scope: Scope, edit: (doc: Doc) => Doc): Promise<void> {
  for (let attempt = 1; ; attempt++) {
    const w = await readWorkspace(scope);
    try {
      return await saveDraft(scope, w, edit(structuredClone(w.doc)));
    } catch (e) {
      if (!isConflict(e) || attempt === 3) throw e;
    }
  }
}

export const releasesQuery = (scope: Scope) =>
  queryOptions({
    queryKey: ["releases", scope.app, scope.env],
    queryFn: () => api.get<{ releases: Release[] }>(envPath(scope, "/releases"), { limit: 100 }).then((r) => r.releases ?? []),
    refetchInterval: 20_000,
  });

export const releaseQuery = (scope: Scope, version: number) =>
  queryOptions({
    queryKey: ["release", scope.app, scope.env, version],
    queryFn: () => api.get<Release>(envPath(scope, `/releases/${version}`)),
    // A release never changes.
    staleTime: Infinity,
  });

export const instancesQuery = (scope: Scope) =>
  queryOptions({
    queryKey: ["instances", scope.app, scope.env],
    queryFn: () => api.get<{ instances: Instance[] }>(envPath(scope, "/instances")).then((r) => r.instances ?? []),
    refetchInterval: 10_000,
  });

export const experimentsQuery = (scope: Scope) =>
  queryOptions({
    queryKey: ["experiments", scope.app, scope.env],
    queryFn: () => api.get<{ experiments: Experiment[] }>(envPath(scope, "/experiments")).then((r) => r.experiments ?? []),
  });

export const experimentQuery = (scope: Scope, id: string) =>
  queryOptions({
    queryKey: ["experiment", scope.app, scope.env, id],
    queryFn: () => api.get<Experiment>(envPath(scope, `/experiments/${enc(id)}`)),
  });

export const resultsQuery = (scope: Scope, id: string, live: boolean) =>
  queryOptions({
    queryKey: ["results", scope.app, scope.env, id],
    queryFn: () => api.get<Results>(envPath(scope, `/experiments/${enc(id)}/results`)),
    refetchInterval: live ? 30_000 : false,
  });

export const schemasQuery = (app: string) =>
  queryOptions({
    queryKey: ["schemas", app],
    queryFn: () => api.get<{ schemas: Schema[] }>(appPath(app, "/schemas")).then((r) => r.schemas ?? []),
  });

export interface EventFilter {
  name?: string;
  subject?: string;
}

export const eventsQuery = ({ app, env }: Scope, { name, subject }: EventFilter = {}) =>
  queryOptions({
    queryKey: ["events", app, env, name ?? "", subject ?? ""],
    queryFn: () => api.get<{ events: StoredEvent[] }>(appPath(app, "/events"), { env, name, subjectId: subject, limit: 100 }).then((r) => r.events ?? []),
    refetchInterval: 15_000,
  });

export const rejectedQuery = (app: string) =>
  queryOptions({
    queryKey: ["rejected", app],
    queryFn: () => api.get<{ errors: IngestError[] }>(appPath(app, "/events:errors"), { limit: 100 }).then((r) => r.errors ?? []),
    refetchInterval: 15_000,
  });

export type Range = "24h" | "7d" | "30d";
export const ranges: Range[] = ["24h", "7d", "30d"];
const days: Record<Range, number> = { "24h": 1, "7d": 7, "30d": 30 };

// A series has a point for every bucket of the range, mast's own leaving
// out those in which nothing happened.
export interface Point {
  at: string;
  count: number;
  subjects: number;
  sum: number;
}

export const granularityOf = (range: Range) => (range === "24h" ? ("hour" as const) : ("day" as const));

export function fill(points: MetricPoint[], range: Range, now = Date.now()): Point[] {
  const step = granularityOf(range) === "hour" ? 3_600_000 : 86_400_000;
  const last = Math.floor(now / step) * step;
  const by = new Map(points.map((p) => [new Date(p.bucket).getTime(), p]));
  return Array.from({ length: (days[range] * 86_400_000) / step }, (_, i, n = (days[range] * 86_400_000) / step) => {
    const at = last - (n - 1 - i) * step;
    const p = by.get(at);
    return { at: new Date(at).toISOString(), count: Number(p?.count ?? 0), subjects: Number(p?.uniqueSubjects ?? 0), sum: p?.valueSum ?? 0 };
  });
}

export const seriesQuery = ({ app, env }: Scope, eventName: string, range: Range) =>
  queryOptions({
    queryKey: ["series", app, env, eventName, range],
    queryFn: async () => {
      const now = Date.now();
      const r = await api.get<{ points: MetricPoint[] }>(appPath(app, "/metrics:series"), {
        env,
        eventName,
        granularity: granularityOf(range),
        startTime: new Date(now - days[range] * 86_400_000).toISOString(),
        endTime: new Date(now).toISOString(),
      });
      return fill(r.points ?? [], range, now);
    },
    enabled: eventName !== "",
    refetchInterval: 60_000,
  });
