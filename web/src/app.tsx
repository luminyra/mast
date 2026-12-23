import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { LogOut } from "lucide-react";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { ErrorAlert } from "@/components/error-alert";
import { passButton, passHint, PassPage } from "@/components/pass-page";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { allows, forgetTokens, savedTokens, saveTokens, type Session, SessionContext, signedOut } from "@/context/session";
import { api, ApiError, config as loadConfig, type LoginInfo, type Me, request, setBearer } from "@/lib/api";
import { needsRefresh } from "@/lib/oidc";
import { callback, finish, refresh, signIn, signOutURL, type WardTokens } from "@/lib/ward";
import { router } from "@/router";

// The sign-in page is its own chunk; a saved session never loads it.
const Login = lazy(() => import("@/features/auth/login").then((m) => ({ default: m.Login })));

// The tokens every request is signed with. The access token is refreshed a
// minute before it expires, once however many requests wait.
let current: WardTokens | null = null;
let refreshing: Promise<string> | null = null;

async function bearer(): Promise<string> {
  const c = current;
  if (!c) return "";
  if (!needsRefresh(c, Date.now())) return c.access_token;
  refreshing ??= refresh(c)
    .then((t) => {
      current = t;
      saveTokens(t);
      return t.access_token;
    })
    .catch((e: Error) => {
      throw new ApiError(401, e.message);
    })
    .finally(() => {
      refreshing = null;
    });
  return refreshing;
}

// The query ward sent the browser back with, read once as the page loads.
const returned = callback();

// App reads config.json, finishes a sign-in at ward, checks the session
// kept from earlier in the tab, and shows the console to whoever it
// belongs to. Without a session it goes straight to ward; its own page
// shows only when mast names no ward, when signing in failed and after
// signing out. The console has no form of its own to sign in or up with.
export function App() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const config = useQuery({ queryKey: ["config"], queryFn: loadConfig, staleTime: Infinity, retry: false });
  const login = useQuery({ queryKey: ["login"], queryFn: () => request<LoginInfo>("GET", "/v1/login", { token: "" }), enabled: config.isSuccess, staleTime: Infinity, retry: 1 });
  const [session, setSession] = useState<WardTokens | null>(() => (current = returned ? null : savedTokens()));
  const back = useQuery({ queryKey: ["oidc-callback"], queryFn: () => finish(returned!), enabled: !!returned, staleTime: Infinity, gcTime: Infinity, retry: false });
  useEffect(() => {
    if (back.data) {
      saveTokens(back.data);
      signedOut.clear();
      current = back.data;
      setSession(back.data);
    }
  }, [back.data]);
  useEffect(() => {
    setBearer(bearer, () => {
      forgetTokens();
      current = null;
      setSession(null);
    });
  }, []);
  const me = useQuery({ queryKey: ["me", session?.id_token ?? ""], queryFn: () => api.get<Me>("/v1/me"), enabled: config.isSuccess && !!session, staleTime: Infinity, retry: false });
  const ward = login.data?.ward;
  const wardLogin = useMutation({ meta: { inline: true }, mutationFn: () => signIn({ issuer: ward!.issuer, client_id: ward!.clientId }) });

  // A page load that ward sent back is not sent there again unless the
  // sign-in worked: a mast that refuses ward's tokens would otherwise
  // bounce the browser between the two for ever.
  const worked = useRef(false);
  if (me.isSuccess) worked.current = true;
  const leave = !session && !!ward && !signedOut.get() && (!returned || worked.current) && !wardLogin.isError;
  const { mutate: goToWard, isIdle } = wardLogin;
  useEffect(() => {
    if (leave && isIdle) goToWard();
  }, [leave, isIdle, goToWard]);

  const signOut = async () => {
    const c = current;
    signedOut.set();
    forgetTokens();
    current = null;
    queryClient.removeQueries({ predicate: (q) => q.queryKey[0] !== "config" && q.queryKey[0] !== "login" });
    const url = c && (await signOutURL(c));
    if (url) {
      window.location.assign(url);
      return;
    }
    void router.navigate({ to: "/" });
    setSession(null);
  };

  if (config.isPending || back.isLoading) return <Booting />;
  if (config.isError) return <ErrorAlert error={config.error} className="mx-auto mt-24 max-w-md" />;
  if (session && me.error instanceof ApiError && me.error.status === 403) return <NoRole onSignOut={() => void signOut()} />;
  if (leave) return <div className="min-h-svh bg-field" role="status" aria-label={t("login.leaving")} />;
  if (!session && login.isPending) return <Booting />;
  if (!session || me.isError) {
    // Ward signed the user in, and mast then refused the token.
    const refused = !session && back.isSuccess && !worked.current && !signedOut.get();
    const failure = login.error ?? wardLogin.error ?? back.error ?? (session ? me.error : null);
    const why = failure ? (back.error === failure ? t("login.callbackFailed", { reason: failure.message }) : failure === login.error ? t("login.unreachable", { reason: failure.message }) : failure.message) : refused ? t("login.rejected") : undefined;
    return (
      <Suspense fallback={null}>
        <Login ward={ward ?? null} pending={wardLogin.isPending || login.isFetching} error={why} unreachable={login.isError} onRetry={() => void login.refetch()} onWard={() => wardLogin.mutate()} />
      </Suspense>
    );
  }
  if (me.isPending) return <Booting />;

  const value: Session = {
    config: config.data,
    me: me.data,
    can: (role) => allows(me.data.role, role),
    signOut: () => void signOut(),
  };
  return (
    <SessionContext value={value}>
      <RouterProvider router={router} context={{ session: value, queryClient }} />
    </SessionContext>
  );
}

// NoRole is what a ward user without a role in mast's app sees.
function NoRole({ onSignOut }: { onSignOut: () => void }) {
  const { t } = useTranslation();
  return (
    <PassPage title={t("noRole.title")}>
      <div>
        <h1 className="text-title">{t("noRole.title")}</h1>
        <p className={`mt-2 text-pretty ${passHint}`}>{t("noRole.description")}</p>
      </div>
      <Button className={passButton} onClick={onSignOut}>
        <LogOut data-icon="inline-start" />
        {t("noRole.signOut")}
      </Button>
    </PassPage>
  );
}

// Booting stands in for the shell while the configuration and a saved
// credential are checked.
function Booting() {
  const { t } = useTranslation();
  return (
    <div className="grid min-h-svh bg-sidebar max-md:grid-rows-[4rem_1fr] md:grid-cols-[18rem_1fr]" role="status" aria-label={t("common.loading")}>
      <div className="hidden flex-col gap-4 px-7 py-5 md:flex">
        <Skeleton className="mb-4 h-7 w-24 bg-on-field/15" />
        {Array.from({ length: 8 }, (_, i) => (
          <Skeleton key={i} className="h-5 w-36 bg-on-field/15" />
        ))}
      </div>
      <div className="bg-background max-md:row-start-2 md:torn">
        <div className="mx-auto w-full max-w-[82rem] p-4 sm:p-6 lg:px-12 lg:pt-20">
        <Skeleton className="h-64 rounded-3xl bg-ticket" />
        <div className="mt-6 grid grid-cols-2 gap-3 lg:grid-cols-4">
          {Array.from({ length: 4 }, (_, i) => (
            <Skeleton key={i} className="h-24" />
          ))}
        </div>
        <Skeleton className="mt-4 h-56" />
        </div>
      </div>
    </div>
  );
}
