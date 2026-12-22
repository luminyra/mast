import type { AuditEntry } from '../../lib/api'
import type { Locale } from '../../locales/messages'
import { messages } from '../../locales/messages'

export function AuditPage({ locale, entries }: { locale: Locale; entries: AuditEntry[] }) {
  const t = messages[locale]
  return (
    <div className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
      <h2 className="text-sm font-semibold">{t.nav.audit} (wake)</h2>
      {entries.length === 0 ? (
        <p className="py-6 text-sm text-slate-500">{t.noData}</p>
      ) : (
        <div className="mt-3 overflow-x-auto">
          <table className="w-full text-left font-mono text-xs">
            <thead className="border-b border-black/10 text-slate-500 dark:border-white/10">
              <tr>
                <th className="py-2">Occurred</th>
                <th className="py-2">Action</th>
                <th className="py-2">Actor</th>
                <th className="py-2">Resource</th>
                <th className="py-2">Reason</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-black/5 dark:divide-white/5">
              {entries.map((e) => (
                <tr key={e.id}>
                  <td className="py-2 text-slate-400">{e.occurredAt}</td>
                  <td className="py-2 font-semibold text-amber-700 dark:text-amber-400">{e.action}</td>
                  <td className="py-2">
                    {e.actorKind}:{e.actorId}
                  </td>
                  <td className="py-2">
                    {e.resourceType}/{e.resourceId}
                  </td>
                  <td className="py-2 text-slate-500">{e.reason || '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
