import { zodResolver } from "@hookform/resolvers/zod";
import { FormDialog } from "@luminyra/console/form-dialog";
import { Button } from "@luminyra/console/ui/button";
import { useQuery } from "@tanstack/react-query";
import { OctagonX, RotateCcw } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { TextField } from "@/components/fields";
import { api, enc, envPath } from "@/lib/api";
import { appQuery, workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

const schema = z.object({ comment: z.string().trim().max(500) });

// KillDialog throws a live flag's kill switch, or takes it back. Either
// is a release of its own at once, whatever waits in the draft.
export function KillDialog({ flagKey, killed, compact }: { flagKey: string; killed: boolean; compact?: boolean }) {
  const { t } = useTranslation();
  const scope = useScope();
  const off = useQuery(appQuery(scope.app)).data?.enabled === false;
  const beside = useQuery(workspaceQuery(scope)).data?.unreadable;
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { comment: "" } });
  // A flag is restored by a release, which cannot be made now.
  if (killed && beside) return null;
  return (
    <FormDialog
      form={form}
      trigger={
        <Button variant={compact ? (killed ? "quiet" : "quietDanger") : killed ? "outline" : "destructive"} size={compact ? "sm" : "default"}>
          {killed ? <RotateCcw data-icon="inline-start" /> : <OctagonX data-icon="inline-start" />}
          {killed ? t("flags.restore") : t("flags.kill")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        form.reset();
        setOpen(next);
      }}
      title={killed ? t("flags.restoreTitle", { key: flagKey }) : t("flags.killTitle", { key: flagKey })}
      description={beside && !off ? t("flags.killBeside", { version: beside.version, env: scope.env }) : off ? t(killed ? "flags.restoreOff" : "flags.killOff") : t(killed ? "flags.restoreHint" : "flags.killHint", { env: scope.env })}
      submitLabel={killed ? t("flags.restore") : t("flags.killNow")}
      done={beside ? t(off ? "flags.killedBesideOff" : "flags.killedBeside") : t(killed ? (off ? "flags.restoredOff" : "flags.restoredDone") : off ? "flags.killedOff" : "flags.killedDone")}
      destructive={!killed}
      onSubmit={({ comment }) => api.post(envPath(scope, `/flags/${enc(flagKey)}:kill`), { killed: !killed, comment })}
    >
      <TextField control={form.control} name="comment" label={t("releases.comment")} placeholder={killed ? t("flags.restorePlaceholder") : t("flags.killPlaceholder")} description={t(beside ? "flags.commentAudit" : "releases.commentNote")} />
    </FormDialog>
  );
}
