import { Crumbs } from "@luminyra/console/crumbs";
import { useLocation } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { nav, pageOf, within } from "@/components/layout/nav";
import { newName } from "@/lib/names";
import { useScope } from "@/lib/scope";

// PageCrumbs names the page's group, the page and, on an item's page, the
// item. A page outside any group is named by its title alone.
export function PageCrumbs() {
  const { t } = useTranslation();
  const { to } = useScope();
  const open = pageOf(useLocation({ select: (l) => l.pathname }));
  const group = nav.find((g) => g.items.some((i) => within(open, i.page)));
  const item = group?.items.find((i) => within(open, i.page));
  if (!group?.title || !item) return null;
  const outer = { label: t(`nav.groups.${group.title}`), wide: true };
  const raw = decodeURIComponent(open.slice(item.page.length + 1));
  const list = { label: t(`nav.pages.${item.label}`), to: to(item.page) };
  if (open.length <= item.page.length + 1) return <Crumbs items={[outer, list]} />;
  return <Crumbs items={[outer, list, { label: raw === newName ? t("common.new") : item.label === "releases" ? `v${raw}` : raw }]} back={list} />;
}
