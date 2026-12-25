import { CopyButton } from "@luminyra/console/copy-button";
import { Facts } from "@luminyra/console/facts";
import { FormDialog } from "@luminyra/console/form-dialog";
import { SecretDialog } from "@luminyra/console/secret-dialog";
import { Row } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Plus } from "lucide-react";
import { useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";

import { ChoiceField, SelectField } from "@/components/fields";
import { Note } from "@/components/note";
import { useApps } from "@/lib/apps";
import type { AppKey } from "@/lib/api";
import { type KeyKind, keyEnvs, keyLine, keyName, newKey } from "@/lib/keys";
import { useScope } from "@/lib/scope";

// Keys lists the app's keys and what each may do. They are in mast's
// configuration, so a new one is made in the browser and pasted there.
export function Keys({ keys, envs }: { keys: AppKey[]; envs: string[] }) {
  const { t } = useTranslation();
  return (
    <Row title={t("keys.title")} description={t("keys.description")}>
      <div className="flex flex-col gap-4">
        {keys.length === 0 && <p className="text-sm text-muted-foreground">{t("keys.none")}</p>}
        <Facts
          align="end"
          items={keys.map((k) => [
            <span className="font-mono text-[13px] text-foreground">{keyName(k)}</span>,
            <span className="flex flex-wrap items-center justify-end gap-2">
              <Badge variant={k.kind === "read" ? "success" : "warning"}>{t(`keys.kinds.${k.kind}`)}</Badge>
              <Badge variant="outline" className={k.env && "font-mono"}>
                {k.env ?? t("keys.everyEnv")}
              </Badge>
            </span>,
          ])}
        />
        <NewKey envs={envs} />
      </div>
    </Row>
  );
}

interface Values {
  kind: KeyKind;
  env: string;
}

function NewKey({ envs }: { envs: string[] }) {
  const { t } = useTranslation();
  const { app, env } = useScope();
  const { name: appName } = useApps()(app);
  const [open, setOpen] = useState(false);
  const [made, setMade] = useState<(Values & { key: string }) | null>(null);
  const choices = keyEnvs(env, envs);
  const blank: Values = { kind: "read", env: choices[0] ?? "" };
  const form = useForm<Values>({ defaultValues: blank });
  const kind = useWatch({ control: form.control, name: "kind" });
  const line = made ? keyLine(made.kind, made.env, made.key) : "";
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
        description={t("keys.newHint")}
        submitLabel={t("keys.make")}
        done={null}
        onSubmit={async (v) => setMade({ ...v, key: newKey(v.kind) })}
      >
        <ChoiceField
          control={form.control}
          name="kind"
          label={t("keys.kind")}
          description={kind === "read" ? t("keys.readHint") : undefined}
          items={(["read", "publish"] as const).map((value) => ({ value, label: t(`keys.kinds.${value}`) }))}
        />
        {kind === "read" ? (
          <SelectField control={form.control} name="env" label={t("nav.environment")} items={choices.map((value) => ({ value, label: value }))} />
        ) : (
          <Note tone="warning">{t("keys.publishHint", { app: appName })}</Note>
        )}
      </FormDialog>
      <SecretDialog value={made?.key ?? null} title={made?.kind === "publish" ? t("keys.madePublish") : t("keys.madeRead", { env: made?.env })} description={t("keys.madeHint")} onClose={() => setMade(null)}>
        <div className="flex flex-col gap-2 text-sm">
          <p>{t("keys.paste", { app, field: line.split(" ")[0] })}</p>
          <div className="flex items-center gap-2">
            <code tabIndex={0} className="flex-1 overflow-x-auto rounded-lg border bg-muted px-3 py-2.5 font-mono text-[13px] whitespace-pre outline-ring focus-visible:outline-2">
              {line}
            </code>
            <CopyButton value={line} />
          </div>
          <p className="text-muted-foreground">{t("keys.restart")}</p>
        </div>
      </SecretDialog>
    </>
  );
}
