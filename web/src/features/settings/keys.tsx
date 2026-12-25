import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FormDialog } from "@luminyra/console/form-dialog";
import { SecretDialog } from "@luminyra/console/secret-dialog";
import { Row } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ChoiceField, SelectField, TextField } from "@/components/fields";
import { Note } from "@/components/note";
import { useSession } from "@/context/session";
import { adminPath, api, type AppKey, enc } from "@/lib/api";
import { useApps } from "@/lib/apps";
import { keyEnvs } from "@/lib/keys";
import { appKeysQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// Keys lists the app's keys and what each may do. A new one is shown once.
export function Keys({ envs }: { envs: string[] }) {
  const { t } = useTranslation();
  const { app } = useScope();
  const { me } = useSession();
  const q = useQuery(appKeysQuery(app));
  return (
    <Row title={t("keys.title")} description={t("keys.description")}>
      <div className="flex flex-col gap-4">
        <ErrorAlert error={q.error} />
        {q.isPending && <Skeleton className="h-24 w-full rounded-xl" />}
        {q.data?.length === 0 && <p className="text-sm text-muted-foreground">{t("keys.none")}</p>}
        {!!q.data?.length && (
          <ul className="divide-y rounded-xl border">
            {q.data.map((k) => (
              <Item key={k.keyId} app={app} k={k} may={me.settings} />
            ))}
          </ul>
        )}
        {me.settings && <NewKey envs={envs} />}
      </div>
    </Row>
  );
}

function Item({ app, k, may }: { app: string; k: AppKey; may: boolean }) {
  const { t } = useTranslation();
  const publish = k.kind === "APP_KEY_KIND_PUBLISH";
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 text-sm">
      <div className="flex min-w-0 flex-1 basis-48 flex-col gap-1">
        <span className="font-medium break-all">{k.name}</span>
        <span className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
          <code>{`${publish ? "mk_" : "mr_"}${k.hint}`}</code>
          {k.createdBy === "import" ? t("keys.imported") : <When value={k.createTime} />}
        </span>
      </div>
      <span className="flex flex-wrap items-center gap-2">
        <Badge variant={publish ? "warning" : "success"}>{t(`keys.kinds.${k.kind}`)}</Badge>
        <Badge variant="outline" className={k.env && "font-mono"}>
          {k.env || t("keys.everyEnv")}
        </Badge>
      </span>
      {may && (
        <ConfirmDialog
          trigger={
            <Button size="sm" variant="quietDanger" aria-label={`${t("keys.revoke")} ${k.name}`}>
              {t("keys.revoke")}
            </Button>
          }
          title={t("keys.revokeTitle", { name: k.name })}
          description={t("keys.revokeConfirm")}
          confirmLabel={t("keys.revoke")}
          done={t("keys.revoked")}
          onConfirm={() => api.del(adminPath(app, `/keys/${enc(k.keyId)}`))}
        />
      )}
    </li>
  );
}

type Kind = AppKey["kind"];
const kinds: [Kind, Kind] = ["APP_KEY_KIND_READ", "APP_KEY_KIND_PUBLISH"];

function NewKey({ envs }: { envs: string[] }) {
  const { t } = useTranslation();
  const { app, env } = useScope();
  const { name: appName } = useApps()(app);
  const [open, setOpen] = useState(false);
  const [made, setMade] = useState<{ name: string; secret: string } | null>(null);
  const choices = keyEnvs(env, envs);
  const blank = { name: "", kind: "APP_KEY_KIND_READ" as Kind, env: choices[0] ?? "" };
  const form = useForm({
    resolver: zodResolver(z.object({ name: z.string().trim().min(1).max(64), kind: z.enum(kinds), env: z.string() })),
    defaultValues: blank,
  });
  const kind = useWatch({ control: form.control, name: "kind" });
  return (
    <>
      <FormDialog
        form={form}
        trigger={
          <Button variant="outline" size="sm" className="w-fit">
            <Plus data-icon="inline-start" />
            {t("keys.new")}
          </Button>
        }
        open={open}
        onOpenChange={(next) => {
          if (next) form.reset(blank);
          setOpen(next);
        }}
        title={t("keys.new")}
        submitLabel={t("keys.make")}
        done={null}
        onSubmit={async (v) => {
          const { secret } = await api.post<{ secret: string }>(adminPath(app, "/keys"), { ...v, env: v.kind === "APP_KEY_KIND_READ" ? v.env : "" });
          setMade({ name: v.name, secret });
        }}
      >
        <TextField control={form.control} name="name" label={t("keys.name")} description={t("keys.nameHint")} placeholder="checkout" />
        <ChoiceField control={form.control} name="kind" label={t("keys.kind")} description={kind === "APP_KEY_KIND_READ" ? t("keys.readHint") : undefined} items={kinds.map((value) => ({ value, label: t(`keys.kinds.${value}`) }))} />
        {kind === "APP_KEY_KIND_READ" ? (
          <SelectField control={form.control} name="env" label={t("nav.environment")} items={choices.map((value) => ({ value, label: value }))} />
        ) : (
          <Note tone="warning">{t("keys.publishHint", { app: appName })}</Note>
        )}
      </FormDialog>
      <SecretDialog value={made?.secret ?? null} title={t("keys.made", { name: made?.name ?? "" })} description={t("keys.madeHint")} onClose={() => setMade(null)} />
    </>
  );
}
