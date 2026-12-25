import { DocumentTitle } from "@luminyra/console/console";
import { Unserved, useHost } from "@luminyra/console/embed";
import { EmptyState } from "@luminyra/console/empty-state";
import { Section } from "@luminyra/console/section";
import { Navigate } from "@tanstack/react-router";
import { ToggleRight } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { AddApp } from "@/features/apps/add-app";
import { lastScope, scopePath } from "@/lib/scope";

// Start leads into the app that is picked in the page this console is
// embedded in, and at every app into the one opened last, as every page here
// is of one app. It says so when mast does not serve the app, which whoever
// sets up apps can change there.
export function Start() {
  const { t } = useTranslation();
  const app = useHost()?.app;
  const { me } = useSession();
  const add = me.settings && <AddApp />;
  if (app && !me.apps.includes(app)) {
    return (
      <>
        <Unserved />
        {add && <div className="mt-5 flex justify-center">{add}</div>}
      </>
    );
  }
  const scope = lastScope(me.apps, app);
  if (scope) return <Navigate to={scopePath(scope) as "/"} replace />;
  return (
    <Section title={t("noApps.title")}>
      <h1 className="sr-only">{t("noApps.title")}</h1>
      <DocumentTitle>{t("noApps.title")}</DocumentTitle>
      <EmptyState icon={ToggleRight}>{t(me.settings ? "noApps.description" : "noApps.ask")}</EmptyState>
      {add && <div className="flex justify-center">{add}</div>}
    </Section>
  );
}
