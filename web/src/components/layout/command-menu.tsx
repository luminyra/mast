import { AppMark } from "@luminyra/console/app-mark";
import { CommandPalette, PaletteGroup, PaletteRow } from "@luminyra/console/command-palette";
import { useHost } from "@luminyra/console/embed";
import type { CommandMenuProps } from "@luminyra/console/shell";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Flag, FlaskConical, Plus } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { useSwitch } from "@/components/layout/app-sidebar";
import { nav } from "@/components/layout/nav";
import { useSession } from "@/context/session";
import { useApps } from "@/lib/apps";
import { newName } from "@/lib/names";
import { experimentsQuery, settingsQuery, workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// CommandMenu jumps to any page, flag or experiment, switches the app and
// environment, and changes the console's preferences, from the keyboard.
export default function CommandMenu({ open, onOpenChange }: CommandMenuProps) {
  const { t } = useTranslation();
  const { can, me, signOut } = useSession();
  const scope = useScope();
  const change = useSwitch();
  const navigate = useNavigate();
  const flags = Object.keys(useQuery({ ...workspaceQuery(scope), enabled: open }).data?.doc.flags ?? {}).sort();
  const experiments = useQuery({ ...experimentsQuery(scope), enabled: open }).data ?? [];
  const envs = useQuery({ ...settingsQuery(scope.app), enabled: open }).data?.envs ?? [];
  // The page that this console is embedded in finds the apps itself.
  const apps = useHost() ? [scope.app] : me.apps;
  const scopes = apps.flatMap((app) => envs.map((env) => ({ app, env }))).filter((s) => s.app !== scope.app || s.env !== scope.env);
  const describe = useApps();
  const where = `${describe(scope.app).name} · ${scope.env}`;
  const [query, setQuery] = useState("");
  return (
    <CommandPalette open={open} onOpenChange={onOpenChange} query={query} onQueryChange={setQuery} onSignOut={signOut}>
      <PaletteGroup heading={t("finder.pages")}>
        {nav.flatMap((g) => g.items.map((item) => (
          <PaletteRow key={item.page} value={`page ${item.page}`} keywords={[t(`nav.pages.${item.label}`), item.label]} icon={item.icon} title={t(`nav.pages.${item.label}`)} opens={{ path: scope.to(item.page) }} />
        )))}
      </PaletteGroup>

      {(flags.length > 0 || can("editor")) && (
        <PaletteGroup heading={t("nav.pages.flags")}>
          {flags.map((k) => (
            <PaletteRow key={k} value={`flag ${k}`} keywords={[k]} icon={Flag} title={k} opens={{ title: k, sub: where, path: scope.to(`flags/${encodeURIComponent(k)}`) }} />
          ))}
          {can("editor") && <PaletteRow value="action new flag" keywords={[t("flags.new"), "new", "flag"]} icon={Plus} title={t("flags.new")} runs={() => navigate({ to: scope.to(`flags/${newName}`) })} />}
        </PaletteGroup>
      )}

      {experiments.length > 0 && (
        <PaletteGroup heading={t("nav.pages.experiments")}>
          {experiments.map((e) => (
            <PaletteRow key={e.id} value={`experiment ${e.id}`} keywords={[e.name, e.flagKey]} icon={FlaskConical} title={e.name} sub={e.flagKey} opens={{ title: e.name, sub: where, path: scope.to(`experiments/${encodeURIComponent(e.id)}`) }} />
          ))}
        </PaletteGroup>
      )}

      {scopes.length > 0 && (
        <PaletteGroup heading={t("finder.switch")}>
          {scopes.map((s) => (
            <PaletteRow key={`${s.app}/${s.env}`} value={`scope ${s.app} ${s.env}`} keywords={[`${describe(s.app).name} ${s.app} ${s.env}`]} mark={<AppMark {...describe(s.app)} size="sm" beside />} title={`${describe(s.app).name} · ${s.env}`} runs={() => change(s.app, s.env)} />
          ))}
        </PaletteGroup>
      )}
    </CommandPalette>
  );
}
