import assert from 'node:assert/strict'
import { Readable } from 'node:stream'
import test from 'node:test'
import { apply } from '../index.js'

const origin = 'http://127.0.0.1:32400'
const owner = { principal: { kind: 'owner' }, signal: new AbortController().signal }
const local = { id: 'test', header: { cwd: import.meta.dirname } }

function setup(t) {
  const effects = []
  const ctx = {
    sessions: { get: id => id === local.id ? local : undefined },
    workingDirectory: { get: session => session.header.cwd, host: () => undefined },
    webServer: { register: route => { ctx.route = route; return () => {} } },
    effect: fn => effects.push(fn()),
    on: (name, handler) => { assert.equal(name, 'session/disposed'); ctx.disposed = handler },
  }
  apply(ctx)
  t.after(() => { for (const cleanup of effects.reverse()) cleanup() })
  assert.equal(ctx.route.auth, 'required')
  assert.equal(ctx.route.kind, 'exact')
  assert.equal(ctx.route.path, '/diffrail/open')
  const post = async ({
    peer = owner, headers = {}, address = '127.0.0.1', method = 'POST',
    body = { sessionId: local.id, mode: 'stop' },
  } = {}) => {
    const req = Object.assign(Readable.from([Buffer.from(typeof body === 'string' ? body : JSON.stringify(body))]), {
      method,
      headers: { 'content-type': 'application/json', origin, host: '127.0.0.1:32400', ...headers },
      socket: { localAddress: '127.0.0.1', localPort: 32400, remoteAddress: address },
    })
    const res = {
      writeHead(status, headers) {
        assert.equal(headers['Cache-Control'], 'no-store')
        this.status = status
      },
      end(text) {
        const value = JSON.parse(text)
        assert.deepEqual(Object.keys(value), ['code'])
        this.code = value.code
      },
    }
    await ctx.route.handler(req, res, peer)
    return [res.status, res.code]
  }
  return { ctx, post }
}

test('requires a live local owner and a same-origin request without forwarding', async t => {
  const { post } = setup(t)
  assert.deepEqual(await post(), [200, 'stopped'])
  for (const overrides of [
    { peer: null }, { peer: { principal: { kind: 'guest' } } },
    { peer: { ...owner, signal: AbortSignal.abort() } },
    { address: '192.0.2.1' }, { headers: { origin: undefined } },
    { headers: { origin: 'http://127.0.0.1:32401' } },
    { headers: { origin: 'http://other.invalid:32400', host: 'other.invalid:32400' } },
    { headers: { 'sec-fetch-site': 'cross-site' } },
    { headers: { 'x-forwarded-for': '192.0.2.1' } },
  ]) assert.deepEqual(await post(overrides), [403, 'forbidden'])
})

test('the wire accepts only a session ID and a known action', async t => {
  const { post } = setup(t)
  const valid = { sessionId: local.id, mode: 'stop' }
  for (const overrides of [
    { method: 'GET' }, { headers: { 'content-type': 'text/plain' } },
    { body: 'not JSON' }, { body: null }, { body: { ...valid, mode: 'run' } },
    { body: { ...valid, path: import.meta.dirname } }, { body: { ...valid, binary: process.execPath } },
    { body: { ...valid, sessionId: 'x'.repeat(2000) } },
  ]) assert.deepEqual(await post(overrides), [400, 'invalid'])
})

test('rejects stale, absent, remote and non-local workspaces before starting any process', async t => {
  const { ctx, post } = setup(t)
  const body = { sessionId: 'not-open', mode: 'review' }
  assert.deepEqual(await post({ body }), [403, 'workspace'])
  ctx.workingDirectory.host = () => ({ id: 'ssh', cwd: import.meta.dirname })
  assert.deepEqual(await post(), [403, 'workspace'])
  ctx.workingDirectory.host = () => undefined
  for (const path of ['relative', '//server/share', '\\\\server\\share']) {
    ctx.workingDirectory.get = () => path
    assert.deepEqual(await post(), [403, 'workspace'])
  }
  let checks = 0
  ctx.workingDirectory.get = () => checks++ ? 'switched' : import.meta.dirname
  assert.deepEqual(await post({ body: { sessionId: local.id, mode: 'review' } }), [403, 'workspace'])
})
