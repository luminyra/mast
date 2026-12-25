import { PageHeader as Header } from "@luminyra/console/page-header";
import { Badge } from "@luminyra/console/ui/badge";
import type { ComponentProps, ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { useApps } from "@/lib/apps";
import { useScope } from "@/lib/scope";

// EnvBadge is the environment a page is about, or that it is about them all.
export function EnvBadge({ wide }: { wide?: boolean }) {
  const { t } = useTranslation();
  const { env } = useScope();
  return (
    <Badge variant="outline" className="h-6 px-2.5 font-mono" title={wide ? t("nav.everyEnv") : t("nav.environment")}>
      {wide ? t("nav.everyEnv") : env}
    </Badge>
  );
}

// PageHeader titles a page, and the document with it. Beside the title
// stands the environment it is about, so that nobody publishes to
// production thinking it is staging; a page about the whole app is wide.
export function PageHeader({ wide, mono, badges, ...props }: Pick<ComponentProps<typeof Header>, "title" | "description" | "actions"> & { wide?: boolean; mono?: boolean; badges?: ReactNode }) {
  const { app } = useScope();
  const { name } = useApps()(app);
  return <Header {...props} documentTitle={`${props.title} · ${name}`} titleClassName={mono ? "font-mono text-2xl" : undefined} badges={<><EnvBadge wide={wide} />{badges}</>} />;
}
