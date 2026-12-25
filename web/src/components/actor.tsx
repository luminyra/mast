import { Hint } from "@luminyra/console/when";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";

// Actor is who did something. mast keeps ward's user IDs, not names, so
// anyone but the one signed in shows as the end of their ID.
export function Actor({ id, kind }: { id: string; kind?: string }) {
  const { t } = useTranslation();
  const { me } = useSession();
  if (!id) return <span className="text-muted-foreground">—</span>;
  if (id === me.subject) return <span>{t("common.you")}</span>;
  if (/^[0-9a-f]{8}-[0-9a-f-]{27}$/i.test(id)) {
    return (
      <Hint content={id}>
        <span className="whitespace-nowrap">
          {t("common.user")} <span className="font-mono text-[0.92em]">…{id.slice(-6)}</span>
        </span>
      </Hint>
    );
  }
  // A key is named after its app: key:<app>/<name>, read_key:<app>/<env>/<name>.
  const key = /^(?:key:[^/]+|read_key:[^/]+\/[^/]+)\/(.+)$/.exec(id);
  if (key) {
    return (
      <Hint content={id}>
        <span className="break-all">
          {t("common.key")} <span className="font-medium">{key[1]}</span>
        </span>
      </Hint>
    );
  }
  return (
    <span className="break-all">
      {kind && kind !== "user" && <span className="text-muted-foreground">{kind} </span>}
      <span className="font-mono text-[0.95em]">{id}</span>
    </span>
  );
}
