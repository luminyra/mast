import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { columns } from "@luminyra/console/lib/table";
import { EmptyState } from "@luminyra/console/empty-state";
import { Card } from "@luminyra/console/ui/card";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { FlaskConical } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ExperimentBadge } from "@/components/badges";
import { Named } from "@/components/icons";
import { PageHeader } from "@/components/page-header";
import { useSession } from "@/context/session";
import { Glance } from "@/features/experiments/glance";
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
        <Named kind="result" mark={<FlaskConical />}>
          <Link to={scope.to(`experiments/${encodeURIComponent(e.id)}`)} className="w-fit font-medium break-words text-link">
            {e.name}
          </Link>
          {e.hypothesis && <span className="line-clamp-1 max-w-md text-xs font-normal text-muted-foreground">{e.hypothesis}</span>}
        </Named>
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
    col.display({ id: "now", header: t("glance.title"), cell: ({ row: { original: e } }) => <span className="flex w-52"><Glance e={e} /></span> }),
    col.accessor((e) => e.startedAt ?? "", { id: "started", header: ({ column }) => <DataTableColumnHeader column={column} title={t("experiments.started")} />, cell: ({ row }) => <When value={row.original.startedAt ?? undefined} /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.experiments")} description={t("experiments.description")} actions={can("editor") && <NewExperiment flag={flag} />} />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(e) => e.id} data={list.data} loading={list.isPending} error={list.error} search={list.data?.length ? t("experiments.search") : undefined} empty={<EmptyState icon={FlaskConical}>{t("experiments.empty")}</EmptyState>} />
      </Card>
    </>
  );
}
