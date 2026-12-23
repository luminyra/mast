import { DataTable } from "@luminyra/console/data-table/data-table";
import { columns } from "@luminyra/console/lib/table";
import { BarList } from "@luminyra/console/charts/bar-list";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { Section } from "@luminyra/console/section";
import { Card } from "@luminyra/console/ui/card";
import { When } from "@luminyra/console/when";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { JSONDialog } from "@/components/json-dialog";
import { LoadOlder } from "@/components/load-older";
import { Named } from "@/components/icons";
import { PageHeader } from "@/components/page-header";
import { Raw } from "@/components/raw";
import type { IngestError } from "@/lib/api";
import { rejectedPagesQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";
import { inWords } from "@/lib/words";

// Rejected lists the events mast did not take, and why.
export function Rejected() {
  const { t } = useTranslation();
  const { app, to } = useScope();
  const list = useInfiniteQuery(rejectedPagesQuery(app));
  const errors = list.data?.pages.flatMap((p) => p.items);
  const [open, setOpen] = useState<IngestError | null>(null);
  const col = columns<IngestError>();
  const cols = col.columns([
    col.accessor("eventName", {
      header: t("events.event"),
      cell: ({ row: { original: e } }) => (
        <Named kind="event">
          <button type="button" className="rounded-sm text-left font-mono text-[13px] font-medium break-all text-link outline-ring focus-visible:outline-2" onClick={() => setOpen(e)}>
            {e.eventName || t("rejected.unnamed")}
          </button>
        </Named>
      ),
    }),
    col.accessor((e) => inWords(e.reason), { id: "reason", header: t("rejected.reason"), meta: { wide: true }, cell: ({ getValue }) => <span className="break-words">{getValue()}</span> }),
    col.display({ id: "at", header: t("common.time"), cell: ({ row }) => <When value={row.original.occurredAt} /> }),
  ]);
  // The reasons the loaded events share, the commonest first.
  const why = new Map<string, { value: number; names: Set<string> }>();
  for (const e of errors ?? []) {
    const w = why.get(inWords(e.reason)) ?? { value: 0, names: new Set() };
    w.value++;
    w.names.add(e.eventName || t("rejected.unnamed"));
    why.set(inWords(e.reason), w);
  }
  return (
    <>
      <PageHeader wide title={t("nav.pages.rejected")} description={t("rejected.description")} />
      {why.size > 0 && (
        <Section
          className="mb-5"
          title={t("rejected.why")}
          description={t("rejected.whyNote", { count: errors!.length })}
          action={
            <Link to={to("schemas")} className="text-sm text-brand-ink underline-offset-4 hover:underline">
              {t("rejected.openSchemas")}
            </Link>
          }
        >
          <BarList label={t("rejected.why")} format={String} total={errors!.length} items={[...why].sort((a, b) => b[1].value - a[1].value).slice(0, 6).map(([reason, { value, names }]) => ({ note: [...names].join(", "), key: reason, name: reason, label: reason, icon: <EntityIcon kind="event" />, value, color: "var(--chart-other)" }))} />
        </Section>
      )}
      <Card className="py-0">
        <DataTable columns={cols} rowId={(e) => e.id} data={errors} loading={list.isPending} error={list.error} search={errors?.length ? t("rejected.search") : undefined} empty={t("rejected.empty")} />
      </Card>
      <LoadOlder list={list} />
      <JSONDialog title={open?.eventName || t("rejected.unnamed")} description={open ? inWords(open.reason) : undefined} json={open?.payloadJson} open={!!open} onClose={() => setOpen(null)}>
        {open && inWords(open.reason) !== open.reason && <Raw>{open.reason}</Raw>}
      </JSONDialog>
    </>
  );
}
