import { Button } from "@luminyra/console/ui/button";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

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
