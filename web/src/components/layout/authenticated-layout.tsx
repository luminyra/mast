import { NotFound } from "@luminyra/console/not-found";
import { Shell } from "@luminyra/console/shell";
import { useQuery } from "@tanstack/react-query";
import { Outlet, useLocation } from "@tanstack/react-router";
import { lazy, useEffect, useMemo } from "react";

import { AppNotices } from "@/components/app-notices";
import { AppSidebar } from "@/components/layout/app-sidebar";
import { pageOf } from "@/components/layout/nav";
import { NavUser } from "@/components/layout/nav-user";
import { PageCrumbs } from "@/components/layout/page-crumbs";
import { SessionContext, useSession } from "@/context/session";
import type { Role } from "@/lib/api";
import { appQuery, settingsQuery } from "@/lib/queries";
import { rememberScope, useScope } from "@/lib/scope";

// The command menu is its own chunk, loaded the first time it opens.
const CommandMenu = lazy(() => import("@/components/layout/command-menu"));

// AuthenticatedLayout is the signed-in console, about one app and
// environment.
export function AuthenticatedLayout() {
  const { app, env } = useScope();
  const envs = useQuery(settingsQuery(app)).data?.envs;
  const session = useSession();
  const mast = useQuery(appQuery(app)).data;
  // Of an app whose events alone are taken, nobody changes anything.
  const here = useMemo(() => ({ ...session, can: (role: Role) => session.can(role) && (role === "viewer" || !mast?.eventsOnly) }), [session, mast?.eventsOnly]);
  const page = pageOf(useLocation({ select: (l) => l.pathname }));
  const unknown = !!envs && !envs.includes(env);
  useEffect(() => {
    if (envs?.includes(env)) rememberScope({ app, env });
  }, [app, env, envs]);
  return (
    <Shell sidebar={<AppSidebar />} menu={CommandMenu} user={<NavUser />}>
      {unknown ? (
        <NotFound />
      ) : (
        <>
          <PageCrumbs />
          {mast && !["apps", "settings", "audit"].includes(page.split("/")[0]) && <AppNotices app={mast} />}
          <SessionContext value={here}>
            <Outlet />
          </SessionContext>
        </>
      )}
    </Shell>
  );
}
