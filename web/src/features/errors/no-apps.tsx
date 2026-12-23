import { entryHint, entryOther, EntryPage } from "@luminyra/console/entry-page";
import { Button } from "@luminyra/console/ui/button";
import { LogOut } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";

// NoApps is what the console shows when mast serves no app.
export function NoApps() {
  const { t } = useTranslation();
  const { signOut } = useSession();
  return (
    <EntryPage title={t("noApps.title")}>
      <div>
        <h1 className="text-title">{t("noApps.title")}</h1>
        <p className={`mt-2 text-pretty ${entryHint}`}>{t("noApps.description")}</p>
      </div>
      <Button variant="outline" className={entryOther} onClick={signOut}>
        <LogOut data-icon="inline-start" />
        {t("nav.signOut")}
      </Button>
    </EntryPage>
  );
}
