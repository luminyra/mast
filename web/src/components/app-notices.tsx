import { Button } from "@luminyra/console/ui/button";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { Note } from "@/components/note";
import { useSession } from "@/context/session";
import { Rollback } from "@/features/releases/rollback";
import type { App } from "@/lib/api";
import { workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// AppNotices say above a page what keeps the app's flags from being what the
// page says they are.
export function AppNotices({ app }: { app: App }) {
  const { t } = useTranslation();
  const scope = useScope();
  const { can } = useSession();
  const w = useQuery(workspaceQuery(scope)).data;
  const lost = w?.unreadable;
  const away = !lost && app.staleFlags?.find((x) => x.env === scope.env && !x.unreadableVersion);
  if (app.enabled && !app.eventsOnly && !lost && !away) return null;
  return (
    <div className="mb-5 flex flex-col gap-3">
      {!app.enabled && (
        <Note
          tone="warning"
          action={
            <Button size="sm" variant="outline" nativeButton={false} render={<Link to={scope.to("settings")} />}>
              {t("notices.toSettings")}
            </Button>
          }
        >
          {t("notices.off")}
        </Note>
      )}
      {app.eventsOnly && <Note>{t("notices.eventsOnly")}</Note>}
      {w && lost && (
        <Note tone="warning" action={w.active.version > 0 && can("publisher") && <Rollback version={w.active.version} workspace={w} label={t("notices.rollBack", { version: w.active.version })} />}>
          {[t("notices.unreadable", { version: lost.version }), w.active.version > 0 ? t("notices.inUse", { version: w.active.version }) : t("notices.none"), t("notices.unreadableMay")].join(t("notices.space"))}
        </Note>
      )}
      {away && (
        <Note tone="warning">
          {t("notices.away")} <When value={away.since} ago />
        </Note>
      )}
    </div>
  );
}
