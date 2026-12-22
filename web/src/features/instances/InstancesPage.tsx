import type { InstanceStatus } from '../../lib/api'
import type { Locale } from '../../locales/messages'
import { messages } from '../../locales/messages'

export function InstancesPage({ locale, instances }: { locale: Locale; instances: InstanceStatus[] }) {
  const t = messages[locale]
  return (
    <div className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
      <h2 className="text-sm font-semibold">{t.nav.instances}</h2>
      {instances.length === 0 ? (
        <p className="py-6 text-sm text-slate-500">{t.noData}</p>
      ) : (
        <div className="mt-4 overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead className="border-b border-black/10 text-xs text-slate-500 dark:border-white/10">
              <tr>
                <th className="py-2">Instance ID</th>
                <th className="py-2">Service</th>
                <th className="py-2">Applied</th>
                <th className="py-2">Rejected</th>
                <th className="py-2">SDK</th>
                <th className="py-2">Last Seen</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-black/5 font-mono text-xs dark:divide-white/5">
              {instances.map((i) => (
                <tr key={i.instanceId}>
                  <td className="py-2.5 font-medium">{i.instanceId}</td>
                  <td className="py-2.5">{i.service || '—'}</td>
                  <td className="py-2.5 text-emerald-700 dark:text-emerald-400">v{i.appliedVersion}</td>
                  <td className="py-2.5 text-rose-600">{Number(i.rejectedVersion) > 0 ? `v${i.rejectedVersion} (${i.rejectReason})` : '—'}</td>
                  <td className="py-2.5">{i.sdkVersion || '—'}</td>
                  <td className="py-2.5 text-slate-400">{i.lastSeenAt || '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
