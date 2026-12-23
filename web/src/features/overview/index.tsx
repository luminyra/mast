import { ErrorAlert } from "@luminyra/console/error-alert";
import { FlowEmpty } from "@luminyra/console/flow-empty";
import { moreLink, overviewColumns, Todo, Todos } from "@luminyra/console/overview";
import { Figure, Figures, List, ListItem, Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight, FileDiff, Flag, FlaskConical, OctagonX, Rocket, Server } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Actor } from "@/components/actor";
import { ExperimentBadge } from "@/components/badges";
import { PageHeader } from "@/components/page-header";
import { Glance } from "@/features/experiments/glance";
import { RolloutFlow } from "@/features/instances/flow";
import { instanceState } from "@/lib/instances";
import { newName } from "@/lib/names";
import { experimentsQuery, instancesQuery, releasesQuery, workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";
import { useSession } from "@/context/session";

// How many releases the overview shows; the rest are in the list.
const shown = 5;

// Overview is where an environment stands: its figures, what waits for
// somebody, how far the live release has come among the backends, the latest
// releases, and beside them what the running experiments say so far.
export function Overview() {
  const { t } = useTranslation();
  const scope = useScope();
  const { can } = useSession();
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
  const late = (["failing", "behind"] as const).filter((s) => tally[s] > 0);
  const running = experiments.data?.filter((e) => e.state === "EXPERIMENT_STATE_RUNNING" || e.state === "EXPERIMENT_STATE_PAUSED") ?? [];
  const fresh = w.isSuccess && active?.version === 0 && flags.length === 0 && changes === 0;
  return (
    <>
      <PageHeader title={t("nav.pages.overview")} description={t("overview.description")} actions={changes > 0 && <Button nativeButton={false} render={<Link to={scope.to("draft")} />}><FileDiff />{t("draft.review")}</Button>} />
      <Figures className="mb-5">
        <Figure icon={Rocket} label={t("overview.active")} loading={w.isPending} value={active?.version ? `v${active.version}` : "—"} sub={active && (active.publishedAt ? <When value={active.publishedAt} ago /> : t("overview.neverPublished"))} />
        <Figure icon={Flag} label={t("overview.liveFlags")} loading={w.isPending} value={w.data ? flags.length : "—"} sub={w.data && (killed.length ? t("overview.killedCount", { count: killed.length }) : t("overview.noneKilled"))} />
        <Figure icon={Server} label={t("overview.onActive")} loading={instances.isPending || w.isPending} value={total ? `${tally.current}/${total}` : "—"} tone={tally.failing ? "alert" : undefined} sub={instances.data && active && (!total ? t("overview.noInstances") : late.length ? late.map((s) => t(`overview.lateShort.${s}`, { count: tally[s] })).join(t("overview.join")) : t("overview.allUpdated"))} />
        <Figure icon={FileDiff} label={t("overview.unpublished")} loading={w.isPending} value={w.data ? changes : "—"} sub={w.data && (changes ? t("overview.waiting") : t("overview.draftClean"))} />
      </Figures>
      <div className={overviewColumns}>
        <div>
          <Todos title={t("overview.todo")} count={late.length + killed.length + Number(changes > 0)} done={t(active?.version === 0 ? "overview.nothingLive" : "overview.todoNone")} loading={w.isPending || instances.isPending} error={w.error ?? instances.error}>
            {late.map((s) => (
              <Todo key={s} icon={<Server />} tone={s === "failing" ? "bad" : "warn"} title={t(`overview.late.${s}`, { count: tally[s] })} action={<Link to={scope.to("instances")} className={moreLink}>{t("overview.whichInstances")}</Link>}>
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
          <Section flush title={active?.version ? t("rollout.title", { version: active.version }) : t("rollout.titleNone")} description={t("overview.instancesHint")} action={<Link to={scope.to("instances")} className={moreLink}>{t("overview.allInstances")}</Link>}>
            {(instances.isPending || w.isPending) && <Skeleton className="m-4 h-40 sm:m-5" />}
            {(instances.error ?? w.error) && <ErrorAlert error={instances.error ?? w.error} className="m-4 w-auto sm:m-5" />}
            {active && total > 0 && <RolloutFlow instances={instances.data!} active={active.version} />}
            {active && instances.isSuccess && total === 0 && (
              <FlowEmpty
                columns={[
                  { title: t("instances.service"), kind: "cluster" },
                  { title: t("instances.applied"), kind: "result" },
                ]}
                action={
                  fresh && can("editor") ? (
                    <Button nativeButton={false} render={<Link to={scope.to(`flags/${newName}`)} />}>
                      {t("flags.first")}
                      <ArrowRight />
                    </Button>
                  ) : (
                    <Button variant="outline" nativeButton={false} render={<Link to={scope.to("settings")} />}>
                      {t("rollout.connect")}
                      <ArrowRight />
                    </Button>
                  )
                }
              >
                {t("rollout.empty")}
              </FlowEmpty>
            )}
          </Section>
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
          <Section flush title={t("overview.running")} action={<Link to={scope.to("experiments")} className={moreLink}>{t("overview.allExperiments")}</Link>}>
            <ErrorAlert error={experiments.error} className="m-4 w-auto" />
            {!experiments.error && (
              <List loading={experiments.isPending} empty={experiments.isSuccess && running.length === 0 && <><FlaskConical aria-hidden="true" />{t("overview.noneRunning")}</>}>
                {running.map((e) => (
                  <ListItem key={e.id} className="flex-col items-stretch gap-2.5 py-3.5">
                    <span className="flex items-start justify-between gap-3">
                      <span className="flex min-w-0 flex-col leading-snug">
                        <Link to={scope.to(`experiments/${encodeURIComponent(e.id)}`)} title={e.name} className="text-link truncate font-medium">{e.name}</Link>
                        <span className="truncate text-xs text-muted-foreground">{e.primaryMetric?.name}</span>
                      </span>
                      <ExperimentBadge state={e.state} />
                    </span>
                    <Glance e={e} />
                  </ListItem>
                ))}
              </List>
            )}
            {running.length > 0 && <p className="border-t px-4 py-2.5 text-xs text-pretty text-muted-foreground sm:px-5">{t("glance.legend")}</p>}
          </Section>
        </div>
      </div>
    </>
  );
}
