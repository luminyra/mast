import { DataTable } from "@luminyra/console/data-table/data-table";
import { columns } from "@luminyra/console/lib/table";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Card } from "@luminyra/console/ui/card";
import { Hint, When } from "@luminyra/console/when";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import type { TFunction } from "i18next";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Actor } from "@/components/actor";
import { ActionIcon } from "@/components/icons";
import { PageHeader } from "@/components/page-header";
import { api, appPath, type AuditEntry } from "@/lib/api";
import { scopePath, useScope } from "@/lib/scope";

const actions = {
  "flag.draft.updated": "outline",
  "flag.draft.discarded": "destructive",
  "flag.release.published": "success",
  "flag.release.rollback": "warning",
  "flag.killed": "destructive",
  "experiment.created": "outline",
  "experiment.started": "success",
  "experiment.paused": "warning",
  "experiment.concluded": "outline",
  "schema.registered": "outline",
  "schema.deleted": "destructive",
  "app.created": "success",
  "app.enabled": "success",
  "app.disabled": "destructive",
  "app.deleted": "destructive",
  "app.events_only.on": "outline",
  "app.events_only.off": "warning",
  "app.key.created": "outline",
  "app.key.revoked": "destructive",
  "app.webhook.saved": "outline",
  "app.webhook.secret_rotated": "warning",
  "app.webhook.deleted": "destructive",
  "app.ward_key.set": "outline",
  "app.ward_key.removed": "destructive",
} as const;
type Action = keyof typeof actions;
const known = (a: string): a is Action => Object.hasOwn(actions, a);

const attrs = (e: AuditEntry): Record<string, unknown> => {
  try {
    return JSON.parse(e.attrsJson || "{}") ?? {};
  } catch {
    return {};
  }
};

// The details worth a line of their own; the rest shows on hover.
const facts = ["unreadable_version", "name", "flag_count", "base_version", "target_version", "winning_variant", "field_count"] as const;

const summary = (a: Record<string, unknown>, t: TFunction) => {
  if (typeof a.fields === "string") return t("audit.attrs.fields", { value: a.fields.split(", ").map((f) => t(`audit.fields.${f as "url"}`, { defaultValue: f })).join(t("audit.attrs.and")) });
  if (a.kind === "read" || a.kind === "publish") return t(`keys.kinds.${a.kind === "read" ? "APP_KEY_KIND_READ" : "APP_KEY_KIND_PUBLISH"}`);
  if (typeof a.overlap_hours === "number") return a.overlap_hours > 0 ? t("audit.attrs.overlap", { count: a.overlap_hours }) : t("audit.attrs.noOverlap");
  return facts
    .filter((k) => a[k] !== undefined && a[k] !== "")
    .map((k) => t(`audit.attrs.${k}`, { value: String(a[k]), count: Number(a[k]) || 0 }))
    .join(" · ");
};

// The flags a release left killed, which its comment does not say. The kill
// switch's own entry names its flag already.
const killed = (e: AuditEntry, t: TFunction) => {
  const keys = attrs(e).killed_flags;
  return e.action !== "flag.killed" && Array.isArray(keys) && keys.length > 0 ? t("audit.attrs.killed_flags", { value: keys.join(", ") }) : "";
};

// Audit pages through every change made to the app, newest first.
export function Audit() {
  const { t } = useTranslation();
  const { app } = useScope();
  return (
    <>
      <PageHeader wide title={t("nav.pages.audit")} description={t("audit.description")} />
      <Log app={app} />
    </>
  );
}

// DeletedAudit is the log of an app that was deleted.
export function DeletedAudit() {
  const { t } = useTranslation();
  const { id = "" } = useParams({ strict: false }) as { id?: string };
  return (
    <>
      <PageHeader wide title={t("nav.pages.audit")} description={t("audit.deleted", { id })} />
      <Log app={id} />
    </>
  );
}

function Log({ app }: { app: string }) {
  const { t } = useTranslation();
  const [action, setAction] = useState("");
  const log = useInfiniteQuery({
    queryKey: ["audit", app, action],
    queryFn: ({ pageParam }) => api.get<{ entries: AuditEntry[]; nextPageToken: string }>(appPath(app, "/audit"), { action, pageSize: 50, pageToken: pageParam }),
    initialPageParam: "",
    getNextPageParam: (page) => page.nextPageToken || undefined,
  });
  const name = (e: AuditEntry) => {
    if (!known(e.action)) return e.action;
    // One action is recorded for the switch either way.
    return e.action === "flag.killed" && attrs(e).killed === false ? t("audit.restored") : t(`audit.actions.${e.action.replaceAll(".", "_") as "flag_killed"}`);
  };
  const col = columns<AuditEntry>();
  const cols = col.columns([
    col.display({ id: "action", header: t("audit.action"), cell: ({ row: { original: e } }) => <span className="flex items-center gap-3"><ActionIcon action={e.action} restored={attrs(e).killed === false} /><Badge variant={e.action === "flag.killed" && attrs(e).killed === false ? "success" : known(e.action) ? actions[e.action] : "outline"} className="h-6 px-2.5">{name(e)}</Badge></span> }),
    col.display({ id: "target", header: t("audit.target"), cell: ({ row: { original: e } }) => <Target entry={e} app={app} /> }),
    col.display({ id: "who", header: t("audit.actor"), cell: ({ row: { original: e } }) => <Actor id={e.actorId} kind={e.actorKind} /> }),
    col.display({
      id: "detail",
      header: t("audit.detail"),
      meta: { className: "max-w-xs @max-[44rem]/table:hidden" },
      cell: ({ row: { original: e } }) => (
        <Hint content={<pre className="font-mono text-xs">{JSON.stringify(attrs(e), null, 2)}</pre>}>
          <span className="line-clamp-2 break-words text-muted-foreground">{[e.reason || summary(attrs(e), t), e.reason && attrs(e).unreadable_version ? t("audit.attrs.unreadable_version", { value: String(attrs(e).unreadable_version) }) : "", killed(e, t)].filter(Boolean).join(" · ") || "—"}</span>
        </Hint>
      ),
    }),
    col.display({ id: "time", header: t("common.time"), cell: ({ row }) => <When value={row.original.occurredAt} /> }),
  ]);
  return (
      <Card className="py-0">
        <DataTable
          key={`${app} ${action}`}
          columns={cols}
          rowId={(e) => e.id}
          loading={log.isPending}
          error={log.error}
          empty={action ? t("common.noMatches") : t("audit.empty")}
          pageSize={50}
          toolbar={<SelectDropdown size="sm" className="w-52" aria-label={t("audit.action")} value={action || "*"} onChange={(v) => setAction(v === "*" ? "" : v)} items={[{ value: "*", label: t("audit.all") }, ...Object.keys(actions).map((a) => ({ value: a, label: t(`audit.actions.${a.replaceAll(".", "_") as "flag_killed"}`) }))]} />}
          cursor={{ pages: log.data?.pages.map((p) => p.entries ?? []) ?? [], hasMore: log.hasNextPage, loading: log.isFetchingNextPage, load: log.fetchNextPage }}
        />
      </Card>
  );
}

// Target is what was changed, with a way to it, and the environment it is
// in: the log is the whole app's.
function Target({ entry: e, app }: { entry: AuditEntry; app: string }) {
  const a = attrs(e);
  const env = String(a.env ?? (e.resourceType === "env" ? e.resourceId : ""));
  const version = a.version ?? a.new_version;
  const page = e.resourceType === "flag" ? `flags/${encodeURIComponent(e.resourceId)}` : e.resourceType === "experiment" ? `experiments/${encodeURIComponent(e.resourceId)}` : version ? `releases/${String(version)}` : "";
  const label = e.resourceType === "app_key" ? String(a.name ?? "") : e.resourceType === "flag" || e.resourceType === "schema" ? e.resourceId : e.resourceType === "experiment" ? String(a.name ?? a.flag_key ?? e.resourceId) : version ? `v${String(version)}` : "";
  return (
    <span className="inline-flex flex-wrap items-center gap-2">
      {label &&
        (env && page ? (
          <Link to={scopePath({ app, env }, page) as "/"} className="font-mono text-[13px] break-all text-link">
            {label}
          </Link>
        ) : (
          <span className="font-mono text-[13px] break-all">{label}</span>
        ))}
      {env && (
        <Badge variant="outline" className="font-mono">
          {env}
        </Badge>
      )}
    </span>
  );
}
