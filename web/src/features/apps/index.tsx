import { AppMark } from "@luminyra/console/app-mark";
import { StatusPill } from "@luminyra/console/cells";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { Badge } from "@luminyra/console/ui/badge";
import { Card } from "@luminyra/console/ui/card";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { AddApp } from "@/features/apps/add-app";
import type { App } from "@/lib/api";
import { useApps } from "@/lib/apps";
import { appsQuery } from "@/lib/queries";
import { scopePath, useScope } from "@/lib/scope";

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
        </span>
      ),
    }),
    col.display({ id: "status", header: t("settings.status"), cell: ({ row: { original: a } }) => <StatusPill tone={a.webhook?.problem || a.wardKeyProblem ? "bad" : a.enabled ? "ok" : "warn"}>{t(a.webhook?.problem || a.wardKeyProblem ? "apps.attention" : a.enabled ? "settings.on" : "apps.off")}</StatusPill> }),
    col.accessor("keyCount", { header: t("keys.title"), meta: { align: "right" } }),
    col.display({ id: "webhook", header: t("webhook.title"), cell: ({ row: { original: a } }) => <span className={a.webhook?.enabled ? undefined : "text-muted-foreground"}>{t(a.webhook ? (a.webhook.enabled ? "settings.on" : "apps.off") : "webhook.unset")}</span> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.apps")} description={t("apps.description")} actions={me.settings && <AddApp />} />
      <Card className="overflow-hidden p-0">
        <DataTable error={q.error} columns={cols} rowId={(a) => a.appId} data={q.data ?? []} loading={q.isPending} empty={t("noApps.title")} />
      </Card>
    </>
  );
}
