import { useQuery } from "@tanstack/react-query";
import { Link, useLocation, useNavigate } from "@tanstack/react-router";
import { Check, ChevronsUpDown } from "lucide-react";
import { motion } from "motion/react";
import { useTranslation } from "react-i18next";

import { AppMark } from "@/components/app-mark";
import { nav, pageOf, within } from "@/components/layout/nav";
import { Logo } from "@/components/logo";
import { Segmented } from "@/components/segmented";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Sidebar, SidebarContent, SidebarGroup, SidebarGroupLabel, SidebarHeader, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarRail, useSidebar } from "@/components/ui/sidebar";
import { useSession } from "@/context/session";
import { settingsQuery, workspaceQuery } from "@/lib/queries";
import { scopePath, useScope } from "@/lib/scope";

// Brand is mast's mark and name, linking home; compact drops the line
// under the name.
export function Brand({ compact }: { compact?: boolean }) {
  const { t } = useTranslation();
  return (
    <Link to="/" aria-label="mast" className="flex items-center gap-2.5 rounded-md outline-sidebar-ring focus-visible:outline-2">
      <Logo className={compact ? "size-7 shrink-0" : "size-8 shrink-0"} />
      <span className="flex flex-col leading-none group-data-[collapsible=icon]:hidden">
        <span className="text-xl font-semibold tracking-tight">mast</span>
        {!compact && <span className="mt-1 text-xs text-sidebar-muted">{t("nav.tagline")}</span>}
      </span>
    </Link>
  );
}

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
  const known = useQuery(settingsQuery(app)).data?.envs ?? [];
  const envs = known.includes(env) ? known : [env, ...known];
  const go = (a: string, e: string) => {
    setOpenMobile(false);
    open(a, e);
  };
  return (
    <div className="mb-3 flex flex-col gap-2 px-4 group-data-[collapsible=icon]:px-0">
      <DropdownMenu>
        <DropdownMenuTrigger aria-label={t("nav.switchApp", { app, env })} className="flex h-12 w-full items-center gap-3 rounded-xl bg-white/12 px-2.5 text-left text-sm text-sidebar-foreground outline-sidebar-ring transition-colors hover:bg-white/18 focus-visible:outline-2 group-data-[collapsible=icon]:mx-auto group-data-[collapsible=icon]:size-10 group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:px-0">
          <AppMark app={app} size="sm" />
          <span className="min-w-0 flex-1 truncate font-medium group-data-[collapsible=icon]:hidden">{app}</span>
          <ChevronsUpDown className="size-4 shrink-0 text-sidebar-muted group-data-[collapsible=icon]:hidden" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="max-h-96 min-w-56">
          <DropdownMenuGroup>
            <DropdownMenuLabel>{t("nav.apps")}</DropdownMenuLabel>
            {me.apps.map((a) => (
              <DropdownMenuItem key={a} onClick={() => go(a, env)}>
                <AppMark app={a} size="xs" />
                <span className="truncate">{a}</span>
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
          className="w-full bg-white/12 group-data-[collapsible=icon]:hidden [&>button]:min-w-0 [&>button]:flex-1 [&>button]:truncate [&>button]:px-1.5 [&>button]:text-[13px] [&>button]:focus-visible:ring-sidebar-ring [&>button:not([data-pressed])]:text-sidebar-foreground"
        />
      )}
    </div>
  );
}

export function AppSidebar() {
  const { t } = useTranslation();
  const scope = useScope();
  const changes = Object.keys(useQuery(workspaceQuery(scope)).data?.changes ?? {}).length;
  const { setOpenMobile } = useSidebar();
  const open = pageOf(useLocation({ select: (l) => l.pathname }));
  return (
    <Sidebar collapsible="icon" role="navigation">
      <SidebarHeader className="h-[4.5rem] justify-center px-7 group-data-[collapsible=icon]:items-center group-data-[collapsible=icon]:px-0">
        <Brand />
      </SidebarHeader>
      <SidebarContent>
        <ScopeSwitcher />
        {nav.map((group, i) => (
          <SidebarGroup key={group.title ?? i} className="px-4 py-1 group-data-[collapsible=icon]:px-0">
            {group.title && <SidebarGroupLabel className="mb-1 text-xs font-medium text-sidebar-muted">{t(`nav.groups.${group.title}`)}</SidebarGroupLabel>}
            <SidebarMenu className="gap-0.5 group-data-[collapsible=icon]:items-center">
              {group.items.map((item) => {
                const active = within(open, item.page);
                const waiting = item.label === "draft" && changes > 0;
                return (
                  <SidebarMenuItem key={item.page}>
                    {/* The selected page's tab slides to it from the last one. It sits
                        behind the button, which clips what overflows it. */}
                    {active && <motion.span layoutId="nav-active" className="absolute inset-0 rounded-lg ticket [--notch:5px] [--stub:calc(100%-2.25rem)] bg-[light-dark(#ffffff,#e8edf9)] group-data-[collapsible=icon]:mask-none group-data-[collapsible=icon]:inset-x-auto group-data-[collapsible=icon]:left-1/2 group-data-[collapsible=icon]:size-10 group-data-[collapsible=icon]:-translate-x-1/2" transition={{ type: "spring", bounce: 0.18, duration: 0.45 }} aria-hidden="true" />}
                    <SidebarMenuButton
                      isActive={active}
                      tooltip={t(`nav.pages.${item.label}`)}
                      className="h-9 gap-3 rounded-lg px-3 font-medium text-sidebar-muted ring-sidebar-ring group-data-[collapsible=icon]:size-10! group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:p-0! relative z-1 transition-colors duration-200 hover:bg-white/10 hover:text-sidebar-foreground data-active:bg-transparent data-active:font-medium data-active:text-on-tint data-active:hover:bg-transparent data-active:hover:text-on-tint [&_svg]:size-[1.125rem]! [&_svg]:transition-transform [&_svg]:duration-300 [&_svg]:ease-spring [&_svg]:text-current"
                      render={<Link to={scope.to(item.page)} aria-label={t(`nav.pages.${item.label}`)} onClick={() => setOpenMobile(false)} />}
                    >
                      <item.icon />
                      <span className="group-data-[collapsible=icon]:hidden">{t(`nav.pages.${item.label}`)}</span>
                      {waiting && (
                        <span className="ml-auto rounded-full bg-waiting-wash px-2 py-0.5 text-xs font-medium text-warning tabular-nums group-data-[collapsible=icon]:hidden" aria-label={t("draft.count", { count: changes })}>
                          {changes}
                        </span>
                      )}
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                );
              })}
            </SidebarMenu>
          </SidebarGroup>
        ))}
      </SidebarContent>
      <SidebarRail />
    </Sidebar>
  );
}
