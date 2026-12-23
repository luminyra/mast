import { EntityIcon } from "@luminyra/console/entity-icon";
import { FlowGraph, FlowKey, type FlowLink, type FlowNode } from "@luminyra/console/flow-graph";
import { color } from "@luminyra/console/lib/chart-colors";
import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@luminyra/console/ui/table";
import { Link } from "@tanstack/react-router";
import type { TFunction } from "i18next";
import { ArrowRight, Minus, PencilLine, Split } from "lucide-react";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";

import { Asks, AudienceIcon, audienceText } from "@/components/audience";
import { ChangeBadge } from "@/components/badges";
import { shareText, takes, valueLabel, ValueIcon } from "@/features/flags/flow";
import type { Change, Doc } from "@/lib/doc";
import { type FlagShift, type Outcome, type Shift, shiftsOf, valueKey, valueSlots } from "@/lib/flag-flow";
import { useScope } from "@/lib/scope";

// outcomeText is what a group gets: its value, or each with its share.
function outcomeText(o: Outcome, t: TFunction): string {
  if (o.absent) return t("shift.none");
  return o.shares.map((s) => `${valueLabel(s.value, t)}${o.shares.length > 1 ? ` ${shareText(s.share)}` : ""}`).join(" / ");
}

const outcomeNote = (o: Outcome, rest: boolean, t: TFunction) => (o.absent ? t("shift.noneNote") : o.idle ? t(`ways.idle.${o.idle}`) : takes(o, rest, t));

const audience = (s: Shift, alone: boolean, t: TFunction) => (s.rule ? audienceText(s.rule, t) : alone ? t("ways.everyone") : t("ways.others"));

const stateOf = (s: Shift, t: TFunction) => (s.before.absent ? t("shift.ruleAdded") : s.after.absent ? t("shift.ruleRemoved") : s.asked ? t("shift.asked") : t("shift.changed"));

// ShiftFlow draws what a change does to who gets what: each flag it touches,
// the groups its rules make, what each group gets before and what it gets
// after. What stays is gray, what changes stands out. Under it are named the
// flags in which nothing a caller gets is changed.
export function ShiftSection({ from, to, changes, labels, single }: { from: Doc; to: Doc; changes: Record<string, Change>; labels: [string, string]; single?: boolean }) {
  const { t } = useTranslation();
  const all = useMemo(() => shiftsOf(from, to, Object.keys(changes)), [from, to, changes]);
  const slots = useMemo(() => valueSlots(from, to), [from, to]);
  const told = all.filter((f) => !f.silent);
  const silent = all.filter((f) => f.silent);
  const moved = told.flatMap((f) => f.shifts).filter((s) => s.changed).length;
  return (
    <Section flush title={t("shift.title")} description={told.length ? t("shift.description", { count: moved, before: labels[0] }) : undefined}>
      {told.length > 0 && <ShiftFlow flags={told} changes={changes} slots={slots} labels={labels} single={single} />}
      {silent.length > 0 && (
        <p className={told.length ? "border-t px-4 py-3 text-sm text-muted-foreground sm:px-5" : "px-4 py-4 text-sm text-muted-foreground sm:px-5"}>
          {t("shift.silent")} {!single && <span className="font-mono text-[13px] break-words text-foreground">{silent.map((f) => f.key).join(", ")}</span>}
        </p>
      )}
    </Section>
  );
}

function ShiftFlow({ flags, changes, slots, labels, single }: { flags: FlagShift[]; changes: Record<string, Change>; slots: Map<string, number>; labels: [string, string]; single?: boolean }) {
  const { t } = useTranslation();
  const scope = useScope();
  const { nodes, links, about } = useMemo(() => {
    const nodes: FlowNode[] = [];
    const links: FlowLink[] = [];
    const about = new Map<string, { flag: FlagShift; shift?: Shift }>();
    for (const f of flags) {
      const id = `f:${f.key}`;
      nodes.push({ id, column: 0, label: f.key, sub: f.reordered ? t("shift.reordered") : f.shifts.every((s) => !s.changed) ? t("shift.moved") : t("shift.groups", { count: f.shifts.filter((s) => s.changed).length }), icon: <EntityIcon kind="flag" />, value: <ChangeBadge change={changes[f.key]} /> });
      about.set(id, { flag: f });
      for (const s of f.shifts) {
        const [a, b, n] = ["a", "b", "n"].map((c) => `${c}:${f.key}:${s.id}`);
        const icon = (o: Outcome) => (o.absent ? <EntityIcon kind="value" mark={<Minus />} /> : o.shares.length === 1 ? <ValueIcon value={o.shares[0].value} slots={slots} /> : <EntityIcon kind="value" mark={<Split />} />);
        const hue = (o: Outcome) => (s.changed && !o.absent && o.shares.length === 1 ? color(slots.get(valueKey(o.shares[0].value)) ?? -1) : "var(--chart-other)");
        const width = (o: Outcome) => (o.absent || o.idle ? 0 : (o.percent ?? 0) / 100);
        nodes.push(
          { id: a, column: 1, label: audience(s, f.shifts.length === 1, t), sub: s.rule ? s.id : t("ways.default"), icon: <AudienceIcon rule={s.rule} rest={!s.rule && f.shifts.length > 1} />, keywords: s.id },
          { id: b, column: 2, label: outcomeText(s.before, t), sub: outcomeNote(s.before, !s.rule, t), icon: icon(s.before) },
          { id: n, column: 3, label: outcomeText(s.after, t), sub: outcomeNote(s.after, !s.rule, t), icon: icon(s.after), value: s.changed && <Badge variant="warning">{stateOf(s, t)}</Badge> },
        );
        for (const x of [a, b, n]) about.set(x, { flag: f, shift: s });
        const tip = <Turn s={s} />;
        links.push(
          { from: id, to: a, value: width(s.before), color: "var(--chart-other)", dashed: s.before.percent === undefined, tip },
          { from: a, to: b, value: width(s.before), color: hue(s.before), dashed: s.before.percent === undefined, tip },
          { from: b, to: n, value: width(s.after), color: hue(s.after), dashed: s.after.percent === undefined, tip },
        );
      }
    }
    return { nodes, links, about };
  }, [flags, changes, slots, t]);
  return (
    <FlowGraph
      label={t("shift.summary", { count: flags.length, before: labels[0], after: labels[1] })}
      columns={[{ title: t("ways.columns.flag"), share: 1.2 }, { title: t("ways.columns.audience") }, { title: t("shift.before", { version: labels[0] }) }, { title: t("shift.after", { version: labels[1] }), share: 1.2 }]}
      nodes={nodes}
      links={links}
      toolbar={!single}
      search={t("ways.search")}
      filters={[{ id: "changed", label: t("shift.onlyChanged"), icon: <PencilLine />, test: (n) => n.id.startsWith("n:") && !!about.get(n.id)?.shift?.changed }]}
      table={(kept) => <ShiftTable flags={flags.map((f) => ({ ...f, shifts: f.shifts.filter((s) => kept.has(`n:${f.key}:${s.id}`)) }))} labels={labels} single={single} />}
      detail={(n) => {
        const { flag, shift } = about.get(n.id)!;
        return (
          <>
            {shift ? (
              <>
                <Asks rule={shift.rule} t={t} />
                <Turn s={shift} />
              </>
            ) : (
              flag.reordered && <p className="text-sm text-muted-foreground">{t("shift.reorderedHint")}</p>
            )}
            {!single && (
              <Button size="sm" variant="outline" className="w-full justify-between" nativeButton={false} render={<Link to={scope.to(`flags/${encodeURIComponent(flag.key)}`)} />}>
                {t("overview.openFlag")}
                <ArrowRight />
              </Button>
            )}
          </>
        );
      }}
      legend={
        <>
          <FlowKey color={color(0)} width={6}>
            {t("ways.legendWidth")}
          </FlowKey>
          <FlowKey color="var(--chart-other)" width={3}>
            {t("shift.legendSame")}
          </FlowKey>
          <FlowKey color="var(--chart-other)" width={2} dashed>
            {t("ways.legendDashed")}
          </FlowKey>
        </>
      }
    />
  );
}

// Turn says a group's change in words.
function Turn({ s }: { s: Shift }) {
  const { t } = useTranslation();
  if (!s.changed) return <span className="text-sm text-muted-foreground">{t("shift.same")}</span>;
  return (
    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-sm">
      {([["shift.was", s.before], ["shift.willBe", s.after]] as const).map(([k, o]) => (
        <div key={k} className="contents">
          <dt className="text-muted-foreground">{t(k)}</dt>
          <dd className="break-words">
            {outcomeText(o, t)} <span className="text-xs text-muted-foreground">{outcomeNote(o, !s.rule, t)}</span>
          </dd>
        </div>
      ))}
    </dl>
  );
}

function ShiftTable({ flags, labels, single }: { flags: FlagShift[]; labels: [string, string]; single?: boolean }) {
  const { t } = useTranslation();
  const rows = flags.flatMap((f) => {
    const changed = f.shifts.filter((s) => s.changed);
    return (changed.length ? changed : f.shifts).map((s) => ({ f, s }));
  });
  return (
    <Table>
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          <TableHead className="pl-4 sm:pl-5">{t("ways.columns.audience")}</TableHead>
          <TableHead>{labels[0]}</TableHead>
          <TableHead className="pr-4 sm:pr-5">{labels[1]}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map(({ f, s }) => (
          <TableRow key={`${f.key} ${s.id}`}>
            <TableCell className="py-2.5 pl-4 align-top whitespace-normal sm:pl-5">
              {!single && <span className="block font-mono text-xs break-all text-muted-foreground">{f.key}</span>}
              <span className="font-medium break-words">{audience(s, f.shifts.length === 1, t)}</span>
              {s.changed && <span className="block text-xs text-warning">{stateOf(s, t)}</span>}
            </TableCell>
            {[s.before, s.after].map((o, i) => (
              <TableCell key={i} className="align-top whitespace-normal last:pr-4 sm:last:pr-5">
                <span className="text-[13px] break-words">{outcomeText(o, t)}</span>
                <span className="block text-xs text-muted-foreground">{outcomeNote(o, !s.rule, t)}</span>
              </TableCell>
            ))}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
