import { useQueryClient } from "@tanstack/react-query";
import { CircleAlert } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { isConflict } from "@/lib/api";

// ErrorAlert says what failed, or nothing when nothing did. When things
// changed since the page read them it offers to read them again; onReload
// then puts away the form that was about the old ones.
export function ErrorAlert({ error, className, onReload }: { error?: Error | string | null; className?: string; onReload?: () => void }) {
  const { t } = useTranslation();
  const queries = useQueryClient();
  if (!error) return null;
  return (
    <Alert variant="destructive" className={className}>
      <CircleAlert />
      <AlertDescription className="break-words">
        {typeof error === "string" ? error : error.message}
        {isConflict(error) && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="mt-2 flex w-fit"
            onClick={() => {
              void queries.invalidateQueries();
              onReload?.();
            }}
          >
            {t("common.reload")}
          </Button>
        )}
      </AlertDescription>
    </Alert>
  );
}
