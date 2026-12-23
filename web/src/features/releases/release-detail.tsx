import { zodResolver } from "@hookform/resolvers/zod";
import { CopyButton } from "@luminyra/console/copy-button";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FormDialog } from "@luminyra/console/form-dialog";
import { NotFound } from "@luminyra/console/not-found";
import { Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@luminyra/console/ui/tabs";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { useNavigate, useParams } from "@tanstack/react-router";
import { History } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Actor } from "@/components/actor";
import { ChangeBadge } from "@/components/badges";
import { CodeBlock, DiffView } from "@/components/diff-view";
import { TextField } from "@/components/fields";
import { DetailError, DetailHeader, DetailHeaderSkeleton } from "@/components/detail-header";
import { Note } from "@/components/note";
import { useSession } from "@/context/session";
import { ShiftSection } from "@/features/flags/shift-flow";
import { api, ApiError, envPath, type Release } from "@/lib/api";
import { changes, type Doc, docText, flagText, killedFlags, parseDoc } from "@/lib/doc";
import { shortSHA } from "@/lib/format";
import { releaseQuery, workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

const empty: Doc = { flags: {} };

// ReleaseDetail is one release: what it changed against the one before
// it, or differs in from the one that is live, and its document.
export function ReleaseDetail() {
  const { t } = useTranslation();
  const scope = useScope();
  const { version = "" } = useParams({ strict: false });
  const number = /^[1-9]\d*$/.test(version) ? Number(version) : 0;
  const { can } = useSession();
  const workspace = useQuery(workspaceQuery(scope)).data;
  const active = workspace?.active.version ?? 0;
  const [against, setAgainst] = useState<"previous" | "active">("previous");
  const base = against === "active" ? active : number - 1;
  const release = useQuery({ ...releaseQuery(scope, number), enabled: number > 0 });
  const other = useQuery({ ...releaseQuery(scope, base), enabled: base > 0 });
  if (number === 0 || (release.error instanceof ApiError && release.error.status === 404)) return <NotFound />;
  if (release.isPending) return <DetailHeaderSkeleton name={t("releases.title", { version: number })} />;
  if (release.isError) return <DetailError name={t("releases.title", { version: number })} error={release.error} />;
  const r = release.data;
  const doc = parseDoc(r.documentJson);
  const from = base > 0 ? parseDoc(other.data?.documentJson) : empty;
  const changed = Object.entries(changes(from, doc));
  const old = active > number;
  return (
    <>
      <DetailHeader
        name={t("releases.title", { version: number })}
        icon={History}
        label={t("releases.about")}
        description={r.comment || undefined}
        status={number === active && <Badge variant="success">{t("releases.active")}</Badge>}
        actions={workspace && old && can("publisher") && <Rollback version={number} active={active} killed={killedFlags(workspace.live)} />}
        facts={[
          [t("releases.by"), <Actor key="by" id={r.publishedBy} />],
          [t("releases.at"), <When key="at" value={r.publishedAt ?? undefined} />],
          [t("nav.pages.flags"), Object.keys(doc.flags).length],
          [
            "SHA-256",
            <span key="sha" className="flex items-center gap-1">
              <code className="font-mono text-xs">{shortSHA(r.sha256)}</code>
              <CopyButton compact value={r.sha256} />
            </span>,
          ],
        ]}
      />
        <Tabs defaultValue="changes">
          <div className="mb-2 flex flex-wrap items-center justify-between gap-3">
            <TabsList>
              <TabsTrigger value="changes">{t("draft.changes")}</TabsTrigger>
              <TabsTrigger value="document">{t("draft.document")}</TabsTrigger>
            </TabsList>
            {old && (
              <Segmented
                label={t("releases.compare")}
                value={against}
                onChange={setAgainst}
                items={[
                  { value: "previous", label: t("releases.previous") },
                  { value: "active", label: t("releases.againstActive", { version: active }) },
                ]}
              />
            )}
          </div>
          <TabsContent value="changes" className="flex flex-col gap-5">
            <ErrorAlert error={other.error} />
            {base > 0 && other.isPending ? (
              <Skeleton className="h-60 w-full rounded-xl" />
            ) : changed.length === 0 ? (
              <Section title={t("draft.changes")}>
                <p className="text-sm text-muted-foreground">{t("diff.none")}</p>
              </Section>
            ) : (
              <>
              <ShiftSection from={from} to={doc} changes={Object.fromEntries(changed)} labels={[base > 0 ? `v${base}` : "∅", `v${number}`]} />
              {changed.map(([key, change]) => (
                <Section key={key} flush title={<span className="font-mono text-[15px] break-all">{key}</span>} action={<ChangeBadge change={change} />}>
                  <DiffView from={flagText(from.flags[key])} to={flagText(doc.flags[key])} labels={[base > 0 ? `v${base}` : "∅", `v${number}`]} />
                </Section>
              ))}
              </>
            )}
          </TabsContent>
          <TabsContent value="document">
            <Section flush title={t("draft.document")} action={<CopyButton value={docText(doc)} />}>
              <div className="pb-5 pl-3">
                <CodeBlock text={docText(doc)} label={t("draft.document")} />
              </div>
            </Section>
          </TabsContent>
        </Tabs>
    </>
  );
}

const schema = z.object({ comment: z.string().trim().max(500) });

// Rollback publishes an old release's document again, as a new release, in
// which the flags that are killed now stay so.
function Rollback({ version, active, killed }: { version: number; active: number; killed: string[] }) {
  const { t } = useTranslation();
  const scope = useScope();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { comment: "" } });
  return (
    <FormDialog
      form={form}
      trigger={
        <Button variant="outline">
          <History data-icon="inline-start" />
          {t("releases.rollback")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        form.reset();
        setOpen(next);
      }}
      title={t("releases.rollbackTitle", { version, env: scope.env })}
      description={t("releases.rollbackHint", { version, active, next: active + 1 })}
      submitLabel={t("releases.rollback")}
      done={t("releases.rolledBack")}
      onSubmit={async ({ comment }) => {
        const r = await api.post<Release>(envPath(scope, "/releases:rollback"), { targetVersion: String(version), comment });
        void navigate({ to: scope.to(`releases/${r.version}`) });
      }}
    >
      {killed.length > 0 && (
        <Note>
          {t("releases.staysKilled")} <span className="font-mono text-[13px] break-words">{killed.join(", ")}</span>
        </Note>
      )}
      <TextField control={form.control} name="comment" label={t("releases.comment")} placeholder={t("releases.rollbackPlaceholder")} description={t("releases.commentNote")} />
    </FormDialog>
  );
}
