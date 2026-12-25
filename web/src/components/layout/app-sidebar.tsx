import { AppMark } from "@luminyra/console/app-mark";
import { Segmented } from "@luminyra/console/segmented";
import { Sidebar, switcherTrigger } from "@luminyra/console/sidebar";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from "@luminyra/console/ui/dropdown-menu";
import { useSidebar } from "@luminyra/console/ui/sidebar";
import { useQuery } from "@tanstack/react-query";
import { useLocation, useNavigate } from "@tanstack/react-router";
import { Check, ChevronsUpDown } from "lucide-react";
import { useTranslation } from "react-i18next";

import { nav, pageOf, within } from "@/components/layout/nav";
import { useSession } from "@/context/session";
import { useApps } from "@/lib/apps";
import { settingsQuery, workspaceQuery } from "@/lib/queries";
import { scopePath, useScope } from "@/lib/scope";

// useSwitch opens the same page of another app or environment, or its
// list when an item of it is open.
export function useSwitch() {
  const navigate = useNavigate();
  const pathname = useLocation({ select: (l) => l.pathname });
  return (app: string, env: string) => void navigate({ to: scopePath({ app, env }, pageOf(pathname).split("/")[0]) as "/" });
}

// ScopeSwitcher picks the app and the environment every page is about.
// The menu has both, so that it does when the sidebar is only icons.
function ScopeSwitcher() {
  const { t } = useTranslation();
  const { app, env } = useScope();
  const { me } = useSession();
  const { setOpenMobile } = useSidebar();
  const open = useSwitch();
  const describe = useApps();
  const known = useQuery(settingsQuery(app)).data?.envs ?? [];
  const envs = known.includes(env) ? known : [env, ...known];
  const go = (a: string, e: string) => {
    setOpenMobile(false);
    open(a, e);
  };
  return (
    <div className="mb-3 flex flex-col gap-2 px-4 group-data-[collapsible=icon]:px-0">
      <DropdownMenu>
        <DropdownMenuTrigger aria-label={t("nav.switchApp", { app: describe(app).name, env })} className={switcherTrigger}>
          <AppMark {...describe(app)} size="sm" beside />
          <span className="min-w-0 flex-1 truncate font-medium group-data-[collapsible=icon]:hidden">{describe(app).name}</span>
          <ChevronsUpDown className="size-4 shrink-0 text-sidebar-muted group-data-[collapsible=icon]:hidden" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="max-h-96 min-w-56">
          <DropdownMenuGroup>
            <DropdownMenuLabel>{t("nav.apps")}</DropdownMenuLabel>
            {me.apps.map((a) => (
              <DropdownMenuItem key={a} onClick={() => go(a, env)}>
                <AppMark {...describe(a)} size="xs" beside />
                <span className="truncate">{describe(a).name}</span>
                {a === app && <Check className="ml-auto" />}
              </DropdownMenuItem>
            ))}
          </DropdownMenuGroup>
          <DropdownMenuSeparator />
          <DropdownMenuGroup>
            <DropdownMenuLabel>{t("nav.environment")}</DropdownMenuLabel>
            {envs.map((e) => (
              <DropdownMenuItem key={e} onClick={() => go(app, e)}>
                <span className="truncate font-mono text-[13px]">{e}</span>
                {e === env && <Check className="ml-auto" />}
              </DropdownMenuItem>
            ))}
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
      {envs.length > 1 && envs.length <= 4 && (
        <Segmented
          items={envs.map((e) => ({ value: e, label: e }))}
          value={env}
          label={t("nav.environment")}
          onChange={(e) => go(app, e)}
          className="w-full group-data-[collapsible=icon]:hidden [&>button]:min-w-0 [&>button]:flex-1 [&>button]:truncate [&>button]:px-1.5 [&>button]:text-[13px] [&>button]:focus-visible:ring-sidebar-ring [&>button:not([data-pressed])]:text-sidebar-foreground"
        />
      )}
    </div>
  );
}

export function AppSidebar() {
  const { t } = useTranslation();
  const scope = useScope();
  const changes = Object.keys(useQuery(workspaceQuery(scope)).data?.changes ?? {}).length;
  const open = pageOf(useLocation({ select: (l) => l.pathname }));
  const groups = nav.map((group) => ({
    title: group.title && t(`nav.groups.${group.title}`),
    items: group.items.map((item) => ({
      to: scope.to(item.page),
      label: t(`nav.pages.${item.label}`),
      icon: item.icon,
      active: within(open, item.page),
      ...(item.label === "draft" && { count: changes, countLabel: t("draft.count", { count: changes }) }),
    })),
  }));
  return <Sidebar tagline={t("nav.tagline")} head={<ScopeSwitcher />} groups={groups} />;
}
