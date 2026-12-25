import { AppMark } from "@luminyra/console/app-mark";
import { useHost } from "@luminyra/console/embed";
import { Segmented } from "@luminyra/console/segmented";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Sidebar, switcherTrigger } from "@luminyra/console/sidebar";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from "@luminyra/console/ui/dropdown-menu";
import { useSidebar } from "@luminyra/console/ui/sidebar";
import { useQuery } from "@tanstack/react-query";
import { useLocation, useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import { Check, ChevronsUpDown } from "lucide-react";
import { useTranslation } from "react-i18next";

import { nav, pageOf, within } from "@/components/layout/nav";
import { useSession } from "@/context/session";
import { useApps } from "@/lib/apps";
import { settingsQuery, workspaceQuery } from "@/lib/queries";
import { scopePath, useScope } from "@/lib/scope";

// usePlace gives the address of the same page of another app or environment,
// or of its list when an item of it is open.
export function usePlace() {
  const pathname = useLocation({ select: (l) => l.pathname });
  return (app: string, env: string) => scopePath({ app, env }, pageOf(pathname).split("/")[0]) as "/";
}

// useSwitch opens that page.
export function useSwitch() {
  const navigate = useNavigate();
  const place = usePlace();
  return (app: string, env: string) => void navigate({ to: place(app, env) });
}

// useEnvs are the environments of the open app, the open one always among them.
function useEnvs(): string[] {
  const { app, env } = useScope();
  const known = useQuery(settingsQuery(app)).data?.envs ?? [];
  return known.includes(env) ? known : [env, ...known];
}

// useGo opens another app or environment from the sidebar, which closes where
// it is a sheet.
function useGo() {
  const { setOpenMobile } = useSidebar();
  const open = useSwitch();
  return (app: string, env: string) => {
    setOpenMobile(false);
    open(app, env);
  };
}

// EnvSwitcher picks the environment alone, by a button for each.
function EnvSwitcher({ className }: { className?: string }) {
  const { t } = useTranslation();
  const { app, env } = useScope();
  const go = useGo();
  return (
    <Segmented
      items={useEnvs().map((e) => ({ value: e, label: e }))}
      value={env}
      label={t("nav.environment")}
      onChange={(e) => go(app, e)}
      className={cn("w-full [&>button]:min-w-0 [&>button]:flex-1 [&>button]:truncate [&>button]:px-1.5 [&>button]:text-[13px] [&>button]:focus-visible:ring-sidebar-ring [&>button:not([data-pressed])]:text-sidebar-foreground", className)}
    />
  );
}

// HostedSwitcher picks the environment in a unified console, which has the
// menu of apps itself.
function HostedSwitcher() {
  const { t } = useTranslation();
  const { app, env } = useScope();
  const envs = useEnvs();
  const go = useGo();
  if (envs.length < 2) return null;
  return <div className="px-3">{envs.length <= 4 ? <EnvSwitcher /> : <SelectDropdown aria-label={t("nav.environment")} items={envs.map((e) => ({ value: e, label: e }))} value={env} onChange={(e) => go(app, e)} />}</div>;
}

// ScopeSwitcher picks the app and the environment every page is about.
// The menu has both, so that it does when the sidebar is only icons.
function ScopeSwitcher() {
  const { t } = useTranslation();
  const { app, env } = useScope();
  const { me } = useSession();
  const describe = useApps();
  const envs = useEnvs();
  const go = useGo();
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
      {envs.length > 1 && envs.length <= 4 && <EnvSwitcher className="group-data-[collapsible=icon]:hidden" />}
    </div>
  );
}

export function AppSidebar() {
  const { t } = useTranslation();
  const hosted = !!useHost();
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
  return <Sidebar tagline={t("nav.tagline")} head={hosted ? <HostedSwitcher /> : <ScopeSwitcher />} groups={groups} />;
}
