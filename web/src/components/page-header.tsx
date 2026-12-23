import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { cn } from "cn";

import { Badge } from "@/components/ui/badge";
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
export function PageHeader({ title, description, actions, wide, mono, badges }: { title: string; description?: ReactNode; actions?: ReactNode; wide?: boolean; mono?: boolean; badges?: ReactNode }) {
  const { app } = useScope();
  return (
    <div className="mb-8 flex flex-wrap items-end justify-between gap-4">
      <title>{`${title} · ${app} · mast`}</title>
      <div className="min-w-0">
        <div className="min-w-0">
          <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
            <h1 className={cn("min-w-0 text-title break-words", mono && "font-mono text-2xl")}>{title}</h1>
            <EnvBadge wide={wide} />
            {badges}
          </div>
          {description && <div className="mt-1 max-w-2xl text-sm text-pretty text-muted-foreground">{description}</div>}
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2 empty:hidden">
        {actions}
      </div>
    </div>
  );
}
