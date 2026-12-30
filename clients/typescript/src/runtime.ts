import { HttpError } from './http.js'
import { MastClient, type MastOptions, type FlagSnapshot, type IngestResult, type MastEvent } from './mast.js'

export interface MastRuntimeOptions extends MastOptions {
  env: string
  ttlMs?: number
  exposureIntervalMs?: number
  batchSize?: number
  maxQueue?: number
  flushIntervalMs?: number
  onError?: (error: unknown) => void
  onResult?: (result: IngestResult) => void
}

export type TrackEvent = Pick<MastEvent, 'name' | 'value' | 'properties' | 'occurred_at' | 'event_id'>

const maxBody = 1024 * 1024
const maxBuffer = 8 * maxBody
const encoder = new TextEncoder()
const envelopeBytes = encoder.encode(JSON.stringify({ events: [], sent_at: new Date().toISOString() })).length

function positive(n: number, max = 2147483647): number {
  if (!Number.isInteger(n) || n <= 0 || n > max) throw new RangeError('Invalid Mast runtime limit')
  return n
}

/** Scoped to a single identity, app and environment. Close before changing any of them. */
export class MastRuntime {
  readonly #client: MastClient
  readonly #options: MastRuntimeOptions
  readonly #controller = new AbortController()
  readonly #exposures = new Map<string, number>()
  readonly #queue: Array<{ event: MastEvent, bytes: number }> = []
  readonly #batch: number
  readonly #capacity: number
  readonly #interval: number
  readonly #ttl: number
  readonly #exposureInterval: number
  #bytes = 0
  #timer?: ReturnType<typeof setTimeout>
  #snapshot?: FlagSnapshot
  #expires = 0
  #refreshing?: Promise<void>
  #flushing?: Promise<IngestResult[]>

  constructor(options: MastRuntimeOptions) {
    this.#options = { ...options }
    this.#client = new MastClient(this.#options)
    this.#batch = positive(options.batchSize ?? 100, 500)
    this.#capacity = positive(options.maxQueue ?? 1000)
    this.#interval = positive(options.flushIntervalMs ?? 2000)
    this.#ttl = positive(options.ttlMs ?? 60000)
    this.#exposureInterval = positive(options.exposureIntervalMs ?? 3600000)
    if (!options.env.trim()) throw new TypeError('Mast environment required')
    if (options.anonymousId && (!options.anonymousId.trim() || options.anonymousId.startsWith('beacon_'))) {
      throw new TypeError('Expected a client anonymous ID')
    }
  }

  get pending(): number { return this.#queue.length }
  get releaseVersion(): number | undefined { return this.#snapshot?.release_version }

  /** Revalidate stale snapshots. Transient failures retain a previously loaded snapshot. */
  async refresh(force = false): Promise<void> {
    const signal = this.#controller.signal
    signal.throwIfAborted()
    if (this.#refreshing) return this.#refreshing
    if (!force && Date.now() < this.#expires) return
    this.#refreshing = this.#client.snapshot(this.#options.env, this.#snapshot, signal).then(snapshot => {
      signal.throwIfAborted()
      if (!snapshot.flags || typeof snapshot.flags !== 'object') throw new TypeError('Invalid Mast snapshot')
      this.#snapshot = snapshot
      this.#expires = Date.now() + this.#ttl
    }).catch(error => {
      signal.throwIfAborted()
      if (error instanceof HttpError && error.status < 500 && error.status !== 429) {
        this.#snapshot = undefined
        this.#expires = 0
      }
      if (!this.#snapshot) throw error
      this.#options.onError?.(error)
    }).finally(() => { this.#refreshing = undefined })
    return this.#refreshing
  }

  bool(flag: string, fallback = false): boolean {
    return this.read(flag, fallback, (v): v is boolean => typeof v === 'boolean')
  }

  string(flag: string, fallback = ''): string {
    return this.read(flag, fallback, (v): v is string => typeof v === 'string')
  }

  number(flag: string, fallback = 0): number {
    return this.read(flag, fallback, (v): v is number => typeof v === 'number' && Number.isFinite(v))
  }

  /** Use a type guard for structured values. Only successful reads count as exposure. */
  read<T>(flag: string, fallback: T, valid: (value: unknown) => value is T): T {
    const flags = this.#snapshot?.flags
    if (!flags || !Object.hasOwn(flags, flag)) return fallback
    const entry = flags[flag]
    if (!entry || typeof entry !== 'object') return fallback
    const { value, variant } = entry
    if (!valid(value)) return fallback
    if (variant) this.#observe(flag, variant)
    return typeof value === 'object' ? structuredClone(value) : value
  }

  #observe(flag: string, variant: string): void {
    const key = JSON.stringify([flag, variant])
    const now = Date.now()
    if (now < (this.#exposures.get(key) ?? 0)) return
    if (!this.track({ name: '$mast.exposure', properties: { flag, variant } })) return
    this.#exposures.delete(key)
    this.#exposures.set(key, now + this.#exposureInterval)
    if (this.#exposures.size > 10000) this.#exposures.delete(this.#exposures.keys().next().value!)
  }

  /** Returns false if an event cannot be buffered. Retried events keep their original IDs. */
  track(input: TrackEvent): boolean {
    this.#controller.signal.throwIfAborted()
    if (!this.#options.anonymousId && !this.#options.accessToken) return false
    if (this.pending >= this.#capacity) return false
    if (!input.name.trim() || (input.value !== undefined && !Number.isFinite(input.value))) {
      throw new TypeError('Invalid Mast event')
    }
    const raw = JSON.stringify({
      name: input.name, value: input.value, properties: input.properties,
      event_id: input.event_id || crypto.randomUUID(), occurred_at: input.occurred_at || new Date().toISOString(),
      anonymous_id: this.#options.anonymousId, env: this.#options.env, source: 'web',
    })
    const bytes = encoder.encode(raw).length + 1
    if (bytes + envelopeBytes > maxBody || this.#bytes + bytes > maxBuffer) return false
    this.#queue.push({ event: JSON.parse(raw), bytes })
    this.#bytes += bytes
    this.#schedule(this.pending >= this.#batch)
    return true
  }

  #schedule(immediate: boolean): void {
    if (this.#flushing || !this.pending || (this.#timer && !immediate)) return
    clearTimeout(this.#timer)
    this.#timer = setTimeout(() => {
      void this.flush().catch(error => {
        if (!this.#controller.signal.aborted) this.#options.onError?.(error)
      })
    }, immediate ? 0 : this.#interval)
  }

  async flush(): Promise<IngestResult[]> {
    this.#controller.signal.throwIfAborted()
    if (this.#flushing) return this.#flushing
    clearTimeout(this.#timer)
    this.#timer = undefined
    this.#flushing = this.#drain().finally(() => {
      this.#flushing = undefined
      this.#schedule(false)
    })
    return this.#flushing
  }

  async #drain(): Promise<IngestResult[]> {
    const results: IngestResult[] = []
    const signal = this.#controller.signal
    let remaining = this.pending
    while (remaining > 0) {
      signal.throwIfAborted()
      const events: MastEvent[] = []
      let bytes = 0
      for (const item of this.#queue) {
        if (events.length >= Math.min(remaining, this.#batch) || bytes + item.bytes + envelopeBytes > maxBody) break
        events.push(item.event)
        bytes += item.bytes
      }
      const result = await this.#client.ingest({ events, sent_at: new Date().toISOString() }, signal)
      signal.throwIfAborted()
      this.#queue.splice(0, events.length)
      remaining -= events.length
      this.#bytes -= bytes
      results.push(result)
      this.#options.onResult?.(result)
    }
    return results
  }

  /** Abort pending work and discard this identity's local state, including unsent events. */
  close(): void {
    this.#controller.abort()
    clearTimeout(this.#timer)
    this.#snapshot = undefined
    this.#exposures.clear()
    this.#queue.length = 0
    this.#bytes = 0
  }
}
