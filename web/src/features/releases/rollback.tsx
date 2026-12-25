import { zodResolver } from "@hookform/resolvers/zod";
import { FormDialog } from "@luminyra/console/form-dialog";
import { Button } from "@luminyra/console/ui/button";
import { When } from "@luminyra/console/when";
import { useNavigate } from "@tanstack/react-router";
import { History } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Actor } from "@/components/actor";
import { SwitchField, TextField } from "@/components/fields";
import { Note } from "@/components/note";
import { api, envPath, type Release } from "@/lib/api";
import { killedFlags } from "@/lib/doc";
import type { Workspace } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// Rollback publishes an old release's document again, as a new release, in
// which the flags that are killed now stay so. Past a release that mast cannot
// read it asks once more, as nobody can see what of that is lost.
export function Rollback({ version, workspace: w, label }: { version: number; workspace: Workspace; label?: string }) {
  const { t } = useTranslation();
  const scope = useScope();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const lost = w.unreadable;
  const killed = killedFlags(w.live);
  const form = useForm({
    resolver: zodResolver(z.object({ comment: z.string().trim().max(500), sure: z.boolean().refine((v) => v || !lost, { error: () => t("releases.confirmLost") }) })),
    defaultValues: { comment: "", sure: false },
  });
  return (
    <FormDialog
      form={form}
      trigger={
        <Button variant="outline" size={label ? "sm" : "default"}>
          <History data-icon="inline-start" />
          {label ?? t("releases.rollback")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        form.reset();
        setOpen(next);
      }}
      title={t("releases.rollbackTitle", { version, env: scope.env })}
      description={t(lost ? "releases.rollbackPast" : "releases.rollbackHint", { version, active: lost ? lost.version : w.active.version, next: Number(lost?.version ?? w.active.version) + 1 })}
      submitLabel={t("releases.rollback")}
      done={t("releases.rolledBack")}
      destructive={!!lost}
      onSubmit={async ({ comment }) => {
        const r = await api.post<Release>(envPath(scope, "/releases:rollback"), { targetVersion: String(version), comment, ...(lost && { overUnreadableVersion: lost.version }) });
        void navigate({ to: scope.to(`releases/${r.version}`) });
      }}
    >
      {lost && (
        <Note tone="warning">
          {t("releases.lost", { version: lost.version })}
          <span className="mt-1 block text-muted-foreground">
            <Actor id={lost.publishedBy} /> · <When value={lost.publishedAt ?? undefined} />
            {lost.comment && ` · ${lost.comment}`}
          </span>
        </Note>
      )}
      {killed.length > 0 && (
        <Note>
          {t("releases.staysKilled")} <span className="font-mono text-[13px] break-words">{killed.join(", ")}</span>
        </Note>
      )}
      <TextField control={form.control} name="comment" label={t("releases.comment")} placeholder={t("releases.rollbackPlaceholder")} description={t("releases.commentNote")} />
      {lost && <SwitchField control={form.control} name="sure" label={t("releases.sure", { version: lost.version })} />}
    </FormDialog>
  );
}
