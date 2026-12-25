import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { EmptyState } from "@luminyra/console/empty-state";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FormDialog } from "@luminyra/console/form-dialog";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@luminyra/console/ui/tabs";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowRight, FileDiff, Rocket, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Actor } from "@/components/actor";
import { ChangeBadge } from "@/components/badges";
import { DiffView } from "@/components/diff-view";
import { TextField } from "@/components/fields";
import { JSONEditor } from "@/components/json-editor";
import { Note } from "@/components/note";
import { PageHeader } from "@/components/page-header";
import { useSession } from "@/context/session";
import { ShiftSection } from "@/features/flags/shift-flow";
import { docText, flagText, parseDoc } from "@/lib/doc";
import { appQuery, discardDraft, publishDraft, saveDraft, type Workspace, workspaceQuery } from "@/lib/queries";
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
          (changed.length > 0 || data.badDraft) && (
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
                  description={t(data.badDraft ? "draft.discardBad" : "draft.discardConfirm")}
                  onConfirm={() => discardDraft(scope, data)}
                />
              )}
              {can("publisher") && !data.badDraft && <Publish w={data} count={changed.length} />}
            </>
          )
        }
      />
      <ErrorAlert error={w.error} className="mb-4" />
      {w.isPending && <Skeleton className="h-80 w-full rounded-xl" />}
      {data && (
        <div className="flex flex-col gap-5">
          {data.stale && !data.uncompared && data.conflicts.length === 0 && changed.length > 0 && <Note>{t("draft.stale", { base: data.base, active: data.active.version })}</Note>}
          {data.uncompared && <Note tone="warning">{t("draft.uncompared", { base: data.base, active: data.active.version })}</Note>}
          {data.conflicts.length > 0 && (
            <Note tone="warning">
              {t("draft.conflicts", { base: data.base, active: data.active.version })} <span className="font-mono text-[13px]">{data.conflicts.join(", ")}</span>
            </Note>
          )}
          {data.unreadable && <Note>{t("draft.unreadable")}</Note>}
          {changed.length > 0 && !can("publisher") && <Note>{t("draft.needPublisher")}</Note>}
          {!data.badDraft && <Tabs defaultValue="changes">
            <TabsList className="mb-2">
              <TabsTrigger value="changes">{t("draft.changes")}</TabsTrigger>
              <TabsTrigger value="json">{t("draft.document")}</TabsTrigger>
            </TabsList>
            <TabsContent value="changes" className="flex flex-col gap-5">
              {changed.length === 0 ? (
                <Section title={t("draft.changes")}>
                  <div className="flex flex-col items-center pb-4">
                    <EmptyState icon={FileDiff} className="pb-4">{t("draft.empty")}</EmptyState>
                    <Button variant="outline" size="sm" nativeButton={false} render={<Link to={scope.to("flags")} />}>
                      {t("draft.toFlags")}
                      <ArrowRight />
                    </Button>
                  </div>
                </Section>
              ) : (
                <>
                <ShiftSection from={data.live} to={data.doc} changes={data.changes} labels={[data.active.version ? `v${data.active.version}` : "∅", t("nav.pages.draft")]} />
                {changed.map(([key, change]) => (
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
                ))}
                </>
              )}
            </TabsContent>
            <TabsContent value="json">
              <Section title={t("draft.document")} description={t("draft.documentHint")}>
                <JSONEditor
                  key={docText(data.doc)}
                  text={docText(data.doc)}
                  label={t("draft.document")}
                  readOnly={!can("editor")}
                  onSave={(text) => saveDraft(scope, data, parseDoc(text))}
                />
              </Section>
            </TabsContent>
          </Tabs>}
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
  const off = useQuery(appQuery(scope.app)).data?.enabled === false;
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
      description={off ? t("draft.publishOff") : t("draft.publishHint", { count })}
      submitLabel={t("draft.publish")}
      done={t(off ? "draft.publishedOff" : "draft.published")}
      onSubmit={async ({ comment }) => {
        const r = await publishDraft(scope, seen, comment);
        void navigate({ to: scope.to(`releases/${r.version}`) });
      }}
    >
      {seen.uncompared && <Note tone="warning">{t("draft.uncompared", { base: seen.base, active: seen.active.version })}</Note>}
      <TextField control={form.control} name="comment" label={t("releases.comment")} placeholder={t("draft.commentPlaceholder")} description={t("releases.commentNote")} />
    </FormDialog>
  );
}
