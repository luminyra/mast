import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@luminyra/console/ui/table";
import { cn } from "cn";
import { useTranslation } from "react-i18next";

import type { MetricResult, VariantStats } from "@/lib/api";
import { count, percent, pValue, signed } from "@/lib/format";

// Where the table is narrow, the two counts go under the rate they make.
const narrow = "@max-[38rem]/table:hidden";

// MetricReport is what each variant did to one metric: a row each, and
// for all but the control how far it is from it, as a 95% interval drawn
// on one scale around zero. The colors say whether a difference is
// significant, not whether it is good: mast cannot know which way is.
export function MetricReport({ title, result, control, guardrail }: { title: string; result: MetricResult; control: string; guardrail?: boolean }) {
  const { t } = useTranslation();
  const { metric, variants } = result;
  const rate = metric.kind === "METRIC_KIND_CONVERSION";
  const write = rate ? (v: number) => percent(v) : count;
  const diff = rate ? (v: number) => `${(v * 100).toLocaleString(undefined, { maximumFractionDigits: 2 })} ${t("experiments.points")}` : count;
  const treated = variants.filter((v) => v.variant !== control);
  const measured = treated.filter((v) => v.ciLow !== 0 || v.ciHigh !== 0);
  const edge = Math.max(...measured.flatMap((v) => [Math.abs(v.ciLow), Math.abs(v.ciHigh)]), 0) * 1.15;
  const significant = treated.filter((v) => v.significant);
  return (
    <Section
      flush
      title={metric.name}
      description={
        <>
          {title} · <span className="font-mono text-[13px]">{metric.eventName}</span> · {rate ? t("experiments.conversion") : t("experiments.mean")}
        </>
      }
      action={<Badge variant={significant.length > 0 ? (guardrail ? "warning" : "success") : "secondary"} className="h-6 px-2.5">{significant.length > 0 ? t("experiments.significant") : t("experiments.notSignificant")}</Badge>}
    >
      <Table>
        <TableHeader>
          <TableRow className="border-y bg-muted/50 hover:bg-muted/50">
            {[t("evaluate.variant"), t("experiments.exposed"), rate ? t("experiments.converted") : t("experiments.withEvent"), rate ? t("experiments.rate") : t("experiments.average"), t("experiments.change"), "p"].map((h, i) => (
              <TableHead key={h} className={cn("h-11 px-3 text-xs font-medium whitespace-nowrap text-muted-foreground first:pl-6 last:pr-6 @max-[38rem]/table:px-2 @max-md/table:first:pl-4 @max-md/table:last:pr-4", i > 0 && "text-right", (i === 1 || i === 2) && narrow)}>
                {h}
              </TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {variants.map((v) => (
            <TableRow key={v.variant} className="[&>td]:px-3 [&>td]:py-3 [&>td]:text-right [&>td]:tabular-nums [&>td:first-child]:pl-6 [&>td:first-child]:text-left [&>td:last-child]:pr-6 @max-[38rem]/table:[&>td]:px-2 @max-md/table:[&>td:first-child]:pl-4 @max-md/table:[&>td:last-child]:pr-4">
              <TableCell>
                <span className="font-mono text-[13px] font-medium">{v.variant}</span>
                {v.variant === control && <span className="ml-2 text-xs text-muted-foreground @max-md/table:ml-0 @max-md/table:block">{t("experiments.control")}</span>}
              </TableCell>
              <TableCell className={narrow}>{count(Number(v.exposures))}</TableCell>
              <TableCell className={narrow}>{count(Number(v.conversions))}</TableCell>
              <TableCell className="font-medium">
                {Number(v.exposures) > 0 ? write(v.mean) : "—"}
                <span className="hidden text-xs font-normal text-muted-foreground @max-[38rem]/table:block">
                  {count(Number(v.conversions))} / {count(Number(v.exposures))}
                </span>
              </TableCell>
              <TableCell>{v.variant === control || Number(v.exposures) === 0 ? "—" : <Lift v={v} />}</TableCell>
              <TableCell>{v.variant === control || Number(v.exposures) === 0 ? "—" : pValue(v.pValue)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      {measured.length > 0 && edge > 0 && (
        <figure className="@container flex flex-col gap-3 px-6 pt-1 pb-6">
          <figcaption className="text-sm text-muted-foreground">{t("experiments.interval", { control })}</figcaption>
          {measured.map((v) => (
              <div key={v.variant} className="grid grid-cols-1 items-center gap-x-4 gap-y-1 @lg:grid-cols-[7rem_minmax(0,1fr)_14rem]">
                <span className="truncate font-mono text-[13px]">{v.variant}</span>
                <Interval v={v} edge={edge} label={`${v.variant}: ${signed(v.lift, diff)} [${signed(v.ciLow, diff)}, ${signed(v.ciHigh, diff)}]`} />
                <span className="text-xs text-muted-foreground tabular-nums @lg:text-right">
                  {signed(v.ciLow, diff)} … {signed(v.ciHigh, diff)}
                </span>
              </div>
          ))}
        </figure>
      )}
    </Section>
  );
}

function Lift({ v }: { v: VariantStats }) {
  return <span className={cn(v.significant && "font-medium")}>{signed(v.relativeLift, (x) => percent(x, 1))}</span>;
}

// Interval draws how far a variant is from the control with its 95% interval,
// around zero in the middle, on a scale that ends at edge.
export function Interval({ v, edge, label, className }: { v: VariantStats; edge: number; label: string; className?: string }) {
  const at = (x: number) => `${50 + (x / edge) * 50}%`;
  const ink = v.significant ? "bg-(--chart-1)" : "bg-(--chart-other)";
  return (
    <div className={cn("relative h-7 rounded-md bg-muted/60", className)} role="img" aria-label={label}>
      <span className="absolute inset-y-0 left-1/2 w-px bg-input" />
      <span className={cn("absolute top-1/2 h-1.5 -translate-y-1/2 rounded-full", ink)} style={{ left: at(v.ciLow), right: `${50 - (v.ciHigh / edge) * 50}%` }} />
      <span className={cn("absolute top-1/2 size-3 -translate-1/2 rounded-full border-2 border-card", ink)} style={{ left: at(v.lift) }} />
    </div>
  );
}
