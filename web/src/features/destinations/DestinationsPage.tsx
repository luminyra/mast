import type { Locale } from '../../locales/messages'

export function DestinationsPage({ locale }: { locale: Locale }) {
  const items = [
    {
      name: 'silo Cold Archive (S3 / R2 / MinIO)',
      desc:
        locale === 'zh'
          ? '按 events/<app>/dt=YYYY-MM-DD/*.jsonl.gz 定期导出冷事件，可用 DuckDB / ClickHouse 直接查询。'
          : 'Exports raw cold events partitioned by app and date as gzipped JSONL for DuckDB / ClickHouse.',
      config: '[archive] enabled = true, hot_max_age = "720h"',
    },
    {
      name: 'dove Outbox -> NATS JetStream',
      desc:
        locale === 'zh'
          ? '事务内写入发件箱并投递 mast.events.<app>.<type>，供下游消费或联动 bell 触发通知。'
          : 'Stages release, kill, experiment, and cleaned events in PostgreSQL outbox and relays to JetStream.',
      config: '[events] enabled = true, stream = "MAST_EVENTS"',
    },
    {
      name: 'hail Standard Webhooks',
      desc:
        locale === 'zh'
          ? '按应用配置签名 Webhook 推送与重试，接收端通过 mast/sdk VerifyAndDispatch 验签。'
          : 'Signed per-app webhook delivery with retries via hail; verify with mast/sdk VerifyAndDispatch.',
      config: '[[apps.webhook]] url = "...", secret = "whsec_..."',
    },
    {
      name: 'Luminyra Platform Streams',
      desc:
        locale === 'zh'
          ? '自动订阅 ward / till / lark / weir / berth 的 NATS 领域事件，直接作为实验转化与护栏指标。'
          : 'Consumes ward, till, lark, weir, and berth JetStream events directly as experiment metrics.',
      config: '[[platform]] name = "till", stream = "TILL_EVENTS"',
    },
  ]

  return (
    <div className="grid gap-4 lg:grid-cols-2">
      {items.map((it) => (
        <div key={it.name} className="rounded-xl border border-black/10 bg-white p-5 dark:border-white/10 dark:bg-slate-900">
          <h3 className="text-sm font-semibold">{it.name}</h3>
          <p className="mt-2 text-sm text-slate-600 dark:text-slate-300">{it.desc}</p>
          <pre className="mt-3 rounded-lg bg-slate-100 p-2.5 font-mono text-xs dark:bg-slate-950">{it.config}</pre>
        </div>
      ))}
    </div>
  )
}
