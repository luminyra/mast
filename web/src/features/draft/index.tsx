import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { FileDiff, Rocket, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Actor } from "@/components/actor";
import { ChangeBadge } from "@/components/badges";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { DiffView } from "@/components/diff-view";
import { EmptyState } from "@/components/empty-state";
import { ErrorAlert } from "@/components/error-alert";
import { TextField } from "@/components/fields";
import { FormDialog } from "@/components/form-dialog";
import { JSONEditor } from "@/components/json-editor";
import { Note } from "@/components/note";
import { PageHeader } from "@/components/page-header";
import { Section } from "@/components/section";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { When } from "@/components/when";
import { useSession } from "@/context/session";
import { api, envPath, type Release } from "@/lib/api";
import { docText, flagText, parseDoc } from "@/lib/doc";
import { readWorkspace, saveDraft, type Workspace, workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// DraftPage is what publishing would change, flag by flag, and where it
// is published or dropped. The whole document can be edited as JSON.
export function DraftPage() {
  const { t } = useTranslation();
  const scope = useScope();
  const { can } = useSession();
  const w = useQuery(workspaceQuery(scope));
  const data = w.data;
  const changed = Object.entries(data?.changes ?? {});
  // Flags whose kill switch the draft would take back.
  const revived = data ? changed.filter(([k]) => data.live.flags[k]?.killed && data.doc.flags[k] && !data.doc.flags[k].killed).map(([k]) => k) : [];
  return (
    <>
      <PageHeader
        title={t("nav.pages.draft")}
        description={
          data?.hasDraft ? (
            <span className="flex flex-wrap items-center gap-x-1.5">
              {t("draft.savedBy")} <Actor id={data.updatedBy} /> · <When value={data.updatedAt ?? undefined} ago />
            </span>
          ) : (
            t("draft.description")
          )
        }
        actions={
          data &&
          changed.length > 0 && (
            <>
              {can("editor") && (
                <ConfirmDialog
                  trigger={
                    <Button variant="outline">
                      <Trash2 data-icon="inline-start" />
                      {t("draft.discard")}
                    </Button>
                  }
                  confirmLabel={t("draft.discard")}
                  description={t("draft.discardConfirm")}
                  onConfirm={() => api.del(envPath(scope, "/draft"))}
                />
              )}
              {can("publisher") && <Publish w={data} count={changed.length} />}
            </>
          )
        }
      />
      <ErrorAlert error={w.error} className="mb-4" />
      {w.isPending && <Skeleton className="h-80 w-full rounded-2xl" />}
      {data && (
        <div className="flex flex-col gap-6">
          {data.stale && data.conflicts.length === 0 && changed.length > 0 && <Note>{t("draft.stale", { base: data.base, active: data.active.version })}</Note>}
          {data.conflicts.length > 0 && (
            <Note tone="warning">
              {t("draft.conflicts", { base: data.base, active: data.active.version })} <span className="font-mono text-[13px]">{data.conflicts.join(", ")}</span>
            </Note>
          )}
          {revived.length > 0 && (
            <Note tone="warning">
              {t("draft.revives")} <span className="font-mono text-[13px]">{revived.join(", ")}</span>
            </Note>
          )}
          {changed.length > 0 && !can("publisher") && <Note>{t("draft.needPublisher")}</Note>}
          <Tabs defaultValue="changes">
            <TabsList className="mb-2">
              <TabsTrigger value="changes">{t("draft.changes")}</TabsTrigger>
              <TabsTrigger value="json">{t("draft.document")}</TabsTrigger>
            </TabsList>
            <TabsContent value="changes" className="flex flex-col gap-6">
              {changed.length === 0 ? (
                <Section title={t("draft.changes")}>
                  <EmptyState icon={FileDiff}>{t("draft.empty")}</EmptyState>
                </Section>
              ) : (
                changed.map(([key, change]) => (
                  <Section
                    key={key}
                    flush
                    title={
                      <Link to={scope.to(`flags/${encodeURIComponent(key)}`)} className="font-mono text-[15px] break-all text-link">
                        {key}
                      </Link>
                    }
                    action={<ChangeBadge change={change} />}
                  >
                    <DiffView from={flagText(data.live.flags[key])} to={flagText(data.doc.flags[key])} labels={[data.active.version ? `v${data.active.version}` : "∅", t("nav.pages.draft")]} />
                  </Section>
                ))
              )}
            </TabsContent>
            <TabsContent value="json">
              <Section title={t("draft.document")} description={t("draft.documentHint")}>
                <JSONEditor
                  key={docText(data.doc)}
                  text={docText(data.doc)}
                  label={t("draft.document")}
                  readOnly={!can("editor")}
                  onSave={async (text) => {
                    // The whole document replaces the draft, so it must be
                    // the one this text was made from.
                    const now = await readWorkspace(scope);
                    if (docText(now.doc) !== docText(data.doc)) throw new Error(t("draft.changedMeanwhile"));
                    await saveDraft(scope, now, parseDoc(text));
                  }}
                />
              </Section>
            </TabsContent>
          </Tabs>
        </div>
      )}
    </>
  );
}

const schema = z.object({ comment: z.string().trim().max(500) });

// Publish makes the draft the next release. It sends the document that is
// on screen, not a note to publish whatever the draft is by then, so that
// what was reviewed is what goes live.
function Publish({ w, count }: { w: Workspace; count: number }) {
  const { t } = useTranslation();
  const scope = useScope();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const [seen, setSeen] = useState(w);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { comment: "" } });
  return (
    <FormDialog
      form={form}
      trigger={
        <Button>
          <Rocket data-icon="inline-start" />
          {t("draft.publish")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        form.reset();
        if (next) setSeen(w);
        setOpen(next);
      }}
      title={t("draft.publishTitle", { version: seen.active.version + 1, env: scope.env })}
      description={t("draft.publishHint", { count })}
      submitLabel={t("draft.publish")}
      done={t("draft.published")}
      onSubmit={async ({ comment }) => {
        const now = await readWorkspace(scope);
        if (now.active.version !== seen.active.version || docText(now.doc) !== docText(seen.doc)) throw new Error(t("draft.changedMeanwhile"));
        const r = await api.post<Release>(envPath(scope, "/releases"), { comment, documentJson: docText(seen.doc) });
        void navigate({ to: scope.to(`releases/${r.version}`) });
      }}
    >
      <TextField control={form.control} name="comment" label={t("releases.comment")} placeholder={t("draft.commentPlaceholder")} description={t("releases.commentNote")} />
    </FormDialog>
  );
}
