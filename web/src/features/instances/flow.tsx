import { EntityIcon } from "@luminyra/console/entity-icon";
import { Facts } from "@luminyra/console/facts";
import { FlowGraph, FlowKey, type FlowLink, type FlowNode, type FlowTone } from "@luminyra/console/flow-graph";
import { Button } from "@luminyra/console/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@luminyra/console/ui/table";
import { When } from "@luminyra/console/when";
import { Link } from "@tanstack/react-router";
import { ArrowRight, History, TriangleAlert } from "lucide-react";
import { type ReactNode, useMemo } from "react";
import { useTranslation } from "react-i18next";

import { InstanceBadge } from "@/components/badges";
import { Raw } from "@/components/raw";
import type { Instance } from "@/lib/api";
import { type InstanceState, instanceState, rejectedFlag, worst } from "@/lib/instances";
import { useScope } from "@/lib/scope";
import { inWords } from "@/lib/words";

const tones: Record<InstanceState, FlowTone> = { current: "ok", behind: "warn", failing: "bad" };
const inks: Record<InstanceState, string> = { current: "var(--chart-1)", behind: "var(--warning)", failing: "var(--destructive)" };

// RolloutFlow draws which release each service runs: from the services,
// through their instances where each is wanted, to the versions.
export function RolloutFlow({ instances, active, each, table }: { instances: Instance[]; active: number; each?: boolean; table?: (kept: Set<string>) => ReactNode }) {
  const { t } = useTranslation();
  const { nodes, links, groups, services } = useMemo(() => {
    const nodes: FlowNode[] = [];
    const links: FlowLink[] = [];
    const sums = new Map<string, FlowLink & { state: InstanceState }>();
    const services = new Map<string, Instance[]>();
    const versions = new Map<number, Instance[]>();
    for (const i of instances) {
      services.set(i.service, [...(services.get(i.service) ?? []), i]);
      versions.set(Number(i.appliedVersion), [...(versions.get(Number(i.appliedVersion)) ?? []), i]);
    }
    const last = each ? 2 : 1;
    for (const [name, is] of [...services].sort(([a], [b]) => (a < b ? -1 : 1))) {
      const state = worst(is.map((i) => instanceState(i, active)));
      const late = is.filter((i) => instanceState(i, active) !== "current").length;
      nodes.push({ id: `s:${name}`, column: 0, label: name || t("rollout.unnamed"), sub: t("rollout.instances", { count: is.length }), icon: <EntityIcon kind="cluster" />, tone: tones[state], state: state === "current" ? undefined : t(`rollout.late.${state}`, { count: late }) });
    }
    for (const i of instances) {
      const state = instanceState(i, active);
      const to = `v:${Number(i.appliedVersion)}`;
      if (each) {
        nodes.push({ id: `i:${i.instanceId}`, column: 1, group: i.service, label: i.instanceId, sub: i.sdkVersion && `SDK ${i.sdkVersion}`, icon: <EntityIcon kind="endpoint" />, tone: tones[state], state: state === "current" ? undefined : t(`instances.states.${state}`), keywords: i.service });
        links.push({ from: `s:${i.service}`, to: `i:${i.instanceId}`, value: 1, color: inks[state], tone: tones[state] }, { from: `i:${i.instanceId}`, to, value: 1, color: inks[state], tone: tones[state] });
        continue;
      }
      const key = `${i.service} ${to}`;
      const was = sums.get(key);
      const all = worst([state, was?.state ?? "current"]);
      sums.set(key, { from: `s:${i.service}`, to, value: (was?.value ?? 0) + 1, state: all, tone: tones[all], color: inks[all] });
    }
    // The release that is live is there to be reached even by none.
    if (active && !versions.has(active)) versions.set(active, []);
    for (const [v, is] of [...versions].sort(([a], [b]) => b - a)) {
      const late = v < active;
      nodes.push({ id: `v:${v}`, column: last, label: v ? `v${v}` : t("rollout.none"), sub: late ? t("rollout.instances", { count: is.length }) : t("rollout.live", { count: is.length }), icon: <EntityIcon kind="result" mark={<History />} color={late ? undefined : "var(--chart-1)"} />, tone: late ? "warn" : "ok", state: late ? t("rollout.old") : undefined, value: is.length });
    }
    for (const { state: _, ...l } of sums.values()) links.push({ ...l, tip: <span className="font-medium tabular-nums">{t("rollout.instances", { count: l.value })}</span> });
    const groups = Object.fromEntries([...services].map(([name, is]) => [name, { label: name || t("rollout.unnamed"), sub: t("rollout.instances", { count: is.length }), icon: <EntityIcon kind="cluster" /> }]));
    return { nodes, links, groups, services };
  }, [instances, active, each, t]);
  const byId = useMemo(() => new Map(instances.map((i) => [`i:${i.instanceId}`, i])), [instances]);
  return (
    <FlowGraph
      label={t("rollout.summary", { count: instances.length, version: active })}
      columns={[{ title: t("instances.service") }, ...(each ? [{ title: t("instances.instance"), share: 1.4 }] : []), { title: t("instances.applied") }]}
      nodes={nodes}
      links={links}
      groups={each ? groups : undefined}
      toolbar={!!each}
      search={t("instances.search")}
      filters={each ? [{ id: "late", label: t("rollout.lateOnly"), icon: <TriangleAlert />, test: (n) => n.id.startsWith("i:") && n.tone !== "ok" }] : undefined}
      table={table ?? (() => <Services services={services} active={active} />)}
      detail={(n) => {
        const i = byId.get(n.id);
        if (i) return <InstanceDetail i={i} active={active} />;
        const is = n.id.startsWith("s:") ? (services.get(n.id.slice(2)) ?? []) : instances.filter((x) => `v:${Number(x.appliedVersion)}` === n.id);
        return <Members instances={is} active={active} version={n.id.startsWith("v:") ? Number(n.id.slice(2)) : 0} />;
      }}
      legend={
        <>
          <FlowKey color="var(--chart-1)">{t("instances.states.current")}</FlowKey>
          <FlowKey color="var(--warning)">{t("instances.states.behind")}</FlowKey>
          <FlowKey color="var(--destructive)" dashed>
            {t("instances.states.failing")}
          </FlowKey>
          <span>{t("rollout.legend")}</span>
        </>
      }
    />
  );
}

// Refusal is why an instance did not take a release, in the console's words
// with the SDK's under them, and the way to what it stumbled on.
export function Refusal({ i }: { i: Instance }) {
  const { t } = useTranslation();
  const scope = useScope();
  const words = inWords(i.rejectReason);
  const flag = rejectedFlag(i.rejectReason);
  return (
    <div className="flex max-w-sm flex-col gap-1.5 text-xs">
      <p className="break-words text-destructive">{t("instances.rejected", { version: i.rejectedVersion, reason: words })}</p>
      {words !== i.rejectReason && <Raw>{i.rejectReason}</Raw>}
      {flag && (
        <Link to={scope.to(`flags/${encodeURIComponent(flag)}`)} className="w-fit text-brand-ink underline-offset-4 hover:underline">
          {t("rollout.openFlag", { key: flag })}
        </Link>
      )}
    </div>
  );
}

function InstanceDetail({ i, active }: { i: Instance; active: number }) {
  const { t } = useTranslation();
  const state = instanceState(i, active);
  return (
    <>
      <Facts
        align="end"
        items={[
          [t("instances.state"), <InstanceBadge state={state} />],
          [t("instances.service"), i.service || "—"],
          [t("instances.applied"), Number(i.appliedVersion) ? `v${i.appliedVersion}` : "—"],
          [t("instances.seen"), <When value={i.lastSeenAt ?? undefined} ago />],
        ]}
      />
      {state === "failing" && <Refusal i={i} />}
      {state === "behind" && <p className="text-xs text-pretty text-muted-foreground">{t("rollout.behindHint")}</p>}
    </>
  );
}

function Members({ instances, active, version }: { instances: Instance[]; active: number; version: number }) {
  const { t } = useTranslation();
  const scope = useScope();
  return (
    <>
      {instances.length === 0 && <p className="text-sm text-muted-foreground">{t("rollout.nobody")}</p>}
      <ul className="flex max-h-56 flex-col gap-2 overflow-y-auto text-sm">
        {instances.map((i) => (
          <li key={i.instanceId} className="flex flex-col gap-1">
            <span className="flex items-center justify-between gap-3">
              <span className="min-w-0 font-mono text-[13px] break-all">{i.instanceId}</span>
              <InstanceBadge state={instanceState(i, active)} />
            </span>
            {instanceState(i, active) === "failing" && <Refusal i={i} />}
          </li>
        ))}
      </ul>
      {version > 0 && (
        <Button size="sm" variant="outline" className="w-full justify-between" nativeButton={false} render={<Link to={scope.to(`releases/${version}`)} />}>
          {t("rollout.openRelease", { version })}
          <ArrowRight />
        </Button>
      )}
    </>
  );
}

function Services({ services, active }: { services: Map<string, Instance[]>; active: number }) {
  const { t } = useTranslation();
  return (
    <Table>
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          <TableHead className="pl-4 sm:pl-5">{t("instances.service")}</TableHead>
          <TableHead>{t("instances.applied")}</TableHead>
          <TableHead className="pr-4 text-right sm:pr-5">{t("instances.state")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {[...services].map(([name, is]) => (
          <TableRow key={name}>
            <TableCell className="pl-4 font-medium whitespace-normal sm:pl-5">{name || t("rollout.unnamed")}</TableCell>
            <TableCell className="tabular-nums">
              {[...new Set(is.map((i) => Number(i.appliedVersion)))]
                .sort((a, b) => b - a)
                .map((v) => (v ? `v${v}` : "—"))
                .join(", ")}
            </TableCell>
            <TableCell className="pr-4 text-right sm:pr-5">
              <InstanceBadge state={worst(is.map((i) => instanceState(i, active)))} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
