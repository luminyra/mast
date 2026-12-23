import { zodResolver } from "@hookform/resolvers/zod";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { Textarea } from "@luminyra/console/ui/textarea";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Plus, Trash2 } from "lucide-react";
import { useMemo, useState } from "react";
import { type Control, useFieldArray, useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ChoiceField, SelectField, TextField } from "@/components/fields";
import { Note } from "@/components/note";
import { api, envPath, type Experiment } from "@/lib/api";
import { type Flag, variantsOf } from "@/lib/doc";
import { eventsQuery, schemasQuery, workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

const blankMetric = { name: "", eventName: "", kind: "METRIC_KIND_CONVERSION" as const, hours: "" };

// weightsOf are the shares a flag deals its variants: those of its first
// rule with a split, or the same for each.
function weightsOf(flag: Flag | undefined): { variant: string; weight: string }[] {
  const split = flag?.rules?.find((r) => r.split?.length)?.split;
  if (split) return split.map((w) => ({ variant: w.variant, weight: String(w.weight) }));
  return Object.keys(flag ? variantsOf(flag) : {}).map((v) => ({ variant: v, weight: "1" }));
}

// NewExperiment sets an experiment up as a draft; it counts nobody until
// a publisher starts it.
export function NewExperiment({ flag: asked }: { flag?: string }) {
  const { t, i18n } = useTranslation();
  const scope = useScope();
  const navigate = useNavigate();
  const [open, setOpen] = useState(!!asked);
  const w = useQuery(workspaceQuery(scope));
  const flags = w.data?.live.flags ?? {};
  const schema = useMemo(() => {
    const required = z.string().trim().min(1, t("form.required"));
    const metric = z.object({ name: required, eventName: required, kind: z.enum(["METRIC_KIND_CONVERSION", "METRIC_KIND_MEAN"]), hours: z.string().trim().refine((v) => v === "" || Number(v) > 0, t("experiments.badWindow")) });
    return z.object({
      name: required,
      hypothesis: z.string().trim(),
      flagKey: required,
      controlVariant: required,
      weights: z.array(z.object({ variant: required, weight: z.string().refine((v) => Number(v) > 0, t("experiments.badWeight")) })).min(2, t("experiments.twoVariants")),
      primary: metric,
      guardrails: z.array(metric),
    });
  }, [t, i18n.resolvedLanguage]);
  type Values = z.input<typeof schema>;
  const form = useForm<Values>({ resolver: zodResolver(schema), defaultValues: { name: "", hypothesis: "", flagKey: "", controlVariant: "", weights: [], primary: blankMetric, guardrails: [] } });
  const { control } = form;
  const flagKey = useWatch({ control, name: "flagKey" });
  const weights = useWatch({ control, name: "weights" });
  const guardrails = useFieldArray({ control, name: "guardrails" });
  const picked = flags[flagKey] as Flag | undefined;
  const pick = (key: string) => {
    const of = weightsOf(flags[key]);
    form.setValue("flagKey", key, { shouldValidate: true });
    form.setValue("weights", of);
    form.setValue("controlVariant", flags[key]?.default ?? of[0]?.variant ?? "");
  };
  const names = useEventNames();
  const metric = (m: Values["primary"], guardrail: boolean) => ({ name: m.name, eventName: m.eventName, kind: m.kind, guardrail, windowSeconds: String(Math.round(Number(m.hours || 0) * 3600)) });
  return (
    <FormDialog
      wide
      form={form}
      trigger={
        <Button>
          <Plus data-icon="inline-start" />
          {t("experiments.new")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        form.reset();
        if (next && asked) pick(asked);
        setOpen(next);
      }}
      title={t("experiments.new")}
      description={t("experiments.newHint")}
      submitLabel={t("experiments.create")}
      done={t("experiments.created")}
      onSubmit={async (v) => {
        const e = await api.post<Experiment>(envPath(scope, "/experiments"), {
          name: v.name,
          hypothesis: v.hypothesis,
          flagKey: v.flagKey,
          controlVariant: v.controlVariant,
          expectedWeights: v.weights.map((x) => ({ variant: x.variant, weight: Number(x.weight) })),
          primaryMetric: metric(v.primary, false),
          guardrailMetrics: v.guardrails.map((g) => metric(g, true)),
        });
        void navigate({ to: scope.to(`experiments/${encodeURIComponent(e.id)}`) });
      }}
    >
      <TextField control={control} name="name" label={t("common.name")} placeholder={t("experiments.namePlaceholder")} />
      <FormField control={control} name="hypothesis" label={t("experiments.hypothesis")}>
        {(field) => <Textarea {...field} placeholder={t("experiments.hypothesisPlaceholder")} />}
      </FormField>
      <div className="grid gap-5 sm:grid-cols-2">
        <FormField control={control} name="flagKey" label={t("flags.flag")} description={t("experiments.flagNote")}>
          {(field) => <SelectDropdown id={field.id} aria-invalid={field["aria-invalid"]} value={field.value} onChange={pick} placeholder={t("flags.pickFlag")} items={Object.keys(flags).sort().map((k) => ({ value: k, label: k }))} />}
        </FormField>
        <SelectField control={control} name="controlVariant" label={t("experiments.control")} description={t("experiments.controlNote")} placeholder={t("flags.pickVariant")} items={weights.map((x) => ({ value: x.variant, label: x.variant }))} />
      </div>
      {picked && !picked.rules?.some((r) => r.split?.length) && <Note tone="warning">{t("experiments.noSplit")}</Note>}
      {weights.length > 0 && (
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-2 text-sm font-medium">{t("experiments.weights")}</legend>
          {weights.map((x, i) => (
            <div key={x.variant} className="grid grid-cols-[minmax(0,1fr)_6rem] items-center gap-3">
              <span className="truncate font-mono text-[13px]">{x.variant}</span>
              <TextField control={control} name={`weights.${i}.weight`} ariaLabel={x.variant} mono />
            </div>
          ))}
          <p className="text-sm text-muted-foreground">{t("experiments.weightsNote")}</p>
        </fieldset>
      )}
      <fieldset className="flex flex-col gap-4 rounded-2xl border p-5">
        <legend className="px-1.5 text-sm font-medium">{t("experiments.primary")}</legend>
        <MetricFields control={control as unknown as Control<MetricForm>} name="primary" />
      </fieldset>
      {guardrails.fields.map((f, i) => (
        <fieldset key={f.id} className="flex flex-col gap-4 rounded-2xl border p-5">
          <legend className="px-1.5 text-sm font-medium">{t("experiments.guardrail", { n: i + 1 })}</legend>
          <MetricFields control={control as unknown as Control<MetricForm>} name={`guardrails.${i}`} />
          <Button type="button" variant="quietDanger" size="sm" className="-ml-2 w-fit" onClick={() => guardrails.remove(i)}>
            <Trash2 />
            {t("common.remove")}
          </Button>
        </fieldset>
      ))}
      <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => guardrails.append(blankMetric)}>
        <Plus />
        {t("experiments.addGuardrail")}
      </Button>
      <datalist id="event-names">
        {names.map((n) => (
          <option key={n} value={n} />
        ))}
      </datalist>
    </FormDialog>
  );
}

// useEventNames are the events mast knows of: those with a schema and
// those seen lately.
export function useEventNames(): string[] {
  const scope = useScope();
  const schemas = useQuery(schemasQuery(scope.app)).data;
  const recent = useQuery(eventsQuery(scope)).data;
  return useMemo(() => [...new Set([...(schemas ?? []).map((s) => s.name), ...(recent ?? []).map((e) => e.name)])].sort(), [schemas, recent]);
}

interface MetricValues {
  name: string;
  eventName: string;
  kind: "METRIC_KIND_CONVERSION" | "METRIC_KIND_MEAN";
  hours: string;
}
interface MetricForm {
  primary: MetricValues;
  guardrails: MetricValues[];
}

function MetricFields({ control, name }: { control: Control<MetricForm>; name: "primary" | `guardrails.${number}` }) {
  const { t } = useTranslation();
  return (
    <>
      <div className="grid gap-4 sm:grid-cols-2">
        <TextField control={control} name={`${name}.name`} label={t("common.name")} placeholder={t("experiments.metricPlaceholder")} />
        <TextField control={control} name={`${name}.eventName`} label={t("events.event")} mono placeholder="order.paid" list="event-names" />
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <ChoiceField
          control={control}
          name={`${name}.kind`}
          label={t("experiments.measure")}
          items={[
            { value: "METRIC_KIND_CONVERSION", label: t("experiments.conversion") },
            { value: "METRIC_KIND_MEAN", label: t("experiments.mean") },
          ]}
        />
        <TextField control={control} name={`${name}.hours`} label={t("experiments.window")} mono placeholder="24" description={t("experiments.windowNote")} />
      </div>
    </>
  );
}
