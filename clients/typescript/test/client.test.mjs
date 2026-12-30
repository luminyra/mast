import assert from 'node:assert/strict'
import test from 'node:test'
import { MastClient, HttpError } from '@luminyra/mast'

const baseUrl = 'https://gateway.test/api/'
function recording(...responses) {
  const calls = []
  const fetch = async (url, init) => {
    calls.push({ url, ...init })
    return responses.shift() ?? Response.json({})
  }
  return { options: { baseUrl, fetch, accessToken: 'current' }, calls }
}

test('Mast supports anonymous snapshots, revalidation and authenticated ingestion', async () => {
  const snapshot = { release_version: 42, etag: '"v42"', flags: { banner: { value: true } } }
  const { options, calls } = recording(Response.json(snapshot), new Response(null, { status: 304 }),
    Response.json({ accepted: 1, deduplicated: 0, rejected: 0, errors: null }))
  let token = ''
  const client = new MastClient({ ...options, accessToken: () => token,
    appId: 'app', anonymousId: 'anon', platform: 'web', version: '1' })
  const initial = await client.snapshot('prod')
  assert.deepEqual(initial, snapshot)
  assert.equal(await client.snapshot('prod', initial), initial)
  assert.equal(calls[0].headers.has('Authorization'), false)
  assert.equal(calls[0].headers.get('X-Anonymous-Id'), 'anon')
  assert.equal(calls[1].url, baseUrl + 'v1/edge/apps/app/envs/prod/snapshot')
  assert.equal(calls[1].headers.get('If-None-Match'), '"v42"')
  token = 'user'
  assert.equal((await client.ingest({ events: [{ name: 'view' }] })).accepted, 1)
  assert.equal(calls[2].headers.get('Authorization'), 'Bearer user')
})

test('rejects service keys and reports HTTP errors', async () => {
  const options = { baseUrl: 'https://gateway.test', appId: 'app',
    fetch: async () => Response.json({ code: 'DENIED' }, { status: 403 }) }
  for (const accessToken of ['sk_example', 'ward_sk_example', 'till_sk_example', 'parley_sk_example', 'berth_enroll_example', 'my-app_enroll_example']) {
    await assert.rejects(new MastClient({ ...options, accessToken }).snapshot('prod'), TypeError)
  }
  await assert.rejects(new MastClient({ ...options, accessToken: 'user' }).snapshot('prod'),
    error => error instanceof HttpError && error.status === 403 && error.code === 'DENIED')
})
