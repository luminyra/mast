import { Button } from "@luminyra/console/ui/button";
import type { UseInfiniteQueryResult } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

// LoadOlder reads the next page of a list below the rows it adds to, so
// that the search box reaches them too.
export function LoadOlder({ list }: { list: Pick<UseInfiniteQueryResult, "hasNextPage" | "isFetchingNextPage" | "fetchNextPage"> }) {
  const { t } = useTranslation();
  if (!list.hasNextPage) return null;
  return (
    <div className="mt-4 flex justify-center">
      <Button variant="outline" size="sm" disabled={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>
        {t("table.loadOlder")}
      </Button>
    </div>
  );
}
