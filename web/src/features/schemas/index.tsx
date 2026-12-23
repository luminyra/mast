import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery } from "@tanstack/react-query";
import { Plus, Trash2, X } from "lucide-react";
import { type ReactElement, useMemo, useState } from "react";
import { useFieldArray, useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { SelectField, SwitchField, TextField } from "@/components/fields";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { TagInput } from "@/components/tag-input";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Textarea } from "@/components/ui/textarea";
import { When } from "@/components/when";
import { useSession } from "@/context/session";
import { api, appPath, enc, type FieldType, type Schema } from "@/lib/api";
import { schemasQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

const types = { SCHEMA_FIELD_TYPE_STRING: "string", SCHEMA_FIELD_TYPE_NUMBER: "number", SCHEMA_FIELD_TYPE_BOOL: "bool" } as const;

// Schemas lists what the app's events must look like. An event with a
// schema that does not fit it is rejected.
export function Schemas() {
  const { t } = useTranslation();
  const { app } = useScope();
  const { can } = useSession();
  const list = useQuery(schemasQuery(app));
  const col = columns<Schema>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("events.event")} />,
      cell: ({ row: { original: s } }) => (
        <span className="flex min-w-0 flex-col items-start">
          <Editor schema={s} trigger={<button type="button" className="rounded-sm text-left font-mono text-[13px] font-medium break-all text-link outline-ring focus-visible:outline-2">{s.name}</button>} />
          {s.description && <span className="line-clamp-1 max-w-md text-xs font-normal text-muted-foreground">{s.description}</span>}
        </span>
      ),
    }),
    col.display({
      id: "fields",
      header: t("schemas.fields"),
      meta: { wide: true },
      cell: ({ row: { original: s } }) =>
        s.fields.length === 0 ? (
          <span className="text-muted-foreground">—</span>
        ) : (
          <span className="flex max-w-lg flex-wrap gap-1.5">
            {s.fields.map((f) => (
              <Badge key={f.name} variant="secondary" className="font-mono">
                {f.name}
                {f.required ? "" : "?"}
                <span className="text-muted-foreground">{types[f.type]}</span>
              </Badge>
            ))}
          </span>
        ),
    }),
    col.accessor((s) => (s.strict ? 1 : 0), { id: "strict", header: ({ column }) => <DataTableColumnHeader column={column} title={t("schemas.other")} />, cell: ({ row }) => (row.original.strict ? t("schemas.refused") : t("schemas.kept")) }),
    col.display({ id: "updated", header: t("schemas.updated"), cell: ({ row }) => <When value={row.original.updatedAt} ago /> }),
    col.display({
      id: "actions",
      cell: ({ row: { original: s } }) =>
        can("editor") && (
          <ConfirmDialog
            trigger={
              <Button variant="quietDanger" size="icon-sm" aria-label={t("common.removeItem", { name: s.name })}>
                <Trash2 />
              </Button>
            }
            description={t("schemas.deleteConfirm", { name: s.name })}
            onConfirm={() => api.del(appPath(app, `/schemas/${enc(s.name)}`))}
          />
        ),
    }),
  ]);
  return (
    <>
      <PageHeader
        wide
        title={t("nav.pages.schemas")}
        description={t("schemas.description")}
        actions={
          can("editor") && (
            <Editor
              trigger={
                <Button>
                  <Plus data-icon="inline-start" />
                  {t("schemas.new")}
                </Button>
              }
            />
          )
        }
      />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(s) => s.name} data={list.data} loading={list.isPending} search={list.data?.length ? t("schemas.search") : undefined} sorting={[{ id: "name", desc: false }]} empty={t("schemas.empty")} />
      </Card>
    </>
  );
}

interface Values {
  name: string;
  description: string;
  strict: boolean;
  fields: { name: string; type: FieldType; required: boolean; enumValues: string[] }[];
}

const values = (s?: Schema): Values => ({ name: s?.name ?? "", description: s?.description ?? "", strict: s?.strict ?? false, fields: s?.fields.map((f) => ({ ...f, enumValues: f.enumValues ?? [] })) ?? [] });

function Editor({ schema: s, trigger }: { schema?: Schema; trigger: ReactElement }) {
  const { t, i18n } = useTranslation();
  const { app } = useScope();
  const { can } = useSession();
  const editor = can("editor");
  const [open, setOpen] = useState(false);
  const taken = useQuery(schemasQuery(app)).data;
  const shape = useMemo(
    () =>
      z
        .object({
          name: z.string().trim().min(1, t("form.required")).max(128),
          description: z.string().trim(),
          strict: z.boolean(),
          fields: z.array(z.object({ name: z.string().trim().min(1, t("form.required")), type: z.enum(["SCHEMA_FIELD_TYPE_STRING", "SCHEMA_FIELD_TYPE_NUMBER", "SCHEMA_FIELD_TYPE_BOOL"]), required: z.boolean(), enumValues: z.array(z.string()) })),
        })
        .superRefine((v, ctx) => {
          if (!s && taken?.some((o) => o.name === v.name)) ctx.addIssue({ code: "custom", message: t("schemas.taken"), path: ["name"] });
          v.fields.forEach((f, i) => {
            if (f.name && v.fields.findIndex((o) => o.name === f.name) < i) ctx.addIssue({ code: "custom", message: t("form.duplicate"), path: ["fields", i, "name"] });
          });
        }),
    [t, i18n.resolvedLanguage, s, taken],
  );
  const form = useForm<Values>({ resolver: zodResolver(shape), defaultValues: values(s), disabled: !editor });
  const list = useFieldArray({ control: form.control, name: "fields" });
  const fields = useWatch({ control: form.control, name: "fields" });
  return (
    <FormDialog
      wide
      readOnly={!editor}
      form={form}
      trigger={trigger}
      open={open}
      onOpenChange={(next) => {
        form.reset(values(s));
        setOpen(next);
      }}
      title={s?.name ?? t("schemas.new")}
      description={t("schemas.editHint")}
      onSubmit={(v) =>
        api.put(appPath(app, `/schemas/${enc(v.name)}`), {
          description: v.description,
          strict: v.strict,
          fields: v.fields.map((f) => ({ ...f, enumValues: f.type === "SCHEMA_FIELD_TYPE_STRING" ? f.enumValues : [] })),
        })
      }
    >
      {!s && <TextField control={form.control} name="name" label={t("schemas.name")} mono placeholder="order.paid" />}
      <FormField control={form.control} name="description" label={t("flags.descriptionLabel")}>
        {(field) => <Textarea {...field} />}
      </FormField>
      <SwitchField control={form.control} name="strict" label={t("schemas.strict")} description={t("schemas.strictNote")} />
      <fieldset className="flex flex-col gap-3">
        <legend className="mb-3 text-sm font-medium">{t("schemas.fields")}</legend>
        {list.fields.length === 0 && <p className="text-sm text-muted-foreground">{t("schemas.noFields")}</p>}
        {list.fields.map((f, i) => (
          <div key={f.id} className="grid grid-cols-[minmax(0,1fr)_7.5rem_2.5rem] items-start gap-x-2 gap-y-3 rounded-2xl border p-4">
            <TextField control={form.control} name={`fields.${i}.name`} ariaLabel={t("common.name")} mono placeholder={t("common.name")} />
            <SelectField control={form.control} name={`fields.${i}.type`} ariaLabel={t("flags.type")} items={Object.entries(types).map(([value, label]) => ({ value, label }))} />
            {editor && (
              <Button type="button" variant="quietDanger" size="icon" aria-label={t("common.removeItem", { name: fields[i]?.name ?? "" })} onClick={() => list.remove(i)}>
                <X />
              </Button>
            )}
            {fields[i]?.type === "SCHEMA_FIELD_TYPE_STRING" && (
              <FormField control={form.control} name={`fields.${i}.enumValues`} className="col-span-3">
                {(field) => <TagInput id={field.id} value={field.value} onChange={field.onChange} mono disabled={!editor} aria-label={t("schemas.enum")} placeholder={t("schemas.enum")} />}
              </FormField>
            )}
            <SwitchField control={form.control} name={`fields.${i}.required`} label={t("schemas.required")} className="col-span-3" />
          </div>
        ))}
        {editor && (
          <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => list.append({ name: "", type: "SCHEMA_FIELD_TYPE_STRING", required: true, enumValues: [] })}>
            <Plus />
            {t("schemas.addField")}
          </Button>
        )}
      </fieldset>
    </FormDialog>
  );
}
