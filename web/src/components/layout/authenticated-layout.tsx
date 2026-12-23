import { NotFound } from "@luminyra/console/not-found";
import { Shell } from "@luminyra/console/shell";
import { useQuery } from "@tanstack/react-query";
import { Outlet } from "@tanstack/react-router";
import { lazy, useEffect } from "react";

import { AppSidebar } from "@/components/layout/app-sidebar";
import { NavUser } from "@/components/layout/nav-user";
import { PageCrumbs } from "@/components/layout/page-crumbs";
import { settingsQuery } from "@/lib/queries";
import { rememberScope, useScope } from "@/lib/scope";

// The command menu is its own chunk, loaded the first time it opens.
const CommandMenu = lazy(() => import("@/components/layout/command-menu"));

// AuthenticatedLayout is the signed-in console, about one app and
// environment.
export function AuthenticatedLayout() {
  const { app, env } = useScope();
  const envs = useQuery(settingsQuery(app)).data?.envs;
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
          <Outlet />
        </>
      )}
    </Shell>
  );
}
