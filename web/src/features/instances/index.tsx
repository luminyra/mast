import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FlowEmpty } from "@luminyra/console/flow-empty";
import { columns } from "@luminyra/console/lib/table";
import { StateBar } from "@luminyra/console/charts/state-bar";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";
import { useTranslation } from "react-i18next";

import { InstanceBadge } from "@/components/badges";
import { Note } from "@/components/note";
import { PageHeader } from "@/components/page-header";
import { Refusal, RolloutFlow } from "@/features/instances/flow";
import type { Instance } from "@/lib/api";
import { instanceState, instanceStates } from "@/lib/instances";
import { instancesQuery, workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// Instances lists the backends that sync flags through mast's SDK, and
// which release each has taken.
export function Instances() {
  const { t } = useTranslation();
  const scope = useScope();
  const list = useQuery(instancesQuery(scope));
  const active = useQuery(workspaceQuery(scope)).data?.active.version ?? 0;
  const older = list.data?.filter((i) => !i.takesKills) ?? [];
  const col = columns<Instance>();
  const cols = col.columns([
    col.accessor("instanceId", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("instances.instance")} />,
      cell: ({ row: { original: i } }) => (
        <span className="flex min-w-0 items-center gap-3">
          <EntityIcon kind="endpoint" className="max-sm:hidden" />
          <span className="flex min-w-0 flex-col">
            <span className="font-mono text-[13px] break-all">{i.instanceId}</span>
            {i.sdkVersion && <span className="text-xs font-normal text-muted-foreground">SDK {i.sdkVersion}</span>}
            {!i.takesKills && <span className="text-xs font-normal text-warning">{t("instances.older")}</span>}
          </span>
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
          {getValue() === "failing" && <Refusal i={i} />}
        </span>
      ),
    }),
    col.accessor((i) => i.lastSeenAt ?? "", { id: "seen", header: ({ column }) => <DataTableColumnHeader column={column} title={t("instances.seen")} />, cell: ({ row }) => <When value={row.original.lastSeenAt ?? undefined} ago /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.instances")} description={t("instances.description")} />
      {older.length > 0 && (
        <Note className="mb-6">
          {t("instances.olderNote", { count: older.length })} <span className="font-mono text-[13px] break-words">{older.map((i) => i.instanceId).join(", ")}</span>
        </Note>
      )}
      <Section flush title={active ? t("rollout.title", { version: active }) : t("rollout.titleNone")} description={t("rollout.description")}>
        <ErrorAlert error={list.error} className="m-4 w-auto sm:m-5" />
        {list.isPending && <Skeleton className="m-4 h-64 sm:m-5" />}
        {list.data?.length === 0 && (
          <FlowEmpty
            columns={[
              { title: t("instances.service"), kind: "cluster" },
              { title: t("instances.instance"), kind: "endpoint" },
              { title: t("instances.applied"), kind: "result" },
            ]}
            action={
              <Button variant="outline" nativeButton={false} render={<Link to={scope.to("settings")} />}>
                {t("rollout.connect")}
                <ArrowRight />
              </Button>
            }
          >
            {t("rollout.empty")}
          </FlowEmpty>
        )}
        {list.data && list.data.length > 0 && (
          <>
            <div className="px-4 pt-4 sm:px-5">
              <StateBar label={t("instances.state")} parts={instanceStates.map((s) => ({ key: s, label: t(`instances.states.${s}`), count: list.data.filter((i) => instanceState(i, active) === s).length, tone: ({ current: "ok", behind: "warn", failing: "bad" } as const)[s] }))} />
            </div>
            <RolloutFlow each instances={list.data} active={active} table={(kept) => <DataTable columns={cols} rowId={(i) => i.instanceId} data={list.data.filter((i) => kept.has(`i:${i.instanceId}`))} sorting={[{ id: "seen", desc: true }]} />} />
          </>
        )}
      </Section>
    </>
  );
}
