import { createContext, useContext } from "react";

import { type ConsoleConfig, type Me, type Role, roles } from "@/lib/api";
import type { WardTokens } from "@/lib/ward";

// Session is who signed in to which mast, and what their role lets them
// do.
export interface Session {
  config: ConsoleConfig;
  me: Me;
  // ward is the issuer of the ward they signed in at.
  ward: string;
  can: (role: Role) => boolean;
  // apps are those that mast serves, as last heard; refresh asks again, after
  // one was added or deleted.
  apps: () => string[];
  refresh: () => Promise<unknown>;
  signOut: () => void;
}

export const SessionContext = createContext<Session | null>(null);

export function useSession(): Session {
  const session = useContext(SessionContext);
  if (!session) throw new Error("useSession must be used within a signed-in console");
  return session;
}

// allows says whether a role covers another: viewer < editor < publisher.
export function allows(have: Role, need: Role): boolean {
  return roles.indexOf(have) >= roles.indexOf(need);
}

const storageKey = "mast.session";

// Signing out leaves a mark for the tab, so that the console shows its own
// page then instead of going straight back to ward.
const signedOutKey = "mast.signed-out";

export const signedOut = {
  get: () => sessionStorage.getItem(signedOutKey) !== null,
  set: () => sessionStorage.setItem(signedOutKey, "1"),
  clear: () => sessionStorage.removeItem(signedOutKey),
};

// Ward's tokens stay in sessionStorage, for the tab's life.
export function savedTokens(): WardTokens | null {
  try {
    const t = JSON.parse(sessionStorage.getItem(storageKey) ?? "null") as WardTokens | null;
    return t?.access_token && t.issuer ? t : null;
  } catch {
    return null;
  }
}

export const saveTokens = (t: WardTokens) => sessionStorage.setItem(storageKey, JSON.stringify(t));
export const forgetTokens = () => sessionStorage.removeItem(storageKey);
