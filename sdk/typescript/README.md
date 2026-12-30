# @luminyra/mast

Feature flag snapshots, conditional revalidation and event batches.
Browser ES modules with TypeScript declarations and no runtime dependencies.

## Install from source

With Node 22 or later, run `npm ci`, `npm test` and `npm pack` in
`sdk/typescript`. In your application install the resulting archive.

```sh
npm install /path/to/luminyra-mast-0.1.0.tgz
```

## Usage

```ts
import { MastClient } from '@luminyra/mast'

const mast = new MastClient({ baseUrl: '/mast', appId, anonymousId, platform: 'web', accessToken })
const snapshot = await mast.snapshot('prod')
const current = await mast.snapshot('prod', snapshot)
await mast.ingest({ events: [{ name: 'view', anonymous_id: anonymousId }] })
```

The token is optional for anonymous sessions. Reuse a cached snapshot on
HTTP 304 only for the same user, anonymous ID, app, platform, version and
environment. Drop it when identity changes. Event batches use snake_case.

## Cached flags and buffered events

```ts
import { MastRuntime } from '@luminyra/mast'
const runtime = new MastRuntime({
  baseUrl: '/mast', appId, env: 'prod', anonymousId, platform: 'web',
  onError: reportError, onResult: checkRejections,
})
await runtime.refresh()
const banner = runtime.bool('banner', false)
const title = runtime.string('title', 'Welcome')
const limit = runtime.number('limit', 10)
const queued = runtime.track({ name: 'view', properties: { banner } })
await runtime.flush()
runtime.close()
```

Reuse one runtime per identity and targeting context. Call `refresh()` when
entering a screen. It shares concurrent reads, caches for 60 seconds by
default and revalidates via ETag. `refresh(true)` bypasses the TTL. A
transient refresh failure keeps the last snapshot and reports to `onError`.
Use `read(key, fallback, typeGuard)` for structured values. Only successful
reads with a variant queue an exposure, once per flag and variant per hour
by default. Configure `ttlMs` and `exposureIntervalMs` as needed.

Provide a user token or a stable anonymous ID for events. `track` returns
false if no identity is configured, the buffer is full, or an event is too
large. Defaults are `batchSize` 100, `maxQueue` 1000 and `flushIntervalMs`
2000. The in-memory buffer is capped at 8 MiB and requests at 1 MiB and 500
events. Failed requests stay queued with the same IDs. Inspect `onResult`
for per-batch rejections, which are final. Flush before changing identity.
`close()` aborts work and discards any remaining events and cached flags.

Use the service's HTTPS base URL including any gateway prefix. The sample
paths assume a same-origin gateway. HTTP is allowed only on localhost.
Supply the user's short-lived `accessToken` as a string or a callback
returning the latest token, optionally async. Never ship machine credentials.
You can inject `fetch` for testing.

HTTP failures throw `HttpError` with `status`, `code`, `message`, `details`
and `retryAfter`. Pass an optional `AbortSignal` last to cancel a request.
Fetch and abort errors propagate directly. Writes are never retried automatically.
A request takes at most 30 seconds, plus the wait of a long poll. Set `timeoutMs` for
another limit, or 0 for none but your signal.

## Contract

[sdk/contract/openapi.json](../../sdk/contract/openapi.json) describes the user API, and a Go test compares it
with the handlers. `npm run generate` writes the types and the HTTP code of all three
clients from it. Names that differ between the languages are in [sdk/contract/rpc.json](../../sdk/contract/rpc.json).
The [generator](tool/generate.mjs) is the same in every service. Change it in
[luminyra/.github](https://github.com/luminyra/.github/tree/main/sdk) and run `sync.sh` there.
