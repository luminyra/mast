import test from 'node:test'
import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { MastRuntime } from '@luminyra/mast'

const settings = { baseUrl: 'https://mast.test', appId: 'app', env: 'prod', anonymousId: 'anon' }
const snapshot = { release_version: 7, etag: '"7"', flags: {
  enabled: { value: true, variant: 'on' }, title: { value: 'Hello' }, count: { value: 42 },
  config: { value: { size: 5 } }, wrong: { value: 'true', variant: 'on' },
} }
const result = (accepted, rejected = 0) => ({ accepted, rejected, deduplicated: 0, errors: rejected ? ['invalid'] : null })

function runtime(t, fetch, extra) {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'], now: 100000 })
  const runtime = new MastRuntime({ ...settings, fetch, ...extra })
  t.after(() => runtime.close())
  return runtime
}

test('coalesces snapshot reads, revalidates on TTL and keeps cache only on transient failure', async t => {
  const errors = [], tags = []
  const responses = [Response.json(snapshot), new Response(null, { status: 304 }),
    new Response(null, { status: 503 }), new Response(null, { status: 401 })]
  const mast = runtime(t, async (_, init) => {
    tags.push(init.headers.get('If-None-Match'))
    return responses.shift()
  }, { ttlMs: 1000, onError: error => errors.push(error) })
  await Promise.all([mast.refresh(), mast.refresh()])
  await mast.refresh()
  assert.equal(mast.releaseVersion, 7)
  assert.deepEqual(tags, [null])
  t.mock.timers.tick(1000)
  await mast.refresh()
  await mast.refresh(true)
  assert.equal(errors[0].status, 503)
  assert.equal(mast.number('count'), 42)
  await assert.rejects(mast.refresh(true), { status: 401 })
  assert.equal(mast.releaseVersion, undefined)
  assert.deepEqual(tags, [null, '"7"', '"7"', '"7"'])
})

test('checks flag types, isolates structured values and deduplicates exposures per window', async t => {
  const events = []
  const mast = runtime(t, async (_, init) => {
    if (!init.body) return Response.json(snapshot)
    events.push(...JSON.parse(init.body).events)
    return Response.json(result(1))
  }, { exposureIntervalMs: 50 })
  await mast.refresh()
  assert.equal(mast.bool('enabled'), true)
  assert.equal(mast.bool('enabled'), true)
  assert.equal(mast.string('title'), 'Hello')
  assert.equal(mast.number('count'), 42)
  assert.equal(mast.bool('wrong'), false)
  assert.equal(mast.bool('__proto__'), false)
  const valid = v => typeof v?.size === 'number'
  mast.read('config', {}, valid).size = 9
  assert.equal(mast.read('config', {}, valid).size, 5)
  assert.equal(mast.pending, 1)
  await mast.flush()
  assert.equal(events[0].name, '$mast.exposure')
  assert.equal(events[0].anonymous_id, 'anon')
  assert.deepEqual(events[0].properties, { flag: 'enabled', variant: 'on' })
  t.mock.timers.tick(50)
  mast.bool('enabled')
  assert.equal(mast.pending, 1)
})

test('preserves event IDs and values on retry and retires partially rejected batches once', async t => {
  const received = [], results = []
  const mast = runtime(t, async (_, init) => {
    received.push(JSON.parse(init.body).events)
    if (received.length === 1) throw new TypeError('offline')
    return Response.json(result(1, 1))
  }, { batchSize: 2, maxQueue: 2, onResult: r => results.push(r) })
  const properties = { cart: ['apple'] }
  assert.equal(mast.track({ name: 'cart', properties, subject_id: 'other' }), true)
  properties.cart.push('pear')
  assert.equal(mast.track({ name: 'view' }), true)
  assert.equal(mast.track({ name: 'extra' }), false)
  await assert.rejects(mast.flush(), /offline/)
  assert.equal(mast.pending, 2)
  await Promise.all([mast.flush(), mast.flush()])
  assert.equal(mast.pending, 0)
  assert.deepEqual(results, [result(1, 1)])
  assert.equal(received.length, 2)
  assert.deepEqual(received[0], received[1])
  assert.ok(received[0][0].event_id)
  assert.equal(received[0][0].subject_id, undefined)
  assert.deepEqual(received[0][0].properties.cart, ['apple'])
})

test('flushes on timer or threshold, splits by encoded bytes and rejects oversized events', async t => {
  const sizes = []
  const mast = runtime(t, async (_, init) => {
    sizes.push(JSON.parse(init.body).events.length)
    assert.ok(Buffer.byteLength(init.body) <= 1024 * 1024)
    return Response.json(result(sizes.at(-1)))
  }, { batchSize: 2, flushIntervalMs: 500 })
  mast.track({ name: 'view' })
  t.mock.timers.tick(500)
  await setImmediate()
  const large = { name: 'big', properties: { data: '🙂'.repeat(150000) } }
  assert.equal(mast.track(large), true)
  assert.equal(mast.track(large), true)
  t.mock.timers.tick(1)
  await setImmediate()
  assert.deepEqual(sizes, [1, 1, 1])
  assert.equal(mast.track({ name: 'huge', properties: { data: '🙂'.repeat(300000) } }), false)
})

test('enforces identity boundaries and aborts pending work on disposal', async t => {
  assert.throws(() => new MastRuntime({ ...settings, anonymousId: 'beacon_forbidden' }), TypeError)
  const anonymous = new MastRuntime({ ...settings, anonymousId: undefined })
  assert.equal(anonymous.track({ name: 'view' }), false)
  let request
  const mast = runtime(t, async (_, init) => {
    request = init.signal
    await setImmediate()
    return Response.json(result(1))
  })
  mast.track({ name: 'view' })
  const sending = mast.flush()
  await Promise.resolve()
  mast.close()
  await assert.rejects(sending, { name: 'AbortError' })
  assert.equal(request.aborted, true)
  assert.equal(mast.pending, 0)
  assert.throws(() => mast.track({ name: 'view' }), { name: 'AbortError' })
})
