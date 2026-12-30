import { MastClient, type HttpOptions } from '@luminyra/mast'

declare const options: HttpOptions
declare const appId: string
new MastClient({ ...options, appId }).snapshot('prod')
// @ts-expect-error Outside the typed user API.
new MastClient({ ...options, appId }).snapshot(1)

import { MastRuntime } from '@luminyra/mast'
const runtime = new MastRuntime({ ...options, appId, env: 'prod' })
await runtime.refresh()
const enabled: boolean = runtime.bool('enabled')
const names: string[] = runtime.read('names', [], (v): v is string[] => Array.isArray(v) && v.every(s => typeof s === 'string'))
// @ts-expect-error User identity is set by the service.
runtime.track({ name: 'view', subject_id: 'other' })
runtime.close()
