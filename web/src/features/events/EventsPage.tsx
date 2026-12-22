import type { EventSchema, IngestErrorRecord, StoredEvent } from '../../lib/api'
import type { Locale } from '../../locales/messages'
import { messages } from '../../locales/messages'

interface Props {
  locale: Locale
  schemas: EventSchema[]
  events: StoredEvent[]
  errors: IngestErrorRecord[]
}

export function EventsPage({ locale, schemas, events, errors }: Props) {
  const t = messages[locale]
  return (
    <div className="space-y-6">
      <div className="grid gap-6 lg:grid-cols-2">
        <div className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
          <h2 className="text-sm font-semibold">{locale === 'zh' ? '事件字典 (Schema)' : 'Event Schemas'}</h2>
          {schemas.length === 0 ? (
            <p className="py-4 text-sm text-slate-500">{t.noData}</p>
          ) : (
            <div className="mt-3 divide-y divide-black/5 text-sm dark:divide-white/5">
              {schemas.map((s) => (
                <div key={s.name} className="py-2.5">
                  <div className="flex items-center justify-between">
                    <span className="font-mono font-semibold">{s.name}</span>
                    <span className="rounded bg-slate-100 px-2 py-0.5 text-xs dark:bg-slate-800">
                      {s.strict ? 'strict' : 'loose'} · {(s.fields ?? []).length} fields
                    </span>
                  </div>
                  {s.description && <p className="mt-1 text-xs text-slate-500">{s.description}</p>}
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
          <h2 className="text-sm font-semibold">{locale === 'zh' ? '校验失败与脏数据 (Ingest Errors)' : 'Ingest Validation Errors'}</h2>
          {errors.length === 0 ? (
            <p className="py-4 text-sm text-slate-500">{t.noData}</p>
          ) : (
            <div className="mt-3 divide-y divide-black/5 font-mono text-xs dark:divide-white/5">
              {errors.map((e) => (
                <div key={e.id} className="py-2.5">
                  <div className="font-semibold text-rose-600">{e.eventName || '(unnamed)'}</div>
                  <div className="mt-0.5 text-slate-500">{e.reason}</div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>

      <div className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
        <h2 className="text-sm font-semibold">{locale === 'zh' ? '实时事件抽样' : 'Recent Events'}</h2>
        {events.length === 0 ? (
          <p className="py-4 text-sm text-slate-500">{t.noData}</p>
        ) : (
          <div className="mt-3 overflow-x-auto">
            <table className="w-full text-left text-xs font-mono">
              <thead className="border-b border-black/10 text-slate-500 dark:border-white/10">
                <tr>
                  <th className="py-2">Event</th>
                  <th className="py-2">Subject</th>
                  <th className="py-2">Source</th>
                  <th className="py-2">Properties</th>
                  <th className="py-2">Occurred</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-black/5 dark:divide-white/5">
                {events.map((ev) => (
                  <tr key={ev.eventId}>
                    <td className="py-2 font-semibold">{ev.name}</td>
                    <td className="py-2">{ev.subjectId || ev.anonymousId}</td>
                    <td className="py-2 text-slate-500">{ev.source}</td>
                    <td className="max-w-md truncate py-2 text-slate-500">{ev.propertiesJson}</td>
                    <td className="py-2 text-slate-400">{ev.occurredAt}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  )
}
