import { AppMark } from "@luminyra/console/app-mark";
import { StatusPill } from "@luminyra/console/cells";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Card } from "@luminyra/console/ui/card";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { Actor } from "@/components/actor";
import { useSession } from "@/context/session";
import { AddApp } from "@/features/apps/add-app";
import type { App } from "@/lib/api";
import { useApps } from "@/lib/apps";
import { appsQuery, deletedAppsQuery } from "@/lib/queries";
import { scopePath, useScope } from "@/lib/scope";

const broken = (a: App) => !!a.webhook?.problem || !!a.wardKeyProblem || !!a.staleFlags?.length;

// Apps lists the apps of ward that mast serves, whichever is open.
export function Apps() {
  const { t } = useTranslation();
  const { env } = useScope();
  const { me } = useSession();
  const describe = useApps();
  const q = useQuery(appsQuery);
  const col = columns<App>();
  const cols = col.columns([
    col.accessor("appId", {
      header: t("apps.app"),
      cell: ({ row: { original: a } }) => (
        <span className="flex min-w-0 items-center gap-3">
          <AppMark {...describe(a.appId)} size="sm" beside />
          <Link to={scopePath({ app: a.appId, env }, "settings") as "/"} className="min-w-0 truncate font-medium text-link">
            {describe(a.appId).name}
          </Link>
          {a.console && <Badge variant="outline">{t("apps.console")}</Badge>}
          {a.eventsOnly && <Badge variant="outline">{t("eventsOnly.title")}</Badge>}
        </span>
      ),
    }),
    col.display({ id: "status", header: t("settings.status"), cell: ({ row: { original: a } }) => <StatusPill tone={broken(a) ? "bad" : a.enabled ? "ok" : "warn"}>{t(broken(a) ? "apps.attention" : a.enabled ? "settings.on" : "apps.off")}</StatusPill> }),
    col.accessor("keyCount", { header: t("keys.title"), meta: { align: "right" } }),
    col.display({ id: "webhook", header: t("webhook.title"), cell: ({ row: { original: a } }) => <span className={a.webhook?.enabled ? undefined : "text-muted-foreground"}>{t(a.webhook ? (a.webhook.enabled ? "settings.on" : "apps.off") : "webhook.unset")}</span> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.apps")} description={t("apps.description")} actions={me.settings && <AddApp />} />
      <Card className="overflow-hidden p-0">
        <DataTable error={q.error} columns={cols} rowId={(a) => a.appId} data={q.data ?? []} loading={q.isPending} empty={t("noApps.title")} />
      </Card>
      {me.settings && <Deleted />}
    </>
  );
}

// Deleted lists the apps that are gone, whose audit logs stay.
function Deleted() {
  const { t } = useTranslation();
  const { app, env } = useScope();
  const list = useQuery(deletedAppsQuery).data ?? [];
  if (list.length === 0) return null;
  return (
    <Section className="mt-5" title={t("apps.gone")} description={t("apps.goneHint")}>
      <ul className="divide-y rounded-xl border">
        {list.map((d) => (
          <li key={d.appId} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3 text-sm">
            <span className="min-w-0 flex-1 basis-56 font-mono text-[13px] break-all">{d.appId}</span>
            <span className="text-muted-foreground">
              <Actor id={d.deletedBy ?? ""} /> · <When value={d.deleteTime} />
            </span>
            <Link to={scopePath({ app, env }, `apps/${encodeURIComponent(d.appId)}`) as "/"} className="text-link">
              {t("nav.pages.audit")}
            </Link>
          </li>
        ))}
      </ul>
    </Section>
  );
}
