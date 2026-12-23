import { entryButton, entryOther, EntryPage } from "@luminyra/console/entry-page";
import { Button } from "@luminyra/console/ui/button";
import { Spinner } from "@luminyra/console/ui/spinner";
import { LogIn, RotateCw } from "lucide-react";
import { useTranslation } from "react-i18next";

// Login is the console's page before anyone is signed in. Signing in
// happens at ward, so all it has is the way there, or how to set one up.
export function Login({ ward, pending, error, unreachable, onRetry, onWard }: { ward: { issuer: string } | null; pending: boolean; error?: string; unreachable: boolean; onRetry: () => void; onWard: () => void }) {
  const { t } = useTranslation();
  return (
    <EntryPage title={t("login.title")} hint={ward ? t("login.wardHint") : unreachable ? t("login.unreachableHint") : t("login.unconfigured")} error={error}>
      {ward ? (
        <Button className={entryButton} disabled={pending} onClick={onWard}>
          {pending ? <Spinner data-icon="inline-start" /> : <LogIn data-icon="inline-start" />}
          {t("login.withWard")}
        </Button>
      ) : unreachable ? (
        <Button variant="outline" className={entryOther} disabled={pending} onClick={onRetry}>
          {pending ? <Spinner data-icon="inline-start" /> : <RotateCw data-icon="inline-start" />}
          {t("common.retry")}
        </Button>
      ) : (
        <pre className="w-full overflow-x-auto rounded-xl bg-[light-dark(#163a9e,#0c1533)] px-4 py-3 font-mono text-[13px] leading-6 outline-white focus-visible:outline-2">{`[auth]\nissuer = "https://auth.example.com"\nconsole_app = "<app id>"`}</pre>
      )}
    </EntryPage>
  );
}
