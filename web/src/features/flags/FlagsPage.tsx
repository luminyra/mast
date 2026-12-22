import { useState } from 'react'
import type { Draft, EvalResult, FlagChange, MastClient, Release } from '../../lib/api'
import type { Locale } from '../../locales/messages'
import { messages } from '../../locales/messages'

interface Props {
  locale: Locale
  client: MastClient
  draft: Draft | null
  releases: Release[]
  onChanged: () => void
}

export function FlagsPage({ locale, client, draft, releases, onChanged }: Props) {
  const t = messages[locale]
  const [docText, setDocText] = useState(() => draft?.documentJson || '{"flags":{}}')
  const [comment, setComment] = useState('')
  const [diff, setDiff] = useState<FlagChange[] | null>(null)
  const [status, setStatus] = useState<string>('')
  const [evalFlag, setEvalFlag] = useState('')
  const [evalSubject, setEvalSubject] = useState('user-1')
  const [evalRoles, setEvalRoles] = useState('staff')
  const [evalUseDraft, setEvalUseDraft] = useState(false)
  const [evalOut, setEvalOut] = useState<EvalResult | null>(null)

  async function handleSaveDraft() {
    try {
      await client.putDraft(docText)
      setStatus(locale === 'zh' ? '草稿已保存' : 'Draft saved')
      onChanged()
    } catch (err) {
      setStatus(String(err))
    }
  }

  async function handleDiff() {
    try {
      const res = await client.diffDraft()
      setDiff(res.changes ?? [])
    } catch (err) {
      setStatus(String(err))
    }
  }

  async function handlePublish() {
    try {
      const rel = await client.publishRelease(comment || 'console publish', docText)
      setStatus(`${locale === 'zh' ? '已发布版本' : 'Published'} v${rel.version}`)
      setComment('')
      setDiff(null)
      onChanged()
    } catch (err) {
      setStatus(String(err))
    }
  }

  async function handleKill(key: string, killed: boolean) {
    try {
      const rel = await client.killFlag(key, killed, killed ? 'emergency kill' : 'restore')
      setStatus(`v${rel.version}: ${key} killed=${killed}`)
      onChanged()
    } catch (err) {
      setStatus(String(err))
    }
  }

  async function handleRollback(ver: number) {
    try {
      const rel = await client.rollbackRelease(ver, `rollback to v${ver}`)
      setStatus(`Rolled back -> v${rel.version}`)
      onChanged()
    } catch (err) {
      setStatus(String(err))
    }
  }

  async function handleEval() {
    try {
      const roles = evalRoles
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)
      const res = await client.evaluate(evalFlag, evalSubject, roles, evalUseDraft)
      setEvalOut(res)
    } catch (err) {
      setStatus(String(err))
    }
  }

  const activeFlags: Array<{ key: string; killed: boolean; def: string }> = []
  if (releases[0]?.documentJson) {
    try {
      const parsed = JSON.parse(releases[0].documentJson) as {
        flags?: Record<string, { killed?: boolean; default?: string }>
      }
      for (const [k, v] of Object.entries(parsed.flags ?? {})) {
        activeFlags.push({ key: k, killed: Boolean(v.killed), def: v.default ?? '' })
      }
    } catch {
      // ignore
    }
  }

  return (
    <div className="space-y-6">
      {status && (
        <div className="rounded-lg border border-amber-500/30 bg-amber-50 px-4 py-2 text-sm text-amber-900 dark:bg-amber-950/40 dark:text-amber-200">
          {status}
        </div>
      )}

      <div className="grid gap-6 lg:grid-cols-3">
        <div className="space-y-3 rounded-xl border border-black/10 bg-white p-5 lg:col-span-2 dark:border-white/10 dark:bg-slate-900">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold">{t.draftEditor}</h2>
            <span className="font-mono text-xs text-slate-400">base v{draft?.baseVersion ?? 0}</span>
          </div>
          <textarea
            value={docText}
            onChange={(e) => setDocText(e.target.value)}
            rows={14}
            className="w-full rounded-lg border border-black/15 bg-slate-50 p-3 font-mono text-xs dark:border-white/15 dark:bg-slate-950"
          />
          <div className="flex flex-wrap items-center gap-2">
            <input
              value={comment}
              onChange={(e) => setComment(e.target.value)}
              placeholder={locale === 'zh' ? '发布说明...' : 'Release comment...'}
              className="flex-1 rounded-lg border border-black/15 px-3 py-1.5 text-sm dark:border-white/15 dark:bg-slate-950"
            />
            <button onClick={handleSaveDraft} className="rounded-lg border border-black/15 px-3 py-1.5 text-sm hover:bg-slate-100 dark:border-white/15 dark:hover:bg-slate-800">
              {t.saveDraft}
            </button>
            <button onClick={handleDiff} className="rounded-lg border border-black/15 px-3 py-1.5 text-sm hover:bg-slate-100 dark:border-white/15 dark:hover:bg-slate-800">
              {t.diffPreview}
            </button>
            <button onClick={handlePublish} className="rounded-lg bg-amber-600 px-4 py-1.5 text-sm font-medium text-white hover:bg-amber-700">
              {t.publish}
            </button>
          </div>
          {diff && (
            <div className="rounded-lg border border-black/10 bg-slate-50 p-3 text-xs dark:border-white/10 dark:bg-slate-950">
              <div className="font-semibold">Diff ({diff.length})</div>
              {diff.map((c) => (
                <div key={c.key} className="mt-1 font-mono">
                  <span className="font-semibold text-amber-700 dark:text-amber-400">[{c.kind}]</span> {c.key}
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="space-y-4 rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
          <h2 className="text-sm font-semibold">{t.explainTitle}</h2>
          <div className="space-y-2 text-sm">
            <input
              value={evalFlag}
              onChange={(e) => setEvalFlag(e.target.value)}
              placeholder="flag key (e.g. checkout-v2)"
              className="w-full rounded-lg border border-black/15 px-3 py-1.5 font-mono text-xs dark:border-white/15 dark:bg-slate-950"
            />
            <input
              value={evalSubject}
              onChange={(e) => setEvalSubject(e.target.value)}
              placeholder="subject (e.g. user-1)"
              className="w-full rounded-lg border border-black/15 px-3 py-1.5 font-mono text-xs dark:border-white/15 dark:bg-slate-950"
            />
            <input
              value={evalRoles}
              onChange={(e) => setEvalRoles(e.target.value)}
              placeholder="roles (comma-separated)"
              className="w-full rounded-lg border border-black/15 px-3 py-1.5 font-mono text-xs dark:border-white/15 dark:bg-slate-950"
            />
            <label className="flex items-center gap-2 text-xs text-slate-600 dark:text-slate-300">
              <input type="checkbox" checked={evalUseDraft} onChange={(e) => setEvalUseDraft(e.target.checked)} />
              {locale === 'zh' ? '使用未发布草稿求值' : 'Evaluate against draft'}
            </label>
            <button onClick={handleEval} className="w-full rounded-lg bg-slate-900 py-1.5 text-sm font-medium text-white dark:bg-slate-100 dark:text-slate-900">
              {t.evaluate}
            </button>
          </div>
          {evalOut && (
            <pre className="overflow-auto rounded-lg bg-slate-950 p-3 font-mono text-xs text-emerald-300">
              {JSON.stringify(evalOut, null, 2)}
            </pre>
          )}
        </div>
      </div>

      <div className="grid gap-6 lg:grid-cols-2">
        <div className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
          <h2 className="text-sm font-semibold">{t.killSwitch}</h2>
          <div className="mt-3 divide-y divide-black/5 dark:divide-white/5">
            {activeFlags.length === 0 ? (
              <p className="py-3 text-sm text-slate-500">{t.noData}</p>
            ) : (
              activeFlags.map((f) => (
                <div key={f.key} className="flex items-center justify-between py-2.5 text-sm">
                  <div>
                    <span className="font-mono font-medium">{f.key}</span>
                    <span className="ml-2 text-xs text-slate-500">default={f.def}</span>
                  </div>
                  <button
                    onClick={() => handleKill(f.key, !f.killed)}
                    className={`rounded-md px-2.5 py-1 text-xs font-medium ${
                      f.killed ? 'bg-emerald-600 text-white' : 'bg-rose-600 text-white'
                    }`}
                  >
                    {f.killed ? (locale === 'zh' ? '恢复' : 'Restore') : (locale === 'zh' ? '急停 Kill' : 'Kill')}
                  </button>
                </div>
              ))
            )}
          </div>
        </div>

        <div className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
          <h2 className="text-sm font-semibold">{locale === 'zh' ? '版本历史与回滚' : 'Release History'}</h2>
          <div className="mt-3 divide-y divide-black/5 dark:divide-white/5">
            {releases.map((r) => (
              <div key={String(r.version)} className="flex items-center justify-between py-2.5 text-sm">
                <div>
                  <span className="font-mono font-semibold">v{r.version}</span>
                  <span className="ml-2 text-slate-500">{r.comment}</span>
                </div>
                <button
                  onClick={() => handleRollback(Number(r.version))}
                  className="rounded-md border border-black/15 px-2.5 py-1 text-xs hover:bg-slate-100 dark:border-white/15 dark:hover:bg-slate-800"
                >
                  {locale === 'zh' ? '回滚到此版本' : 'Rollback'}
                </button>
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  )
}
