import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight, FileDiff } from "lucide-react";
import { useTranslation } from "react-i18next";
import { cn } from "cn";

import { Actor } from "@/components/actor";
import { ExperimentBadge, InstanceBadge } from "@/components/badges";
import { ErrorAlert } from "@/components/error-alert";
import { Facts } from "@/components/facts";
import { PageHeader } from "@/components/page-header";
import { Pass } from "@/components/pass";
import { Section } from "@/components/section";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { When } from "@/components/when";
import { useSession } from "@/context/session";
import type { Release } from "@/lib/api";
import { shortSHA } from "@/lib/format";
import { instanceState, instanceStates } from "@/lib/instances";
import { experimentsQuery, instancesQuery, releasesQuery, workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

const row = "group flex items-center gap-3 rounded-xl border p-3 outline-ring transition-colors hover:border-input hover:bg-muted/50 focus-visible:outline-2";

// Overview is where an environment stands: what is live, what waits in
// the draft, whether the backends run it, and what is being tested.
export function Overview() {
  const { t } = useTranslation();
  const scope = useScope();
  const { me } = useSession();
  const w = useQuery(workspaceQuery(scope));
  const releases = useQuery(releasesQuery(scope));
  const instances = useQuery(instancesQuery(scope));
  const experiments = useQuery(experimentsQuery(scope));
  const active = w.data?.active;
  const waiting = Object.keys(w.data?.changes ?? {}).length;
  const killed = Object.entries(w.data?.live.flags ?? {}).filter(([, f]) => f.killed).map(([k]) => k);
  const tally = { current: 0, behind: 0, failing: 0 };
  for (const i of instances.data ?? []) tally[instanceState(i, active?.version ?? 0)]++;
  const total = instances.data?.length ?? 0;
  const running = experiments.data?.filter((e) => e.state === "EXPERIMENT_STATE_RUNNING" || e.state === "EXPERIMENT_STATE_PAUSED") ?? [];
  return (
    <>
      <PageHeader
        title={t("nav.pages.overview")}
        description={t("overview.hello", { name: me.name || me.subject })}
        actions={
          waiting > 0 && (
            <Button nativeButton={false} render={<Link to={scope.to("draft")} />}>
              <FileDiff data-icon="inline-start" />
              {t("draft.review")}
            </Button>
          )
        }
      />
      <ErrorAlert error={w.error ?? instances.error ?? experiments.error} className="mb-4" />
      <ul className="mb-8 grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3">
        {(w.isPending || instances.isPending) && !w.error && !instances.error && Array.from({ length: 3 }, (_, i) => <Skeleton key={i} className="h-28 rounded-2xl" />)}
        {w.data && active && instances.data && (
          <>
            <Pass to={active.version ? scope.to(`releases/${active.version}`) : scope.to("releases")} stub={active.version ? `v${active.version}` : "—"} ink={active.version ? "blue" : "slate"} title={t("overview.active")} note={active.version ? active.comment || t("overview.flags", { count: Object.keys(w.data.live.flags).length }) : t("overview.nothingLive")} sub={active.publishedAt && <When value={active.publishedAt} ago />} />
            <Pass to={scope.to("draft")} stub={waiting} ink={waiting > 0 ? "amber" : "slate"} title={t("overview.unpublished")} note={waiting > 0 ? t("overview.waiting") : t("overview.clean")} />
            <Pass
              to={scope.to("instances")}
              stub={total ? `${tally.current}/${total}` : "—"}
              ink={!total ? "slate" : tally.failing > 0 ? "red" : tally.behind > 0 ? "amber" : "green"}
              title={t("overview.onActive")}
              note={!total ? t("overview.noInstances") : tally.current === total ? t("overview.allCurrent") : t("overview.notCurrent", { count: total - tally.current })}
            />
          </>
        )}
      </ul>
      <div className="grid grid-cols-1 gap-6 lg:grid-cols-12">
        <Section className="lg:col-span-7 lg:self-start" title={t("overview.recent")} action={<More to={scope.to("releases")}>{t("overview.allReleases")}</More>}>
          <ErrorAlert error={releases.error} />
          {releases.isPending ? (
            <Skeleton className="h-40 w-full" />
          ) : releases.data?.length ? (
            <ul className="flex flex-col gap-2">
              {releases.data.slice(0, 6).map((r) => (
                <ReleaseRow key={r.version} release={r} active={Number(r.version) === active?.version} />
              ))}
            </ul>
          ) : (
            !releases.error && <p className="text-sm text-muted-foreground">{t("releases.empty")}</p>
          )}
        </Section>
        <div className="flex min-w-0 flex-col gap-6 lg:col-span-5">
          {killed.length > 0 && (
            <Section title={t("overview.killed")} description={t("overview.killedHint")}>
              <ul className="flex flex-col gap-2">
                {killed.map((k) => (
                  <li key={k}>
                    <Link to={scope.to(`flags/${encodeURIComponent(k)}`)} className={row}>
                      <span className="min-w-0 flex-1 truncate font-mono text-[13px] font-medium">{k}</span>
                      <Badge variant="destructive">{t("flags.killed")}</Badge>
                    </Link>
                  </li>
                ))}
              </ul>
            </Section>
          )}
          <Section title={t("overview.running")} action={<More to={scope.to("experiments")}>{t("overview.allExperiments")}</More>}>
            {experiments.isPending ? (
              <Skeleton className="h-16 w-full" />
            ) : running.length === 0 ? (
              <p className="text-sm text-muted-foreground">{t("overview.noneRunning")}</p>
            ) : (
              <ul className="flex flex-col gap-2">
                {running.map((e) => (
                  <li key={e.id}>
                    <Link to={scope.to(`experiments/${encodeURIComponent(e.id)}`)} className={row}>
                      <span className="flex min-w-0 flex-1 flex-col">
                        <span className="truncate font-medium">{e.name}</span>
                        <span className="truncate font-mono text-xs text-muted-foreground">{e.flagKey}</span>
                      </span>
                      <ExperimentBadge state={e.state} />
                    </Link>
                  </li>
                ))}
              </ul>
            )}
          </Section>
          <Section title={t("nav.pages.instances")} action={<More to={scope.to("instances")}>{t("overview.allInstances")}</More>}>
            <Facts items={instanceStates.map((s) => ({ key: s, label: <InstanceBadge state={s} />, value: <span className={cn("tabular-nums", tally[s] ? "font-medium" : "text-muted-foreground")}>{tally[s]}</span> }))} />
          </Section>
        </div>
      </div>
    </>
  );
}

function More({ to, children }: { to: string; children: string }) {
  return (
    <Button variant="ghost" size="sm" className="max-sm:-ml-3 max-sm:self-start" nativeButton={false} render={<Link to={to as "/"} />}>
      {children}
      <ArrowRight />
    </Button>
  );
}

function ReleaseRow({ release: r, active }: { release: Release; active: boolean }) {
  const { t } = useTranslation();
  const scope = useScope();
  return (
    <li>
      <Link to={scope.to(`releases/${r.version}`)} className={row}>
        <span className="grid h-9 min-w-9 shrink-0 place-items-center rounded-lg bg-muted px-2 text-sm font-semibold text-muted-foreground tabular-nums">v{r.version}</span>
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate font-medium">{r.comment || t("overview.noComment")}</span>
          <span className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
            <Actor id={r.publishedBy} />
            <When value={r.publishedAt ?? undefined} ago />
            <code className="font-mono max-sm:hidden">{shortSHA(r.sha256)}</code>
          </span>
        </span>
        {active && <Badge variant="success">{t("releases.active")}</Badge>}
        <ArrowRight className="size-4 text-muted-foreground transition-transform group-hover:translate-x-0.5" aria-hidden="true" />
      </Link>
    </li>
  );
}
