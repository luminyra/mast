import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { AccentPicker } from "@/components/accent-picker";
import { CopyButton } from "@/components/copy-button";
import { ErrorAlert } from "@/components/error-alert";
import { Facts } from "@/components/facts";
import { PageHeader } from "@/components/page-header";
import { Row, Settings } from "@/components/section";
import { Segmented } from "@/components/segmented";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { useSession } from "@/context/session";
import { useTheme } from "@/context/theme-provider";
import { type Language, languages } from "@/i18n";
import { goDuration } from "@/lib/format";
import { settingsQuery } from "@/lib/queries";
import { useScope } from "@/lib/scope";

// SettingsPage is how mast is set up for the app. All of it but the look
// of the console comes from mast's configuration file, so it is shown and
// not edited here.
export function SettingsPage() {
  const { t } = useTranslation();
  const scope = useScope();
  const { config } = useSession();
  const s = useQuery(settingsQuery(scope.app));
  const d = s.data;
  return (
    <>
      <PageHeader wide title={t("nav.pages.settings")} description={t("settings.description")} />
      <ErrorAlert error={s.error} className="mb-4" />
      <Settings>
        <Appearance />
        <Row title={t("settings.connect")} description={t("settings.connectHint")}>
          <div className="flex flex-col gap-6">
            <Facts
              items={[
                { key: "app", label: t("settings.app"), value: <Copy value={scope.app} /> },
                { key: "env", label: t("nav.environment"), value: <Copy value={scope.env} /> },
              ]}
            />
            <Code title={t("settings.go")} text={goSnippet(scope.app, scope.env)} />
            <Code title={t("settings.snapshot")} text={`GET ${edge(config.server, scope.app)}/envs/${encodeURIComponent(scope.env)}/snapshot`} />
            <Code title={t("settings.ingest")} text={`POST ${edge(config.server, scope.app)}/events`} />
          </div>
        </Row>
        {s.isPending && <Skeleton className="my-8 h-60 w-full rounded-2xl" />}
        {d && (
          <>
            <Row title={t("settings.stream")} description={t("settings.streamHint")}>
              <Facts
                items={[
                  { key: "on", label: t("settings.status"), value: <OnOff on={d.stream.enabled} /> },
                  ...(d.stream.enabled
                    ? [
                        { key: "stream", label: t("settings.streamName"), value: <Mono>{d.stream.name}</Mono> },
                        { key: "subjects", label: t("settings.subjects"), value: <Mono>{`${d.stream.subjectPrefix}.>`}</Mono> },
                      ]
                    : []),
                ]}
              />
            </Row>
            <Row title={t("settings.webhook")} description={t("settings.webhookHint")}>
              {d.webhook ? (
                <Facts
                  items={[
                    { key: "state", label: t("settings.status"), value: d.webhook.usable ? <Badge variant="success">{t("settings.on")}</Badge> : <Badge variant="destructive">{t("settings.badSecret")}</Badge> },
                    { key: "host", label: t("settings.host"), value: <Mono>{d.webhook.host}</Mono> },
                    { key: "events", label: t("nav.pages.events"), value: d.webhook.events?.length ? <span className="flex flex-wrap justify-end gap-1.5">{d.webhook.events.map((e) => <Badge key={e} variant="secondary" className="font-mono">{e}</Badge>)}</span> : t("settings.everyEvent") },
                  ]}
                />
              ) : (
                <p className="text-sm text-muted-foreground">{t("settings.noWebhook")}</p>
              )}
            </Row>
            <Row title={t("settings.platforms")} description={t("settings.platformsHint")}>
              {d.platforms?.length ? (
                <Facts
                  items={d.platforms.map((p) => ({
                    key: p.name,
                    label: <span className="font-medium text-foreground">{p.name}</span>,
                    value: (
                      <span className="flex flex-wrap items-center justify-end gap-2">
                        <Mono>{p.stream}</Mono>
                        <Badge variant="outline" className="font-mono">
                          {p.env}
                        </Badge>
                      </span>
                    ),
                  }))}
                />
              ) : (
                <p className="text-sm text-muted-foreground">{t("settings.noPlatforms")}</p>
              )}
            </Row>
            <Row title={t("settings.data")} description={t("settings.dataHint")}>
              <Facts
                items={[
                  { key: "limit", label: t("settings.limit"), value: d.limits.ingestPerWindow > 0 ? t("settings.limitValue", { events: d.limits.ingestPerWindow.toLocaleString(), window: goDuration(d.limits.window) }) : t("settings.noLimit") },
                  { key: "rollup", label: t("settings.rollup"), value: t("settings.rollupValue", { every: goDuration(d.rollup.every), dayEvery: goDuration(d.rollup.dayEvery) }) },
                  { key: "archive", label: t("settings.archive"), value: d.archive.enabled ? t("settings.archiveValue", { age: goDuration(d.archive.hotMaxAge) }) : <OnOff on={false} /> },
                  ...(d.archive.enabled ? [{ key: "where", label: d.archive.kind === "bucket" ? t("settings.bucket") : t("settings.directory"), value: <Mono>{d.archive.location}</Mono> }] : []),
                ]}
              />
            </Row>
          </>
        )}
      </Settings>
    </>
  );
}

const edge = (server: string, app: string) => `${server.replace(/\/$/, "")}/v1/edge/apps/${encodeURIComponent(app)}`;

const goSnippet = (app: string, env: string) => `syncer := mast.NewSyncer(client, flags, mast.SyncConfig{
	AppID:   ${JSON.stringify(app)},
	Env:     ${JSON.stringify(env)},
	Service: "checkout",
})`;

function Mono({ children }: { children: ReactNode }) {
  return <span className="font-mono text-[13px] break-all">{children}</span>;
}

function Copy({ value }: { value: string }) {
  return (
    <span className="flex items-center justify-end gap-1">
      <Mono>{value}</Mono>
      <CopyButton compact value={value} />
    </span>
  );
}

function OnOff({ on }: { on: boolean }) {
  const { t } = useTranslation();
  return on ? <Badge variant="success">{t("settings.on")}</Badge> : <Badge variant="secondary" className="h-6 px-2.5">{t("settings.off")}</Badge>;
}

function Code({ title, text }: { title: string; text: string }) {
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between gap-2">
        <span className="text-sm font-medium">{title}</span>
        <CopyButton compact value={text} />
      </div>
      <pre tabIndex={0} className="overflow-x-auto rounded-xl bg-muted outline-ring focus-visible:outline-2 px-4 py-3 font-mono text-[12.5px] leading-5 [tab-size:4]">{text}</pre>
    </div>
  );
}

// Appearance is how the console looks in this browser: the scheme, the
// theme color and the language.
function Appearance() {
  const { t, i18n } = useTranslation();
  const { theme, setTheme } = useTheme();
  const schemes = [
    { value: "system" as const, label: t("nav.system") },
    { value: "light" as const, label: t("nav.light") },
    { value: "dark" as const, label: t("nav.dark") },
  ];
  return (
    <Row title={t("nav.appearance")} description={t("accent.description")}>
      <div className="flex flex-col gap-6">
        <div className="flex flex-col gap-2">
          <span className="text-sm font-medium">{t("accent.scheme")}</span>
          <Segmented items={schemes} value={theme} label={t("accent.scheme")} onChange={(v) => setTheme(v)} />
        </div>
        <div className="flex flex-col gap-2">
          <span className="text-sm font-medium">{t("accent.label")}</span>
          <AccentPicker />
        </div>
        <div className="flex flex-col gap-2">
          <span className="text-sm font-medium">{t("nav.language")}</span>
          <Segmented items={(Object.keys(languages) as Language[]).map((l) => ({ value: l, label: languages[l] }))} value={i18n.resolvedLanguage as Language} label={t("nav.language")} onChange={(l) => void i18n.changeLanguage(l)} />
        </div>
      </div>
    </Row>
  );
}
