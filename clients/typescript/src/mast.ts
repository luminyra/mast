import { Http, segment, type HttpOptions } from './http.js'
import type { FlagSnapshot, IngestResult, MastBatch } from './models.js'

export * from './models.js'

export interface MastOptions extends HttpOptions {
  appId: string
  anonymousId?: string
  platform?: string
  version?: string
}

export class MastClient {
  readonly #http: Http
  readonly #path: string
  readonly #headers: Record<string, string> = {}

  constructor(options: MastOptions) {
    this.#http = new Http(options)
    this.#path = '/v1/edge/apps/' + segment(options.appId)
    if (options.anonymousId) this.#headers['X-Anonymous-Id'] = options.anonymousId
    if (options.platform) this.#headers['X-Platform'] = options.platform
    if (options.version) this.#headers['X-Client-Version'] = options.version
  }

  /** Pass only a previous snapshot for this same user, app and environment. */
  async snapshot(env: string, previous?: FlagSnapshot, signal?: AbortSignal): Promise<FlagSnapshot> {
    const path = this.#path + '/envs/' + segment(env) + '/snapshot'
    const result = await this.#http.request<FlagSnapshot | undefined>('GET', path, {}, {
      auth: 'optional', headers: this.#headers, ifNoneMatch: previous?.etag, signal,
    })
    if (!result && !previous) throw new Error('Missing Mast snapshot')
    return result ?? previous!
  }

  ingest(batch: MastBatch, signal?: AbortSignal): Promise<IngestResult> {
    return this.#http.request('POST', this.#path + '/events', batch, { auth: 'optional', signal })
  }
}
