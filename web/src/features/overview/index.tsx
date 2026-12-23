import { DocumentTitle } from "@luminyra/console/console";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { ArrowRight, FileDiff } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { Actor } from "@/components/actor";
import { ExperimentBadge, InstanceBadge } from "@/components/badges";
import { EnvBadge } from "@/components/page-header";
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
      <DocumentTitle>{`${t("nav.pages.overview")} · ${scope.app}`}</DocumentTitle>
      <section className="ticket mb-6 grid overflow-hidden rounded-3xl bg-ticket [--art:17rem] [--notch:12px] [--stub:calc(100%-var(--art))] max-lg:mask-none lg:grid-cols-[1fr_var(--art)] xl:[--art:24rem]">
        <div className="flex min-w-0 flex-col p-5 sm:p-8 xl:p-10">
          <div className="flex flex-wrap items-start justify-between gap-4">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <h1 className="text-title">{t("nav.pages.overview")}</h1>
                <EnvBadge />
              </div>
              <p className="mt-1 max-w-xl text-pretty text-muted-foreground">{t("overview.hello", { name: me.name || me.subject })}</p>
            </div>
            {waiting > 0 && (
              <Button nativeButton={false} render={<Link to={scope.to("draft")} />}>
                <FileDiff data-icon="inline-start" />
                {t("draft.review")}
              </Button>
            )}
          </div>
          <ul className="mt-8 grid flex-1 content-end gap-x-8 sm:grid-cols-3">
            <Stand
              to={active?.version ? scope.to(`releases/${active.version}`) : scope.to("releases")}
              value={active?.version ? `v${active.version}` : "—"}
              loading={w.isPending}
              title={t("overview.active")}
              note={!active ? "" : active.version ? active.comment || t("overview.flags", { count: Object.keys(w.data?.live.flags ?? {}).length }) : t("overview.nothingLive")}
              sub={active?.publishedAt && <When value={active.publishedAt} ago />}
            />
            <Stand to={scope.to("draft")} value={w.data ? waiting : "—"} tone={waiting > 0 ? "text-warning" : undefined} loading={w.isPending} title={t("overview.unpublished")} note={!w.data ? "" : waiting > 0 ? t("overview.waiting") : t("overview.clean")} />
            <Stand
              to={scope.to("instances")}
              value={total && active ? `${tally.current}/${total}` : "—"}
              tone={!total || !active ? undefined : tally.failing > 0 ? "text-destructive" : tally.behind > 0 ? "text-warning" : "text-success"}
              loading={w.isPending || instances.isPending}
              title={t("overview.onActive")}
              note={!instances.data || !active ? "" : !total ? t("overview.noInstances") : tally.current === total ? t("overview.allCurrent") : t("overview.notCurrent", { count: total - tally.current })}
            />
          </ul>
        </div>
        <div className="drawing hidden items-center border-l-2 border-dashed border-background lg:grid">
          <img src={`${import.meta.env.BASE_URL}cover.webp`} alt="" width={640} height={480} className="w-full" />
        </div>
      </section>
      <ErrorAlert error={w.error ?? instances.error ?? experiments.error} className="mb-4" />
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
            <Facts align="end" items={instanceStates.map((s) => [<InstanceBadge state={s} />, <span className={cn("tabular-nums", tally[s] ? "font-medium" : "text-muted-foreground")}>{tally[s]}</span>])} />
          </Section>
        </div>
      </div>
    </>
  );
}

// Stand is one thing to know at a glance: its figure, what it means, and
// the page that has more behind it.
function Stand({ to, value, tone, loading, title, note, sub }: { to: string; value: ReactNode; tone?: string; loading: boolean; title: string; note: string; sub?: ReactNode }) {
  return (
    <li className="min-w-0 border-t border-ticket-line pt-3 pb-4">
      <Link to={to as "/"} className="group flex flex-col gap-0.5 rounded-md outline-ring focus-visible:outline-2 focus-visible:outline-offset-4">
        <span className="flex items-center gap-1 text-sm text-muted-foreground transition-colors group-hover:text-foreground">
          <span className="truncate">{title}</span>
          <ArrowRight className="size-3.5 shrink-0 transition-transform group-hover:translate-x-0.5" aria-hidden="true" />
        </span>
        {loading ? (
          <Skeleton className="mt-1 h-9 w-20 bg-ticket-line/60" />
        ) : (
          <>
            <span className={cn("mt-1 truncate text-[1.75rem] leading-9 font-bold font-stretch-semi-condensed tabular-nums", tone)}>{value}</span>
            <span className="line-clamp-2 text-sm text-pretty text-muted-foreground">{note}</span>
            {sub && <span className="text-xs text-muted-foreground">{sub}</span>}
          </>
        )}
      </Link>
    </li>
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
