import { useParams } from "@tanstack/react-router";
import { useMemo } from "react";

import type { Scope } from "@/lib/api";

const storageKey = "mast.scope";

// lastScope is the app and environment opened last in this browser, or
// the production of the first app.
export function lastScope(apps: string[]): Scope | null {
  try {
    const s = JSON.parse(localStorage.getItem(storageKey) ?? "null") as Partial<Scope> | null;
    if (s?.app && s.env && apps.includes(s.app)) return { app: s.app, env: s.env };
  } catch {
    // An unreadable note is no note.
  }
  return apps.length > 0 ? { app: apps[0], env: "prod" } : null;
}

export const rememberScope = (s: Scope) => localStorage.setItem(storageKey, JSON.stringify(s));

// scopePath is the address of a page of an app and environment.
export const scopePath = ({ app, env }: Scope, page = "") => `/${encodeURIComponent(app)}/${encodeURIComponent(env)}${page && `/${page}`}`;

// useScope is the app and environment in the address, and where their
// other pages are. The addresses are of the router's pages, which it
// cannot check once they are put together, hence the type of the root.
export function useScope() {
  const { app = "", env = "" } = useParams({ strict: false });
  return useMemo(() => ({ app, env, to: (page = "") => scopePath({ app, env }, page) as "/" }), [app, env]);
}
