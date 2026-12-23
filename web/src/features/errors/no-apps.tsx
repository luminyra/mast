import { passHint, passOther, PassPage } from "@luminyra/console/pass-page";
import { Button } from "@luminyra/console/ui/button";
import { LogOut } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";

// NoApps is what the console shows when mast serves no app.
export function NoApps() {
  const { t } = useTranslation();
  const { signOut } = useSession();
  return (
    <PassPage title={t("noApps.title")}>
      <div>
        <h1 className="text-title">{t("noApps.title")}</h1>
        <p className={`mt-2 text-pretty ${passHint}`}>{t("noApps.description")}</p>
      </div>
      <Button variant="outline" className={passOther} onClick={signOut}>
        <LogOut data-icon="inline-start" />
        {t("nav.signOut")}
      </Button>
    </PassPage>
  );
}
