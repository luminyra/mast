import { StatusPill } from "@luminyra/console/cells";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { useAction } from "@luminyra/console/lib/use-action";
import { Row } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { useNavigate } from "@tanstack/react-router";
import { Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { Note } from "@/components/note";
import { useSession } from "@/context/session";
import { adminPath, api, type App } from "@/lib/api";
import { useApps } from "@/lib/apps";

// Status is whether mast serves the app, and what turning it off means.
export function Status({ app }: { app: App }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const { name } = useApps()(app.appId);
  const start = useAction({ mutationFn: () => api.post(adminPath(app.appId, ":enable")), onSuccess: () => toast.success(t("apps.turnedOn")) });
  return (
    <Row title={t("settings.status")} description={t("apps.statusHint")}>
      <div className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center gap-3">
          <StatusPill tone={app.enabled ? "ok" : "warn"}>{t(app.enabled ? "settings.on" : "apps.off")}</StatusPill>
          {me.settings &&
            (app.enabled ? (
              <ConfirmDialog
                trigger={<Button size="sm" variant="outline">{t("apps.turnOff")}</Button>}
                title={t("apps.turnOffTitle", { name })}
                description={t("apps.turnOffConfirm")}
                confirmLabel={t("apps.turnOff")}
                done={t("apps.turnedOff")}
                onConfirm={() => api.post(adminPath(app.appId, ":disable"))}
              />
            ) : (
              <Button size="sm" variant="outline" disabled={start.isPending} onClick={() => start.mutate()}>
                {t("apps.turnOn")}
              </Button>
            ))}
        </div>
        {!app.enabled && <Note tone="warning">{t("notices.off")}</Note>}
        {app.console && <Note tone="warning">{t("apps.consoleHint")}</Note>}
      </div>
    </Row>
  );
}

// EventsOnly limits the app to the events that the platform tells of it.
export function EventsOnly({ app }: { app: App }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const set = (eventsOnly: boolean) => api.post(adminPath(app.appId, ":setEventsOnly"), { eventsOnly });
  return (
    <Row title={t("eventsOnly.title")} description={t("eventsOnly.description")}>
      <div className="flex flex-wrap items-center gap-3">
        <StatusPill tone={app.eventsOnly ? "ok" : "off"}>{t(app.eventsOnly ? "settings.on" : "settings.off")}</StatusPill>
        {me.settings && (
          <ConfirmDialog
            tone={app.eventsOnly ? "danger" : "default"}
            trigger={<Button size="sm" variant="outline">{t(app.eventsOnly ? "eventsOnly.lift" : "eventsOnly.limit")}</Button>}
            title={t(app.eventsOnly ? "eventsOnly.liftTitle" : "eventsOnly.limitTitle")}
            description={t(app.eventsOnly ? "eventsOnly.liftConfirm" : "eventsOnly.limitConfirm")}
            confirmLabel={t(app.eventsOnly ? "eventsOnly.lift" : "eventsOnly.limit")}
            done={t("common.saved")}
            onConfirm={() => set(!app.eventsOnly)}
          />
        )}
      </div>
    </Row>
  );
}

// Delete takes an app away that nothing is stored of.
export function Delete({ app }: { app: App }) {
  const { t } = useTranslation();
  const { refresh } = useSession();
  const navigate = useNavigate();
  const { name } = useApps()(app.appId);
  return (
    <Row title={t("apps.delete")} description={t("apps.deleteHint")}>
      <ConfirmDialog
        trigger={<Button size="sm" variant="destructive" className="w-fit"><Trash2 data-icon="inline-start" />{t("apps.delete")}</Button>}
        title={t("apps.deleteTitle", { name })}
        description={t("apps.deleteConfirm")}
        confirmLabel={t("apps.delete")}
        done={t("apps.deleted")}
        onConfirm={async () => {
          await api.del(adminPath(app.appId));
          await refresh();
          void navigate({ to: "/" });
        }}
      />
    </Row>
  );
}
