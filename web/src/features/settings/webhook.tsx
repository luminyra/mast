import { zodResolver } from "@hookform/resolvers/zod";
import { CheckList } from "@luminyra/console/check-list";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { Facts } from "@luminyra/console/facts";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { SecretDialog } from "@luminyra/console/secret-dialog";
import { Row } from "@luminyra/console/section";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Field, FieldLabel } from "@luminyra/console/ui/field";
import { When } from "@luminyra/console/when";
import { useId, useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { SwitchField, TextField } from "@/components/fields";
import { Note } from "@/components/note";
import { useSession } from "@/context/session";
import { adminPath, api, type App, type Webhook as Hook } from "@/lib/api";
import { useApps } from "@/lib/apps";
import { chosen, eventTypes, picked } from "@/lib/webhook";

interface Saved {
  secret?: string;
}

// Webhook is where the app's events are posted, and the secret that signs
// them, which is shown when it is made and never after.
export function Webhook({ app }: { app: App }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const { name } = useApps()(app.appId);
  const [made, setMade] = useState<string | null>(null);
  const w = app.webhook;
  return (
    <Row title={t("webhook.title")} description={t("webhook.description")}>
      <div className="flex flex-col gap-4">
        {w?.problem && <Note tone="warning">{t("webhook.problem")}</Note>}
        {w ? (
          <Facts
            align="end"
            items={[
              [t("settings.status"), w.enabled ? <Badge variant="success">{t("settings.on")}</Badge> : <Badge variant="secondary" className="h-6 px-2.5">{t("apps.off")}</Badge>],
              [t("webhook.url"), <span className="font-mono text-[13px] break-all">{w.urlHint || "—"}</span>],
              [t("nav.pages.events"), w.eventTypes?.length ? <span className="flex flex-wrap justify-end gap-1.5">{w.eventTypes.map((e) => <Badge key={e} variant="secondary" className="font-mono">{e}</Badge>)}</span> : t("settings.everyEvent")],
              [t("webhook.secret"), <span className="font-mono text-[13px]">{w.secretHint || "—"}</span>],
              w.previousSecretUntil ? [t("webhook.previous"), <When value={w.previousSecretUntil} />] : false,
            ]}
          />
        ) : (
          <p className="text-sm text-muted-foreground">{t("webhook.none")}</p>
        )}
        {me.settings && (
          <div className="flex flex-wrap items-center gap-2">
            <Edit app={app.appId} hook={w} onMade={setMade} />
            {w && !w.problem && <Rotate app={app.appId} onMade={setMade} />}
            {w && (
              <ConfirmDialog
                trigger={<Button size="sm" variant="quietDanger">{t("webhook.remove")}</Button>}
                title={t("webhook.removeTitle", { name })}
                description={t("webhook.removeConfirm")}
                confirmLabel={t("webhook.remove")}
                done={t("webhook.removed")}
                onConfirm={() => api.del(adminPath(app.appId, "/webhook"))}
              />
            )}
          </div>
        )}
      </div>
      <SecretDialog value={made} title={t("webhook.made")} description={t("webhook.madeHint")} onClose={() => setMade(null)} />
    </Row>
  );
}

function Edit({ app, hook, onMade }: { app: string; hook?: Hook; onMade: (secret: string) => void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const values = () => ({ enabled: hook?.enabled ?? true, url: "", events: picked(hook?.eventTypes) });
  const form = useForm({ resolver: zodResolver(z.object({ enabled: z.boolean(), url: hook && !hook.problem ? z.string().trim() : z.string().trim().min(1), events: z.array(z.string()).min(1, { error: () => t("webhook.pickOne") }) })), defaultValues: values() });
  const url = useWatch({ control: form.control, name: "url" });
  return (
    <FormDialog
      form={form}
      trigger={<Button size="sm" variant="outline">{t(hook ? "webhook.edit" : "webhook.setUp")}</Button>}
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset(values());
        setOpen(next);
      }}
      title={t(hook ? "webhook.edit" : "webhook.setUp")}
      onSubmit={async (v) => {
        const { secret } = await api.put<Saved>(adminPath(app, "/webhook"), { enabled: v.enabled, url: v.url, eventTypes: chosen(v.events), revision: hook?.revision ?? "0" });
        if (secret) onMade(secret);
      }}
    >
      <TextField control={form.control} name="url" label={t("webhook.url")} description={t(hook && !hook.problem ? "webhook.urlKeep" : "webhook.urlHint")} mono placeholder={hook?.urlHint || "https://shop.example.com/hooks/mast"} />
      {hook && (hook.problem || url.trim()) && <Note tone="warning">{t("webhook.newSecret")}</Note>}
      <FormField control={form.control} name="events" label={t("nav.pages.events")}>
        {(field) => <CheckList value={field.value} onChange={field.onChange} items={eventTypes.map((value) => ({ value, label: t(`webhook.types.${value.replaceAll(".", "_") as "flag_killed"}`), hint: value }))} />}
      </FormField>
      <SwitchField control={form.control} name="enabled" label={t("webhook.enabled")} description={t("webhook.enabledHint")} />
    </FormDialog>
  );
}

const overlaps = [0, 1, 24, 72, 168] as const;

function Rotate({ app, onMade }: { app: string; onMade: (secret: string) => void }) {
  const { t } = useTranslation();
  const id = useId();
  const [overlap, setOverlap] = useState("24");
  return (
    <ConfirmDialog
      trigger={<Button size="sm" variant="outline">{t("webhook.rotate")}</Button>}
      title={t("webhook.rotate")}
      description={t("webhook.rotateConfirm")}
      confirmLabel={t("webhook.rotate")}
      done={null}
      onConfirm={async () => {
        const { secret } = await api.post<Saved>(adminPath(app, "/webhook:rotateSecret"), { overlapHours: Number(overlap) });
        if (secret) onMade(secret);
      }}
    >
      <Field>
        <FieldLabel htmlFor={id}>{t("webhook.overlap")}</FieldLabel>
        <SelectDropdown id={id} value={overlap} onChange={setOverlap} items={overlaps.map((h) => ({ value: String(h), label: h === 0 ? t("webhook.overlapNone") : h < 48 ? t("webhook.overlapHours", { count: h }) : t("webhook.overlapDays", { count: h / 24 }) }))} />
      </Field>
    </ConfirmDialog>
  );
}
