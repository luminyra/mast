import { color } from "@luminyra/console/lib/chart-colors";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { TriangleAlert } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Interval } from "@/features/experiments/metric-report";
import type { Experiment, Results } from "@/lib/api";
import { percent, signed } from "@/lib/format";
import { resultsQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// Glance is where an experiment stands in two lines: for its primary metric,
// each variant's distance from the control.
export function Glance({ e }: { e: Experiment }) {
  const { t } = useTranslation();
  const scope = useScope();
  const started = e.state !== "EXPERIMENT_STATE_DRAFT";
  const r = useQuery({ ...resultsQuery(scope, e.id, e.state === "EXPERIMENT_STATE_RUNNING"), enabled: started });
  if (!started) return <span className="text-xs text-muted-foreground">{t("glance.notStarted")}</span>;
  if (r.isPending) return <Skeleton className="h-7 w-full" />;
  if (r.isError) return <span className="text-xs text-destructive">{t("glance.failed")}</span>;
  const treated = r.data.primary?.variants.filter((v) => v.variant !== e.controlVariant && (v.ciLow !== 0 || v.ciHigh !== 0)) ?? [];
  if (treated.length === 0) return <span className="text-xs text-muted-foreground">{t("glance.noData")}</span>;
  const edge = Math.max(...treated.flatMap((v) => [Math.abs(v.ciLow), Math.abs(v.ciHigh)])) * 1.15;
  return (
    <div className="flex w-full min-w-40 flex-col gap-1.5">
      {treated.map((v) => {
        const lift = signed(v.relativeLift, (x) => percent(x, 1));
        const sure = t(v.significant ? "experiments.significant" : "experiments.notSignificant");
        return (
          <div key={v.variant} className="flex flex-col gap-1">
            <span className="flex items-baseline justify-between gap-3 text-xs">
              <span className="min-w-0 truncate font-mono">{v.variant}</span>
              <span className="shrink-0 tabular-nums">
                <span className="font-medium">{lift}</span> <span className="text-muted-foreground">{sure}</span>
              </span>
            </span>
            <Interval v={v} edge={edge} label={`${v.variant}: ${lift}, ${sure}`} className="h-4" />
          </div>
        );
      })}
      {r.data.srm?.mismatch && (
        <span className="flex items-center gap-1 text-xs text-destructive">
          <TriangleAlert className="size-3.5" aria-hidden="true" />
          {t("glance.srm")}
        </span>
      )}
    </div>
  );
}

// SplitCheck sets how many people each variant got against the share it was
// meant to get: a bar for what is, and a tick where it should end.
export function SplitCheck({ e, results }: { e: Experiment; results?: Results }) {
  const { t } = useTranslation();
  const weights = e.expectedWeights.reduce((n, w) => n + w.weight, 0) || 1;
  const seen = new Map(results?.primary?.variants.map((v) => [v.variant, Number(v.exposures)]));
  const total = [...seen.values()].reduce((a, b) => a + b, 0);
  return (
    <ul aria-label={t("experiments.srm")} className="flex flex-col gap-3">
      {e.expectedWeights.map((w, i) => {
        const want = w.weight / weights;
        const got = total ? (seen.get(w.variant) ?? 0) / total : undefined;
        return (
          <li key={w.variant} className="flex flex-col gap-1 text-sm">
            <span className="flex items-baseline justify-between gap-3">
              <span className="min-w-0 truncate font-mono text-[13px]">
                {w.variant}
                {w.variant === e.controlVariant && <span className="font-sans text-xs text-muted-foreground"> {t("experiments.control")}</span>}
              </span>
              <span className="shrink-0 tabular-nums">
                {got === undefined ? "—" : percent(got, 1)} <span className="text-xs text-muted-foreground">{t("glance.expected", { share: percent(want, 1) })}</span>
              </span>
            </span>
            <span className="relative block h-2 rounded-full bg-muted" aria-hidden="true">
              <span className="absolute inset-y-0 left-0 rounded-full" style={{ width: `${(got ?? 0) * 100}%`, background: color(i < 6 ? i : -1) }} />
              <span className="absolute -inset-y-1 w-0.5 rounded-full bg-foreground" style={{ left: `calc(${want * 100}% - 1px)` }} />
            </span>
          </li>
        );
      })}
    </ul>
  );
}
