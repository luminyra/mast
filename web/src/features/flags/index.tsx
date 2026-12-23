import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FlowEmpty } from "@luminyra/console/flow-empty";
import { columns } from "@luminyra/console/lib/table";
import { Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { FileDiff, OctagonX, PencilLine, Plus } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { ChangeBadge } from "@/components/badges";
import { Note } from "@/components/note";
import { PageHeader } from "@/components/page-header";
import { useSession } from "@/context/session";
import { FlagFlow } from "@/features/flags/flow";
import { KillDialog } from "@/features/flags/kill-dialog";
import { Serving } from "@/features/flags/serving";
import type { Change, Flag } from "@/lib/doc";
import { valueSlots } from "@/lib/flag-flow";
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

// A graph of more flags than this is too long to begin with.
const many = 30;

// Flags shows how the flags of an environment answer, as they are live or as
// the draft has them, in a graph or a table, each with how the two differ.
export function Flags() {
  const { t } = useTranslation();
  const scope = useScope();
  const { can } = useSession();
  const w = useQuery(workspaceQuery(scope));
  const [version, setVersion] = useState<"live" | "draft">("live");
  const rows = useMemo<FlagRow[]>(() => {
    if (!w.data) return [];
    const { doc, live, changes } = w.data;
    return [...new Set([...Object.keys(doc.flags), ...Object.keys(live.flags)])].sort().map((key) => ({ key, flag: doc.flags[key] ?? live.flags[key], live: live.flags[key], change: changes[key] }));
  }, [w.data]);
  const slots = useMemo(() => (w.data ? valueSlots(w.data.live, w.data.doc) : new Map<string, number>()), [w.data]);
  // Without changes there is one version to show.
  const drawn = Object.keys(w.data?.changes ?? {}).length ? version : "live";
  const flags = useMemo(() => rows.map((r) => ({ key: r.key, flag: (drawn === "live" ? w.data?.live : w.data?.doc)?.flags[r.key], change: r.change })), [rows, drawn, w.data]);
  const changed = rows.filter((r) => r.change).length;
  const add = can("editor") && rows.length > 0 && (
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
        <span className="flex min-w-0 items-center gap-3">
          <EntityIcon kind="flag" className="max-sm:hidden" />
          <span className="flex min-w-0 flex-col">
          <Link to={scope.to(`flags/${encodeURIComponent(r.key)}`)} className="w-fit font-mono text-[13px] font-medium break-all text-link">
            {r.key}
          </Link>
          {r.flag.description && <span className="line-clamp-1 max-w-md text-xs font-normal text-muted-foreground">{r.flag.description}</span>}
          </span>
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
      <Section
        flush
        title={t("ways.title")}
        description={rows.length > 0 ? t(can("editor") ? "ways.description" : "ways.readOnly") : undefined}
        action={
          changed > 0 && (
            <Segmented
              label={t("ways.version")}
              value={version}
              onChange={setVersion}
              items={[
                { value: "live", label: t("evaluate.live", { version: w.data!.active.version }) },
                { value: "draft", label: t("nav.pages.draft") },
              ]}
            />
          )
        }
      >
        <ErrorAlert error={w.error} className="m-4 w-auto sm:m-5" />
        {w.isPending && <Skeleton className="m-4 h-80 sm:m-5" />}
        {w.isSuccess && rows.length === 0 && (
          <FlowEmpty
            columns={[
              { title: t("ways.columns.flag"), kind: "flag" },
              { title: t("ways.columns.rule"), kind: "rule" },
              { title: t("ways.columns.audience"), kind: "segment" },
              { title: t("ways.columns.value"), kind: "value" },
            ]}
            action={
              can("editor") && (
                <Button nativeButton={false} render={<Link to={scope.to(`flags/${newName}`)} />}>
                  <Plus data-icon="inline-start" />
                  {t("flags.first")}
                </Button>
              )
            }
          >
            {t("ways.empty")}
          </FlowEmpty>
        )}
        {rows.length > 0 && (
          <FlagFlow
            flags={flags}
            slots={slots}
            draft={w.data!.doc}
            version={drawn === "live" ? `v${w.data!.active.version}` : t("nav.pages.draft")}
            initial={rows.length > many ? "table" : "graph"}
            filters={[
              { id: "changed", label: t("flags.views.changed"), icon: <PencilLine />, test: (n) => n.id.startsWith("f:") && !!rows.find((r) => `f:${r.key}` === n.id)?.change },
              { id: "killed", label: t("flags.views.killed"), icon: <OctagonX />, test: (n) => n.id.startsWith("f:") && !!rows.find((r) => `f:${r.key}` === n.id)?.live?.killed },
            ]}
            table={(kept) => <DataTable columns={cols} rowId={(r) => r.key} data={rows.filter((r) => kept.has(`f:${r.key}`))} />}
          />
        )}
      </Section>
    </>
  );
}
