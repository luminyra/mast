import { AccentPicker } from "@luminyra/console/accent-picker";
import { CopyButton } from "@luminyra/console/copy-button";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { type Fact, Facts } from "@luminyra/console/facts";
import { type Language, languages } from "@luminyra/console/lib/i18n";
import { Row, Settings } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { useTheme } from "@luminyra/console/theme-provider";
import { Badge } from "@luminyra/console/ui/badge";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { PageHeader } from "@/components/page-header";
import { useSession } from "@/context/session";
import { Keys } from "@/features/settings/keys";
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
  const limit = (events: number, window: string) => (events > 0 ? t("settings.limitValue", { events: events.toLocaleString(), window: goDuration(window) }) : t("settings.noLimit"));
  return (
    <>
      <PageHeader wide title={t("nav.pages.settings")} description={t("settings.description")} />
      <ErrorAlert error={s.error} className="mb-4" />
      <Settings>
        <Appearance />
        <Row title={t("settings.connect")} description={t("settings.connectHint")}>
          <div className="flex flex-col gap-5">
            <Facts
              align="end"
              items={[
                [t("settings.app"), <Copy value={scope.app} />],
                [t("nav.environment"), <Copy value={scope.env} />],
              ]}
            />
            <Code title={t("settings.go")} text={goSnippet(scope.app, scope.env)} />
            <Code title={t("settings.snapshot")} text={`GET ${edge(config.server, scope.app)}/envs/${encodeURIComponent(scope.env)}/snapshot`} />
            <Code title={t("settings.ingest")} text={`POST ${edge(config.server, scope.app)}/events`} />
          </div>
        </Row>
        {s.isPending && <Skeleton className="my-8 h-60 w-full rounded-xl" />}
        {d && (
          <>
            {d.keys && <Keys keys={d.keys} envs={d.envs} />}
            <Row title={t("settings.stream")} description={t("settings.streamHint")}>
              <Facts
                align="end"
                items={[
                  [t("settings.status"), <OnOff on={d.stream.enabled} />],
                  d.stream.enabled && [t("settings.streamName"), <Mono>{d.stream.name}</Mono>],
                  d.stream.enabled && [t("settings.subjects"), <Mono>{`${d.stream.subjectPrefix}.>`}</Mono>],
                ]}
              />
            </Row>
            <Row title={t("settings.webhook")} description={t("settings.webhookHint")}>
              {d.webhook ? (
                <Facts
                  align="end"
                  items={[
                    [t("settings.status"), d.webhook.usable ? <Badge variant="success">{t("settings.on")}</Badge> : <Badge variant="destructive">{t("settings.badSecret")}</Badge>],
                    [t("settings.host"), <Mono>{d.webhook.host}</Mono>],
                    [t("nav.pages.events"), d.webhook.events?.length ? <span className="flex flex-wrap justify-end gap-1.5">{d.webhook.events.map((e) => <Badge key={e} variant="secondary" className="font-mono">{e}</Badge>)}</span> : t("settings.everyEvent")],
                  ]}
                />
              ) : (
                <p className="text-sm text-muted-foreground">{t("settings.noWebhook")}</p>
              )}
            </Row>
            <Row title={t("settings.platforms")} description={t("settings.platformsHint")}>
              {d.platforms?.length ? (
                <Facts
                  align="end"
                  items={d.platforms.map((p): Fact => [
                    <span className="font-medium text-foreground">{p.name}</span>,
                    <span className="flex flex-wrap items-center justify-end gap-2">
                      <Mono>{p.stream}</Mono>
                      <Badge variant="outline" className="font-mono">
                        {p.env}
                      </Badge>
                    </span>,
                  ])}
                />
              ) : (
                <p className="text-sm text-muted-foreground">{t("settings.noPlatforms")}</p>
              )}
            </Row>
            <Row title={t("settings.data")} description={t("settings.dataHint")}>
              <Facts
                align="end"
                items={[
                  [t("settings.limit"), limit(d.limits.ingestPerWindow, d.limits.window)],
                  // An older mast does not say.
                  d.limits.usersPerWindow !== undefined && [t("settings.usersLimit"), limit(d.limits.usersPerWindow, d.limits.window)],
                  d.limits.visitorsPerWindow !== undefined && [t("settings.visitorsLimit"), limit(d.limits.visitorsPerWindow, d.limits.window)],
                  d.limits.clientPerWindow !== undefined && [t("settings.clientLimit"), limit(d.limits.clientPerWindow, d.limits.window)],
                  [t("settings.rollup"), t("settings.rollupValue", { every: goDuration(d.rollup.every), dayEvery: goDuration(d.rollup.dayEvery) })],
                  [t("settings.archive"), d.archive.enabled ? t("settings.archiveValue", { age: goDuration(d.archive.hotMaxAge) }) : <OnOff on={false} />],
                  d.archive.enabled && [d.archive.kind === "bucket" ? t("settings.bucket") : t("settings.directory"), <Mono>{d.archive.location}</Mono>],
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
      <div className="flex flex-col gap-5">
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
