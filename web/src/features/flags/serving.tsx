import { Badge } from "@luminyra/console/ui/badge";
import { useTranslation } from "react-i18next";

import type { Flag } from "@/lib/doc";

// Serving says in a word what callers get from the live release.
export function Serving({ flag }: { flag?: Flag }) {
  const { t } = useTranslation();
  if (!flag) return <span className="text-muted-foreground">{t("flags.notLive")}</span>;
  if (flag.killed) return <Badge variant="destructive">{t("flags.killed")}</Badge>;
  const rules = flag.rules?.length ?? 0;
  return (
    <span className="flex flex-wrap items-center gap-x-2">
      <span className="font-mono text-[13px]">{flag.default}</span>
      {rules > 0 && <span className="text-xs text-muted-foreground">{t("flags.rulesCount", { count: rules })}</span>}
    </span>
  );
}
