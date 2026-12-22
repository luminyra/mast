import { useState } from 'react'
import type { Experiment, ExperimentResults, MastClient } from '../../lib/api'
import type { Locale } from '../../locales/messages'
import { messages } from '../../locales/messages'

interface Props {
  locale: Locale
  client: MastClient
  experiments: Experiment[]
  onChanged: () => void
}

export function ExperimentsPage({ locale, client, experiments, onChanged }: Props) {
  const t = messages[locale]
  const [selected, setSelected] = useState<ExperimentResults | null>(null)
  const [msg, setMsg] = useState('')

  async function loadResults(id: string) {
    try {
      setSelected(await client.getExperimentResults(id))
      setMsg('')
    } catch (err) {
      setMsg(String(err))
    }
  }

  async function action(fn: () => Promise<unknown>) {
    try {
      await fn()
      onChanged()
    } catch (err) {
      setMsg(String(err))
    }
  }

  return (
    <div className="space-y-6">
      {msg && <div className="rounded-lg bg-rose-50 px-4 py-2 text-sm text-rose-800">{msg}</div>}

      <div className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
        <h2 className="text-sm font-semibold">{t.nav.experiments}</h2>
        {experiments.length === 0 ? (
          <p className="py-6 text-sm text-slate-500">{t.noData}</p>
        ) : (
          <div className="mt-3 divide-y divide-black/5 dark:divide-white/5">
            {experiments.map((e) => (
              <div key={e.id} className="flex flex-wrap items-center justify-between gap-3 py-3 text-sm">
                <div>
                  <div className="font-medium">{e.name}</div>
                  <div className="font-mono text-xs text-slate-500">
                    flag={e.flagKey} · control={e.controlVariant} · {e.state.replace('EXPERIMENT_STATE_', '')}
                  </div>
                </div>
                <div className="flex items-center gap-2">
                  <button
                    onClick={() => loadResults(e.id)}
                    className="rounded-md bg-slate-900 px-3 py-1 text-xs text-white dark:bg-slate-100 dark:text-slate-900"
                  >
                    {locale === 'zh' ? '查看统计' : 'Results'}
                  </button>
                  {e.state !== 'EXPERIMENT_STATE_RUNNING' && e.state !== 'EXPERIMENT_STATE_CONCLUDED' && (
                    <button
                      onClick={() => action(() => client.startExperiment(e.id))}
                      className="rounded-md border border-emerald-600 px-2.5 py-1 text-xs text-emerald-700"
                    >
                      Start
                    </button>
                  )}
                  {e.state === 'EXPERIMENT_STATE_RUNNING' && (
                    <button
                      onClick={() => action(() => client.pauseExperiment(e.id))}
                      className="rounded-md border border-amber-600 px-2.5 py-1 text-xs text-amber-700"
                    >
                      Pause
                    </button>
                  )}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      {selected && (
        <div className="space-y-4 rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
          <div className="flex items-center justify-between">
            <h3 className="text-sm font-semibold">
              {selected.primary?.metric?.name} ({selected.primary?.metric?.eventName})
            </h3>
            {selected.srm && (
              <span
                className={`rounded-full px-3 py-0.5 text-xs font-medium ${
                  selected.srm.mismatch
                    ? 'bg-rose-100 text-rose-800 dark:bg-rose-950 dark:text-rose-200'
                    : 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-200'
                }`}
              >
                {selected.srm.mismatch ? t.srmWarning : `${t.srmHealthy} (n=${selected.srm.totalExposures}, p=${selected.srm.pValue.toFixed(4)})`}
              </span>
            )}
          </div>
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead className="border-b border-black/10 text-xs text-slate-500 dark:border-white/10">
                <tr>
                  <th className="py-2">Variant</th>
                  <th className="py-2">Exposures</th>
                  <th className="py-2">Conversions</th>
                  <th className="py-2">Mean / Rate</th>
                  <th className="py-2">Lift</th>
                  <th className="py-2">95% CI</th>
                  <th className="py-2">p-value</th>
                  <th className="py-2">Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-black/5 font-mono text-xs dark:divide-white/5">
                {(selected.primary?.variants ?? []).map((v) => (
                  <tr key={v.variant}>
                    <td className="py-2.5 font-semibold">{v.variant}</td>
                    <td className="py-2.5">{v.exposures}</td>
                    <td className="py-2.5">{v.conversions}</td>
                    <td className="py-2.5">{(v.mean * 100).toFixed(2)}%</td>
                    <td className="py-2.5">{(v.lift * 100).toFixed(2)}pp</td>
                    <td className="py-2.5">
                      [{(v.ciLow * 100).toFixed(2)}%, {(v.ciHigh * 100).toFixed(2)}%]
                    </td>
                    <td className="py-2.5">{v.pValue.toFixed(4)}</td>
                    <td className="py-2.5">
                      <span
                        className={`rounded px-2 py-0.5 ${
                          v.significant ? 'bg-emerald-600 text-white' : 'bg-slate-200 text-slate-700 dark:bg-slate-800 dark:text-slate-300'
                        }`}
                      >
                        {v.significant ? t.significant : t.notSignificant}
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </div>
  )
}
