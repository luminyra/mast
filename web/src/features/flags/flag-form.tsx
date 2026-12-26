import { zodResolver } from "@hookform/resolvers/zod";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FormField } from "@luminyra/console/form-field";
import { Row, Settings } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { FieldGroup } from "@luminyra/console/ui/field";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Textarea } from "@luminyra/console/ui/textarea";
import { useMutation } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, Plus, Trash2, X } from "lucide-react";
import { useEffect, useMemo, useRef } from "react";
import { type Control, useFieldArray, useForm, type UseFormReturn, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { ChoiceField, MomentField, SelectField, SwitchField, TextField } from "@/components/fields";
import { TagInput } from "@luminyra/console/tag-input";
import { Unsaved } from "@luminyra/console/unsaved";
import { useSession } from "@/context/session";
import { flagSchema, type FormValues } from "@/features/flags/schema";
import { type Doc, type Flag, type FlagType, flagTypes, listConditions, variantsOf } from "@/lib/doc";
import { blankRule, startingVariants, toFlag, toForm } from "@/lib/flag-form";

type Form = UseFormReturn<FormValues>;
type C = Control<FormValues>;

// FlagForm edits a flag as a form: what it is, its variants, and the
// rules that pick one. Saving writes it to the draft; nothing is live
// until the draft is published.
export function FlagForm({ doc, name, flag, create, onSave, onDirty }: { doc: Doc; name?: string; flag?: Flag; create?: boolean; onSave: (key: string, flag: Flag) => Promise<unknown>; onDirty?: (dirty: boolean) => void }) {
  const { t, i18n } = useTranslation();
  const { can } = useSession();
  const schema = useMemo(() => flagSchema(t, create ? Object.keys(doc.flags) : null), [t, create, doc, i18n.resolvedLanguage]);
  const defaults = useMemo<FormValues>(() => ({ key: name ?? "", ...toForm(flag ?? { default: "off" }) }), [name, flag]);
  const form = useForm<FormValues>({ resolver: zodResolver(schema), defaultValues: defaults, disabled: !can("editor") });
  const saved = useRef(false);
  const save = useMutation({
    mutationFn: async ({ key, ...f }: FormValues) => {
      // A new flag goes on to its own address by itself.
      saved.current = !!create;
      try {
        await onSave(key.trim(), toFlag(f, flag));
      } catch (e) {
        saved.current = false;
        throw e;
      }
    },
    meta: { inline: true },
    onSuccess: () => toast.success(t("draft.savedTo")),
  });
  const { isDirty: dirty, submitCount, isValid } = form.formState;
  useEffect(() => onDirty?.(dirty), [dirty]);
  const type = useWatch({ control: form.control, name: "type" });
  const retype = (next: FlagType) => {
    if (next === type) return;
    const variants = startingVariants(next);
    form.setValue("type", next, { shouldDirty: true });
    form.setValue("variants", variants, { shouldDirty: true });
    form.setValue("default", variants[0].name, { shouldDirty: true });
  };
  return (
    <form noValidate onSubmit={form.handleSubmit((v) => save.mutate(v))}>
      <Unsaved dirty={can("editor") && dirty} saved={saved} />
      <Settings>
        <Row title={t("flags.about")} description={create ? t("flags.keyNote") : undefined}>
          <FieldGroup className="gap-5">
            {create && <TextField control={form.control} name="key" label={t("flags.key")} mono placeholder="checkout.new-flow" />}
            <FormField control={form.control} name="description" label={t("flags.descriptionLabel")}>
              {(field) => <Textarea {...field} placeholder={t("flags.descriptionPlaceholder")} />}
            </FormField>
            <FormField control={form.control} name="type" label={t("flags.type")} description={create ? undefined : t("flags.typeNote")}>
              {() => <Types value={type} disabled={!can("editor")} onChange={retype} />}
            </FormField>
            <SwitchField control={form.control} name="serverOnly" label={t("flags.serverOnly")} description={t("flags.serverOnlyNote")} />
          </FieldGroup>
        </Row>
        <Variants form={form} type={type} />
        <Rules form={form} />
        <Requires control={form.control} doc={doc} name={name} />
        <Row title={t("flags.rollout")} description={t("flags.rolloutHint")}>
          <FieldGroup className="gap-5">
            <div className="grid gap-5 sm:grid-cols-2">
              <TextField control={form.control} name="bucketBy" label={t("flags.bucketBy")} placeholder="subject" mono description={t("flags.bucketByNote")} />
              <TextField control={form.control} name="salt" label={t("flags.salt")} placeholder={name ?? t("flags.key")} mono description={t("flags.saltNote")} />
            </div>
            <div className="grid gap-5 sm:grid-cols-2">
              <MomentField control={form.control} name="after" label={t("flags.after")} />
              <MomentField control={form.control} name="before" label={t("flags.before")} />
            </div>
            <p className="-mt-2 text-sm text-muted-foreground">{t("flags.windowNote", { zone: Intl.DateTimeFormat().resolvedOptions().timeZone })}</p>
          </FieldGroup>
        </Row>
      </Settings>
      {can("editor") && (create || dirty) && (
        <div className="sticky bottom-4 z-10 mb-8 flex flex-col gap-3 rounded-xl border bg-popover p-3 pl-5 shadow-lg">
          <ErrorAlert error={save.error} />
          <div className="flex flex-wrap items-center gap-2">
            <span className="mr-auto text-sm text-muted-foreground">{submitCount > 0 && !isValid ? <span className="text-destructive">{t("flags.invalid")}</span> : t("flags.saveHint")}</span>
            {dirty && (
              <Button type="button" variant="ghost" onClick={() => { form.reset(); save.reset(); }}>
                {t("common.discard")}
              </Button>
            )}
            <Button type="submit" disabled={save.isPending}>
              {save.isPending && <Spinner />}
              {t("draft.save")}
            </Button>
          </div>
        </div>
      )}
    </form>
  );
}

function Types({ value, onChange, disabled }: { value: FlagType; onChange: (t: FlagType) => void; disabled?: boolean }) {
  const { t } = useTranslation();
  return (
    <div role="radiogroup" aria-label={t("flags.type")} className="flex flex-wrap gap-2">
      {flagTypes.map((x) => (
        <Button key={x} type="button" role="radio" aria-checked={x === value} variant="outline" size="sm" disabled={disabled} onClick={() => onChange(x)} className="aria-checked:border-primary aria-checked:bg-brand-wash aria-checked:text-brand-ink">
          {t(`flags.types.${x}`)}
        </Button>
      ))}
    </div>
  );
}

// useVariantNames are the names the form's variants have right now.
function useVariantNames(control: C): string[] {
  const variants = useWatch({ control, name: "variants" });
  return [...new Set((variants ?? []).map((v) => v.name.trim()).filter(Boolean))];
}

const options = (names: string[], picked?: string) => [...new Set([...names, ...(picked ? [picked] : [])])].map((n) => ({ value: n, label: n }));

function Variants({ form: { control, formState }, type }: { form: Form; type: FlagType }) {
  const { t } = useTranslation();
  const { can } = useSession();
  const list = useFieldArray({ control, name: "variants" });
  const names = useVariantNames(control);
  const problem = formState.errors.variants?.root?.message ?? formState.errors.variants?.message;
  return (
    <Row title={t("flags.variants")} description={t("flags.variantsHint")}>
      <FieldGroup className="gap-5">
        <ul className="flex flex-col gap-3">
          {list.fields.map((f, i) => (
            <li key={f.id} className="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)_2.5rem] items-start gap-2">
              <TextField control={control} name={`variants.${i}.name`} ariaLabel={t("common.name")} mono placeholder={t("common.name")} />
              {type === "bool" ? (
                <SelectField control={control} name={`variants.${i}.value`} ariaLabel={t("flags.value")} items={["true", "false"].map((v) => ({ value: v, label: v }))} />
              ) : type === "json" ? (
                <FormField control={control} name={`variants.${i}.value`}>
                  {(field) => <Textarea {...field} spellCheck={false} aria-label={t("flags.value")} className="min-h-10 font-mono" />}
                </FormField>
              ) : (
                <TextField control={control} name={`variants.${i}.value`} ariaLabel={t("flags.value")} mono placeholder={t("flags.value")} />
              )}
              {can("editor") && list.fields.length > 1 && (
                <Button type="button" variant="quietDanger" size="icon" aria-label={t("common.removeItem", { name: names[i] ?? "" })} onClick={() => list.remove(i)}>
                  <Trash2 />
                </Button>
              )}
            </li>
          ))}
        </ul>
        {problem && <p className="text-sm text-destructive">{problem}</p>}
        {can("editor") && (
          <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => list.append({ name: "", value: type === "bool" ? "true" : type === "json" ? "{}" : type === "string" ? "" : "0" })}>
            <Plus />
            {t("flags.addVariant")}
          </Button>
        )}
        <DefaultVariant control={control} names={names} />
      </FieldGroup>
    </Row>
  );
}

function DefaultVariant({ control, names }: { control: C; names: string[] }) {
  const { t } = useTranslation();
  const value = useWatch({ control, name: "default" });
  return <SelectField control={control} name="default" label={t("flags.default")} description={t("flags.defaultNote")} items={options(names, value)} className="max-w-xs" />;
}

function Rules({ form }: { form: Form }) {
  const { t } = useTranslation();
  const { can } = useSession();
  const { control, getValues } = form;
  const list = useFieldArray({ control, name: "rules" });
  const names = useVariantNames(control);
  const add = () => {
    const ids = new Set(getValues("rules").map((r) => r.id));
    let n = list.fields.length + 1;
    while (ids.has(`rule-${n}`)) n++;
    const other = names.find((v) => v !== getValues("default")) ?? names[0] ?? "";
    list.append(blankRule(n, other));
  };
  return (
    <section aria-label={t("flags.rules")} className="flex flex-col gap-4 px-4 py-5 sm:px-5 sm:py-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="max-w-2xl">
          <h2 className="text-section">{t("flags.rules")}</h2>
          <p className="mt-0.5 text-sm text-pretty text-muted-foreground">{t("flags.rulesHint")}</p>
        </div>
        {can("editor") && (
          <Button type="button" variant="outline" size="sm" onClick={add}>
            <Plus />
            {t("flags.addRule")}
          </Button>
        )}
      </div>
      {list.fields.length === 0 ? (
        <p className="rounded-xl border border-dashed px-6 py-8 text-center text-sm text-muted-foreground">{t("flags.noRules")}</p>
      ) : (
        <ol className="flex flex-col gap-4">
          {list.fields.map((f, i) => (
            <RuleCard key={f.id} control={control} at={i} count={list.fields.length} names={names} onMove={(to) => list.move(i, to)} onRemove={() => list.remove(i)} />
          ))}
        </ol>
      )}
    </section>
  );
}

const platforms = ["web", "ios", "android", "macos", "windows", "linux"];

function RuleCard({ control, at, count, names, onMove, onRemove }: { control: C; at: number; count: number; names: string[]; onMove: (to: number) => void; onRemove: () => void }) {
  const { t } = useTranslation();
  const { can } = useSession();
  const editor = can("editor");
  const conditions = useFieldArray({ control, name: `rules.${at}.conditions` });
  const rule = useWatch({ control, name: `rules.${at}` });
  const attributes = [...listConditions.map((c) => ({ value: c as string, label: t(`flags.conditions.${c}`) })), { value: "attribute", label: t("flags.conditions.attribute") }];
  return (
    <li className="rounded-xl border bg-card">
      <div className="flex items-start gap-2 border-b px-4 py-3">
        <span className="mt-1.5 grid size-7 shrink-0 place-items-center rounded-full bg-brand-wash text-xs font-semibold text-brand-ink tabular-nums">{at + 1}</span>
        <TextField control={control} name={`rules.${at}.id`} ariaLabel={t("common.name")} mono className="max-w-64" />
        {editor && (
          <div className="ml-auto flex items-center">
            <Button type="button" variant="quiet" size="icon" aria-label={t("flags.moveUp")} disabled={at === 0} onClick={() => onMove(at - 1)}>
              <ArrowUp />
            </Button>
            <Button type="button" variant="quiet" size="icon" aria-label={t("flags.moveDown")} disabled={at === count - 1} onClick={() => onMove(at + 1)}>
              <ArrowDown />
            </Button>
            <Button type="button" variant="quietDanger" size="icon" aria-label={t("common.removeItem", { name: rule?.id ?? "" })} onClick={onRemove}>
              <Trash2 />
            </Button>
          </div>
        )}
      </div>
      <div className="grid gap-x-10 gap-y-6 p-5 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
        <div className="flex min-w-0 flex-col gap-3">
          <h3 className="text-sm font-medium">{t("flags.when")}</h3>
          {conditions.fields.length === 0 && !rule?.version && <p className="text-sm text-muted-foreground">{t("flags.everyone")}</p>}
          {conditions.fields.map((f, i) => {
            const attr = rule?.conditions?.[i]?.attr;
            return (
              <div key={f.id} className="grid grid-cols-[minmax(0,1fr)_2.5rem] items-start gap-2 sm:grid-cols-[10rem_minmax(0,1fr)_2.5rem]">
                <div className="flex flex-col gap-2">
                  <SelectField control={control} name={`rules.${at}.conditions.${i}.attr`} ariaLabel={t("flags.when")} items={attributes} />
                  {attr === "attribute" && <TextField control={control} name={`rules.${at}.conditions.${i}.name`} ariaLabel={t("flags.attributeName")} mono placeholder={t("flags.attributeName")} />}
                </div>
                {editor && (
                  <Button type="button" variant="quiet" size="icon" className="sm:order-last" aria-label={t("flags.removeCondition")} onClick={() => conditions.remove(i)}>
                    <X />
                  </Button>
                )}
                <FormField control={control} name={`rules.${at}.conditions.${i}.values`} className="max-sm:col-span-2">
                  {(field) => <TagInput id={field.id} value={field.value} onChange={field.onChange} mono disabled={!editor} aria-label={t("flags.anyOf")} aria-invalid={field["aria-invalid"]} placeholder={t("flags.anyOf")} suggestions={attr === "platforms" ? platforms.map((value) => ({ value })) : []} />}
                </FormField>
              </div>
            );
          })}
          {editor && (
            <Button type="button" variant="ghost" size="sm" className="-ml-2 w-fit" onClick={() => conditions.append({ attr: "roles", name: "", values: [] })}>
              <Plus />
              {t("flags.addCondition")}
            </Button>
          )}
          <div className="mt-1 grid gap-4 sm:grid-cols-2">
            <TextField control={control} name={`rules.${at}.version`} label={t("flags.version")} mono placeholder=">=2.3.0 <3" />
            <TextField control={control} name={`rules.${at}.percent`} label={t("flags.percent")} mono placeholder="100" description={t("flags.percentNote")} />
          </div>
        </div>
        <div className="flex min-w-0 flex-col gap-4 lg:border-l lg:pl-10">
          <ChoiceField control={control} name={`rules.${at}.mode`} label={t("flags.serve")} items={[{ value: "serve", label: t("flags.oneVariant") }, { value: "split", label: t("flags.split") }]} />
          {rule?.mode === "split" ? <Split control={control} at={at} names={names} /> : <SelectField control={control} name={`rules.${at}.serve`} ariaLabel={t("flags.serve")} items={options(names, rule?.serve)} placeholder={t("flags.pickVariant")} />}
        </div>
      </div>
    </li>
  );
}

function Split({ control, at, names }: { control: C; at: number; names: string[] }) {
  const { t } = useTranslation();
  const { can } = useSession();
  const list = useFieldArray({ control, name: `rules.${at}.split` });
  const split = useWatch({ control, name: `rules.${at}.split` }) ?? [];
  const total = split.reduce((n, w) => n + (Number(w.weight) || 0), 0);
  // A split starts with every variant at the same weight.
  useEffect(() => {
    if (list.fields.length === 0 && can("editor")) list.replace(names.map((v) => ({ variant: v, weight: "1" })));
  }, []);
  return (
    <div className="flex flex-col gap-2">
      {list.fields.map((f, i) => (
        <div key={f.id} className="grid grid-cols-[minmax(0,1fr)_4.5rem_3rem_2rem] items-start gap-2">
          <SelectField control={control} name={`rules.${at}.split.${i}.variant`} ariaLabel={t("flags.pickVariant")} items={options(names, split[i]?.variant)} placeholder={t("flags.pickVariant")} />
          <TextField control={control} name={`rules.${at}.split.${i}.weight`} ariaLabel={split[i]?.variant} mono />
          <span className="mt-2.5 text-right text-sm text-muted-foreground tabular-nums">{total > 0 ? `${Math.round(((Number(split[i]?.weight) || 0) / total) * 1000) / 10}%` : "—"}</span>
          {can("editor") && list.fields.length > 1 && (
            <Button type="button" variant="quiet" size="icon-sm" className="mt-1" aria-label={t("common.removeItem", { name: split[i]?.variant ?? "" })} onClick={() => list.remove(i)}>
              <X />
            </Button>
          )}
        </div>
      ))}
      {can("editor") && (
        <Button type="button" variant="ghost" size="sm" className="-ml-2 w-fit" onClick={() => list.append({ variant: names.find((n) => !split.some((w) => w.variant === n)) ?? "", weight: "1" })}>
          <Plus />
          {t("flags.addWeight")}
        </Button>
      )}
      <p className="text-sm text-muted-foreground">{t("flags.splitNote")}</p>
    </div>
  );
}

function Requires({ control, doc, name }: { control: C; doc: Doc; name?: string }) {
  const { t } = useTranslation();
  const { can } = useSession();
  const list = useFieldArray({ control, name: "requires" });
  const picked = useWatch({ control, name: "requires" }) ?? [];
  const others = Object.keys(doc.flags).filter((k) => k !== name).sort();
  return (
    <Row title={t("flags.requires")} description={t("flags.requiresHint")}>
      <div className="flex flex-col gap-3">
        {list.fields.map((f, i) => {
          const other = doc.flags[picked[i]?.flag ?? ""];
          return (
            <div key={f.id} className="grid grid-cols-[minmax(0,1fr)_2.5rem] items-start gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_2.5rem]">
              <SelectField control={control} name={`requires.${i}.flag`} ariaLabel={t("flags.pickFlag")} items={options(others, picked[i]?.flag)} placeholder={t("flags.pickFlag")} />
              {can("editor") && (
                <Button type="button" variant="quiet" size="icon" className="sm:order-last" aria-label={t("common.removeItem", { name: picked[i]?.flag ?? "" })} onClick={() => list.remove(i)}>
                  <X />
                </Button>
              )}
              <FormField control={control} name={`requires.${i}.variants`} className="max-sm:col-span-2">
                {(field) => <TagInput id={field.id} value={field.value} onChange={field.onChange} mono disabled={!can("editor")} aria-label={t("flags.servesOneOf")} aria-invalid={field["aria-invalid"]} placeholder={t("flags.servesOneOf")} suggestions={other ? Object.keys(variantsOf(other)).map((value) => ({ value })) : []} />}
              </FormField>
            </div>
          );
        })}
        {list.fields.length === 0 && !can("editor") && <p className="text-sm text-muted-foreground">{t("flags.noRequires")}</p>}
        {can("editor") && (
          <Button type="button" variant="outline" size="sm" className="w-fit" disabled={others.length === 0} onClick={() => list.append({ flag: "", variants: [] })}>
            <Plus />
            {t("flags.addRequires")}
          </Button>
        )}
      </div>
    </Row>
  );
}

