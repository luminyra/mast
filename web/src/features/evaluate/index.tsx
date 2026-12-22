import { useMutation, useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Play, TestTubeDiagonal } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";

import { EmptyState } from "@/components/empty-state";
import { ErrorAlert } from "@/components/error-alert";
import { Facts } from "@/components/facts";
import { TextField } from "@/components/fields";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { Section } from "@/components/section";
import { Segmented } from "@/components/segmented";
import { SelectDropdown } from "@/components/select-dropdown";
import { TagInput } from "@/components/tag-input";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { FieldGroup } from "@/components/ui/field";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { api, type Caller, envPath, type Evaluation, type Snapshot } from "@/lib/api";
import { workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

interface Values {
  subject: string;
  org: string;
  roles: string[];
  orgRoles: string[];
  platform: string;
  clientVersion: string;
  authMethod: string;
  attrs: string;
}

const blank: Values = { subject: "", org: "", roles: [], orgRoles: [], platform: "", clientVersion: "", authMethod: "", attrs: "" };

// attributes reads one name=value to a line; null is text it cannot read.
function attributes(text: string): Record<string, string> | null {
  const out: Record<string, string> = {};
  for (const line of text.split("\n").map((l) => l.trim()).filter(Boolean)) {
    const at = line.indexOf("=");
    if (at < 1) return null;
    out[line.slice(0, at).trim()] = line.slice(at + 1).trim();
  }
  return out;
}

const everything = "*";
const reasons = ["fallthrough", "rule", "killed", "inactive", "prerequisite", "unknown", "error"] as const;
type Reason = (typeof reasons)[number];

type Outcome = { one: Evaluation; draft: boolean } | { all: Snapshot };

// Evaluate asks mast what a caller would be served, and why: of one flag,
// as it is live or as the draft has it, or of all that a client sees.
export function Evaluate() {
  const { t } = useTranslation();
  const scope = useScope();
  const { flag = "" } = useSearch({ strict: false });
  const navigate = useNavigate();
  const w = useQuery(workspaceQuery(scope));
  const [draft, setDraft] = useState(false);
  const form = useForm<Values>({ defaultValues: blank });
  const keys = Object.keys({ ...w.data?.live.flags, ...w.data?.doc.flags }).sort();
  const picked = flag || everything;
  const all = picked === everything;
  const run = useMutation({
    meta: { inline: true },
    mutationFn: async (v: Values): Promise<Outcome> => {
      const caller: Caller = { subject: v.subject, org: v.org, app: scope.app, roles: v.roles, orgRoles: v.orgRoles, platform: v.platform, clientVersion: v.clientVersion, authMethod: v.authMethod, attrs: attributes(v.attrs) ?? {} };
      if (all) return { all: await api.post<Snapshot>(envPath(scope, ":snapshot"), { caller }) };
      return { one: await api.post<Evaluation>(envPath(scope, ":evaluate"), { flagKey: picked, caller, useDraft: draft }), draft };
    },
  });
  const pick = (key: string) => {
    run.reset();
    void navigate({ to: scope.to("evaluate"), search: key === everything ? {} : { flag: key }, replace: true });
  };
  return (
    <>
      <PageHeader title={t("nav.pages.evaluate")} description={t("evaluate.description")} />
      <ErrorAlert error={w.error} className="mb-4" />
      <div className="grid grid-cols-1 items-start gap-6 lg:grid-cols-2">
        <Section title={t("evaluate.caller")} description={t("evaluate.callerHint")}>
          <form noValidate onSubmit={form.handleSubmit((v) => run.mutate(v))}>
            <FieldGroup className="gap-5">
              <div className="flex flex-col gap-2">
                <span className="text-sm font-medium">{t("evaluate.flag")}</span>
                <SelectDropdown aria-label={t("evaluate.flag")} items={[{ value: everything, label: t("evaluate.all") }, ...[...new Set([...keys, ...(flag ? [flag] : [])])].map((k) => ({ value: k, label: k }))]} value={picked} onChange={pick} />
              </div>
              {!all && (
                <Segmented
                  label={t("evaluate.against")}
                  value={draft ? "draft" : "live"}
                  onChange={(v) => {
                    setDraft(v === "draft");
                    run.reset();
                  }}
                  items={[
                    { value: "live", label: w.data?.active.version ? t("evaluate.live", { version: w.data.active.version }) : t("evaluate.liveNone") },
                    { value: "draft", label: t("nav.pages.draft") },
                  ]}
                />
              )}
              <div className="grid gap-5 sm:grid-cols-2">
                <TextField control={form.control} name="subject" label={t("evaluate.subject")} mono placeholder="user_42" />
                <TextField control={form.control} name="org" label={t("evaluate.org")} mono />
              </div>
              <FormField control={form.control} name="roles" label={t("evaluate.roles")}>
                {(field) => <TagInput id={field.id} value={field.value} onChange={field.onChange} mono placeholder="staff" />}
              </FormField>
              <FormField control={form.control} name="orgRoles" label={t("evaluate.orgRoles")}>
                {(field) => <TagInput id={field.id} value={field.value} onChange={field.onChange} mono placeholder="owner" />}
              </FormField>
              <div className="grid gap-5 sm:grid-cols-3">
                <TextField control={form.control} name="platform" label={t("evaluate.platform")} mono placeholder="ios" />
                <TextField control={form.control} name="clientVersion" label={t("evaluate.version")} mono placeholder="2.4.0" />
                <TextField control={form.control} name="authMethod" label={t("evaluate.authMethod")} mono placeholder="passkey" />
              </div>
              <Attributes form={form} />
              <Button type="submit" className="w-fit" disabled={run.isPending || !w.data}>
                {run.isPending ? <Spinner data-icon="inline-start" /> : <Play data-icon="inline-start" />}
                {t("evaluate.run")}
              </Button>
            </FieldGroup>
          </form>
        </Section>
        <Section title={t("evaluate.result")} className="lg:sticky lg:top-20">
          <ErrorAlert error={run.error} />
          {!run.data && !run.error && <EmptyState icon={TestTubeDiagonal}>{t("evaluate.empty")}</EmptyState>}
          {run.data && ("one" in run.data ? <One e={run.data.one} draft={run.data.draft} /> : <All s={run.data.all} />)}
        </Section>
      </div>
    </>
  );
}

function Attributes({ form }: { form: ReturnType<typeof useForm<Values>> }) {
  const { t } = useTranslation();
  return (
    <FormField control={form.control} name="attrs" label={t("evaluate.attrs")} description={t("evaluate.attrsNote")}>
      {(field) => <Textarea {...field} {...form.register("attrs", { validate: (v) => attributes(v) !== null || t("evaluate.badAttrs") })} spellCheck={false} placeholder={"city=Paris\nplan=pro"} className="font-mono text-[13px]!" />}
    </FormField>
  );
}

function Value({ json }: { json: string }) {
  return <code className="block max-h-60 overflow-auto rounded-lg bg-muted px-3 py-2 font-mono text-[13px] break-all whitespace-pre-wrap">{pretty(json)}</code>;
}

function pretty(json: string): string {
  try {
    return JSON.stringify(JSON.parse(json), null, 2);
  } catch {
    return json;
  }
}

function One({ e, draft }: { e: Evaluation; draft: boolean }) {
  const { t } = useTranslation();
  const codeDefault = e.reason === "killed" || e.reason === "unknown" || e.reason === "error";
  const known = (reasons as readonly string[]).includes(e.reason);
  return (
    <div className="flex flex-col gap-5">
      {codeDefault ? <p className="text-sm">{t("evaluate.codeDefault")}</p> : <Value json={e.valueJson} />}
      <p className="text-sm text-pretty text-muted-foreground">{known ? t(`evaluate.why.${e.reason as Reason}`) : e.reason}</p>
      <Facts
        items={[
          { key: "variant", label: t("evaluate.variant"), value: e.variant ? <Badge variant="secondary" className="h-6 px-2.5 font-mono">{e.variant}</Badge> : "—" },
          ...(e.rule ? [{ key: "rule", label: t("evaluate.rule"), value: <span className="font-mono text-[13px]">{e.rule}</span> }] : []),
          // A bucket is one of ten thousand: a percentage to two places.
          ...(e.bucket >= 0 && e.reason === "rule" ? [{ key: "bucket", label: t("evaluate.bucket"), value: <span className="tabular-nums">{(e.bucket / 100).toFixed(2)}%</span> }] : []),
          { key: "release", label: t("evaluate.from"), value: draft ? t("nav.pages.draft") : `v${e.releaseVersion}` },
        ]}
      />
    </div>
  );
}

function All({ s }: { s: Snapshot }) {
  const { t } = useTranslation();
  const scope = useScope();
  const flags = Object.entries(s.flags ?? {}).sort(([a], [b]) => (a < b ? -1 : 1));
  return (
    <div className="flex flex-col gap-4">
      <p className="text-sm text-pretty text-muted-foreground">{t("evaluate.snapshotNote", { version: s.releaseVersion })}</p>
      {flags.length === 0 ? (
        <EmptyState>{t("evaluate.nothingServed")}</EmptyState>
      ) : (
        <ul className="flex flex-col divide-y">
          {flags.map(([key, f]) => (
            <li key={key} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 py-2.5 text-sm first:pt-0">
              <Link to={scope.to(`flags/${encodeURIComponent(key)}`)} className="font-mono text-[13px] break-all text-link">
                {key}
              </Link>
              <span className="flex min-w-0 items-center gap-2">
                <code className="max-w-48 truncate font-mono text-xs text-muted-foreground">{f.valueJson}</code>
                <Badge variant="secondary" className="font-mono">
                  {f.variant}
                </Badge>
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
