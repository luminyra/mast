import { useInfiniteQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { JSONDialog } from "@/components/json-dialog";
import { LoadOlder } from "@/components/load-older";
import { PageHeader } from "@/components/page-header";
import { Card } from "@/components/ui/card";
import { When } from "@/components/when";
import type { IngestError } from "@/lib/api";
import { rejectedPagesQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// Rejected lists the events mast did not take, and why.
export function Rejected() {
  const { t } = useTranslation();
  const { app } = useScope();
  const list = useInfiniteQuery(rejectedPagesQuery(app));
  const errors = list.data?.pages.flatMap((p) => p.items);
  const [open, setOpen] = useState<IngestError | null>(null);
  const col = columns<IngestError>();
  const cols = col.columns([
    col.accessor("eventName", {
      header: t("events.event"),
      cell: ({ row: { original: e } }) => (
        <button type="button" className="rounded-sm text-left font-mono text-[13px] font-medium break-all text-link outline-ring focus-visible:outline-2" onClick={() => setOpen(e)}>
          {e.eventName || t("rejected.unnamed")}
        </button>
      ),
    }),
    col.accessor("reason", { header: t("rejected.reason"), meta: { wide: true }, cell: ({ getValue }) => <span className="break-words">{getValue()}</span> }),
    col.display({ id: "at", header: t("common.time"), cell: ({ row }) => <When value={row.original.occurredAt} /> }),
  ]);
  return (
    <>
      <PageHeader wide title={t("nav.pages.rejected")} description={t("rejected.description")} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(e) => e.id} data={errors} loading={list.isPending} search={errors?.length ? t("rejected.search") : undefined} empty={t("rejected.empty")} />
      </Card>
      <LoadOlder list={list} />
      <JSONDialog title={open?.eventName || t("rejected.unnamed")} description={open?.reason} json={open?.payloadJson} open={!!open} onClose={() => setOpen(null)} />
    </>
  );
}
