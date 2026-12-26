import { NotFound } from "@luminyra/console/not-found";
import { type RouterPlace, useHost } from "@luminyra/console/embed";
import { record, scrolls, withRecords } from "@luminyra/console/records";
import type { QueryClient } from "@tanstack/react-query";
import { type AnyRouter, createRootRouteWithContext, createRoute, createRouter, lazyRouteComponent, redirect } from "@tanstack/react-router";
import { z } from "zod";

import { AuthenticatedLayout } from "@/components/layout/authenticated-layout";
import type { Session } from "@/context/session";
import { Start } from "@/features/embed/start";
import { NoApps } from "@/features/errors/no-apps";
import { lastScope } from "@/lib/scope";

interface RouterContext {
  session: Session;
  queryClient: QueryClient;
  // embedded says that the console stands in another page, which picks the app.
  embedded?: boolean;
}

// Routes live in the URL's hash, so any static host serves one file for
// every page, and ward's redirect back to the console's address keeps its
// query to itself. Every page is about one app and environment, which its
// address names. Each page is its own chunk, loaded when first opened.

const rootRoute = createRootRouteWithContext<RouterContext>()({ notFoundComponent: NotFound });

// Home is where an address without an app leads.
function Home() {
  return useHost() ? <Start /> : <NoApps />;
}

const homeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/",
  beforeLoad: ({ context }) => {
    if (context.embedded) return;
    const scope = lastScope(context.session.apps());
    if (scope) throw redirect({ to: "/$app/$env", params: scope, replace: true });
  },
  component: Home,
});

const scopeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/$app/$env",
  beforeLoad: ({ context, params }) => {
    // The links on the first page of a unified console have no session: they
    // load pages ahead, and show none.
    if (context.session && !context.session.apps().includes(params.app)) throw redirect({ to: "/", replace: true });
  },
  component: AuthenticatedLayout,
  notFoundComponent: NotFound,
});

const page = <T extends string>(path: T, component: Parameters<typeof createRoute>[0]["component"]) => createRoute({ getParentRoute: () => scopeRoute, path, component });

const eventsRoute = createRoute({
  getParentRoute: () => scopeRoute,
  path: "/events",
  validateSearch: z.object({ name: z.string().optional().catch(undefined), subject: z.string().optional().catch(undefined) }),
  component: lazyRouteComponent(() => import("@/features/events"), "Events"),
});

const evaluateRoute = createRoute({
  getParentRoute: () => scopeRoute,
  path: "/evaluate",
  validateSearch: z.object({ flag: z.string().optional().catch(undefined) }),
  component: lazyRouteComponent(() => import("@/features/evaluate"), "Evaluate"),
});

const experimentsRoute = createRoute({
  getParentRoute: () => scopeRoute,
  path: "/experiments",
  validateSearch: z.object({ flag: z.string().optional().catch(undefined) }),
  component: withRecords(lazyRouteComponent(() => import("@/features/experiments"), "Experiments")),
});

const flagsRoute = page("/flags", withRecords(lazyRouteComponent(() => import("@/features/flags"), "Flags")));

const releasesRoute = page("/releases", withRecords(lazyRouteComponent(() => import("@/features/releases"), "Releases")));

const appsRoute = page("/apps", withRecords(lazyRouteComponent(() => import("@/features/apps"), "Apps")));

const routeTree = rootRoute.addChildren([
  homeRoute,
  scopeRoute.addChildren([
    page("/", lazyRouteComponent(() => import("@/features/overview"), "Overview")),
    flagsRoute.addChildren([createRoute({ getParentRoute: () => flagsRoute, path: "$key", ...record(lazyRouteComponent(() => import("@/features/flags/flag-page"), "FlagPage")) })]),
    page("/draft", lazyRouteComponent(() => import("@/features/draft"), "DraftPage")),
    releasesRoute.addChildren([createRoute({ getParentRoute: () => releasesRoute, path: "$version", ...record(lazyRouteComponent(() => import("@/features/releases/release-detail"), "ReleaseDetail")) })]),
    evaluateRoute,
    experimentsRoute.addChildren([createRoute({ getParentRoute: () => experimentsRoute, path: "$id", ...record(lazyRouteComponent(() => import("@/features/experiments/experiment-page"), "ExperimentPage")) })]),
    eventsRoute,
    page("/schemas", lazyRouteComponent(() => import("@/features/schemas"), "Schemas")),
    page("/rejected", lazyRouteComponent(() => import("@/features/rejected"), "Rejected")),
    page("/instances", lazyRouteComponent(() => import("@/features/instances"), "Instances")),
    page("/audit", lazyRouteComponent(() => import("@/features/audit"), "Audit")),
    appsRoute.addChildren([createRoute({ getParentRoute: () => appsRoute, path: "$id", ...record(lazyRouteComponent(() => import("@/features/audit"), "DeletedAudit")) })]),
    page("/settings", lazyRouteComponent(() => import("@/features/settings"), "SettingsPage")),
  ]),
]);

// makeRouter makes the router of these pages, for a history and the part of the
// address before them.
export const makeRouter = (at: RouterPlace) => {
  const router = createRouter({
    routeTree,
    ...at,
    // Whoever renders the router passes the session and query client.
    context: { session: undefined!, queryClient: undefined! },
    defaultPreload: "intent",
    scrollRestoration: scrolls((): AnyRouter => router),
  });
  return router;
};

export type Router = ReturnType<typeof makeRouter>;

declare module "@tanstack/react-router" {
  interface Register {
    router: Router;
  }
}
