import { entryButton, entryOther, EntryPage } from "@luminyra/console/entry-page";
import { Button } from "@luminyra/console/ui/button";
import { LogOut } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { AddApp } from "@/features/apps/add-app";

// NoApps is what the console shows when mast serves no app.
export function NoApps() {
  const { t } = useTranslation();
  const { me, signOut } = useSession();
  return (
    <EntryPage title={t("noApps.title")} hint={t(me.settings ? "noApps.description" : "noApps.ask")}>
      {me.settings && <AddApp trigger={<Button className={entryButton}>{t("apps.add")}</Button>} />}
      <Button variant="outline" className={entryOther} onClick={signOut}>
        <LogOut data-icon="inline-start" />
        {t("nav.signOut")}
      </Button>
    </EntryPage>
  );
}
