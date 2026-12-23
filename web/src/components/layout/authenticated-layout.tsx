import { useQuery } from "@tanstack/react-query";
import { Outlet, useLocation } from "@tanstack/react-router";
import { useEffect } from "react";

import { AppSidebar } from "@/components/layout/app-sidebar";
import { Crumbs, TopBar } from "@/components/layout/top-bar";
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar";
import { NotFound } from "@/features/errors/not-found";
import { settingsQuery } from "@/lib/queries";
import { rememberScope, useScope } from "@/lib/scope";

// The sidebar remembers whether it is open in a cookie, as shadcn's does.
function sidebarOpen(): boolean {
  return !document.cookie.split("; ").includes("sidebar_state=false");
}

// AuthenticatedLayout is the shell of a signed-in console: the sidebar,
// and on a sheet torn off it the top bar and the page, whose blocks rise in
// turn as the route changes (.page-enter in styles.css).
export function AuthenticatedLayout() {
  const pathname = useLocation({ select: (l) => l.pathname });
  const { app, env } = useScope();
  const envs = useQuery(settingsQuery(app)).data?.envs;
  const unknown = !!envs && !envs.includes(env);
  useEffect(() => {
    if (envs?.includes(env)) rememberScope({ app, env });
  }, [app, env, envs]);
  return (
    <SidebarProvider defaultOpen={sidebarOpen()}>
      <AppSidebar />
      <SidebarInset className="min-w-0 bg-sidebar">
        <div className="flex flex-1 flex-col bg-background md:torn">
          <TopBar />
          <main key={pathname} className="page-enter mx-auto w-full max-w-[82rem] flex-1 p-4 pb-20 sm:p-6 lg:px-12 lg:pt-6">
            {unknown ? (
              <NotFound />
            ) : (
              <>
                <Crumbs />
                <Outlet />
              </>
            )}
          </main>
        </div>
      </SidebarInset>
    </SidebarProvider>
  );
}
