import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { Count, Counts, moreLink, overviewColumns, Picture, Todo, Todos } from "@luminyra/console/overview";
import { List, ListItem, Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { FileDiff, OctagonX, Server } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Actor } from "@/components/actor";
import { ExperimentBadge, InstanceBadge } from "@/components/badges";
import { PageHeader } from "@/components/page-header";
import { instanceState, instanceStates } from "@/lib/instances";
import { experimentsQuery, instancesQuery, releasesQuery, workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// How many releases the overview shows; the rest are in the list.
const shown = 6;

// Overview is where an environment stands: its figures in a line, what waits
// for somebody, the latest releases, and beside them what is being tested and
// whether the backends run what is live.
export function Overview() {
  const { t } = useTranslation();
  const scope = useScope();
  const w = useQuery(workspaceQuery(scope));
  const releases = useQuery(releasesQuery(scope));
  const instances = useQuery(instancesQuery(scope));
  const experiments = useQuery(experimentsQuery(scope));
  const active = w.data?.active;
  const changes = Object.keys(w.data?.changes ?? {}).length;
  const flags = Object.entries(w.data?.live.flags ?? {});
  const killed = flags.filter(([, f]) => f.killed).map(([k]) => k);
  const tally = { current: 0, behind: 0, failing: 0 };
  if (active) for (const i of instances.data ?? []) tally[instanceState(i, active.version)]++;
  const total = instances.data?.length ?? 0;
  const known = !!active && instances.isSuccess;
  const late = (["failing", "behind"] as const).filter((s) => tally[s] > 0);
  const running = experiments.data?.filter((e) => e.state === "EXPERIMENT_STATE_RUNNING" || e.state === "EXPERIMENT_STATE_PAUSED") ?? [];
  return (
    <>
      <PageHeader
        title={t("nav.pages.overview")}
        description={
          <Counts>
            {active && <Count label={t("overview.active")} note={active.publishedAt && <When value={active.publishedAt} ago />}>{active.version ? `v${active.version}` : "—"}</Count>}
            {active && <Count label={t("nav.pages.flags")}>{flags.length}</Count>}
            {active && <Count label={t("overview.unpublished")} tone={changes > 0 ? "warn" : undefined}>{changes}</Count>}
            {known && <Count label={t("overview.onActive")} tone={tally.failing > 0 ? "bad" : tally.behind > 0 ? "warn" : undefined}>{total ? `${tally.current}/${total}` : "—"}</Count>}
          </Counts>
        }
        actions={changes > 0 && <Button nativeButton={false} render={<Link to={scope.to("draft")} />}><FileDiff />{t("draft.review")}</Button>}
      />
      <div className={overviewColumns}>
        <div>
          <Todos title={t("overview.todo")} count={late.length + killed.length + Number(changes > 0)} done={t(active?.version === 0 ? "overview.nothingLive" : "overview.todoNone")} loading={w.isPending || instances.isPending} error={w.error ?? instances.error}>
            {late.map((s) => (
              <Todo key={s} icon={<Server />} tone={s === "failing" ? "bad" : "warn"} title={t(`overview.late.${s}`, { count: tally[s] })} action={<Link to={scope.to("instances")} className={moreLink}>{t("overview.allInstances")}</Link>}>
                {t(`overview.lateHint.${s}`)}
              </Todo>
            ))}
            {killed.map((k) => (
              <Todo key={k} icon={<OctagonX />} tone="bad" title={<span className="font-mono text-[13px]">{k}</span>} action={<Link to={scope.to(`flags/${encodeURIComponent(k)}`)} className={moreLink}>{t("overview.openFlag")}</Link>}>
                {t("overview.killedHint")}
              </Todo>
            ))}
            {changes > 0 && (
              <Todo icon={<FileDiff />} title={t("overview.draftChanges", { count: changes })} action={<Link to={scope.to("draft")} className={moreLink}>{t("draft.review")}</Link>}>
                {t("overview.waiting")}
              </Todo>
            )}
          </Todos>
          <Section flush title={t("overview.recent")} action={<Link to={scope.to("releases")} className={moreLink}>{t("overview.allReleases")}</Link>}>
            <ErrorAlert error={releases.error} className="m-4 w-auto sm:m-5" />
            {!releases.error && (
              <List loading={releases.isPending} empty={releases.data?.length === 0 && t("releases.empty")}>
                {releases.data?.slice(0, shown).map((r) => (
                  <ListItem key={r.version} className="min-h-15 gap-4">
                    <span className="w-9 shrink-0 font-medium text-muted-foreground tabular-nums">v{r.version}</span>
                    <span className="flex min-w-0 flex-1 flex-col leading-snug">
                      <Link to={scope.to(`releases/${r.version}`)} title={r.comment} className="text-link truncate font-medium">{r.comment || t("overview.noComment")}</Link>
                      <span className="truncate text-xs text-muted-foreground"><Actor id={r.publishedBy} /></span>
                    </span>
                    {Number(r.version) === active?.version && <Badge variant="success">{t("releases.active")}</Badge>}
                    <span className="shrink-0 text-muted-foreground"><When value={r.publishedAt ?? undefined} ago /></span>
                  </ListItem>
                ))}
              </List>
            )}
          </Section>
        </div>
        <div>
          <Section title={t("nav.pages.instances")} action={<Link to={scope.to("instances")} className={moreLink}>{t("overview.allInstances")}</Link>}>
            <div className="flex items-center gap-4">
              <Picture />
              <p className="text-xs text-pretty text-muted-foreground">{t("overview.instancesHint")}</p>
            </div>
            <Facts align="end" items={instanceStates.map((s) => [<InstanceBadge state={s} />, <span className={cn("tabular-nums", tally[s] ? "font-medium" : "text-muted-foreground")}>{known ? tally[s] : "—"}</span>])} />
          </Section>
          <Section flush title={t("overview.running")} action={<Link to={scope.to("experiments")} className={moreLink}>{t("overview.allExperiments")}</Link>}>
            <ErrorAlert error={experiments.error} className="m-4 w-auto" />
            {!experiments.error && (
              <List loading={experiments.isPending} empty={experiments.isSuccess && running.length === 0 && t("overview.noneRunning")}>
                {running.map((e) => (
                  <ListItem key={e.id} className="min-h-15">
                    <span className="flex min-w-0 flex-col leading-snug">
                      <Link to={scope.to(`experiments/${encodeURIComponent(e.id)}`)} title={e.name} className="text-link truncate font-medium">{e.name}</Link>
                      <span className="truncate font-mono text-xs text-muted-foreground">{e.flagKey}</span>
                    </span>
                    <ExperimentBadge state={e.state} />
                  </ListItem>
                ))}
              </List>
            )}
          </Section>
        </div>
      </div>
    </>
  );
}
