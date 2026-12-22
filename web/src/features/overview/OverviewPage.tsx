import type { AuditEntry, Experiment, InstanceStatus, Release } from '../../lib/api'
import type { Locale } from '../../locales/messages'
import { messages } from '../../locales/messages'

interface Props {
  locale: Locale
  releases: Release[]
  instances: InstanceStatus[]
  experiments: Experiment[]
  audit: AuditEntry[]
}

export function OverviewPage({ locale, releases, instances, experiments, audit }: Props) {
  const t = messages[locale]
  const latest = releases[0]
  let flagCount = 0
  if (latest?.documentJson) {
    try {
      const parsed = JSON.parse(latest.documentJson) as { flags?: Record<string, unknown> }
      flagCount = Object.keys(parsed.flags ?? {}).length
    } catch {
      flagCount = 0
    }
  }
  const running = experiments.filter((e) => e.state === 'EXPERIMENT_STATE_RUNNING').length

  const cards = [
    { label: t.activeRelease, value: latest ? `v${latest.version}` : 'v0' },
    { label: t.flagCount, value: String(flagCount) },
    { label: t.connectedInstances, value: String(instances.length) },
    { label: t.runningExperiments, value: String(running) },
  ]

  return (
    <div className="space-y-6">
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
        {cards.map((c) => (
          <div key={c.label} className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
            <div className="text-xs font-medium text-slate-500">{c.label}</div>
            <div className="mt-2 text-3xl font-semibold tracking-tight">{c.value}</div>
          </div>
        ))}
      </div>

      <div className="grid gap-6 lg:grid-cols-2">
        <div className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
          <h2 className="text-sm font-semibold">{locale === 'zh' ? '最近发布记录' : 'Recent Releases'}</h2>
          <div className="mt-3 divide-y divide-black/5 dark:divide-white/5">
            {releases.length === 0 ? (
              <p className="py-4 text-sm text-slate-500">{t.noData}</p>
            ) : (
              releases.slice(0, 6).map((r) => (
                <div key={String(r.version)} className="flex items-center justify-between py-2.5 text-sm">
                  <div>
                    <span className="font-mono font-semibold">v{r.version}</span>
                    <span className="ml-2 text-slate-500">{r.comment || '—'}</span>
                  </div>
                  <span className="font-mono text-xs text-slate-400">{r.publishedBy}</span>
                </div>
              ))
            )}
          </div>
        </div>

        <div className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
          <h2 className="text-sm font-semibold">{locale === 'zh' ? '最新审计动态' : 'Recent Audit Activity'}</h2>
          <div className="mt-3 divide-y divide-black/5 dark:divide-white/5">
            {audit.length === 0 ? (
              <p className="py-4 text-sm text-slate-500">{t.noData}</p>
            ) : (
              audit.slice(0, 6).map((a) => (
                <div key={a.id} className="flex items-center justify-between py-2.5 text-sm">
                  <div>
                    <span className="font-mono text-xs font-semibold text-amber-700 dark:text-amber-400">{a.action}</span>
                    <span className="ml-2 text-slate-500">{a.resourceId}</span>
                  </div>
                  <span className="font-mono text-xs text-slate-400">{a.actorId}</span>
                </div>
              ))
            )}
          </div>
        </div>
      </div>
    </div>
  )
}
