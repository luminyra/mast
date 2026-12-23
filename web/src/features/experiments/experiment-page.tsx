import { zodResolver } from "@hookform/resolvers/zod";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { type Fact, Facts } from "@luminyra/console/facts";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { NotFound } from "@luminyra/console/not-found";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Textarea } from "@luminyra/console/ui/textarea";
import { Hint, When } from "@luminyra/console/when";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { Flag as FlagIcon, FlaskConical, Pause, Play } from "lucide-react";
import { lazy, type ReactNode, Suspense, useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ExperimentBadge } from "@/components/badges";
import { SelectField } from "@/components/fields";
import { DetailError, DetailHeader, DetailHeaderSkeleton } from "@/components/detail-header";
import { Note } from "@/components/note";
import { useSession } from "@/context/session";
import { SplitCheck } from "@/features/experiments/glance";
import { MetricReport } from "@/features/experiments/metric-report";
import { api, ApiError, enc, envPath, type Experiment, type Metric, type Results } from "@/lib/api";
import { bucketLabel, count, pValue } from "@/lib/format";
import { experimentQuery, resultsQuery, seriesQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// Recharts comes with the first chart, after the page.
const TimeChart = lazy(() => import("@/components/charts/time-chart").then((m) => ({ default: m.TimeChart })));

// ExperimentPage is one experiment: what it asks, and what the numbers
// say so far.
export function ExperimentPage() {
  const { t } = useTranslation();
  const scope = useScope();
  const { id = "" } = useParams({ strict: false });
  const { can } = useSession();
  const e = useQuery(experimentQuery(scope, id));
  const draft = e.data?.state === "EXPERIMENT_STATE_DRAFT";
  // Before it starts there is nothing to count: mast would answer with
  // every exposure there ever was.
  const results = useQuery({ ...resultsQuery(scope, id, e.data?.state === "EXPERIMENT_STATE_RUNNING"), enabled: e.isSuccess && !draft });
  if (e.error instanceof ApiError && e.error.status === 404) return <NotFound />;
  if (e.isPending) return <DetailHeaderSkeleton />;
  if (e.isError) return <DetailError name={id} error={e.error} />;
  const x = e.data;
  const concluded = x.state === "EXPERIMENT_STATE_CONCLUDED";
  const total = x.expectedWeights.reduce((n, w) => n + w.weight, 0);
  const r = results.data;
  return (
    <>
      <DetailHeader
        icon={FlaskConical}
        name={x.name}
        label={t("experiments.setup")}
        description={x.hypothesis || undefined}
        status={<ExperimentBadge state={x.state} />}
        actions={!concluded && can("publisher") && <Lifecycle e={x} />}
        facts={[
          [
            t("flags.flag"),
            <Link key="flag" to={scope.to(`flags/${encodeURIComponent(x.flagKey)}`)} className="font-mono text-[13px] break-all text-link">
              {x.flagKey}
            </Link>,
          ],
          [t("experiments.createdAt"), <When key="created" value={x.createdAt} />],
          [t("experiments.started"), <When key="started" value={x.startedAt ?? undefined} />],
          ...(x.endedAt ? [[t("experiments.ended"), <When key="ended" value={x.endedAt} />] as [string, ReactNode]] : []),
        ]}
      />
      {concluded && (
        <Note className="mb-6">
          <span className="font-medium">{x.winningVariant ? t("experiments.won", { variant: x.winningVariant }) : t("experiments.noWinner")}</span>
          {x.conclusion && <span className="mt-1 block text-muted-foreground">{x.conclusion}</span>}
        </Note>
      )}
      <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-12">
        <div className="flex min-w-0 flex-col gap-5 lg:col-span-8">
          {draft ? (
            <Section title={t("experiments.results")}>
              <p className="text-sm text-pretty text-muted-foreground">{t("experiments.notStarted")}</p>
            </Section>
          ) : (
            <>
              <ErrorAlert error={results.error} />
              {results.isPending && <Skeleton className="h-80 w-full rounded-xl" />}
              {r?.srm?.mismatch && <Note tone="warning">{t("experiments.srmMismatch", { p: pValue(r.srm.pValue) })}</Note>}
              {r?.primary && <MetricReport title={t("experiments.primary")} result={r.primary} control={x.controlVariant} />}
              {r?.guardrails.map((g, i) => <MetricReport key={i} title={t("experiments.guardrail", { n: i + 1 })} result={g} control={x.controlVariant} guardrail />)}
              {x.primaryMetric && <Trend metric={x.primaryMetric} />}
            </>
          )}
        </div>
        <div className="flex min-w-0 flex-col gap-5 lg:col-span-4">
          {r && (
            <Section title={t("experiments.health")}>
              <Facts
                align="end"
                items={[
                  [t("experiments.exposed"), <span className="font-medium tabular-nums">{count(Number(r.srm?.totalExposures ?? 0))}</span>],
                  [
                    <Hint content={t("experiments.srmNote")}>{t("experiments.srm")}</Hint>,
                    r.srm && Number(r.srm.totalExposures) > 0 ? <span className={r.srm.mismatch ? "text-destructive" : "text-success"}>{r.srm.mismatch ? t("experiments.srmBad") : t("experiments.srmGood")} · p {r.srm.pValue < 0.001 ? "" : "= "}{pValue(r.srm.pValue)}</span> : "—",
                  ],
                  [t("experiments.computed"), <When value={r.computedAt} ago />],
                ]}
              />
              <SplitCheck e={x} results={r} />
            </Section>
          )}
          <Section title={t("experiments.setup")}>
            <Facts
              align="end"
              items={[
                ...(r ? [] : x.expectedWeights).map((w): Fact => [
                  (
                    <span className="font-mono text-[13px]">
                      {w.variant}
                      {w.variant === x.controlVariant && <span className="font-sans text-xs"> · {t("experiments.control")}</span>}
                    </span>
                  ),
                  <span className="tabular-nums">{Math.round((w.weight / total) * 1000) / 10}%</span>,
                ]),
                !!x.primaryMetric && [t("experiments.primary"), <MetricLine m={x.primaryMetric} />],
                ...x.guardrailMetrics.map((m, i): Fact => [t("experiments.guardrail", { n: i + 1 }), <MetricLine m={m} />]),
              ]}
            />
          </Section>
        </div>
      </div>
    </>
  );
}

// Trend is how often the primary metric's event comes in, from everybody:
// mast counts no days apart by variant.
function Trend({ metric }: { metric: Metric }) {
  const { t } = useTranslation();
  const scope = useScope();
  const series = useQuery(seriesQuery(scope, metric.eventName, "30d"));
  return (
    <Section
      title={t("glance.trend")}
      description={t("glance.trendNote", { event: metric.eventName })}
      action={
        <Button variant="outline" size="sm" nativeButton={false} render={<Link to={scope.to("events")} search={{ name: metric.eventName }} />}>
          {t("glance.openEvents")}
        </Button>
      }
    >
      <ErrorAlert error={series.error} />
      {!series.error && (
        <Suspense fallback={<Skeleton className="h-50 w-full" />}>
          <TimeChart kind="bar" height={200} loading={series.isPending} empty={t("events.nothingInRange")} data={(series.data ?? []).map((p) => ({ x: p.at, count: p.count }))} series={[{ key: "count", label: t("events.count"), color: "var(--chart-solo)" }]} format={count} label={(at, full) => bucketLabel(at, "day", full)} />
        </Suspense>
      )}
    </Section>
  );
}

function MetricLine({ m }: { m: Metric }) {
  const { t } = useTranslation();
  const hours = Number(m.windowSeconds) / 3600;
  return (
    <span className="flex flex-col items-end">
      <span>{m.name}</span>
      <span className="text-xs text-muted-foreground">
        <span className="font-mono">{m.eventName}</span> · {m.kind === "METRIC_KIND_MEAN" ? t("experiments.mean") : t("experiments.conversion")}
        {hours > 0 && <> · {t("experiments.within", { hours: count(hours) })}</>}
      </span>
    </span>
  );
}

function Lifecycle({ e }: { e: Experiment }) {
  const { t } = useTranslation();
  const scope = useScope();
  const running = e.state === "EXPERIMENT_STATE_RUNNING";
  const path = envPath(scope, `/experiments/${enc(e.id)}`);
  const act = useMutation({ mutationFn: () => api.post(`${path}:${running ? "pause" : "start"}`) });
  return (
    <>
      <Button variant={running ? "outline" : "default"} disabled={act.isPending} onClick={() => act.mutate()}>
        {act.isPending ? <Spinner data-icon="inline-start" /> : running ? <Pause data-icon="inline-start" /> : <Play data-icon="inline-start" />}
        {running ? t("experiments.pause") : e.state === "EXPERIMENT_STATE_PAUSED" ? t("experiments.resume") : t("experiments.start")}
      </Button>
      {e.state !== "EXPERIMENT_STATE_DRAFT" && <Conclude e={e} path={path} />}
    </>
  );
}

const none = "*";
const schema = z.object({ winner: z.string(), conclusion: z.string().trim().max(2000) });

function Conclude({ e, path }: { e: Experiment; path: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { winner: none, conclusion: "" } });
  return (
    <FormDialog
      form={form}
      trigger={
        <Button variant="outline">
          <FlagIcon data-icon="inline-start" />
          {t("experiments.conclude")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        form.reset();
        setOpen(next);
      }}
      title={t("experiments.conclude")}
      description={t("experiments.concludeHint")}
      submitLabel={t("experiments.conclude")}
      done={t("experiments.concluded")}
      onSubmit={async (v) => {
        // Once concluded, mast answers with the results it worked out
        // last, so they are worked out now.
        await api.get<Results>(`${path}/results`);
        await api.post(`${path}:conclude`, { winningVariant: v.winner === none ? "" : v.winner, conclusion: v.conclusion });
      }}
    >
      <SelectField control={form.control} name="winner" label={t("experiments.winner")} items={[{ value: none, label: t("experiments.noWinner") }, ...e.expectedWeights.map((w) => ({ value: w.variant, label: w.variant }))]} />
      <FormField control={form.control} name="conclusion" label={t("experiments.conclusion")} description={t("experiments.conclusionNote")}>
        {(field) => <Textarea {...field} placeholder={t("experiments.conclusionPlaceholder")} />}
      </FormField>
    </FormDialog>
  );
}
