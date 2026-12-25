import "@/zod";
import { defineModule, SessionGate, useHost } from "@luminyra/console/embed";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { type AnyRouter, RouterProvider } from "@tanstack/react-router";
import type { ReactNode } from "react";

import { allows, SessionContext, useSession } from "@/context/session";
import { Home } from "@/features/embed/home";
import { texts } from "@/i18n";
import { connect, connection, type Me, type Role, whoami } from "@/lib/api";
import { product, queryClient } from "@/own";
import { makeRouter } from "@/router";

// The console as a part of another page, bridge's. App (app.tsx) is its
// counterpart where the console stands alone: here the page signed the
// operator in, and mast is only asked who that is.

const meKey = ["me", "host"];

function Session({ children }: { children: ReactNode }) {
  const host = useHost();
  const queryClient = useQueryClient();
  const who = useQuery({ queryKey: meKey, queryFn: whoami, staleTime: Infinity });
  return (
    <SessionGate query={who}>
      {(me) => {
        const { server, ward } = connection();
        const value = { config: { server }, me, ward: ward.issuer, can: (role: Role) => allows(me.role, role), apps: () => queryClient.getQueryData<Me>(meKey)?.apps ?? me.apps, refresh: () => who.refetch(), signOut: host!.signOut };
        return <SessionContext value={value}>{children}</SessionContext>;
      }}
    </SessionGate>
  );
}

function View({ router }: { router: AnyRouter }) {
  const session = useSession();
  const queryClient = useQueryClient();
  return <RouterProvider router={router} context={{ session, queryClient, embedded: true }} />;
}

// mast knows no users by themselves: what one is served depends on what else is
// known of them at that moment. So it has no Person.
export default defineModule({ product, texts, connect, client: queryClient, router: makeRouter, Session, View, Home, apps: () => whoami().then((me) => me.apps.map((id) => ({ id, name: id }))) });
