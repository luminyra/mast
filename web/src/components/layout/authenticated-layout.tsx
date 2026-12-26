import { useHost, useHostApp } from "@luminyra/console/embed";
import { NotFound } from "@luminyra/console/not-found";
import { Shell } from "@luminyra/console/shell";
import { useQuery } from "@tanstack/react-query";
import { Outlet, useLocation, useNavigate } from "@tanstack/react-router";
import { lazy, useEffect, useMemo } from "react";

import { AppNotices } from "@/components/app-notices";
import { AppSidebar, usePlace } from "@/components/layout/app-sidebar";
import { pageOf } from "@/components/layout/nav";
import { NavUser } from "@/components/layout/nav-user";
import { PageCrumbs } from "@/components/layout/page-crumbs";
import { SessionContext, useSession } from "@/context/session";
import type { Role } from "@/lib/api";
import { appQuery, settingsQuery, workspaceQuery } from "@/lib/queries";
import { rememberScope, useScope } from "@/lib/scope";

// The command menu is its own chunk, loaded the first time it opens.
const CommandMenu = lazy(() => import("@/components/layout/command-menu"));

// AuthenticatedLayout is the signed-in console, about one app and
// environment. In a unified console the app is the one picked there; one that
// mast does not serve has no pages, which / says. While none is picked the page
// is that of its address: ward may not know the app, which then cannot be.
export function AuthenticatedLayout() {
  const { app, env } = useScope();
  const envs = useQuery(settingsQuery(app)).data?.envs;
  const session = useSession();
  const navigate = useNavigate();
  const place = usePlace();
  const everyApp = useHost()?.app === "";
  const agreed = useHostApp(app, (next) => void navigate({ to: session.apps().includes(next) ? place(next, env) : "/", replace: true }), true);
  const mast = useQuery(appQuery(app)).data;
  // Of an app whose events alone are taken, nobody changes anything.
  const page = pageOf(useLocation({ select: (l) => l.pathname }));
  // Nor does anybody edit flags while the latest release or the draft cannot be
  // read. Such a draft can be discarded, on its page.
  const w = useQuery(workspaceQuery({ app, env })).data;
  const top = page.split("/")[0];
  const unreadable = (!!w?.unreadable && ["flags", "draft"].includes(top)) || (!!w?.badDraft && top === "flags");
  const here = useMemo(
    () => ({ ...session, can: (role: Role) => session.can(role) && (role === "viewer" || !mast?.eventsOnly) && (role !== "editor" || !unreadable) }),
    [session, mast?.eventsOnly, unreadable],
  );
  const unknown = !!envs && !envs.includes(env);
  useEffect(() => {
    if (envs?.includes(env)) rememberScope({ app, env });
  }, [app, env, envs]);
  const shown = (agreed || everyApp) && !unknown;
  const notices = shown && mast && !["apps", "settings", "audit"].includes(top) && <SessionContext value={here}><AppNotices app={mast} /></SessionContext>;
  return (
    <Shell sidebar={<AppSidebar />} menu={CommandMenu} user={<NavUser />} notices={notices}>
      {!agreed && !everyApp ? null : unknown ? (
        <NotFound />
      ) : (
        <>
          <PageCrumbs />
          <SessionContext value={here}>
            <Outlet />
          </SessionContext>
        </>
      )}
    </Shell>
  );
}
