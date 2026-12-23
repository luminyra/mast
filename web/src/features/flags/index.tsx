import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight, FileDiff, Plus } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { ChangeBadge } from "@/components/badges";
import { DataTable } from "@/components/data-table/data-table";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { Note } from "@/components/note";
import { PageHeader } from "@/components/page-header";
import { Segmented } from "@/components/segmented";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useSession } from "@/context/session";
import { KillDialog } from "@/features/flags/kill-dialog";
import { Serving } from "@/features/flags/serving";
import type { Change, Flag } from "@/lib/doc";
import { newName } from "@/lib/names";
import { workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

interface FlagRow {
  key: string;
  // flag is the draft's, or the live one when the draft removes it.
  flag: Flag;
  live?: Flag;
  change?: Change;
}

const views = ["all", "changed", "killed"] as const;
type View = (typeof views)[number];

// Flags lists the flags of an environment as the draft has them, each
// with how it differs from what is live.
export function Flags() {
  const { t } = useTranslation();
  const scope = useScope();
  const { can } = useSession();
  const w = useQuery(workspaceQuery(scope));
  const [view, setView] = useState<View>("all");
  const rows = useMemo<FlagRow[]>(() => {
    if (!w.data) return [];
    const { doc, live, changes } = w.data;
    return [...new Set([...Object.keys(doc.flags), ...Object.keys(live.flags)])].sort().map((key) => ({ key, flag: doc.flags[key] ?? live.flags[key], live: live.flags[key], change: changes[key] }));
  }, [w.data]);
  const shown = rows.filter((r) => view === "all" || (view === "changed" ? r.change : r.live?.killed));
  const changed = rows.filter((r) => r.change).length;
  const add = can("editor") && (
    <Button nativeButton={false} render={<Link to={scope.to(`flags/${newName}`)} />}>
      <Plus data-icon="inline-start" />
      {t("flags.new")}
    </Button>
  );
  const col = columns<FlagRow>();
  const cols = col.columns([
    col.accessor((r) => `${r.key} ${r.flag.description ?? ""}`, {
      id: "key",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("flags.flag")} />,
      cell: ({ row: { original: r } }) => (
        <span className="flex min-w-0 flex-col">
          <Link to={scope.to(`flags/${encodeURIComponent(r.key)}`)} className="w-fit font-mono text-[13px] font-medium break-all text-link">
            {r.key}
          </Link>
          {r.flag.description && <span className="line-clamp-1 max-w-md text-xs font-normal text-muted-foreground">{r.flag.description}</span>}
        </span>
      ),
    }),
    col.accessor((r) => t(`flags.types.${r.flag.type ?? "bool"}`), {
      id: "type",
      meta: { className: "@max-[52rem]/table:hidden" },
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("flags.type")} />,
      cell: ({ getValue }) => <span className="text-muted-foreground">{getValue()}</span>,
    }),
    col.display({ id: "serving", header: t("flags.serving"), cell: ({ row: { original: r } }) => <Serving flag={r.live} /> }),
    col.accessor((r) => r.change ?? "", {
      id: "change",
      meta: { aside: true },
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("flags.draft")} />,
      cell: ({ row: { original: r } }) => (r.change ? <ChangeBadge change={r.change} /> : <span className="text-muted-foreground max-sm:hidden">—</span>),
    }),
    col.display({
      id: "actions",
      cell: ({ row: { original: r } }) => (r.live && can("publisher") ? <KillDialog flagKey={r.key} killed={!!r.live.killed} compact /> : null),
    }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.flags")} description={t("flags.description")} actions={add} />
      <ErrorAlert error={w.error} className="mb-4" />
      {changed > 0 && (
        <Note
          className="mb-6"
          action={
            <Button variant="outline" size="sm" nativeButton={false} render={<Link to={scope.to("draft")} />}>
              <FileDiff />
              {t("draft.review")}
            </Button>
          }
        >
          {t("draft.count", { count: changed })}
        </Note>
      )}
      <Card className="py-0">
        <DataTable
          key={view}
          columns={cols}
          rowId={(r) => r.key}
          data={shown}
          loading={w.isPending}
          search={rows.length > 0 ? t("flags.search") : undefined}
          toolbar={rows.length > 0 && <Segmented label={t("flags.view")} value={view} onChange={setView} items={views.map((v) => ({ value: v, label: t(`flags.views.${v}`) }))} />}
          empty={
            view !== "all" ? (
              t("common.noMatches")
            ) : (
              <span className="flex flex-col items-center gap-4">
                {t("flags.empty")}
                {can("editor") && (
                  <Button variant="outline" size="sm" nativeButton={false} render={<Link to={scope.to(`flags/${newName}`)} />}>
                    {t("flags.first")}
                    <ArrowRight />
                  </Button>
                )}
              </span>
            )
          }
        />
      </Card>
    </>
  );
}
