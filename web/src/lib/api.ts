export interface ConnectionConfig {
  server: string
  token: string
  appId: string
  env: string
}

export interface Draft {
  appId: string
  env: string
  documentJson: string
  baseVersion: number | string
  updatedBy: string
  updatedAt?: string
}

export interface Release {
  appId: string
  env: string
  version: number | string
  documentJson: string
  sha256: string
  comment: string
  publishedBy: string
  publishedAt?: string
}

export interface FlagChange {
  key: string
  kind: string
  oldJson?: string
  newJson?: string
}

export interface EvalResult {
  key: string
  valueJson: string
  variant: string
  reason: string
  rule: string
  bucket: number
  releaseVersion: number | string
}

export interface InstanceStatus {
  instanceId: string
  service: string
  appliedVersion: number | string
  rejectedVersion: number | string
  rejectReason: string
  sdkVersion: string
  lastSeenAt?: string
}

export interface EventSchema {
  appId: string
  name: string
  description: string
  strict: boolean
  fields?: Array<{ name: string; type: string; required?: boolean; enumValues?: string[] }>
  updatedAt?: string
}

export interface StoredEvent {
  eventId: string
  name: string
  env: string
  subjectId: string
  anonymousId: string
  source: string
  value?: number
  hasValue?: boolean
  propertiesJson: string
  occurredAt?: string
}

export interface IngestErrorRecord {
  id: string
  eventId: string
  eventName: string
  reason: string
  payloadJson: string
  occurredAt?: string
}

export interface Experiment {
  id: string
  name: string
  hypothesis: string
  flagKey: string
  controlVariant: string
  state: string
  winningVariant?: string
  conclusion?: string
  startedAt?: string
  endedAt?: string
}

export interface VariantMetricStats {
  variant: string
  exposures: number | string
  conversions: number | string
  mean: number
  lift: number
  relativeLift: number
  ciLow: number
  ciHigh: number
  pValue: number
  significant: boolean
}

export interface ExperimentResults {
  experimentId: string
  srm?: { chiSquare: number; pValue: number; mismatch: boolean; totalExposures: number | string }
  primary?: { metric?: { name: string; eventName: string; kind: string }; variants?: VariantMetricStats[] }
  guardrails?: Array<{ metric?: { name: string; eventName: string; kind: string }; variants?: VariantMetricStats[] }>
  computedAt?: string
}

export interface AuditEntry {
  id: string
  actorKind: string
  actorId: string
  action: string
  resourceType: string
  resourceId: string
  outcome: string
  reason: string
  attrsJson: string
  occurredAt?: string
}

export class MastClient {
  constructor(private cfg: ConnectionConfig) {}

  private async request<T>(path: string, init?: RequestInit): Promise<T> {
    const base = this.cfg.server.replace(/\/$/, '')
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
    }
    if (this.cfg.token) {
      headers['Authorization'] = `Bearer ${this.cfg.token}`
    }
    const resp = await fetch(`${base}${path}`, { ...init, headers: { ...headers, ...(init?.headers as Record<string, string>) } })
    if (!resp.ok) {
      const text = await resp.text()
      throw new Error(`${resp.status}: ${text || resp.statusText}`)
    }
    if (resp.status === 204) return {} as T
    return (await resp.json()) as T
  }

  private appEnv() {
    return `/v1/apps/${encodeURIComponent(this.cfg.appId)}/envs/${encodeURIComponent(this.cfg.env)}`
  }

  private app() {
    return `/v1/apps/${encodeURIComponent(this.cfg.appId)}`
  }

  getDraft() {
    return this.request<Draft>(`${this.appEnv()}/draft`)
  }

  putDraft(documentJson: string, expectedBaseVersion = 0) {
    return this.request<Draft>(`${this.appEnv()}/draft`, {
      method: 'PUT',
      body: JSON.stringify({ documentJson, expectedBaseVersion }),
    })
  }

  diffDraft() {
    return this.request<{ baseVersion: number | string; changes?: FlagChange[] }>(`${this.appEnv()}/draft:diff`)
  }

  publishRelease(comment: string, documentJson?: string) {
    return this.request<Release>(`${this.appEnv()}/releases`, {
      method: 'POST',
      body: JSON.stringify({ comment, documentJson }),
    })
  }

  rollbackRelease(targetVersion: number, comment: string) {
    return this.request<Release>(`${this.appEnv()}/releases:rollback`, {
      method: 'POST',
      body: JSON.stringify({ targetVersion, comment }),
    })
  }

  killFlag(flagKey: string, killed: boolean, comment: string) {
    return this.request<Release>(`${this.appEnv()}/flags/${encodeURIComponent(flagKey)}:kill`, {
      method: 'POST',
      body: JSON.stringify({ killed, comment }),
    })
  }

  listReleases() {
    return this.request<{ releases?: Release[] }>(`${this.appEnv()}/releases?limit=20`)
  }

  evaluate(flagKey: string, subject: string, roles: string[], useDraft: boolean) {
    return this.request<EvalResult>(`${this.appEnv()}:evaluate`, {
      method: 'POST',
      body: JSON.stringify({
        flagKey,
        useDraft,
        caller: { subject, roles },
      }),
    })
  }

  listInstances() {
    return this.request<{ instances?: InstanceStatus[] }>(`${this.appEnv()}/instances`)
  }

  listSchemas() {
    return this.request<{ schemas?: EventSchema[] }>(`${this.app()}/schemas`)
  }

  registerSchema(name: string, description: string, strict: boolean, fields: EventSchema['fields']) {
    return this.request<EventSchema>(`${this.app()}/schemas/${encodeURIComponent(name)}`, {
      method: 'PUT',
      body: JSON.stringify({ description, strict, fields }),
    })
  }

  listRecentEvents() {
    return this.request<{ events?: StoredEvent[] }>(`${this.app()}/events?limit=50`)
  }

  listIngestErrors() {
    return this.request<{ errors?: IngestErrorRecord[] }>(`${this.app()}/events:errors?limit=50`)
  }

  listExperiments() {
    return this.request<{ experiments?: Experiment[] }>(`${this.appEnv()}/experiments`)
  }

  startExperiment(id: string) {
    return this.request<Experiment>(`${this.appEnv()}/experiments/${encodeURIComponent(id)}:start`, {
      method: 'POST',
      body: JSON.stringify({}),
    })
  }

  pauseExperiment(id: string) {
    return this.request<Experiment>(`${this.appEnv()}/experiments/${encodeURIComponent(id)}:pause`, {
      method: 'POST',
      body: JSON.stringify({}),
    })
  }

  concludeExperiment(id: string, winningVariant: string, conclusion: string) {
    return this.request<Experiment>(`${this.appEnv()}/experiments/${encodeURIComponent(id)}:conclude`, {
      method: 'POST',
      body: JSON.stringify({ winningVariant, conclusion }),
    })
  }

  getExperimentResults(id: string) {
    return this.request<ExperimentResults>(`${this.appEnv()}/experiments/${encodeURIComponent(id)}/results`)
  }

  listAudit() {
    return this.request<{ entries?: AuditEntry[] }>(`${this.app()}/audit?pageSize=50`)
  }
}
