import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { Row } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Note } from "@/components/note";
import { useSession } from "@/context/session";
import { adminPath, api, type App } from "@/lib/api";

// WardKey is the key with which mast asks ward who of the app's users was
// deleted. It is written and never read.
export function WardKey({ app }: { app: App }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(z.object({ key: z.string().trim().min(1) })), defaultValues: { key: "" } });
  const set = (key: string) => api.post(adminPath(app.appId, ":setWardKey"), { key });
  const label = t(app.wardKeyHint ? "wardKey.replace" : "wardKey.set");
  return (
    <Row title={t("wardKey.title")} description={t("wardKey.description")}>
      <div className="flex flex-col gap-4 text-sm">
        {app.wardKeyProblem && <Note tone="warning">{t("wardKey.problem")}</Note>}
        <div className="flex flex-wrap items-center gap-2">
          <span className={app.wardKeyHint ? "mr-1 font-mono text-[13px]" : "mr-1 text-muted-foreground"}>{app.wardKeyHint || t("wardKey.none")}</span>
          {me.settings && (
            <FormDialog
              form={form}
              trigger={<Button size="sm" variant="outline">{label}</Button>}
              open={open}
              onOpenChange={(next) => {
                if (next) form.reset();
                setOpen(next);
              }}
              title={label}
              description={t("wardKey.checked")}
              onSubmit={(v) => set(v.key)}
            >
              <FormField control={form.control} name="key" label={t("wardKey.label")}>
                {(field) => <Input {...field} type="password" autoComplete="new-password" spellCheck={false} placeholder="rk_…" />}
              </FormField>
            </FormDialog>
          )}
          {me.settings && app.wardKeyHint && <ConfirmDialog trigger={<Button size="sm" variant="quietDanger">{t("wardKey.remove")}</Button>} title={t("wardKey.removeTitle")} description={t("wardKey.removeConfirm")} confirmLabel={t("wardKey.remove")} onConfirm={() => set("")} />}
        </div>
      </div>
    </Row>
  );
}
