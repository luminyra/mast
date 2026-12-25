import { Button } from "@luminyra/console/ui/button";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { Raw } from "@/components/raw";
import { ApiError, isConflict } from "@/lib/api";

// Reload stands under an error that says things changed since the page read
// them: it reads them again, and onDone puts away the form that was about the
// old ones.
export function Reload({ onDone }: { onDone?: () => void }) {
  const { t } = useTranslation();
  const queries = useQueryClient();
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      className="mt-2 flex w-fit"
      onClick={() => {
        void queries.invalidateQueries();
        onDone?.();
      }}
    >
      {t("common.reload")}
    </Button>
  );
}

// errorAction is what stands under an error of mast's: its own words, and a
// way to read the page again after a conflict.
export const errorAction = (error: Error, done?: () => void) => (
  <>
    {error instanceof ApiError && error.raw && <Raw className="mt-1.5">{error.raw}</Raw>}
    {isConflict(error) && <Reload onDone={done} />}
  </>
);
