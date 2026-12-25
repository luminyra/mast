import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { NotFound } from "@luminyra/console/not-found";
import { Row, Section, Settings } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@luminyra/console/ui/tabs";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { Flag as FlagIcon, FlaskConical, TestTubeDiagonal, Undo2 } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { ChangeBadge } from "@/components/badges";
import { DiffView } from "@/components/diff-view";
import { DetailError, DetailHeader, DetailHeaderSkeleton } from "@/components/detail-header";
import { JSONEditor } from "@/components/json-editor";
import { Note } from "@/components/note";
import { PageHeader } from "@/components/page-header";
import { useSession } from "@/context/session";
import { FlagForm } from "@/features/flags/flag-form";
import { FlagFlow } from "@/features/flags/flow";
import { KillDialog } from "@/features/flags/kill-dialog";
import { Serving } from "@/features/flags/serving";
import { ShiftSection } from "@/features/flags/shift-flow";
import { type Flag, flagText, referrers, variantsOf } from "@/lib/doc";
import { valueSlots } from "@/lib/flag-flow";
import { newName } from "@/lib/names";
import { editDraft, experimentsQuery, type Workspace, workspaceQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// FlagPage is one flag: its settings and rules as the draft has them,
// the same as JSON, and how they differ from what is live.
export function FlagPage() {
  const { t } = useTranslation();
  const scope = useScope();
  const { key = "" } = useParams({ strict: false });
  const { can } = useSession();
  const w = useQuery(workspaceQuery(scope));
  if (w.isPending) return <DetailHeaderSkeleton />;
  if (w.isError) return <DetailError name={key === newName ? t("flags.new") : key} error={w.error} />;
  if (key === newName) return can("editor") ? <NewFlag w={w.data} /> : <NotFound />;
  if (!Object.hasOwn(w.data.doc.flags, key) && !Object.hasOwn(w.data.live.flags, key)) return <NotFound />;
  return <OneFlag key={key} name={key} w={w.data} />;
}

function NewFlag({ w }: { w: Workspace }) {
  const { t } = useTranslation();
  const scope = useScope();
  const navigate = useNavigate();
  return (
    <>
      <PageHeader title={t("flags.new")} description={t("flags.newHint")} />
      <FlagForm
        create
        doc={w.doc}
        onSave={async (key, flag) => {
          await editDraft(scope, (doc) => {
            if (Object.hasOwn(doc.flags, key)) throw new Error(t("flags.taken"));
            doc.flags[key] = flag;
            return doc;
          });
          void navigate({ to: scope.to(`flags/${encodeURIComponent(key)}`), replace: true });
        }}
      />
    </>
  );
}

function OneFlag({ name, w }: { name: string; w: Workspace }) {
  const { t } = useTranslation();
  const scope = useScope();
  const navigate = useNavigate();
  const { can } = useSession();
  const live = w.live.flags[name] as Flag | undefined;
  const flag = w.doc.flags[name] as Flag | undefined;
  const change = w.changes[name];
  // While the form has unsaved changes it stays on the flag they were
  // made on, whatever the draft becomes meanwhile.
  const [held, setHeld] = useState<Flag | null>(null);
  const experiments = useQuery(experimentsQuery(scope)).data?.filter((e) => e.flagKey === name) ?? [];
  const undo = useMutation({
    mutationFn: () =>
      editDraft(scope, (doc) => {
        if (live) doc.flags[name] = live;
        else delete doc.flags[name];
        return doc;
      }),
    onSuccess: () => {
      if (!live) void navigate({ to: scope.to("flags"), replace: true });
    },
  });
  const used = referrers(w.doc, name);
  const save = (next: Flag, killed?: boolean) =>
    editDraft(scope, (doc) => {
      // The form does not touch the kill switch, which may have been
      // thrown since it was opened.
      doc.flags[name] = killed === undefined ? { ...next, killed: doc.flags[name]?.killed } : next;
      return doc;
    });
  const shown = held ?? flag;
  return (
    <>
      <DetailHeader
        mono
        icon={FlagIcon}
        name={name}
        label={t("flags.about")}
        description={(flag ?? live)?.description}
        status={
          <>
            {live?.killed && <Badge variant="destructive">{t("flags.killed")}</Badge>}
            {!live && <Badge variant="secondary" className="h-6 px-2.5">{t("flags.notLive")}</Badge>}
            <ChangeBadge change={change} />
          </>
        }
        actions={
          <>
            <Button variant="outline" nativeButton={false} render={<Link to={scope.to("evaluate")} search={{ flag: name }} />}>
              <TestTubeDiagonal data-icon="inline-start" />
              {t("flags.try")}
            </Button>
            {live && can("publisher") && <KillDialog flagKey={name} killed={!!live.killed} />}
          </>
        }
        facts={[
          [t("flags.type"), t(`flags.types.${(flag ?? live)?.type ?? "bool"}`)],
          [t("flags.serving"), <Serving key="serving" flag={live} />],
          [t("flags.variants"), Object.keys(variantsOf((flag ?? live)!)).join(", ")],
        ]}
      />
      {w.killedBeside.includes(name) && (
        <Note tone="warning" className="mb-6">
          {t(w.unreadable ? "flags.olderLost" : "flags.older", { version: w.active.version })}
        </Note>
      )}
      {!flag && (
        <Note
          tone="warning"
          className="mb-6"
          action={
            can("editor") && (
              <Button variant="outline" size="sm" disabled={undo.isPending} onClick={() => undo.mutate()}>
                <Undo2 />
                {t("flags.keep")}
              </Button>
            )
          }
        >
          {t("flags.removedNote")}
        </Note>
      )}
      {held && flag && flagText(held) !== flagText(flag) && (
        <Note tone="warning" className="mb-6">
          {t("flags.changedMeanwhile")}
        </Note>
      )}
      {experiments.length > 0 && (
        <ul className="mb-6 flex flex-wrap gap-2">
          {experiments.map((e) => (
            <li key={e.id}>
              <Button variant="outline" size="sm" nativeButton={false} render={<Link to={scope.to(`experiments/${encodeURIComponent(e.id)}`)} />}>
                <FlaskConical />
                {e.name}
              </Button>
            </li>
          ))}
        </ul>
      )}
      <Answers name={name} w={w} />
      <Tabs defaultValue={flag ? "settings" : "changes"}>
        <TabsList className="mb-2">
          {flag && <TabsTrigger value="settings">{t("flags.tabs.settings")}</TabsTrigger>}
          {flag && <TabsTrigger value="json">JSON</TabsTrigger>}
          <TabsTrigger value="changes">
            {t("flags.tabs.changes")}
            {change && <span className="size-1.5 rounded-full bg-warning" aria-hidden="true" />}
          </TabsTrigger>
        </TabsList>
        {flag && shown && (
          <TabsContent value="settings" keepMounted className="flex flex-col gap-5 data-hidden:hidden">
            <FlagForm
              key={flagText(shown)}
              doc={w.doc}
              name={name}
              flag={shown}
              onDirty={(dirty) => setHeld(dirty ? (held ?? flag) : null)}
              onSave={async (_key, next) => {
                await save(next);
                setHeld(null);
              }}
            />
            {can("editor") && (
              <Settings>
                <Row title={t("flags.delete")} description={t("flags.deleteHint")}>
                  {used.length > 0 ? (
                    <p className="text-sm text-muted-foreground">
                      {t("flags.required")} <span className="font-mono text-[13px] text-foreground">{used.join(", ")}</span>
                    </p>
                  ) : (
                    <ConfirmDialog
                      trigger={<Button variant="destructive">{t("flags.delete")}</Button>}
                      description={live ? t("flags.deleteConfirm", { key: name }) : t("flags.deleteUnpublished", { key: name })}
                      onConfirm={() =>
                        editDraft(scope, (doc) => {
                          delete doc.flags[name];
                          return doc;
                        })
                      }
                      onDone={() => void navigate({ to: scope.to("flags") })}
                    />
                  )}
                </Row>
              </Settings>
            )}
          </TabsContent>
        )}
        {flag && (
          <TabsContent value="json">
            <Section title="JSON" description={t("flags.jsonHint")}>
              <JSONEditor key={flagText(flag)} text={flagText(flag)} label={name} readOnly={!can("editor")} onSave={(text) => save(JSON.parse(text) as Flag, true)} />
            </Section>
          </TabsContent>
        )}
        <TabsContent value="changes" className="flex flex-col gap-5">
          {change && <ShiftSection single from={w.live} to={w.doc} changes={{ [name]: change }} labels={[w.active.version ? `v${w.active.version}` : "∅", t("nav.pages.draft")]} />}
          <Section
            flush
            title={t("flags.changesTitle")}
            description={t("flags.changesHint")}
            action={
              flag &&
              change &&
              can("editor") && (
                <ConfirmDialog
                  trigger={
                    <Button variant="outline" size="sm">
                      <Undo2 />
                      {t("flags.undo")}
                    </Button>
                  }
                  confirmLabel={t("flags.undo")}
                  description={t("flags.undoConfirm")}
                  onConfirm={() => undo.mutateAsync()}
                />
              )
            }
          >
            <DiffView from={flagText(live)} to={flagText(flag)} labels={[w.active.version ? `v${w.active.version}` : "∅", t("nav.pages.draft")]} empty={t("flags.noChanges")} />
          </Section>
        </TabsContent>
      </Tabs>
    </>
  );
}

// Answers draws who gets what from the flag, live or once the draft is
// published, and where a rule's rollout is changed on the spot.
function Answers({ name, w }: { name: string; w: Workspace }) {
  const { t } = useTranslation();
  const { can } = useSession();
  const change = w.changes[name];
  const [picked, setPicked] = useState<"live" | "draft">("live");
  const slots = useMemo(() => valueSlots(w.live, w.doc), [w]);
  // A flag that is not live yet, or no longer changed, has one version.
  const version = change === "added" ? "draft" : change ? picked : "live";
  const flags = useMemo(() => [{ key: name, flag: (version === "live" ? w.live : w.doc).flags[name] as Flag | undefined }], [name, version, w]);
  return (
    <Section
      flush
      className="mb-6"
      title={t("ways.titleOne")}
      description={t(can("editor") ? "ways.descriptionOne" : "ways.readOnlyOne")}
      action={
        change === "modified" || change === "removed" ? (
          <Segmented
            label={t("ways.version")}
            value={picked}
            onChange={setPicked}
            items={[
              { value: "live", label: t("evaluate.live", { version: w.active.version }) },
              { value: "draft", label: t("nav.pages.draft") },
            ]}
          />
        ) : (
          <Badge variant="outline" className="h-6 px-2.5">
            {version === "draft" ? t("nav.pages.draft") : t("evaluate.live", { version: w.active.version })}
          </Badge>
        )
      }
    >
      <FlagFlow flags={flags} slots={slots} draft={w.doc} version={version === "live" ? `v${w.active.version}` : t("nav.pages.draft")} toolbar={false} />
    </Section>
  );
}
