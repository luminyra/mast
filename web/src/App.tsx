import { useCallback, useEffect, useMemo, useState } from 'react'
import { Activity, Flag, FlaskConical, LayoutDashboard, RefreshCw, Route, Server, ShieldCheck } from 'lucide-react'
import {
  MastClient,
  type AuditEntry,
  type ConnectionConfig,
  type Draft,
  type EventSchema,
  type Experiment,
  type IngestErrorRecord,
  type InstanceStatus,
  type Release,
  type StoredEvent,
} from './lib/api'
import { messages, type Locale } from './locales/messages'
import { OverviewPage } from './features/overview/OverviewPage'
import { FlagsPage } from './features/flags/FlagsPage'
import { InstancesPage } from './features/instances/InstancesPage'
import { ExperimentsPage } from './features/experiments/ExperimentsPage'
import { EventsPage } from './features/events/EventsPage'
import { DestinationsPage } from './features/destinations/DestinationsPage'
import { AuditPage } from './features/audit/AuditPage'

type Tab = 'overview' | 'flags' | 'instances' | 'experiments' | 'events' | 'destinations' | 'audit'

const STORAGE_KEY = 'mast_console_conn'

function loadInitialConn(): ConnectionConfig {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (raw) return JSON.parse(raw) as ConnectionConfig
  } catch {
    // ignore
  }
  return { server: 'http://localhost:8080', token: '', appId: 'demo', env: 'prod' }
}

export function App() {
  const [locale, setLocale] = useState<Locale>('zh')
  const [tab, setTab] = useState<Tab>('overview')
  const [conn, setConn] = useState<ConnectionConfig>(loadInitialConn)
  const [showConn, setShowConn] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  const [draft, setDraft] = useState<Draft | null>(null)
  const [releases, setReleases] = useState<Release[]>([])
  const [instances, setInstances] = useState<InstanceStatus[]>([])
  const [experiments, setExperiments] = useState<Experiment[]>([])
  const [schemas, setSchemas] = useState<EventSchema[]>([])
  const [events, setEvents] = useState<StoredEvent[]>([])
  const [ingestErrors, setIngestErrors] = useState<IngestErrorRecord[]>([])
  const [audit, setAudit] = useState<AuditEntry[]>([])

  const t = messages[locale]
  const client = useMemo(() => new MastClient(conn), [conn])

  const reload = useCallback(async () => {
    if (!conn.token) return
    setLoading(true)
    setError('')
    try {
      const [d, rels, inst, exps, scs, evs, errs, aud] = await Promise.all([
        client.getDraft(),
        client.listReleases(),
        client.listInstances(),
        client.listExperiments(),
        client.listSchemas(),
        client.listRecentEvents(),
        client.listIngestErrors(),
        client.listAudit(),
      ])
      setDraft(d)
      setReleases(rels.releases ?? [])
      setInstances(inst.instances ?? [])
      setExperiments(exps.experiments ?? [])
      setSchemas(scs.schemas ?? [])
      setEvents(evs.events ?? [])
      setIngestErrors(errs.errors ?? [])
      setAudit(aud.entries ?? [])
    } catch (err) {
      setError(String(err))
    } finally {
      setLoading(false)
    }
  }, [client, conn.token])

  useEffect(() => {
    void reload()
  }, [reload])

  function saveConn(next: ConnectionConfig) {
    setConn(next)
    localStorage.setItem(STORAGE_KEY, JSON.stringify(next))
    setShowConn(false)
  }

  const navItems: Array<{ id: Tab; label: string; icon: typeof Flag }> = [
    { id: 'overview', label: t.nav.overview, icon: LayoutDashboard },
    { id: 'flags', label: t.nav.flags, icon: Flag },
    { id: 'instances', label: t.nav.instances, icon: Server },
    { id: 'experiments', label: t.nav.experiments, icon: FlaskConical },
    { id: 'events', label: t.nav.events, icon: Activity },
    { id: 'destinations', label: t.nav.destinations, icon: Route },
    { id: 'audit', label: t.nav.audit, icon: ShieldCheck },
  ]

  return (
    <div className="flex min-h-screen">
      <aside className="w-60 shrink-0 border-r border-black/10 bg-white p-4 dark:border-white/10 dark:bg-slate-950">
        <div className="px-2 pb-4">
          <div className="text-lg font-bold tracking-tight">mast</div>
          <div className="text-xs text-slate-500">{t.brandSub}</div>
        </div>
        <nav className="space-y-1">
          {navItems.map((item) => {
            const Icon = item.icon
            const active = tab === item.id
            return (
              <button
                key={item.id}
                onClick={() => setTab(item.id)}
                className={`flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-sm transition ${
                  active
                    ? 'bg-amber-500/15 font-semibold text-amber-800 dark:text-amber-300'
                    : 'text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-900'
                }`}
              >
                <Icon className="h-4 w-4" />
                {item.label}
              </button>
            )
          })}
        </nav>
      </aside>

      <div className="flex flex-1 flex-col">
        <header className="flex items-center justify-between border-b border-black/10 bg-white px-6 py-3 dark:border-white/10 dark:bg-slate-950">
          <div className="flex items-center gap-2 font-mono text-xs">
            <span className="rounded bg-slate-100 px-2 py-1 dark:bg-slate-800">{conn.appId}</span>
            <span className="rounded bg-amber-500/15 px-2 py-1 text-amber-800 dark:text-amber-300">{conn.env}</span>
          </div>
          <div className="flex items-center gap-2">
            <button
              onClick={() => setLocale(locale === 'zh' ? 'en' : 'zh')}
              className="rounded-lg border border-black/15 px-2.5 py-1 text-xs dark:border-white/15"
            >
              {locale === 'zh' ? 'EN' : '中文'}
            </button>
            <button
              onClick={() => void reload()}
              disabled={loading}
              className="flex items-center gap-1 rounded-lg border border-black/15 px-2.5 py-1 text-xs dark:border-white/15"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} />
              {t.refresh}
            </button>
            <button
              onClick={() => setShowConn(!showConn)}
              className="rounded-lg bg-slate-900 px-3 py-1 text-xs font-medium text-white dark:bg-slate-100 dark:text-slate-900"
            >
              {t.connect}
            </button>
          </div>
        </header>

        <main className="flex-1 p-6">
          {showConn && <ConnPanel locale={locale} conn={conn} onSave={saveConn} />}
          {error && (
            <div className="mb-4 rounded-lg border border-rose-500/30 bg-rose-50 px-4 py-2 text-sm text-rose-800 dark:bg-rose-950/40 dark:text-rose-200">
              {error}
            </div>
          )}

          {tab === 'overview' && (
            <OverviewPage locale={locale} releases={releases} instances={instances} experiments={experiments} audit={audit} />
          )}
          {tab === 'flags' && <FlagsPage locale={locale} client={client} draft={draft} releases={releases} onChanged={() => void reload()} />}
          {tab === 'instances' && <InstancesPage locale={locale} instances={instances} />}
          {tab === 'experiments' && (
            <ExperimentsPage locale={locale} client={client} experiments={experiments} onChanged={() => void reload()} />
          )}
          {tab === 'events' && <EventsPage locale={locale} schemas={schemas} events={events} errors={ingestErrors} />}
          {tab === 'destinations' && <DestinationsPage locale={locale} />}
          {tab === 'audit' && <AuditPage locale={locale} entries={audit} />}
        </main>
      </div>
    </div>
  )
}

function ConnPanel({
  locale,
  conn,
  onSave,
}: {
  locale: Locale
  conn: ConnectionConfig
  onSave: (c: ConnectionConfig) => void
}) {
  const t = messages[locale]
  const [form, setForm] = useState(conn)
  return (
    <div className="mb-6 grid gap-3 rounded-xl border border-black/15 bg-white p-4 sm:grid-cols-4 dark:border-white/15 dark:bg-slate-900">
      <input
        value={form.server}
        onChange={(e) => setForm({ ...form, server: e.target.value })}
        placeholder={t.serverUrl}
        className="rounded-lg border border-black/15 px-3 py-1.5 text-sm dark:border-white/15 dark:bg-slate-950"
      />
      <input
        type="password"
        value={form.token}
        onChange={(e) => setForm({ ...form, token: e.target.value })}
        placeholder={t.token}
        className="rounded-lg border border-black/15 px-3 py-1.5 text-sm dark:border-white/15 dark:bg-slate-950"
      />
      <input
        value={form.appId}
        onChange={(e) => setForm({ ...form, appId: e.target.value })}
        placeholder={t.appId}
        className="rounded-lg border border-black/15 px-3 py-1.5 text-sm dark:border-white/15 dark:bg-slate-950"
      />
      <div className="flex gap-2">
        <input
          value={form.env}
          onChange={(e) => setForm({ ...form, env: e.target.value })}
          placeholder={t.env}
          className="w-24 rounded-lg border border-black/15 px-3 py-1.5 text-sm dark:border-white/15 dark:bg-slate-950"
        />
        <button onClick={() => onSave(form)} className="flex-1 rounded-lg bg-amber-600 px-3 py-1.5 text-sm font-medium text-white">
          {t.save}
        </button>
      </div>
    </div>
  )
}
