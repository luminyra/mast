import { CopyButton } from "@luminyra/console/copy-button";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { NotFound } from "@luminyra/console/not-found";
import { Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Badge } from "@luminyra/console/ui/badge";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@luminyra/console/ui/tabs";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { useParams } from "@tanstack/react-router";
import { History } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Actor } from "@/components/actor";
import { ChangeBadge } from "@/components/badges";
import { CodeBlock, DiffView } from "@/components/diff-view";
import { DetailError, DetailHeader, DetailHeaderSkeleton } from "@/components/detail-header";
import { Note } from "@/components/note";
import { useSession } from "@/context/session";
import { Rollback } from "@/features/releases/rollback";
import { KillDialog } from "@/features/flags/kill-dialog";
import { ShiftSection } from "@/features/flags/shift-flow";
import { ApiError } from "@/lib/api";
import { changes, type Doc, docText, flagText, parseDoc } from "@/lib/doc";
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
  const latest = workspace?.unreadable?.version === version;
  const beforeUnreadable = base > 0 && other.data?.unreadable;
  return (
    <>
      <DetailHeader
        name={t("releases.title", { version: number })}
        icon={History}
        label={t("releases.about")}
        description={r.comment || undefined}
        status={r.unreadable ? <Badge variant="destructive">{t("releases.unreadable")}</Badge> : number === active && <Badge variant="success">{t("releases.active")}</Badge>}
        actions={workspace && !r.unreadable && (old || !!workspace.unreadable) && can("publisher") && <Rollback version={number} workspace={workspace} />}
        facts={[
          [t("releases.by"), <Actor key="by" id={r.publishedBy} />],
          [t("releases.at"), <When key="at" value={r.publishedAt ?? undefined} />],
          [t("nav.pages.flags"), r.unreadable ? (r.flags?.length ?? 0) : Object.keys(doc.flags).length],
          [
            "SHA-256",
            <span key="sha" className="flex items-center gap-1">
              <code className="font-mono text-xs">{shortSHA(r.sha256)}</code>
              <CopyButton compact value={r.sha256} />
            </span>,
          ],
        ]}
      />
      {r.unreadable ? (
        <div className="flex flex-col gap-5">
          <Note tone="warning">{t("releases.unreadableHint")}</Note>
          <Section title={t("releases.itsFlags")} description={latest ? t("releases.itsFlagsHint") : undefined}>
            {r.flags?.length ? (
              <ul className="divide-y divide-border">
                {r.flags.map((f) => (
                  <li key={f.key} className="flex min-h-12 flex-wrap items-center justify-between gap-3 py-2">
                    <span className="font-mono text-[13px] break-all">{f.key}</span>
                    {f.killed ? <Badge variant="destructive">{t("flags.killed")}</Badge> : latest && can("publisher") && <KillDialog flagKey={f.key} killed={false} compact />}
                  </li>
                ))}
              </ul>
            ) : (
              <p className="text-sm text-muted-foreground">{t("releases.noFlags")}</p>
            )}
          </Section>
        </div>
      ) : (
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
            ) : beforeUnreadable ? (
              <Note>{t("releases.beforeUnreadable", { version: base })}</Note>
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
      )}
    </>
  );
}
