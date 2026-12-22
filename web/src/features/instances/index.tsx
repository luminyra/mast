import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { InstanceBadge } from "@/components/badges";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { Card } from "@/components/ui/card";
import { When } from "@/components/when";
import type { Instance } from "@/lib/api";
import { instanceState } from "@/lib/instances";
import { instancesQuery, workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// Instances lists the backends that sync flags through mast's SDK, and
// which release each has taken.
export function Instances() {
  const { t } = useTranslation();
  const scope = useScope();
  const list = useQuery(instancesQuery(scope));
  const active = useQuery(workspaceQuery(scope)).data?.active.version ?? 0;
  const col = columns<Instance>();
  const cols = col.columns([
    col.accessor("instanceId", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("instances.instance")} />,
      cell: ({ row: { original: i } }) => (
        <span className="flex min-w-0 flex-col">
          <span className="font-mono text-[13px] break-all">{i.instanceId}</span>
          {i.sdkVersion && <span className="text-xs font-normal text-muted-foreground">SDK {i.sdkVersion}</span>}
        </span>
      ),
    }),
    col.accessor("service", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("instances.service")} />, cell: ({ getValue }) => getValue() || "—" }),
    col.accessor((i) => Number(i.appliedVersion), { id: "applied", header: ({ column }) => <DataTableColumnHeader column={column} title={t("instances.applied")} />, cell: ({ getValue }) => <span className="tabular-nums">{getValue() ? `v${getValue()}` : "—"}</span> }),
    col.accessor((i) => instanceState(i, active), {
      id: "state",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("instances.state")} />,
      cell: ({ row: { original: i }, getValue }) => (
        <span className="flex flex-col items-start gap-1 max-sm:items-end">
          <InstanceBadge state={getValue()} />
          {getValue() === "failing" && <span className="max-w-sm text-xs break-words text-destructive">{t("instances.rejected", { version: i.rejectedVersion, reason: i.rejectReason })}</span>}
        </span>
      ),
    }),
    col.accessor((i) => i.lastSeenAt ?? "", { id: "seen", header: ({ column }) => <DataTableColumnHeader column={column} title={t("instances.seen")} />, cell: ({ row }) => <When value={row.original.lastSeenAt ?? undefined} ago /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.instances")} description={t("instances.description")} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(i) => i.instanceId} data={list.data} loading={list.isPending} search={list.data?.length ? t("instances.search") : undefined} sorting={[{ id: "seen", desc: true }]} empty={t("instances.empty")} />
      </Card>
    </>
  );
}
