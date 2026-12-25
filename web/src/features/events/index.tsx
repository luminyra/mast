import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { BarList } from "@luminyra/console/charts/bar-list";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { Facts } from "@luminyra/console/facts";
import { columns } from "@luminyra/console/lib/table";
import { Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@luminyra/console/ui/input-group";
import { When } from "@luminyra/console/when";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { Search } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { TimeChart } from "@/components/charts/time-chart";
import { JSONDialog } from "@/components/json-dialog";
import { Named } from "@/components/icons";
import { PageHeader } from "@/components/page-header";
import { useEventNames } from "@/features/experiments/new-experiment";
import type { StoredEvent } from "@/lib/api";
import { origin } from "@/lib/events";
import { bucketLabel, count, time } from "@/lib/format";
import { eventPagesQuery, eventsQuery, granularityOf, type Range, ranges, seriesQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

const every = "*";

// Events is what the apps report: how often an event happens, and the
// ones that happened last, by name and by whom they are about.
export function Events() {
  const { t } = useTranslation();
  const scope = useScope();
  const navigate = useNavigate();
  const { name = "", subject = "" } = useSearch({ strict: false });
  const list = useInfiniteQuery(eventPagesQuery(scope, { name, subject }));
  const recent = useQuery(eventsQuery(scope)).data ?? [];
  const known = useEventNames();
  const names = [...new Set([...known, ...(name ? [name] : [])])].sort();
  // Without a name picked, the chart shows the event seen most lately.
  const tally = new Map<string, number>();
  for (const e of recent) tally.set(e.name, (tally.get(e.name) ?? 0) + 1);
  const top = [...tally].sort((a, b) => b[1] - a[1])[0]?.[0] ?? known[0] ?? "";
  const [open, setOpen] = useState<StoredEvent | null>(null);
  const filter = (next: { name?: string; subject?: string }) => void navigate({ to: scope.to("events"), search: { name: next.name || undefined, subject: next.subject || undefined }, replace: true });
  const col = columns<StoredEvent>();
  const cols = col.columns([
    col.accessor("name", {
      header: t("events.event"),
      cell: ({ row: { original: e } }) => (
        <Named kind="event">
          <button type="button" className="rounded-sm text-left font-mono text-[13px] font-medium break-all text-link outline-ring focus-visible:outline-2" onClick={() => setOpen(e)}>
            {e.name}
          </button>
          <Origin event={e} />
        </Named>
      ),
    }),
    col.display({
      id: "who",
      header: t("events.subject"),
      cell: ({ row: { original: e } }) => (
        <span className="inline-flex flex-wrap items-center gap-2">
          <button type="button" className="rounded-sm text-left font-mono text-[13px] break-all text-link outline-ring focus-visible:outline-2 max-sm:max-w-56 max-sm:truncate" title={e.subjectId || e.anonymousId} onClick={() => filter({ name, subject: e.subjectId || `anon:${e.anonymousId}` })}>
            {e.subjectId || e.anonymousId}
          </button>
          {!e.subjectId && <Badge variant="outline">{t("events.anonymous")}</Badge>}
        </span>
      ),
    }),
    col.accessor("source", { meta: { className: "@max-[44rem]/table:hidden" }, header: t("events.source"), cell: ({ getValue }) => getValue() || "—" }),
    col.display({ id: "value", header: t("events.value"), meta: { align: "right" }, cell: ({ row: { original: e } }) => (e.hasValue ? count(e.value) : <span className="text-muted-foreground">—</span>) }),
    col.display({ id: "at", header: t("common.time"), cell: ({ row }) => <When value={row.original.occurredAt} /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.events")} description={t("events.description")} />
      <div className="flex flex-col gap-5">
        <div className="grid grid-cols-1 gap-5 lg:grid-cols-[minmax(0,1fr)_20rem]">
          <Series name={name || top} />
          <Section title={t("events.mix")} description={t("events.mixNote", { count: recent.length })}>
            <BarList
              label={t("events.mix")}
              empty={t("events.empty")}
              format={count}
              items={[...tally]
                .sort((a, b) => b[1] - a[1])
                .slice(0, 6)
                .map(([n, value]) => ({ key: n, name: n, label: <span className="font-mono text-[13px]">{n}</span>, icon: <EntityIcon kind="event" />, value, onOpen: () => filter({ name: n, subject }) }))}
              total={recent.length}
            />
          </Section>
        </div>
        <Section flush title={t("events.recent")}>
          <DataTable
            key={`${name} ${subject}`}
            columns={cols}
            rowId={(e) => e.eventId}
            pageSize={50}
            cursor={{ pages: list.data?.pages.map((p) => p.items) ?? [], hasMore: list.hasNextPage, loading: list.isFetchingNextPage, load: list.fetchNextPage }}
            loading={list.isPending}
            error={list.error}
            empty={name || subject ? t("events.noMatches") : t("events.empty")}
            toolbar={
              <div className="flex w-full flex-wrap items-center gap-2">
                <SelectDropdown size="sm" className="w-56 max-sm:w-full" aria-label={t("events.event")} value={name || every} onChange={(v) => filter({ name: v === every ? "" : v, subject })} items={[{ value: every, label: t("events.all") }, ...names.map((n) => ({ value: n, label: n }))]} />
                <Subject key={subject} value={subject} onChange={(v) => filter({ name, subject: v })} />
                {(name || subject) && (
                  <Button variant="ghost" size="sm" onClick={() => filter({})}>
                    {t("table.clearFilters")}
                  </Button>
                )}
              </div>
            }
          />
        </Section>
      </div>
      <JSONDialog title={open?.name ?? ""} json={open?.propertiesJson} open={!!open} onClose={() => setOpen(null)}>
        {open && (
          <Facts
            align="end"
            items={[
              ["ID", <span className="font-mono text-xs break-all">{open.eventId}</span>],
              !!open.subjectId && [t("events.subject"), <span className="font-mono text-[13px] break-all">{open.subjectId}</span>],
              !!open.anonymousId && [t("events.anonymousId"), <span className="font-mono text-[13px] break-all">{open.anonymousId}</span>],
              !!open.source && [t("events.source"), <span className="flex flex-wrap items-center justify-end gap-2"><Origin event={open} /><span className="font-mono text-[13px] break-all">{open.source}</span></span>],
              !!open.orgId && [t("evaluate.org"), <span className="font-mono text-[13px] break-all">{open.orgId}</span>],
              open.hasValue && [t("events.value"), open.value.toLocaleString()],
              [t("events.occurred"), time(open.occurredAt)],
              [t("events.received"), time(open.receivedAt)],
            ]}
          />
        )}
      </JSONDialog>
    </>
  );
}

// Origin tells a platform service's own event from one that an app reported
// under such a name. Other events are the app's, which needs no word.
function Origin({ event }: { event: StoredEvent }) {
  const { t } = useTranslation();
  const from = origin(event);
  return from && <Badge variant={from === "platform" ? "secondary" : "outline"}>{t(`events.from.${from}`)}</Badge>;
}

function Subject({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState(value);
  return (
    <form
      className="w-56 max-sm:w-full"
      onSubmit={(e) => {
        e.preventDefault();
        onChange(text.trim());
      }}
    >
      <InputGroup className="h-8">
        <InputGroupAddon>
          <Search />
        </InputGroupAddon>
        <InputGroupInput aria-label={t("events.bySubject")} placeholder={t("events.bySubject")} value={text} onChange={(e) => setText(e.target.value)} onBlur={() => text.trim() !== value && onChange(text.trim())} />
      </InputGroup>
    </form>
  );
}

function Series({ name }: { name: string }) {
  const { t } = useTranslation();
  const scope = useScope();
  const [range, setRange] = useState<Range>("24h");
  const series = useQuery(seriesQuery(scope, name, range));
  const points = series.data ?? [];
  const total = points.reduce((n, p) => n + p.count, 0);
  const sum = points.reduce((n, p) => n + p.sum, 0);
  const g = granularityOf(range);
  return (
    <Section
      title={name ? <span className="font-mono text-[15px] break-all">{name}</span> : t("events.over")}
      description={name ? t("events.seriesHint") : undefined}
      action={<Segmented label={t("events.range")} value={range} onChange={setRange} items={ranges.map((r) => ({ value: r, label: t(`events.ranges.${r}`) }))} />}
    >
      <ErrorAlert error={series.error} />
      {total > 0 && (
        <dl className="flex flex-wrap gap-x-10 gap-y-3">
          <Figure label={t("events.count")} value={count(total)} />
          {sum !== 0 && <Figure label={t("events.sum")} value={count(sum)} />}
        </dl>
      )}
      <TimeChart
        kind="line"
        height={240}
        loading={series.isLoading}
        empty={name ? t("events.nothingInRange") : t("events.empty")}
        data={points.map((p) => ({ x: p.at, count: p.count, subjects: p.subjects }))}
        series={[
          { key: "count", label: t("events.count"), color: "var(--chart-1)" },
          { key: "subjects", label: t("events.subjects"), color: "var(--chart-3)", dashed: true },
        ]}
        format={count}
        label={(x, full) => bucketLabel(x, g, full)}
      />
    </Section>
  );
}

function Figure({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className="mt-0.5 text-2xl font-semibold tabular-nums">{value}</dd>
    </div>
  );
}
