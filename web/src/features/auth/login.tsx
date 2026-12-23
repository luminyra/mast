import { LogIn, RotateCw } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ErrorAlert } from "@/components/error-alert";
import { passButton, passError, passHint, passOther, PassPage } from "@/components/pass-page";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";

// Login is the console's page before anyone is signed in. Signing in
// happens at ward, so all it has is the way there, or how to set one up.
export function Login({ ward, pending, error, unreachable, onRetry, onWard }: { ward: { issuer: string } | null; pending: boolean; error?: string; unreachable: boolean; onRetry: () => void; onWard: () => void }) {
  const { t } = useTranslation();
  return (
    <PassPage title={t("login.title")}>
      <div>
        <h1 className="text-title md:text-[2.75rem] md:leading-tight">{t("login.title")}</h1>
        <p className={`mt-2 text-pretty ${passHint}`}>{ward ? t("login.wardHint") : unreachable ? t("login.unreachableHint") : t("login.unconfigured")}</p>
      </div>
      <ErrorAlert error={error} className={passError} />
      {ward ? (
        <Button className={passButton} disabled={pending} onClick={onWard}>
          {pending ? <Spinner data-icon="inline-start" /> : <LogIn data-icon="inline-start" />}
          {t("login.withWard")}
        </Button>
      ) : unreachable ? (
        <Button variant="outline" className={passOther} disabled={pending} onClick={onRetry}>
          {pending ? <Spinner data-icon="inline-start" /> : <RotateCw data-icon="inline-start" />}
          {t("common.retry")}
        </Button>
      ) : (
        <pre className="w-full overflow-x-auto rounded-xl bg-[light-dark(#163a9e,#0c1533)] px-4 py-3 font-mono text-[13px] leading-6 outline-white focus-visible:outline-2">{`[auth]\nissuer = "https://auth.example.com"\nconsole_app = "<app id>"`}</pre>
      )}
    </PassPage>
  );
}
