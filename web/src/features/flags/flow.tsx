import { EntityIcon } from "@luminyra/console/entity-icon";
import { FlowGraph, type FlowFilter, type FlowGroup, FlowKey, type FlowLink, type FlowNode, type FlowTone } from "@luminyra/console/flow-graph";
import { color } from "@luminyra/console/lib/chart-colors";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@luminyra/console/ui/table";
import { Link } from "@tanstack/react-router";
import type { TFunction } from "i18next";
import { ArrowRight, Code2, ListFilter, Split, UsersRound } from "lucide-react";
import { type ReactNode, useMemo } from "react";
import { useTranslation } from "react-i18next";

import { Asks, AudienceIcon, audienceText } from "@/components/audience";
import { ChangeBadge } from "@/components/badges";
import { useSession } from "@/context/session";
import { RolloutEdit } from "@/features/flags/rollout-edit";
import type { Change, Doc, Flag } from "@/lib/doc";
import { codeDefault, type Value, valueKey, valueText, type Way, waysOf } from "@/lib/flag-flow";
import { useScope } from "@/lib/scope";

export interface FlowFlag {
  key: string;
  // flag is the version drawn, or undefined where that version has none.
  flag?: Flag;
  change?: Change;
}

export const shareText = (share: number) => `${Number((share * 100).toFixed(share < 0.01 ? 2 : 1))}%`;

const short = (s: string, n = 40) => (s.length > n ? `${s.slice(0, n - 1)}…` : s);

export const valueLabel = (v: Value, t: TFunction) => (v === codeDefault ? t("ways.codeDefault") : short(valueText(v)));

// ValueIcon is a value in the color it has in every graph.
export function ValueIcon({ value, slots }: { value: Value; slots: Map<string, number> }) {
  return value === codeDefault ? <EntityIcon kind="value" mark={<Code2 />} /> : <EntityIcon kind="value" color={color(slots.get(valueKey(value)) ?? -1)} />;
}

// takes says how many of its audience a way takes; rest is the way of whoever
// no rule takes.
export const takes = (w: Pick<Way, "percent">, rest: boolean, t: TFunction) => (w.percent === undefined ? t("ways.theRest") : w.percent >= 100 ? t("ways.all") : t(rest ? "ways.left" : "ways.rollout", { percent: shareText(w.percent / 100) }));

// FlagFlow draws how flags answer: from each through its rules, tried from
// the top, and who they ask for, to the value returned. A band is as wide as
// the share its rule lets in, and wears its value's color.
export function FlagFlow({ flags, slots, draft, version, table, filters, initial, toolbar }: { flags: FlowFlag[]; slots: Map<string, number>; draft: Doc; version: string; table?: (kept: Set<string>) => ReactNode; filters?: FlowFilter[]; initial?: "graph" | "table"; toolbar?: boolean }) {
  const { t } = useTranslation();
  const drawn = useMemo(() => {
    const nodes = new Map<string, FlowNode>();
    const links: FlowLink[] = [];
    const groups: Record<string, FlowGroup> = {};
    const about = new Map<string, { key?: string; flag?: Flag; way?: Way; value?: Value }>();
    const returned = new Map<string, { value: Value; variants: Set<string>; flags: Set<string> }>();
    for (const { key, flag, change } of flags) {
      const killed = !!flag?.killed;
      const tone: FlowTone = killed ? "bad" : flag ? "ok" : "off";
      const ways = waysOf(flag && !killed ? flag : { default: "", killed: true });
      nodes.set(`f:${key}`, {
        id: `f:${key}`,
        column: 0,
        label: key,
        sub: flag?.description || t(`flags.types.${flag?.type ?? "bool"}`),
        icon: <EntityIcon kind="flag" />,
        tone,
        state: killed ? t("flags.killed") : flag ? undefined : t("flags.notLive"),
        keywords: flag?.description,
        value: change && <ChangeBadge change={change} />,
      });
      about.set(`f:${key}`, { key, flag });
      for (const [k, name] of [["r", "ways.ruleCount"], ["a", "ways.audienceCount"]] as const) groups[`${k}:${key}`] = { label: key, sub: t(name, { count: ways.length }), icon: <EntityIcon kind={k === "r" ? "rule" : "segment"} /> };
      ways.forEach((w, i) => {
        const [r, a] = [`r:${key}:${i}`, `a:${key}:${i}`];
        const idle = w.idle && t(`ways.idle.${w.idle}`);
        const off = !!w.idle || !flag;
        const only = w.shares.length === 1 ? w.shares[0] : undefined;
        // Among many flags only the last stretch has the color: a group that is
        // folded stands for ways of several.
        const hue = only && flags.length === 1 ? color(slots.get(valueKey(only.value)) ?? -1) : "var(--chart-other)";
        const band = { value: off || killed ? 0 : (w.percent ?? 0) / 100, tone: (killed ? "bad" : off ? "off" : "ok") as FlowTone, dashed: w.percent === undefined };
        const plainWay = killed ? t("ways.killed") : flag ? t("ways.default") : t("flags.notLive");
        nodes.set(r, {
          id: r,
          column: 1,
          group: `r:${key}`,
          label: w.rule ? w.id : plainWay,
          sub: w.rule ? (w.shares.length > 1 ? t("ways.split", { count: w.shares.length }) : takes(w, !w.rule, t)) : killed || !flag ? t("ways.noRules") : t("ways.defaultNote"),
          icon: <EntityIcon kind="rule" mark={w.shares.length > 1 ? <Split /> : w.rule ? <ListFilter /> : <UsersRound />} />,
          tone: w.idle ? "off" : "ok",
          state: idle,
          value: w.rule && w.percent !== undefined && w.percent < 100 ? shareText(w.percent / 100) : undefined,
        });
        nodes.set(a, {
          id: a,
          column: 2,
          group: `a:${key}`,
          label: w.rule ? audienceText(w.rule, t) : ways.length > 1 ? t("ways.others") : t("ways.everyone"),
          sub: takes(w, !w.rule, t),
          icon: <AudienceIcon rule={w.rule} rest={!w.rule && ways.length > 1} />,
          tone: w.idle ? "off" : "ok",
          state: idle,
          keywords: JSON.stringify(w.rule ?? ""),
        });
        about.set(r, { key, flag, way: w }).set(a, { key, flag, way: w });
        const tip = <span className="font-medium tabular-nums">{idle || takes(w, !w.rule, t)}</span>;
        links.push({ from: `f:${key}`, to: r, ...band, color: hue, tip }, { from: r, to: a, ...band, color: hue, tip });
        const to = new Map<string, number>();
        for (const s of w.shares) {
          const id = `v:${valueKey(s.value)}`;
          to.set(id, (to.get(id) ?? 0) + s.share);
          const seen = returned.get(id) ?? { value: s.value, variants: new Set(), flags: new Set() };
          if (s.variant) seen.variants.add(s.variant);
          seen.flags.add(key);
          returned.set(id, seen);
        }
        for (const [id, share] of to) {
          const all = w.percent === undefined ? undefined : (w.percent / 100) * share;
          const part = all === undefined ? (share < 1 ? shareText(share) : undefined) : shareText(all);
          links.push({ from: a, to: id, ...band, value: band.value * share, color: color(slots.get(id.slice(2)) ?? -1), mark: off || killed || part === "100%" ? undefined : part, tip: <span className="font-medium tabular-nums">{idle || (part ?? t("ways.theRest"))}</span> });
        }
      });
    }
    for (const [id, r] of returned) {
      nodes.set(id, { id, column: 3, label: valueLabel(r.value, t), sub: r.value === codeDefault ? t("ways.codeDefaultNote") : flags.length > 1 ? t("ways.flagCount", { count: r.flags.size }) : [...r.variants].join(", "), icon: <ValueIcon value={r.value} slots={slots} /> });
      about.set(id, { value: r.value });
    }
    return { nodes: [...nodes.values()], links, groups, about, returned };
  }, [flags, slots, t]);

  return (
    <FlowGraph
      label={t("ways.summary", { count: flags.length, version })}
      columns={[{ title: t("ways.columns.flag"), share: 1.2 }, { title: t("ways.columns.rule") }, { title: t("ways.columns.audience"), share: 1.1 }, { title: t("ways.columns.value") }]}
      nodes={drawn.nodes}
      links={drawn.links}
      groups={drawn.groups}
      filters={filters}
      initial={initial}
      toolbar={toolbar}
      search={t("ways.search")}
      table={table ?? ((kept) => <WaysTable flags={flags.filter((f) => kept.has(`f:${f.key}`))} slots={slots} />)}
      detail={(n, close) => <Detail about={drawn.about.get(n.id)} returned={drawn.returned.get(n.id)} draft={draft} single={flags.length === 1} close={close} />}
      legend={
        <>
          <FlowKey color={color(0)} width={6}>
            {t("ways.legendWidth")}
          </FlowKey>
          <FlowKey color="var(--chart-other)" width={2} dashed>
            {t("ways.legendDashed")}
          </FlowKey>
          <span>{t("ways.legendOrder")}</span>
        </>
      }
    />
  );
}

function Detail({ about, returned, draft, single, close }: { about?: { key?: string; flag?: Flag; way?: Way; value?: Value }; returned?: { value: Value; variants: Set<string>; flags: Set<string> }; draft: Doc; single: boolean; close: () => void }) {
  const { t } = useTranslation();
  const scope = useScope();
  const { can } = useSession();
  if (!about) return null;
  const { key, flag, way } = about;
  const open = key && !single && (
    <Button size="sm" variant="outline" className="w-full justify-between" nativeButton={false} render={<Link to={scope.to(`flags/${encodeURIComponent(key)}`)} />}>
      {t("overview.openFlag")}
      <ArrowRight />
    </Button>
  );
  if (returned) {
    const text = returned.value === codeDefault ? "" : JSON.stringify(returned.value, null, 2);
    return (
      <>
        {returned.value === codeDefault ? <p className="text-sm text-muted-foreground">{t("ways.codeDefaultHint")}</p> : <pre className="max-h-40 overflow-auto rounded-lg bg-muted px-3 py-2 font-mono text-xs">{text}</pre>}
        {!single && (
          <ul aria-label={t("ways.returnedBy")} className="flex max-h-44 flex-col gap-1 overflow-y-auto text-sm">
            {[...returned.flags].map((f) => (
              <li key={f}>
                <Link to={scope.to(`flags/${encodeURIComponent(f)}`)} className="font-mono text-[13px] break-all text-link">
                  {f}
                </Link>
              </li>
            ))}
          </ul>
        )}
      </>
    );
  }
  if (way) {
    const next = key ? draft.flags[key]?.rules?.find((r) => r.id === way.id) : undefined;
    return (
      <>
        {way.idle && <p className="text-sm text-muted-foreground">{t(`ways.idleHint.${way.idle}`)}</p>}
        {way.rule ? <Asks rule={way.rule} t={t} /> : <p className="text-sm text-muted-foreground">{t(flag && !flag.killed ? "ways.defaultHint" : "ways.codeDefaultHint")}</p>}
        {way.shares.length > 1 && <Shares way={way} />}
        {key && way.rule && next && can("editor") && <RolloutEdit key={next.percent ?? 100} flagKey={key} rule={way.id} percent={next.percent ?? 100} shown={way.rule.percent ?? 100} onDone={close} />}
        {open}
      </>
    );
  }
  return (
    <>
      {flag?.description && <p className="text-sm text-pretty text-muted-foreground">{flag.description}</p>}
      {flag?.killed && <p className="text-sm text-destructive">{t("overview.killedHint")}</p>}
      {!flag && <p className="text-sm text-muted-foreground">{t("ways.notLiveHint")}</p>}
      {(flag?.requires?.length ?? 0) > 0 && (
        <p className="text-sm text-muted-foreground">
          {t("ways.requires")} <span className="font-mono text-[13px] text-foreground">{flag!.requires!.map((p) => p.flag).join(", ")}</span>
        </p>
      )}
      {open}
    </>
  );
}

function Shares({ way }: { way: Way }) {
  const { t } = useTranslation();
  return (
    <ul className="flex flex-col gap-1 text-sm">
      {way.shares.map((s) => (
        <li key={s.variant} className="flex items-baseline justify-between gap-3">
          <span className="min-w-0 truncate font-mono text-[13px]" title={valueText(s.value)}>
            {s.variant}
          </span>
          <span className="shrink-0 text-muted-foreground tabular-nums">{t("ways.shareOf", { share: shareText(s.share) })}</span>
        </li>
      ))}
    </ul>
  );
}

// WaysTable is the ways as rows, in the order the rules are tried, for narrow
// screens and for who prefers them.
export function WaysTable({ flags, slots }: { flags: FlowFlag[]; slots: Map<string, number> }) {
  const { t } = useTranslation();
  return (
    <Table>
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          <TableHead className="pl-4 sm:pl-5">{t("ways.columns.rule")}</TableHead>
          <TableHead className="max-sm:hidden">{t("ways.columns.audience")}</TableHead>
          <TableHead className="pr-4 text-right sm:pr-5">{t("ways.columns.value")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {flags.flatMap(({ key, flag }) => {
          const ways = waysOf(flag && !flag.killed ? flag : { default: "", killed: true });
          return ways.map((w, i) => {
            const who = w.rule ? audienceText(w.rule, t) : ways.length > 1 ? t("ways.others") : t("ways.everyone");
            return (
              <TableRow key={`${key} ${i}`} className={w.idle ? "text-muted-foreground" : undefined}>
                <TableCell className="py-2.5 pl-4 align-top whitespace-normal sm:pl-5">
                  {flags.length > 1 && <span className="block font-mono text-xs break-all text-muted-foreground">{key}</span>}
                  <span className="font-medium break-words">{w.rule ? w.id : flag?.killed ? t("ways.killed") : flag ? t("ways.default") : t("flags.notLive")}</span>
                  <span className="block text-xs text-muted-foreground sm:hidden">{who}</span>
                  <span className="block text-xs text-muted-foreground">{w.idle ? t(`ways.idle.${w.idle}`) : takes(w, !w.rule, t)}</span>
                </TableCell>
                <TableCell className="align-top whitespace-normal max-sm:hidden">{who}</TableCell>
                <TableCell className="pr-4 align-top whitespace-normal sm:pr-5">
                  <span className="flex flex-col items-end gap-1">
                    {w.shares.map((s) => (
                      <span key={s.variant} className="flex max-w-56 min-w-0 items-center gap-2">
                        <span className="min-w-0 text-right font-mono text-[13px] break-all">{valueLabel(s.value, t)}</span>
                        {w.shares.length > 1 && <Badge variant="outline" className="tabular-nums">{shareText(s.share)}</Badge>}
                        <span aria-hidden="true" className="size-2 shrink-0 rounded-full" style={{ background: color(slots.get(valueKey(s.value)) ?? -1) }} />
                      </span>
                    ))}
                  </span>
                </TableCell>
              </TableRow>
            );
          });
        })}
      </TableBody>
    </Table>
  );
}
