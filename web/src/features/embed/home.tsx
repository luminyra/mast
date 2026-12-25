import { AppMark } from "@luminyra/console/app-mark";
import { HomeBody, Unserved, useHost } from "@luminyra/console/embed";
import { moreLink } from "@luminyra/console/overview";
import { ListItem } from "@luminyra/console/section";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { standing, Waiting, waiting } from "@/features/overview/waiting";
import { useApps } from "@/lib/apps";
import { experimentsQuery, instancesQuery, workspaceQuery } from "@/lib/queries";
import { scopePath } from "@/lib/scope";

// The card is about the environment that customers see.
const env = "prod";
// How many apps the card lists; the unified console has the menu of them all.
const shown = 4;

// Home is mast on the first page of a unified console: where production of the
// picked app stands, and what waits for somebody there. At every app it lists
// the apps, as asking after each would be a burst of requests.
export function Home() {
  const { me } = useSession();
  const picked = useHost()?.app;
  if (picked && !me.apps.includes(picked)) return <Unserved />;
  const app = picked || (me.apps.length === 1 ? me.apps[0] : "");
  return app ? <OfApp app={app} /> : <Apps />;
}

function OfApp({ app }: { app: string }) {
  const { t } = useTranslation();
  const scope = { app, env };
  const slow = { refetchInterval: 60_000 };
  const w = useQuery({ ...workspaceQuery(scope), ...slow });
  const instances = useQuery({ ...instancesQuery(scope), ...slow });
  const experiments = useQuery(experimentsQuery(scope));
  const stand = standing(w.data, instances.data);
  const { flags, tally } = stand;
  const total = instances.data?.length ?? 0;
  const running = experiments.data?.filter((e) => e.state === "EXPERIMENT_STATE_RUNNING").length;
  const missing = !w.data || !instances.data;
  const error = missing ? (w.error ?? instances.error) : null;
  return (
    <HomeBody
      loading={!error && (missing || experiments.isPending)}
      error={error}
      figures={[
        { label: `${t("overview.liveFlags")} · ${env}`, value: flags },
        { label: t("embedded.running"), value: running ?? "—" },
        { label: t("overview.onActive"), value: total ? `${tally.current}/${total}` : "—", tone: tally.failing ? "bad" : tally.behind ? "warn" : undefined },
      ]}
      count={waiting(stand, true)}
      done={t(w.data?.active.version === 0 ? "overview.nothingLive" : "overview.todoNone")}
    >
      <Waiting scope={scope} standing={stand} brief />
    </HomeBody>
  );
}

function Apps() {
  const { t } = useTranslation();
  const { me } = useSession();
  const describe = useApps();
  const rest = me.apps.length - shown;
  return (
    <HomeBody figures={[{ label: t("embedded.apps"), value: me.apps.length }]} count={me.apps.length} done={t("noApps.title")}>
      {me.apps.slice(0, shown).map((a) => (
        <ListItem key={a}>
          <AppMark {...describe(a)} size="sm" beside />
          <span className="min-w-0 flex-1 truncate font-medium">{describe(a).name}</span>
          <Link to={scopePath({ app: a, env }) as "/"} aria-label={t("embedded.openApp", { name: describe(a).name })} className={moreLink}>{t("embed.open")}</Link>
        </ListItem>
      ))}
      {rest > 0 && <ListItem className="text-muted-foreground">{t("embedded.more", { count: rest })}</ListItem>}
    </HomeBody>
  );
}
