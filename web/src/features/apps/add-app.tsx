import { zodResolver } from "@hookform/resolvers/zod";
import { FormDialog } from "@luminyra/console/form-dialog";
import { Button } from "@luminyra/console/ui/button";
import { useNavigate } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { type ReactElement, useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { TextField } from "@/components/fields";
import { useSession } from "@/context/session";
import { adminPath, api } from "@/lib/api";
import { scopePath } from "@/lib/scope";

// AddApp has mast serve another app of ward, and goes on to its settings.
export function AddApp({ trigger }: { trigger?: ReactElement }) {
  const { t } = useTranslation();
  const { refresh } = useSession();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(z.object({ appId: z.string().trim().min(1) })), defaultValues: { appId: "" } });
  return (
    <FormDialog
      form={form}
      trigger={trigger ?? <Button><Plus data-icon="inline-start" />{t("apps.add")}</Button>}
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset();
        setOpen(next);
      }}
      title={t("apps.add")}
      description={t("apps.addHint")}
      submitLabel={t("apps.add")}
      done={t("apps.added")}
      onSubmit={async ({ appId }) => {
        await api.post(adminPath(), { appId });
        await refresh();
        void navigate({ to: scopePath({ app: appId, env: "prod" }, "settings") as "/" });
      }}
    >
      <TextField control={form.control} name="appId" mono label={t("apps.id")} description={t("apps.idHint")} />
    </FormDialog>
  );
}
