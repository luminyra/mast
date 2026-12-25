import { Button } from "@luminyra/console/ui/button";
import { When } from "@luminyra/console/when";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { Note } from "@/components/note";
import type { App } from "@/lib/api";
import { useScope } from "@/lib/scope";

// AppNotices say above a page what keeps the app's flags from being what the
// page says they are.
export function AppNotices({ app }: { app: App }) {
  const { t } = useTranslation();
  const scope = useScope();
  const stale = app.staleFlags?.find((x) => x.env === scope.env);
  if (app.enabled && !app.eventsOnly && !stale) return null;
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
      {stale && (
        <Note tone="warning">
          {stale.unreadableVersion ? t("notices.unreadable", { version: stale.unreadableVersion }) : t("notices.away")} {stale.versionInUse ? t("notices.inUse", { version: stale.versionInUse }) : t("notices.none")} <When value={stale.since} ago />
        </Note>
      )}
    </div>
  );
}
