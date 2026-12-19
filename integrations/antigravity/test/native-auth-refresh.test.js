import assert from 'node:assert/strict'
import { test } from 'node:test'
import { AgyAcpClient } from '../lib/acp.js'
import { isAuthenticationRequired } from '../lib/errors.js'
import { AgyAcpPool, NativeOAuthRecovery, isNativeOAuthChannel, normalizeChannel } from '../lib/pool.js'

const native = { id: 'native', authMode: 'oauth', keyMode: false, env: null }
const authError = { code: -32000, message: 'Authentication required', data: { private: 'sensitive-provider-payload' } }
const deferred = () => Promise.withResolvers()

// In-memory JSON-RPC transport: exercise real pending calls, errors, notifications and timeouts, without credentials or a CLI.
function fixture(t, { spec = native, advertised = true, recovery = new NativeOAuthRecovery(), handle, authMethod = '' } = {}) {
  const calls = [], logs = []
  const client = new AgyAcpClient({ channelSpec: spec, authRecovery: recovery, authMethod, log: text => logs.push(text) })
  let kills = 0
  client.ensureStarted = async () => {
    if (client.closed) throw new Error('stopped')
    if (!client.proc) client.proc = { stdin: { writable: true } }
    client.authMethods = advertised ? [{ id: 'oauth-personal' }] : [{ id: 'gemini-api-key' }]
  }
  client._kill = async () => { kills++ }
  client._send = msg => {
    const child = client.proc
    calls.push(msg)
    if (msg.id === undefined) return
    const reply = (result = {}) => client._onMessage({ id: msg.id, result }, child)
    const reject = (error = authError) => client._onMessage({ id: msg.id, error }, child)
    const update = (sessionId = msg.params?.sessionId, sessionUpdate = 'agent_message_chunk') => client._onMessage({
      method: 'session/update', params: { sessionId, update: { sessionUpdate, content: { type: 'text', text: 'partial' } } },
    }, child)
    queueMicrotask(() => handle({ msg, reply, reject, update, client, child }))
  }
  t.after(() => client.stop())
  return { client, calls, logs, count: method => calls.filter(call => call.method === method).length, kills: () => kills }
}

for (const method of ['session/new', 'session/resume', 'session/load', 'session/list', 'session/set_model', 'session/close', 'session/prompt']) {
  test(`native OAuth refresh safely retries ${method} once`, async t => {
    let authed = false
    const f = fixture(t, { handle({ msg, reply, reject }) {
      if (msg.method === 'authenticate') { assert.deepEqual(msg.params, { methodId: 'oauth-personal' }); authed = true; reply({ _meta: { antigravity: { tier: 'test-tier' } } }) }
      else if (!authed) reject()
      else reply({ sessionId: 'mock-session', stopReason: 'end_turn' })
    } })
    f.client.loadedSessions.set('existing', { mcpKey: '[]' })
    const result = await f.client.call(method, { sessionId: 'mock-session' }, method === 'session/prompt' ? 0 : 1000)
    assert.equal(result.sessionId, 'mock-session')
    assert.equal(f.count(method), 2)
    assert.equal(f.count('authenticate'), 1)
    assert.equal(f.client.loadedSessions.has('existing'), true, 'refresh must preserve existing session state')
    assert.equal(f.kills(), 0)
    assert.deepEqual(f.logs.map(JSON.parse).map(row => row.outcome), ['started', 'succeeded'])
    assert.ok(!f.logs.join().includes('test-tier'))
  })
}

test('parallel requests on one connection singleflight authentication', async t => {
  const release = deferred(), entered = deferred()
  let authed = false
  const f = fixture(t, { handle({ msg, reply, reject }) {
    if (msg.method === 'authenticate') { entered.resolve(); release.promise.then(() => { authed = true; reply() }) }
    else authed ? reply() : reject()
  } })
  const requests = Array.from({ length: 12 }, (_, i) => f.client.call('session/resume', { sessionId: `session-${i}` }))
  await entered.promise
  assert.equal(f.count('authenticate'), 1)
  release.resolve()
  await Promise.all(requests)
  assert.equal(f.count('authenticate'), 1)
  assert.equal(f.count('session/resume'), 24)
})

test('dedicated connections in the same pool share a flight and late stale errors do not refresh twice', async t => {
  const recovery = new NativeOAuthRecovery(), entered = deferred(), release = deferred(), late = deferred()
  let authed = false
  const handle = ({ msg, reply, reject }) => {
    if (msg.method === 'authenticate') { entered.resolve(); release.promise.then(() => { authed = true; reply() }) }
    else if (!authed && msg.params.sessionId === 'late') late.promise.then(() => reject())
    else authed ? reply() : reject()
  }
  const a = fixture(t, { recovery, handle }), b = fixture(t, { recovery, handle })
  const first = a.client.call('session/new', { sessionId: 'first' })
  const stale = b.client.call('session/resume', { sessionId: 'late' })
  await entered.promise
  release.resolve()
  await first
  late.resolve()
  await stale
  assert.equal(a.count('authenticate') + b.count('authenticate'), 1)
  assert.equal(b.count('session/resume'), 2)
})

test('separate pools refresh independently', async t => {
  const make = () => {
    let authed = false
    return fixture(t, { handle({ msg, reply, reject }) {
      if (msg.method === 'authenticate') { authed = true; reply() } else authed ? reply() : reject()
    } })
  }
  const a = make(), b = make()
  await Promise.all([a.client.call('session/new', {}), b.client.call('session/new', {})])
  assert.equal(a.count('authenticate'), 1)
  assert.equal(b.count('authenticate'), 1)
})

test('a successful authenticate followed by another auth error stops after one retry and pauses auto recovery', async t => {
  const f = fixture(t, { handle: ({ msg, reply, reject }) => msg.method === 'authenticate' ? reply() : reject() })
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'retry_exhausted' && !error.data)
  // #21466: after an unsuccessful outage the pool pauses interactive oauth-personal instead of a 60s cooldown
  // that would open another browser sign-in tab every minute.
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'paused')
  assert.equal(f.count('authenticate'), 1)
  assert.equal(f.count('session/new'), 3)
})

test('a failed automatic authentication pauses oauth-personal until explicit resume evidence', async t => {
  let now = 100
  const recovery = new NativeOAuthRecovery({ now: () => now, cooldownMs: 60_000 })
  const f = fixture(t, { recovery, handle({ msg, reply, reject }) {
    if (msg.method === 'authenticate') reject({ code: 'private-code', message: 'sensitive-provider-payload', data: authError.data })
    else reject()
  } })
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'failed')
  assert.equal(f.count('authenticate'), 1)
  // Advancing the old cooldown must NOT re-arm the interactive recovery: the pause is outage-scoped.
  now += 60_001
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'paused')
  assert.equal(f.count('authenticate'), 1, 'paused pool must never send a second interactive authenticate')
  assert.ok(f.logs.some(row => JSON.parse(row).outcome === 'paused'))
  // Resume evidence (a completed prompt or a new CLI sign-in stamp) re-arms exactly one more attempt.
  assert.equal(recovery.resume('prompt-completed'), true)
  assert.equal(recovery.resume('prompt-completed'), false, 'resume is idempotent while already armed')
  let authed = false
  f.client._send = (() => {
    const original = f.client._send.bind(f.client)
    return msg => {
      if (msg.method === 'authenticate') { authed = true; return original(msg) }
      if (!authed) {
        f.calls.push(msg)
        queueMicrotask(() => f.client._onMessage({ id: msg.id, error: authError }, f.client.proc))
        return
      }
      return original(msg)
    }
  })()
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'failed')
  assert.equal(f.count('authenticate'), 2)
})

test('a completed session/prompt on a paused pool resumes automatic recovery without another sign-in tab storm', async t => {
  const recovery = new NativeOAuthRecovery()
  let authenticateCalls = 0
  let networkBack = false
  const f = fixture(t, { recovery, handle({ msg, reply, reject }) {
    if (msg.method === 'authenticate') {
      authenticateCalls++
      if (!networkBack) reject(new Error('network error'))
      else reply()
    } else if (msg.method === 'session/prompt') {
      // agy's own quiet token refresh succeeds once the network is back; the prompt reaches the model.
      networkBack = true
      reply({ sessionId: 'mock-session', stopReason: 'end_turn' })
    } else if (!networkBack) reject()
    else reply({ sessionId: 'mock-session' })
  } })
  // First outage: one interactive authenticate attempt fails and the pool pauses.
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'failed')
  assert.equal(authenticateCalls, 1)
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'paused')
  assert.equal(authenticateCalls, 1)
  // A background prompt completes (agy refreshed its own token): the client reports the evidence and resumes.
  const promptResult = await f.client.prompt('mock-session', [{ type: 'text', text: 'hi' }])
  assert.ok(promptResult)
  assert.equal(recovery.paused, false)
  // The next session call succeeds directly because agy's own quiet refresh already recovered the token;
  // resume only re-arms the interactive path for a *future* expiry, it does not force another authenticate now.
  await f.client.call('session/new', {})
  assert.equal(authenticateCalls, 1, 'a completed prompt must not trigger another interactive sign-in')
  // A later outage after resume is allowed exactly one new interactive attempt (the once-per-outage bound resets).
  networkBack = false
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'failed')
  assert.equal(authenticateCalls, 2)
  assert.equal(recovery.paused, true)
})

test('authentication failure is sanitized, shared with waiters and paused until resume evidence', async t => {
  let now = 100, failed = true
  const recovery = new NativeOAuthRecovery({ now: () => now, cooldownMs: 60_000 })
  const f = fixture(t, { recovery, handle({ msg, reply, reject }) {
    if (msg.method === 'authenticate') failed ? reject({ code: 'private-code', message: 'sensitive-provider-payload', data: authError.data }) : reply()
    else failed ? reject() : reply()
  } })
  const results = await Promise.allSettled(Array.from({ length: 5 }, () => f.client.call('session/new', {})))
  for (const result of results) {
    assert.equal(result.status, 'rejected')
    assert.equal(result.reason.authRecovery, 'failed')
    assert.equal(result.reason.code, 'auth_required')
    assert.equal(result.reason.data, undefined)
    assert.ok(!result.reason.message.includes('sensitive-provider-payload'))
  }
  const before = f.calls.length
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'paused')
  assert.equal(f.calls.length, before + 1, 'pause must reject without another authentication or delayed retry')
  assert.equal(f.count('authenticate'), 1)
  now += 60_001
  // The old time-based cooldown no longer re-arms an outage-scoped pause.
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'paused')
  assert.equal(f.count('authenticate'), 1)
  // A new CLI sign-in stamp is the resume evidence; the next call may authenticate once more.
  recovery.resume('sign-in-stamp')
  failed = false
  // Force an immediate auth rejection on the next call to exercise recovery after resume.
  const original = f.client._send.bind(f.client)
  let next = true
  f.client._send = msg => {
    if (next && msg.method === 'session/new') {
      next = false
      f.calls.push(msg)
      queueMicrotask(() => f.client._onMessage({ id: msg.id, error: authError }, f.client.proc))
    } else original(msg)
  }
  await f.client.call('session/new', {})
  assert.equal(f.count('authenticate'), 2)
  assert.ok(!f.logs.join().includes('sensitive-provider-payload'))
})

test('authentication timeout terminates the potentially interactive process and the pause survives restart-shaped reuse', async t => {
  const f = fixture(t, { recovery: new NativeOAuthRecovery({ timeoutMs: 30 }), handle({ msg, reject }) {
    if (msg.method !== 'authenticate') reject()
  } })
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'timeout')
  assert.equal(f.kills(), 1)
  assert.equal(f.client.proc, null)
  assert.equal(f.client.pending.size, 0)
  assert.deepEqual(f.client.authMethods, [])
  await assert.rejects(f.client.call('session/new', {}), error => error.authRecovery === 'paused')
  assert.equal(f.count('authenticate'), 1)
  assert.equal(f.count('session/new'), 2)
})

for (const activity of ['agent_message_chunk', 'agent_thought_chunk', 'tool_call', 'usage_update', 'permission', 'unscoped-request']) {
  test(`prompt with ${activity} is never replayed`, async t => {
    const f = fixture(t, { handle({ msg, reject, update, client, child }) {
      if (msg.method !== 'session/prompt') throw new Error('must not authenticate')
      if (activity === 'permission' || activity === 'unscoped-request') client._onMessage({
        id: 'server-request', method: 'unknown/request', params: activity === 'permission' ? { sessionId: msg.params.sessionId } : {},
      }, child)
      else update(msg.params.sessionId, activity)
      reject()
    } })
    await assert.rejects(f.client.prompt('mock-session', []), error => error.authRecovery === 'prompt_started' && error.noPromptReplay && !error.data)
    assert.equal(f.count('session/prompt'), 1)
    assert.equal(f.count('authenticate'), 0)
  })
}

test('a delayed auth rejection without output is not considered safe to replay', async t => {
  t.mock.timers.enable({ apis: ['Date'], now: 100 })
  const f = fixture(t, { handle({ reject }) { t.mock.timers.tick(1001); reject() } })
  await assert.rejects(f.client.prompt('mock-session', []), error => error.authRecovery === 'prompt_started')
  assert.equal(f.count('authenticate'), 0)
})

test('an unrelated session update does not block a safely rejected prompt', async t => {
  let authed = false
  const f = fixture(t, { handle({ msg, reply, reject, update }) {
    if (msg.method === 'authenticate') { authed = true; reply() }
    else if (!authed) { update('other-session'); reject() } else reply()
  } })
  await f.client.prompt('mock-session', [])
  assert.equal(f.count('session/prompt'), 2)
})

for (const action of ['cancel', 'replace', 'stop']) {
  test(`${action} during authentication prevents prompt replay`, async t => {
    const f = fixture(t, { handle({ msg, reply, reject, client }) {
      if (msg.method !== 'authenticate') reject()
      else {
        if (action === 'cancel') client.notify('session/cancel', { sessionId: 'mock-session' })
        if (action === 'replace') {
          const old = client.proc
          reply()
          client._forget(old, new Error('replaced'))
          client.proc = { stdin: { writable: true } }
          return
        }
        if (action === 'stop') { client.stop(); return }
        reply()
      }
    } })
    await assert.rejects(f.client.prompt('mock-session', []), error => error.noPromptReplay === true)
    assert.equal(f.count('session/prompt'), 1)
    assert.equal(f.client.promptAttempts.size, 0)
  })
}

for (const spec of [
  { ...native, id: 'managed-gateway' },
  { ...native, id: 'managed-oauth' },
  { ...native, authMode: 'gemini-api-key', keyMode: true },
  { ...native, env: { GEMINI_API_KEY: 'mock-key' } },
  { ...native, env: { GOOGLE_GEMINI_BASE_URL: 'https://gateway.example.com' } },
  { ...native, env: { PERSONA_AGY_MODEL_PROVIDER: 'gemini' } },
  undefined,
]) {
  test(`non-native or overridden channel cannot authenticate with personal OAuth: ${JSON.stringify(spec)}`, async t => {
    // Explicitly replace the fixture default when testing an absent channel declaration.
    const f = fixture(t, { spec, handle: ({ reject }) => reject() })
    f.client.channelSpec = spec
    await assert.rejects(f.client.call('session/new', {}), /Authentication required/)
    assert.equal(f.count('authenticate'), 0)
    assert.equal(isNativeOAuthChannel(spec), false)
  })
}

test('no advertised oauth-personal method means no blind authentication', async t => {
  const f = fixture(t, { advertised: false, handle: ({ reject }) => reject() })
  await assert.rejects(f.client.call('session/new', {}), /Authentication required/)
  assert.equal(f.count('authenticate'), 0)
})

test('a configured API-key authentication method prevents OAuth recovery', async t => {
  const f = fixture(t, { authMethod: 'gemini-api-key', handle: ({ reject }) => reject() })
  await assert.rejects(f.client.call('session/new', {}), /Authentication required/)
  assert.equal(f.count('authenticate'), 0)
})

test('native pool classification rejects gateway overrides even when auth_mode claims OAuth', () => {
  for (const env of [{ GEMINI_API_KEY: 'mock-key' }, { GOOGLE_GEMINI_BASE_URL: 'https://gateway.example.com' }, { PERSONA_AGY_MODEL_PROVIDER: 'gemini' }]) {
    assert.equal(isNativeOAuthChannel(normalizeChannel({ id: 'native', auth_mode: 'oauth', env })), false)
  }
  assert.equal(isNativeOAuthChannel(native), true)
})

test('auth_required protocol codes and data discriminators are recognized without inspecting arbitrary payload text', () => {
  for (const error of [{ code: 'auth_required' }, { message: 'Authentication required' }, { data: { code: 'AUTH_REQUIRED' } }, { data: { reason: 'auth_required' } }, { data: { error: { code: 'auth_required' } } }]) assert.equal(isAuthenticationRequired(error), true)
  for (const error of [{ code: 401 }, { message: 'quota exhausted' }, { data: { private: 'Authentication required' } }]) assert.equal(isAuthenticationRequired(error), false)
})

test('an auth_required error code triggers recovery and unrelated errors retain their identity', async t => {
  let first = true
  const f = fixture(t, { handle({ msg, reply, reject }) {
    if (msg.method === 'authenticate') reply()
    else if (first) { first = false; reject({ code: 'auth_required', message: 'Unavailable' }) }
    else reply()
  } })
  await f.client.call('session/load', {})
  assert.equal(f.count('authenticate'), 1)
  const unrelated = fixture(t, { handle: ({ reject }) => reject({ code: 'quota_exhausted', message: 'quota exhausted' }) })
  await assert.rejects(unrelated.client.call('session/new', {}), error => error.code === 'quota_exhausted')
  assert.equal(unrelated.count('authenticate'), 0)
})


test('simultaneous dedicated connections in the same pool share the in-flight authentication', async t => {
  const recovery = new NativeOAuthRecovery(), entered = deferred(), release = deferred()
  let authed = false
  const handle = ({ msg, reply, reject }) => {
    if (msg.method === 'authenticate') { entered.resolve(); release.promise.then(() => { authed = true; reply() }) }
    else authed ? reply() : reject()
  }
  const a = fixture(t, { recovery, handle }), b = fixture(t, { recovery, handle })
  const first = a.client.call('session/resume', { sessionId: 'first' })
  const second = b.client.call('session/resume', { sessionId: 'second' })
  await entered.promise
  release.resolve()
  await Promise.all([first, second])
  assert.equal(a.count('authenticate') + b.count('authenticate'), 1)
  assert.equal(a.count('session/resume'), 2)
  assert.equal(b.count('session/resume'), 2)
})

test('late prompt activity while authentication is pending prevents replay', async t => {
  const f = fixture(t, { handle({ msg, reply, reject, update }) {
    if (msg.method !== 'authenticate') reject()
    else { update('mock-session'); reply() }
  } })
  await assert.rejects(f.client.prompt('mock-session', []), error => error.authRecovery === 'prompt_started')
  assert.equal(f.count('authenticate'), 1)
  assert.equal(f.count('session/prompt'), 1)
})


test('closeSession does not swallow authentication recovery failures', async t => {
  const f = fixture(t, { handle: ({ reject }) => reject() })
  await assert.rejects(f.client.closeSession('mock-session'), error => error.authRecovery === 'failed')
  assert.equal(f.count('authenticate'), 1)
})

test('pre-authenticate connection_changed preserves reason and does not pause sibling workers', async t => {
  const recovery = new NativeOAuthRecovery()
  let authed = false
  const a = fixture(t, { recovery, handle({ msg, reject, client }) {
    if (msg.method === 'session/new') {
      reject()
      client.proc = { stdin: { writable: true } }
    }
  } })
  const b = fixture(t, { recovery, handle({ msg, reply, reject }) {
    if (msg.method === 'authenticate') { authed = true; reply() }
    else authed ? reply({ sessionId: 'b-ok' }) : reject()
  } })
  await assert.rejects(
    a.client.call('session/new', {}),
    error => error.authRecovery === 'connection_changed' && error.noPromptReplay === true,
  )
  assert.equal(a.count('authenticate'), 0)
  assert.equal(recovery.paused, false)
  assert.equal(recovery.generation, 0)
  const res = await b.client.call('session/new', {})
  assert.equal(res.sessionId, 'b-ok')
  assert.equal(b.count('authenticate'), 1)
  assert.equal(recovery.generation, 1)
})

for (const action of ['stop', 'recycle']) {
  test(`worker ${action} during authenticate does not pause pool and lets healthy waiter take over`, async t => {
    const recovery = new NativeOAuthRecovery()
    const aAuthEntered = deferred(), bJoined = deferred()
    const origRefresh = recovery.refresh.bind(recovery)
    recovery.refresh = function (...args) {
      if (this.flight) bJoined.resolve()
      return origRefresh(...args)
    }
    let authed = false
    const a = fixture(t, { recovery, handle({ msg, reject }) {
      if (msg.method === 'authenticate') aAuthEntered.resolve()
      else reject()
    } })
    const b = fixture(t, { recovery, handle({ msg, reply, reject }) {
      if (msg.method === 'authenticate') { authed = true; reply() }
      else authed ? reply({ sessionId: 'b-ok' }) : reject()
    } })
    const aCall = a.client.call('session/new', {})
    await aAuthEntered.promise
    const bCall = b.client.call('session/new', {})
    await bJoined.promise
    if (action === 'stop') a.client.stop()
    else a.client.recycle('idle recycle')
    await assert.rejects(
      aCall,
      error => error.authRecovery === 'connection_changed' && error.noPromptReplay === true,
    )
    const bRes = await bCall
    assert.equal(bRes.sessionId, 'b-ok')
    assert.equal(recovery.paused, false)
    assert.equal(recovery.generation, 1)
    assert.equal(a.count('authenticate'), 1)
    assert.equal(b.count('authenticate'), 1)
    assert.equal(b.count('session/new'), 2)
  })
}

test('process replacement after authenticate succeeds still advances pool generation without pausing', async t => {
  const recovery = new NativeOAuthRecovery()
  const aAuthEntered = deferred(), bJoined = deferred(), releaseAuth = deferred()
  const origRefresh = recovery.refresh.bind(recovery)
  recovery.refresh = function (...args) {
    if (this.flight) bJoined.resolve()
    return origRefresh(...args)
  }
  let authed = false
  const a = fixture(t, { recovery, handle({ msg, reply, reject, client }) {
    if (msg.method === 'authenticate') {
      aAuthEntered.resolve()
      releaseAuth.promise.then(() => {
        authed = true
        const old = client.proc
        reply()
        client._forget(old, new Error('replaced'))
        client.proc = { stdin: { writable: true } }
      })
    } else reject()
  } })
  const b = fixture(t, { recovery, handle({ msg, reply, reject }) {
    if (msg.method === 'authenticate') throw new Error('sibling must not authenticate again')
    else authed ? reply({ sessionId: 'b-ok' }) : reject()
  } })
  const aCall = a.client.prompt('mock-session', [])
  await aAuthEntered.promise
  const bCall = b.client.call('session/new', {})
  await bJoined.promise
  releaseAuth.resolve()
  await assert.rejects(
    aCall,
    error => error.authRecovery === 'connection_changed' && error.noPromptReplay === true,
  )
  const bRes = await bCall
  assert.equal(bRes.sessionId, 'b-ok')
  assert.equal(a.count('session/prompt'), 1)
  assert.equal(a.count('authenticate'), 1)
  assert.equal(b.count('authenticate'), 0)
  assert.equal(recovery.paused, false)
  assert.equal(recovery.generation, 1)
})

test('AgyAcpPool rekeyAuth preserves scope suffix after auth generation bump', () => {
  const spec = { ...native, rev: 'r1', key: 'native\0oauth\0r1' }
  const pool = new AgyAcpPool({
    defaultSpec: spec,
    defaultCwd: '/tmp/proj',
    make: (s, key, binaryGen, authGen, opts) => ({
      channelSpec: s,
      poolKey: key,
      binaryGen,
      authGen,
      scope: opts?.scope || '',
      proc: { pid: 1 },
      recycling: false,
    }),
  })
  const roWorker = pool.get(spec, '/tmp/proj', { scope: 'ro' })
  pool.bindSession('raw-ro-1', spec, '/tmp/proj', 'ro')
  assert.equal(roWorker.poolKey, pool.keyFor(spec, '/tmp/proj', 0, 0, 'ro'))

  const nextGen = pool.bumpAuthGeneration(spec, () => true)
  assert.equal(nextGen, 1)
  const expectedKey = pool.keyFor(spec, '/tmp/proj', 0, 1, 'ro')
  assert.equal(roWorker.poolKey, expectedKey)
  assert.equal(pool.forSession('raw-ro-1', true), roWorker)
  assert.equal(pool.get(spec, '/tmp/proj', { scope: 'ro' }), roWorker, 'must reuse rekeyed scoped worker without duplicating')

  const nextGen2 = pool.bumpAuthGeneration(spec, () => true)
  assert.equal(nextGen2, 2)
  assert.equal(roWorker.poolKey, pool.keyFor(spec, '/tmp/proj', 0, 2, 'ro'))
  assert.equal(pool.get(spec, '/tmp/proj', { scope: 'ro' }), roWorker)
})

test('unexpected child exit during authenticate still pauses pool-wide recovery', async t => {
  const recovery = new NativeOAuthRecovery()
  const a = fixture(t, { recovery, handle({ msg, reject, client, child }) {
    if (msg.method === 'authenticate') client._forget(child, new Error('agy acp exited (1)'))
    else reject()
  } })
  const b = fixture(t, { recovery, handle({ reject }) { reject() } })
  await assert.rejects(a.client.call('session/new', {}), error => error.authRecovery === 'failed')
  assert.equal(recovery.paused, true)
  await assert.rejects(b.client.call('session/new', {}), error => error.authRecovery === 'paused')
  assert.equal(b.count('authenticate'), 0)
})

test('multiple healthy waiters share a single replacement flight when the first worker stops', async t => {
  const recovery = new NativeOAuthRecovery()
  const aAuthEntered = deferred(), bJoined = deferred(), cJoined = deferred()
  let joinedCount = 0
  const origRefresh = recovery.refresh.bind(recovery)
  recovery.refresh = function (...args) {
    if (this.flight) {
      joinedCount++
      if (joinedCount === 1) bJoined.resolve()
      if (joinedCount === 2) cJoined.resolve()
    }
    return origRefresh(...args)
  }
  let authed = false
  const a = fixture(t, { recovery, handle({ msg, reject }) {
    if (msg.method === 'authenticate') aAuthEntered.resolve()
    else reject()
  } })
  const makeHealthy = label => fixture(t, { recovery, handle({ msg, reply, reject }) {
    if (msg.method === 'authenticate') { authed = true; reply() }
    else authed ? reply({ sessionId: label }) : reject()
  } })
  const b = makeHealthy('b-ok'), c = makeHealthy('c-ok')
  const aCall = a.client.call('session/new', {})
  await aAuthEntered.promise
  const bCall = b.client.call('session/new', {})
  const cCall = c.client.call('session/new', {})
  await Promise.all([bJoined.promise, cJoined.promise])
  a.client.stop()
  await assert.rejects(aCall, error => error.authRecovery === 'connection_changed')
  const [bRes, cRes] = await Promise.all([bCall, cCall])
  assert.equal(bRes.sessionId, 'b-ok')
  assert.equal(cRes.sessionId, 'c-ok')
  assert.equal(b.count('authenticate') + c.count('authenticate'), 1)
  assert.equal(recovery.paused, false)
  assert.equal(recovery.generation, 1)
})

test('AgyAcpPool rekeyAuth preserves scope suffix after auth generation bump', () => {
  const spec = { ...native, rev: 'r1', key: 'native\0oauth\0r1' }
  const pool = new AgyAcpPool({
    defaultSpec: spec,
    defaultCwd: '/tmp/proj',
    make: (s, key, binaryGen, authGen, opts) => ({
      channelSpec: s,
      poolKey: key,
      binaryGen,
      authGen,
      scope: opts?.scope || '',
      proc: { pid: 1 },
      recycling: false,
    }),
  })
  const roWorker = pool.get(spec, '/tmp/proj', { scope: 'ro' })
  pool.bindSession('raw-ro-1', spec, '/tmp/proj', 'ro')
  assert.equal(roWorker.poolKey, pool.keyFor(spec, '/tmp/proj', 0, 0, 'ro'))

  const nextGen = pool.bumpAuthGeneration(spec, () => true)
  assert.equal(nextGen, 1)
  const expectedKey = pool.keyFor(spec, '/tmp/proj', 0, 1, 'ro')
  assert.equal(roWorker.poolKey, expectedKey)
  assert.equal(pool.forSession('raw-ro-1', true), roWorker)
  assert.equal(pool.get(spec, '/tmp/proj', { scope: 'ro' }), roWorker, 'must reuse rekeyed scoped worker without duplicating')

  const nextGen2 = pool.bumpAuthGeneration(spec, () => true)
  assert.equal(nextGen2, 2)
  assert.equal(roWorker.poolKey, pool.keyFor(spec, '/tmp/proj', 0, 2, 'ro'))
  assert.equal(pool.get(spec, '/tmp/proj', { scope: 'ro' }), roWorker)
})
