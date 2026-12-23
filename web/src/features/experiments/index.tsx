import { useQuery } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { ExperimentBadge } from "@/components/badges";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { Card } from "@/components/ui/card";
import { When } from "@/components/when";
import { useSession } from "@/context/session";
import { NewExperiment } from "@/features/experiments/new-experiment";
import type { Experiment } from "@/lib/api";
import { experimentsQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// Experiments lists the experiments of an environment, newest first.
export function Experiments() {
  const { t } = useTranslation();
  const scope = useScope();
  const { can } = useSession();
  const { flag } = useSearch({ strict: false });
  const list = useQuery(experimentsQuery(scope));
  const col = columns<Experiment>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("experiments.experiment")} />,
      cell: ({ row: { original: e } }) => (
        <span className="flex min-w-0 flex-col">
          <Link to={scope.to(`experiments/${encodeURIComponent(e.id)}`)} className="w-fit font-medium break-words text-link">
            {e.name}
          </Link>
          {e.hypothesis && <span className="line-clamp-1 max-w-md text-xs font-normal text-muted-foreground">{e.hypothesis}</span>}
        </span>
      ),
    }),
    col.accessor("state", { meta: { aside: true }, header: ({ column }) => <DataTableColumnHeader column={column} title={t("experiments.state")} />, cell: ({ getValue }) => <ExperimentBadge state={getValue()} /> }),
    col.accessor("flagKey", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("flags.flag")} />,
      cell: ({ getValue }) => (
        <Link to={scope.to(`flags/${encodeURIComponent(getValue())}`)} className="font-mono text-[13px] break-all text-link">
          {getValue()}
        </Link>
      ),
    }),
    col.display({ id: "metric", header: t("experiments.primary"), meta: { className: "@max-[52rem]/table:hidden" }, cell: ({ row: { original: e } }) => e.primaryMetric?.name ?? "—" }),
    col.accessor((e) => e.startedAt ?? "", { id: "started", header: ({ column }) => <DataTableColumnHeader column={column} title={t("experiments.started")} />, cell: ({ row }) => <When value={row.original.startedAt ?? undefined} /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.experiments")} description={t("experiments.description")} actions={can("editor") && <NewExperiment flag={flag} />} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(e) => e.id} data={list.data} loading={list.isPending} search={list.data?.length ? t("experiments.search") : undefined} empty={t("experiments.empty")} />
      </Card>
    </>
  );
}
