import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { Button } from "@luminyra/console/ui/button";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link, useLocation } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { Note } from "@/components/note";
import { useSession } from "@/context/session";
import { Rollback } from "@/features/releases/rollback";
import { api, type App, enc, envPath } from "@/lib/api";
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
  const there = useLocation({ select: (l) => l.pathname }) === scope.to(`releases/${lost?.version}`);
  // While a release cannot be read, its notice tells of these.
  const beside = w?.killedBeside ?? [];
  if (app.enabled && !app.eventsOnly && !lost && !away && !beside.length && !w?.badDraft) return null;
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
          {beside.length > 0 && (
            <span className="mt-1 block">
              {t("notices.olderLost")} <span className="font-mono text-[13px] break-words">{beside.join(", ")}</span>
            </span>
          )}
          {!there && (
            <span className="mt-1 block">
              {t("notices.onlyThere", { version: lost.version })}{" "}
              <Link to={scope.to(`releases/${lost.version}`)} className="text-link underline underline-offset-4">
                {t("notices.itsFlags", { version: lost.version })}
              </Link>
            </span>
          )}
        </Note>
      )}
      {w && !lost && beside.length > 0 && (
        <Note
          tone="warning"
          action={
            can("publisher") && (
              <ConfirmDialog
                tone="default"
                trigger={
                  <Button size="sm" variant="outline">
                    {t("notices.write")}
                  </Button>
                }
                title={t("notices.writeTitle", { version: w.active.version + 1, env: scope.env })}
                description={t("notices.writeHint")}
                confirmLabel={t("notices.write")}
                done={t(app.enabled ? "notices.written" : "draft.publishedOff")}
                // Killing one again makes a release, which has all of them.
                onConfirm={() => api.post(envPath(scope, `/flags/${enc(beside[0])}:kill`), { killed: true, comment: t("notices.writeComment") })}
              />
            )
          }
        >
          {t("notices.beside", { version: w.active.version })} <span className="font-mono text-[13px] break-words">{beside.join(", ")}</span>
        </Note>
      )}
      {w?.badDraft && (
        <Note
          tone="warning"
          action={
            <Button size="sm" variant="outline" nativeButton={false} render={<Link to={scope.to("draft")} />}>
              {t("notices.toDraft")}
            </Button>
          }
        >
          {t("notices.badDraft")}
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
