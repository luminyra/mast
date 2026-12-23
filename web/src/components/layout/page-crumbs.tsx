import { Crumbs } from "@luminyra/console/crumbs";
import { useLocation } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { nav, pageOf, within } from "@/components/layout/nav";
import { newName } from "@/lib/names";
import { useScope } from "@/lib/scope";

// PageCrumbs leads back from an item's page to its list; a list is named by
// its title alone.
export function PageCrumbs() {
  const { t } = useTranslation();
  const { to } = useScope();
  const open = pageOf(useLocation({ select: (l) => l.pathname }));
  const item = nav.flatMap((g) => g.items).find((i) => within(open, i.page));
  if (!item || open.length <= item.page.length + 1) return null;
  const raw = decodeURIComponent(open.slice(item.page.length + 1));
  const list = { label: t(`nav.pages.${item.label}`), to: to(item.page) };
  return <Crumbs items={[list, { label: raw === newName ? t("common.new") : item.label === "releases" ? `v${raw}` : raw }]} back={list} />;
}
