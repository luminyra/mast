import { LogIn, RotateCw } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ErrorAlert } from "@/components/error-alert";
import { PassPage } from "@/components/pass-page";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";

// Login is the console's page before anyone is signed in. Signing in
// happens at ward, so all it has is the way there, or how to set one up.
export function Login({ ward, pending, error, unreachable, onRetry, onWard }: { ward: { issuer: string } | null; pending: boolean; error?: string; unreachable: boolean; onRetry: () => void; onWard: () => void }) {
  const { t } = useTranslation();
  return (
    <PassPage title={t("login.title")}>
      <div>
        <h1 className="text-title">{t("login.title")}</h1>
        <p className="mt-1.5 text-sm text-pretty text-muted-foreground">{ward ? t("login.wardHint") : unreachable ? t("login.unreachableHint") : t("login.unconfigured")}</p>
      </div>
      <ErrorAlert error={error} />
      {ward ? (
        <Button size="lg" disabled={pending} onClick={onWard}>
          {pending ? <Spinner data-icon="inline-start" /> : <LogIn data-icon="inline-start" />}
          {t("login.withWard")}
        </Button>
      ) : unreachable ? (
        <Button size="lg" variant="outline" disabled={pending} onClick={onRetry}>
          {pending ? <Spinner data-icon="inline-start" /> : <RotateCw data-icon="inline-start" />}
          {t("common.retry")}
        </Button>
      ) : (
        <pre className="w-full overflow-x-auto rounded-lg bg-muted px-4 py-3 font-mono text-xs leading-5">{`[auth]\nissuer = "https://auth.example.com"\nconsole_app = "<app id>"`}</pre>
      )}
    </PassPage>
  );
}
