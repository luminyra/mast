import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { Actor } from "@/components/actor";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Card } from "@/components/ui/card";
import { When } from "@/components/when";
import type { Release } from "@/lib/api";
import { shortSHA } from "@/lib/format";
import { releasesQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// Releases lists what was published, newest first. mast answers with the
// last hundred.
export function Releases() {
  const { t } = useTranslation();
  const scope = useScope();
  const list = useQuery(releasesQuery(scope));
  const active = list.data?.[0]?.version;
  const col = columns<Release>();
  const cols = col.columns([
    col.display({
      id: "version",
      header: t("releases.release"),
      cell: ({ row: { original: r } }) => (
        <span className="flex flex-wrap items-center gap-2">
          <Link to={scope.to(`releases/${r.version}`)} className="font-medium text-link tabular-nums">
            v{r.version}
          </Link>
          {r.version === active && <Badge variant="success">{t("releases.active")}</Badge>}
        </span>
      ),
    }),
    col.accessor("comment", { header: t("releases.comment"), cell: ({ getValue }) => (getValue() ? <span className="line-clamp-2 break-words">{getValue()}</span> : <span className="text-muted-foreground">—</span>) }),
    col.accessor("publishedBy", { header: t("releases.by"), cell: ({ getValue }) => <Actor id={getValue()} /> }),
    col.display({ id: "at", header: t("releases.at"), cell: ({ row }) => <When value={row.original.publishedAt ?? undefined} /> }),
    col.accessor("sha256", { header: "SHA-256", meta: { className: "max-lg:hidden" }, cell: ({ getValue }) => <code className="font-mono text-xs text-muted-foreground">{shortSHA(getValue())}</code> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.releases")} description={t("releases.description")} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(r) => r.version} data={list.data} loading={list.isPending} search={list.data?.length ? t("releases.search") : undefined} empty={t("releases.empty")} />
      </Card>
      {list.data?.length === 100 && <p className="mt-3 text-sm text-muted-foreground">{t("releases.limited")}</p>}
    </>
  );
}
