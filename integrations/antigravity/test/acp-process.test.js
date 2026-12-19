import assert from 'node:assert/strict'
import { once } from 'node:events'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { basename, dirname, isAbsolute, join, relative } from 'node:path'
import { describe, it } from 'node:test'
import { fileURLToPath } from 'node:url'
import { AgyAcpClient } from '../lib/acp.js'

const FAKE = fileURLToPath(new URL('./fake-acp-process.mjs', import.meta.url))
const TIMEOUT = { timeout: 15_000 }

/** A client running the fake agy in `mode`; every process it spawned is killed when the test ends. */
function fakeClient(t, mode, options = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'agy-acp-'))
  const pidFile = join(dir, 'pids')
  const logs = []
  const client = new AgyAcpClient({
    bin: process.execPath,
    args: [FAKE, pidFile, mode, join(dir, 'marker')],
    log: (m) => logs.push(m),
    ...options,
  })
  const pids = () => (existsSync(pidFile) ? readFileSync(pidFile, 'utf8').split('\n').filter(Boolean).map(Number) : [])
  const cwds = () => (existsSync(`${pidFile}.cwds`) ? readFileSync(`${pidFile}.cwds`, 'utf8').split('\n').filter(Boolean) : [])
  const configDirs = () => (existsSync(`${pidFile}.config-dirs`) ? readFileSync(`${pidFile}.config-dirs`, 'utf8').split('\n').filter(Boolean) : [])
  const fileStores = () => (existsSync(`${pidFile}.file-stores`) ? readFileSync(`${pidFile}.file-stores`, 'utf8').split('\n') : []).slice(0, -1)
  t.after(() => {
    const left = new Set([...pids(), client.proc?.pid].filter(Boolean))
    client.stop()
    for (const pid of left) {
      try {
        process.kill(pid, 'SIGKILL')
      } catch {}
    }
    rmSync(dir, { recursive: true, force: true })
  })
  return { client, logs, pids, cwds, configDirs, fileStores }
}

function alive(pid) {
  try {
    process.kill(pid, 0)
    return true
  } catch (err) {
    return err.code !== 'ESRCH'
  }
}

async function waitFor(cond, ms, what) {
  const deadline = Date.now() + ms
  while (!cond()) {
    if (Date.now() > deadline) throw new Error(`timed out after ${ms}ms waiting for ${what}`)
    await new Promise((r) => setTimeout(r, 20))
  }
}

function watchUnhandled(t) {
  const seen = []
  const on = (err) => seen.push(err)
  process.on('unhandledRejection', on)
  process.on('uncaughtException', on)
  t.after(() => {
    process.off('unhandledRejection', on)
    process.off('uncaughtException', on)
  })
  return seen
}

describe('agy acp process lifecycle', () => {
  it('starts agy in the empty temporary launch directory', TIMEOUT, async (t) => {
    const { client, cwds } = fakeClient(t, 'ok')
    await client.ensureStarted()
    const { directory } = client.nativeLogs.get(client.proc)
    assert.deepEqual(cwds().map((cwd) => realpathSync(cwd)), [realpathSync(directory)])
  })

  it('resolves a path-like relative agy before changing the launch directory', TIMEOUT, async (t) => {
    const { client, cwds } = fakeClient(t, 'ok', { bin: relative(process.cwd(), process.execPath) })
    await client.ensureStarted()
    assert.equal(cwds().length, 1)
  })

  it('resolves a relative PATH entry before changing the launch directory', TIMEOUT, async (t) => {
    const { client, cwds } = fakeClient(t, 'ok', {
      bin: basename(process.execPath),
      env: { PATH: relative(process.cwd(), dirname(process.execPath)) },
    })
    await client.ensureStarted()
    assert.equal(cwds().length, 1)
  })

  it('preserves symlink and parent-directory executable resolution', TIMEOUT, async (t) => {
    const root = mkdtempSync(join(tmpdir(), 'agy-link-'))
    t.after(() => rmSync(root, { recursive: true, force: true }))
    const target = join(root, 'target')
    mkdirSync(join(target, 'inner'), { recursive: true })
    symlinkSync(process.execPath, join(target, 'node'))
    symlinkSync(join(target, 'inner'), join(root, 'link'))
    // The kernel follows link into target/inner before .., so this names target/node.
    // Lexically collapsing link/.. would instead name the nonexistent root/node.
    const bin = relative(process.cwd(), root) + '/link/../node'
    const { client, cwds } = fakeClient(t, 'ok', { bin })
    await client.ensureStarted()
    assert.equal(cwds().length, 1)
  })

  it('resolves a relative ACP config directory against the launcher cwd', TIMEOUT, async (t) => {
    const { client, configDirs } = fakeClient(t, 'echo', {
      env: { ANTIGRAVITY_CLI_CONFIG_DIR: 'state/config' },
    })
    await client.ensureStarted()
    assert.deepEqual(configDirs(), [join(process.cwd(), 'state/config')])
  })

  it('keeps agy on the token file its config directory holds (#19904)', TIMEOUT, async (t) => {
    const config = mkdtempSync(join(tmpdir(), 'agy-config-'))
    t.after(() => rmSync(config, { recursive: true, force: true }))
    writeFileSync(join(config, 'antigravity-oauth-token'), '{}')
    const { client, fileStores } = fakeClient(t, 'echo', { env: { ANTIGRAVITY_CLI_CONFIG_DIR: config }, unsetEnv: ['AGY_CLI_FORCE_FILE_TOKEN_STORAGE'] })
    await client.ensureStarted()
    assert.deepEqual(fileStores(), ['1'])
  })

  it('leaves the sign-in store to agy when there is no token file', TIMEOUT, async (t) => {
    const config = mkdtempSync(join(tmpdir(), 'agy-config-'))
    t.after(() => rmSync(config, { recursive: true, force: true }))
    const { client, fileStores } = fakeClient(t, 'echo', { env: { ANTIGRAVITY_CLI_CONFIG_DIR: config }, unsetEnv: ['AGY_CLI_FORCE_FILE_TOKEN_STORAGE'] })
    await client.ensureStarted()
    assert.deepEqual(fileStores(), [''])
  })

  it('passes an absolute native log path when TMPDIR is relative', TIMEOUT, async (t) => {
    const temporary = mkdtempSync(join(tmpdir(), 'agy-tmp-root-'))
    const { client } = fakeClient(t, 'echo')
    const previous = process.env.TMPDIR
    process.env.TMPDIR = relative(process.cwd(), temporary)
    t.after(() => {
      if (previous === undefined) delete process.env.TMPDIR
      else process.env.TMPDIR = previous
      rmSync(temporary, { recursive: true, force: true })
    })
    await client.ensureStarted()
    const [{ directory, file }] = [...client.nativeLogs.values()]
    assert.ok(isAbsolute(directory), directory)
    assert.ok(isAbsolute(file), file)
    assert.equal(realpathSync(dirname(file)), realpathSync(directory))
  })

  it('a missing agy fails the start instead of crashing the process', TIMEOUT, async (t) => {
    const crashes = watchUnhandled(t)
    const client = new AgyAcpClient({ bin: '/nonexistent/agy', log: () => {} })
    t.after(() => client.stop())
    await assert.rejects(client.ensureStarted(), /ENOENT/)
    assert.equal(client.proc, null)
    // Forgotten: the next call tries again, and fails the same way.
    await assert.rejects(client.listSessions(), /ENOENT/)
    assert.equal(client.proc, null)
    assert.deepEqual(crashes, [])
  })

  it('a permission answered after agy exited is dropped instead of thrown', TIMEOUT, async (t) => {
    const crashes = watchUnhandled(t)
    let answered
    const done = new Promise((r) => {
      answered = r
    })
    const { client, logs } = fakeClient(t, 'permission-exit', {
      onPermissionRequest: async () => {
        // agy goes away while the phone decides.
        const child = client.proc
        const gone = once(child, 'exit')
        child.stdin.write(`${JSON.stringify({ jsonrpc: '2.0', method: 'test/exit' })}\n`)
        await gone
        answered()
        return { outcome: { outcome: 'selected', optionId: 'allow' } }
      },
    })
    await assert.rejects(client.prompt('s1', [{ type: 'text', text: 'hi' }]), /exited/)
    await done
    await waitFor(() => logs.some((m) => /dropped/.test(m)), 2000, 'the dropped reply')
    await new Promise((r) => setTimeout(r, 50))
    assert.deepEqual(crashes, [])
    assert.equal(logs.filter((m) => /dropped/.test(m)).length, 1)
  })

  it('a write to an agy that closed its stdin fails the calls instead of crashing', TIMEOUT, async (t) => {
    const crashes = watchUnhandled(t)
    const { client, logs } = fakeClient(t, 'close-stdin')
    await client.ensureStarted()
    const first = client.listSessions()
    await waitFor(() => logs.some((m) => /stdin closed/.test(m)), 3000, 'the fake to close its stdin')
    const second = client.newSession({ cwd: '/tmp' })
    await assert.rejects(first, /EPIPE/)
    await assert.rejects(second, /EPIPE/)
    assert.equal(client.proc, null)
    assert.deepEqual(crashes, [])
  })

  it('stop() fails pending and later calls and never spawns agy again', TIMEOUT, async (t) => {
    const { client, pids } = fakeClient(t, 'ok')
    await client.ensureStarted()
    const pid = client.proc.pid
    const turn = client.prompt('s1', [{ type: 'text', text: 'hi' }]) // never answered
    await waitFor(() => client.pending.size === 1, 2000, 'the prompt to be sent')
    const next = client.listSessions() // still waiting for its start when stop() comes
    const stopped = client.stop()
    await assert.rejects(turn, /stopped/)
    await assert.rejects(next, /stopped/)
    await assert.rejects(client.listSessions(), /stopped/)
    await assert.rejects(client.ensureStarted(), /stopped/)
    assert.equal(client.proc, null)
    await stopped
    assert.equal(alive(pid), false)
    assert.deepEqual(pids(), [pid])
  })

  it('stop() kills an agy that ignores SIGTERM after the grace period', TIMEOUT, async (t) => {
    const grace = 300
    const { client } = fakeClient(t, 'ignore-term', { killGraceMs: grace })
    await client.ensureStarted()
    const pid = client.proc.pid
    client.stop()
    await waitFor(() => !alive(pid), grace + 1000, `agy ${pid} to be gone`)
  })

  it('stop() also waits for an agy that a failed initialize is still ending', TIMEOUT, async (t) => {
    const grace = 300
    const { client } = fakeClient(t, 'silent-once', { initTimeoutMs: 200, killGraceMs: grace })
    const starting = client.ensureStarted()
    const stale = client.proc.pid
    await assert.rejects(starting, /initialize timed out/)
    assert.equal(client.proc, null)
    assert.equal(alive(stale), true) // it ignores SIGTERM and is inside its grace period
    await client.stop()
    assert.equal(alive(stale), false)
  })

  for (const [mode, why] of [
    ['silent-once', /initialize timed out/],
    ['fail-once', /initialize failed/],
  ]) {
    it(`an initialize that fails (${mode}) kills that agy and the next call starts a fresh one`, TIMEOUT, async (t) => {
      const { client, pids } = fakeClient(t, mode, { initTimeoutMs: 300, killGraceMs: 300 })
      const starting = client.ensureStarted()
      const stale = client.proc.pid
      await assert.rejects(starting, why)
      assert.equal(client.proc, null)
      // The next call starts a new agy at once, while the old one may still be dying.
      assert.deepEqual(await client.listSessions(), [])
      const fresh = client.proc.pid
      assert.notEqual(fresh, stale)
      assert.equal(client.agentVersion, '9.9.9')
      await waitFor(() => !alive(stale), 2000, `the failed agy ${stale} to be killed`)
      // The old process's exit leaves the new one alone.
      assert.equal(client.proc?.pid, fresh)
      assert.deepEqual(await client.listSessions(), [])
      assert.deepEqual(pids(), [stale, fresh])
    })
  }
})

describe('ACP session recovery', () => {
  it('retains advertised auth method IDs without eagerly signing in and clears them when the process ends', TIMEOUT, async t => {
    const { client } = fakeClient(t, 'auth-methods', { channelSpec: { id: 'native', authMode: 'oauth', keyMode: false } })
    await client.ensureStarted()
    assert.deepEqual(client.authMethods, [{ id: 'oauth-personal' }, { id: 'gemini-api-key' }])
    assert.equal(client._canRefreshAuth(), true)
    await client.recycle('test', true)
    assert.deepEqual(client.authMethods, [])
    assert.equal(client._canRefreshAuth(), false)
  })

  it('ignores every event from a replaced process', () => {
    const client = new AgyAcpClient()
    const old = {}
    client.proc = {}
    let updates = 0
    let answers = 0
    client.on('update', () => updates++)
    client.pending.set(7, { resolve: () => answers++, reject: () => answers++ })
    client._onMessage({ method: 'session/update', params: { sessionId: 's1' } }, old)
    client._onMessage({ id: 7, result: {} }, old)
    client._onMessage({ id: 7, error: { message: 'stale' } }, old)
    assert.equal(updates, 0)
    assert.equal(answers, 0)
    assert.equal(client.pending.has(7), true)
    client._onMessage({ id: 7, result: {} }, client.proc)
    assert.equal(answers, 1)
  })

  it('keeps valid capacity changes local to the reporting session', () => {
    const client = new AgyAcpClient()
    client.proc = {}
    client.loadedSessions.set('first', { mcpKey: '[]' })
    const changed = []
    client.on('contextWindowChanged', (id) => changed.push(id))
    const report = (sessionId, size) => client._onMessage({
      method: 'session/update', params: { sessionId, update: { sessionUpdate: 'usage_update', used: 17, size } },
    }, client.proc)
    report('first', 524288)
    for (const size of [524288, -1, 1.5, '64000', 2 ** 31, null]) report('first', size)
    assert.deepEqual(client.loadedSessions.get('first'), { mcpKey: '[]', contextWindow: 524288 })
    report('second', 131072)
    report('first', 0)
    assert.equal(client.loadedSessions.get('second').contextWindow, 131072)
    assert.equal(client.loadedSessions.get('first').contextWindow, 0)
    assert.deepEqual(changed, ['first', 'second', 'first'])
  })

  it('resumes a deleted working directory from home', async () => {
    const client = new AgyAcpClient()
    client.ensureStarted = async () => {}
    let request
    client.call = async (method, params) => { request = { method, params }; return {} }
    await client.ensureSessionLoaded('s1', '/nonexistent/removed-worktree')
    assert.equal(request.method, 'session/resume')
    assert.equal(request.params.cwd, process.env.HOME || '/tmp')
  })

  it('anchors session workspaces and additional directories at the manager cwd', async () => {
    const client = new AgyAcpClient()
    client.ensureStarted = async () => {}
    const requests = []
    client.call = async (method, params) => { requests.push({ method, params }); return {} }
    await client.newSession({ cwd: '.', additionalDirectories: ['../shared', '/already/absolute'] })
    await client.ensureSessionLoaded('s1', '.', [], ['../shared'])
    assert.equal(requests[0].method, 'session/new')
    assert.equal(requests[0].params.cwd, process.cwd() + '/.')
    assert.deepEqual(requests[0].params.additionalDirectories, [process.cwd() + '/../shared', '/already/absolute'])
    assert.equal(requests[1].method, 'session/resume')
    assert.equal(requests[1].params.cwd, process.cwd() + '/.')
    assert.deepEqual(requests[1].params.additionalDirectories, [process.cwd() + '/../shared'])
  })

  // agy 1.5.x says this when its process no longer has the session loaded (after a model service error, for example).
  for (const message of ['Session not found', 'Invalid session', 'session_not_found', 'invalid_session', 'Failed to read session da824ba1-9904-4416-9917-491d8bcc8fd1; retry, or load it with session/load']) {
    it(`evicts cached sessions after ${message}`, async () => {
      const client = new AgyAcpClient()
      client.ensureStarted = async () => {}
      client._rawCall = async () => { throw new Error(message) }
      client.loadedSessions.set('s1', true)
      await assert.rejects(client.prompt('s1', []), (error) => error.invalidSession === true)
      assert.equal(client.loadedSessions.has('s1'), false)
    })
  }

  it('evicts a cached session when the error code identifies a missing session', async () => {
    const client = new AgyAcpClient()
    client.ensureStarted = async () => {}
    client._rawCall = async () => { throw Object.assign(new Error('Unavailable'), { code: 'SESSION_NOT_FOUND' }) }
    client.loadedSessions.set('s1', true)
    await assert.rejects(client.prompt('s1', []), (error) => error.invalidSession === true)
    assert.equal(client.loadedSessions.has('s1'), false)
  })

  it('keeps cached sessions on unrelated errors', async () => {
    const client = new AgyAcpClient()
    client.ensureStarted = async () => {}
    client._rawCall = async () => { throw new Error('quota exhausted') }
    client.loadedSessions.set('s1', true)
    await assert.rejects(client.prompt('s1', []), /quota exhausted/)
    assert.equal(client.loadedSessions.has('s1'), true)
  })

  it('logs only the allowed fields from a correlated ACP stage error', async () => {
    const logs = []
    const client = new AgyAcpClient({ log: line => logs.push(line) })
    client.proc = {}
    client.ready = true
    client.availableModels = [{ id: 'test-model' }]
    client.loadedSessions.set('s1', { acpModel: 'test-model' })
    client._send = ({ id }) => client._onMessage({
      id, error: {
        code: -32000, message: 'Private input and Private credential',
        data: { error: { code: 'MODEL_NOT_FOUND' }, input: 'Private input', credential: 'Private credential' },
      },
    }, client.proc)
    for (const [stage, params, model] of [
      ['session/new', {}, null],
      ['session/resume', { sessionId: 's1' }, 'test-model'],
      ['session/set_model', { sessionId: 's1', modelId: 'test-model' }, 'test-model'],
      ['session/prompt', { sessionId: 's1', prompt: ['Private input'] }, 'test-model'],
    ]) {
      await assert.rejects(client.call(stage, params), error => error.resourceError === 'model_not_found' && !error.sessionRetry)
      assert.deepEqual(JSON.parse(logs.at(-1)), {
        event: 'agy_acp_error', stage, model, resource_error: 'model_not_found',
        rpc_code: -32000, not_executed: stage !== 'session/prompt',
      })
    }
    assert.doesNotMatch(logs.join('\n'), /Private input|Private credential/)
    assert.equal(client.loadedSessions.has('s1'), true)
  })

  it('never uses a local error or a cancelled prompt as a session replay receipt', async () => {
    const client = new AgyAcpClient()
    client.proc = { stdin: { writable: true } }
    client.ready = true
    client._send = () => { throw new Error('Invalid session') }
    await assert.rejects(client.prompt('s1', []), error => error.invalidSession && !error.sessionRetry)
    client._send = ({ id }) => {
      if (id === undefined) return
      client.notify('session/cancel', { sessionId: 's1' })
      client._onMessage({ id, error: { code: -32000, message: 'Invalid session' } }, client.proc)
    }
    await assert.rejects(client.prompt('s1', []), error => error.invalidSession && !error.sessionRetry)
  })

  it('accepts a correlated structured session refusal with explicit non-delivery', async () => {
    const client = new AgyAcpClient()
    client.proc = {}
    client.ready = true
    client._send = ({ id }) => client._onMessage({
      id, error: { code: -32000, message: 'Request refused', data: { reason: 'INVALID_SESSION', delivered: 'none' } },
    }, client.proc)
    await assert.rejects(client.prompt('s1', []), error => error.sessionRetry === true)
  })

  it('ignores JSON null, primitive, and array stdout frames without crashing the companion', TIMEOUT, async (t) => {
    const unhandled = watchUnhandled(t)
    const { client } = fakeClient(t, 'null-frame')
    await client.ensureStarted()
    const sessions = await client.listSessions()
    assert.deepEqual(sessions, [])
    assert.deepEqual(unhandled, [])
  })

  it('rejects stale _start() without sending authenticate or clobbering state if stopped or replaced after initialize', TIMEOUT, async (t) => {
    // Case A: stop() races after initialize resolves while authMethod is set.
    const { client: c1 } = fakeClient(t, 'ok', { authMethod: 'gemini-api-key' })
    const rawCalls1 = []
    const origRaw1 = c1._rawCall.bind(c1)
    c1._rawCall = async (method, params, timeoutMs) => {
      rawCalls1.push(method)
      if (method === 'initialize') {
        const res = await origRaw1(method, params, timeoutMs)
        c1.stop()
        return { ...res, authMethods: [{ id: 'gemini-api-key' }] }
      }
      return origRaw1(method, params, timeoutMs)
    }
    await assert.rejects(c1.ensureStarted(), /stopped/)
    assert.deepEqual(rawCalls1, ['initialize'])
    assert.equal(c1.agentVersion, '')

    // Case B: proc is replaced after initialize resolves; stale _start must not send authenticate to the replacement proc.
    const { client: c2 } = fakeClient(t, 'ok', { authMethod: 'gemini-api-key' })
    const rawCalls2 = []
    const origRaw2 = c2._rawCall.bind(c2)
    const replacementProc = { pid: 999999, stdin: { writable: true, write() {} } }
    c2._rawCall = async (method, params, timeoutMs) => {
      rawCalls2.push(method)
      if (method === 'initialize') {
        const res = await origRaw2(method, params, timeoutMs)
        const old = c2.proc
        c2._forget(old, new Error('replaced'))
        c2._kill(old)
        c2.proc = replacementProc
        c2.agentVersion = 'replacement-version'
        return { ...res, authMethods: [{ id: 'gemini-api-key' }] }
      }
      return origRaw2(method, params, timeoutMs)
    }
    await assert.rejects(c2.ensureStarted(), /process changed during startup/)
    assert.deepEqual(rawCalls2, ['initialize'])
    assert.equal(c2.proc, replacementProc)
    assert.equal(c2.agentVersion, 'replacement-version')
    c2.proc = null
  })

  it('tracks process startedAt across start, recycle, and restart', TIMEOUT, async (t) => {
    const { client } = fakeClient(t, 'ok')
    assert.equal(client.startedAt, 0)
    const beforeFirst = Date.now()
    await client.ensureStarted()
    const firstStartedAt = client.startedAt
    assert.ok(firstStartedAt >= beforeFirst && firstStartedAt <= Date.now())

    await client.recycle('test restart')
    assert.equal(client.proc, null)
    assert.equal(client.startedAt, 0)
    assert.equal(client.loadedSessions.size, 0)

    await new Promise((r) => setTimeout(r, 20))
    const beforeSecond = Date.now()
    await client.ensureStarted()
    assert.ok(client.startedAt >= beforeSecond && client.startedAt > firstStartedAt)
  })

  it('records initial loadedAt per session, preserves it across same-process re-resumes, and resets after eviction', async () => {
    const client = new AgyAcpClient()
    client.ensureStarted = async () => {}
    client.proc = { pid: 100 }
    client.ready = true
    client.startedAt = Date.now() - 100
    client._rawCall = async (method) => (method === 'session/new' ? { sessionId: 's-new' } : {})

    const beforeNew = Date.now()
    await client.newSession({ cwd: '/tmp', mcpServers: [] })
    const initialNewAt = client.loadedSessions.get('s-new')?.loadedAt
    assert.ok(initialNewAt >= beforeNew && initialNewAt >= client.startedAt)

    await new Promise((r) => setTimeout(r, 25))
    await client.ensureSessionLoaded('s-new', '/tmp', [{ name: 'persona' }], [])
    assert.equal(client.loadedSessions.get('s-new')?.loadedAt, initialNewAt)

    const beforeResume = Date.now()
    await client.ensureSessionLoaded('s-resumed', '/tmp', [], [])
    const resumedAt = client.loadedSessions.get('s-resumed')?.loadedAt
    assert.ok(resumedAt >= beforeResume && resumedAt >= client.startedAt)

    await new Promise((r) => setTimeout(r, 25))
    await client.ensureSessionLoaded('s-resumed', '/tmp', [], ['/extra'])
    assert.equal(client.loadedSessions.get('s-resumed')?.loadedAt, resumedAt)

    await client.closeSession('s-resumed')
    assert.equal(client.loadedSessions.has('s-resumed'), false)

    await new Promise((r) => setTimeout(r, 25))
    const beforeReload = Date.now()
    await client.ensureSessionLoaded('s-resumed', '/tmp', [], [])
    const reloadedAt = client.loadedSessions.get('s-resumed')?.loadedAt
    assert.ok(reloadedAt >= beforeReload && reloadedAt > resumedAt)
  })

  it('drops stale newSession/ensureSessionLoaded writes after _forget and replacement child startup', async () => {
    const client = new AgyAcpClient()
    const procA = { pid: 101 }
    const procB = { pid: 202 }
    client.proc = procA
    client.ready = true
    client.startedAt = Date.now() - 100
    client.ensureStarted = async () => {}

    const pending = []
    client._rawCall = (method, params) => new Promise((resolve) => pending.push({ method, params, resolve }))

    const newP = client.newSession({ cwd: '/tmp', mcpServers: [] })
    const resumeP = client.ensureSessionLoaded('s-old', '/tmp', [], [])
    await new Promise((r) => setTimeout(r, 10))
    assert.equal(pending.length, 2)

    // Old child dies and a replacement child starts before the stale responses settle.
    client._forget(procA, new Error('procA exited'))
    client.proc = procB
    client.ready = true
    client.startedAt = Date.now()

    pending[0].resolve({ sessionId: 's-new-stale', models: { availableModels: [{ id: 'stale-model' }] } })
    pending[1].resolve({ models: { availableModels: [{ id: 'stale-model-2' }] } })
    await Promise.all([newP, resumeP])

    assert.equal(client.loadedSessions.has('s-new-stale'), false)
    assert.equal(client.isSessionLoaded('s-new-stale'), false)
    assert.equal(client.loadedSessions.has('s-old'), false)
    assert.equal(client.isSessionLoaded('s-old'), false)
    assert.equal(client.availableModels, null)
  })

  it('prevents an in-flight ensureSessionLoaded from resurrecting a session after closeSession or invalid-session eviction', async () => {
    const client = new AgyAcpClient()
    const proc = { pid: 303 }
    client.proc = proc
    client.ready = true
    client.startedAt = Date.now() - 100
    client.ensureStarted = async () => {}

    let resolveResume
    client._rawCall = async (method) => {
      if (method === 'session/resume') return new Promise((resolve) => { resolveResume = resolve })
      return {}
    }

    // Case 1: closeSession interleaved while session/resume is in flight.
    const p1 = client.ensureSessionLoaded('s-close', '/tmp', [], [])
    await new Promise((r) => setTimeout(r, 10))
    await client.closeSession('s-close', { noSpawn: true })
    resolveResume({ models: { availableModels: [{ id: 'stale-after-close' }] } })
    await p1
    assert.equal(client.loadedSessions.has('s-close'), false)
    assert.equal(client.isSessionLoaded('s-close'), false)
    assert.equal(client.availableModels, null)

    // Case 2: invalid-session eviction interleaved while session/resume is in flight.
    let resolveResume2
    client._rawCall = async (method) => {
      if (method === 'session/resume') return new Promise((resolve) => { resolveResume2 = resolve })
      throw new Error('Session not found')
    }
    const p2 = client.ensureSessionLoaded('s-evict', '/tmp', [], [])
    await new Promise((r) => setTimeout(r, 10))
    await assert.rejects(client.prompt('s-evict', []), (err) => err.invalidSession === true)
    resolveResume2({})
    await p2
    assert.equal(client.loadedSessions.has('s-evict'), false)
    assert.equal(client.isSessionLoaded('s-evict'), false)
  })

  it('preserves the earlier loadedAt when concurrent same-generation resumes complete out of order', async () => {
    const client = new AgyAcpClient()
    const proc = { pid: 404 }
    client.proc = proc
    client.ready = true
    client.startedAt = Date.now() - 200
    client.ensureStarted = async () => {}

    const waiters = []
    client._rawCall = () => new Promise((resolve) => waiters.push(resolve))

    const beforeFirst = Date.now()
    const first = client.ensureSessionLoaded('s-concurrent', '/tmp', [], [])
    await new Promise((r) => setTimeout(r, 35))
    const beforeSecond = Date.now()
    const second = client.ensureSessionLoaded('s-concurrent', '/tmp', [], ['/extra'])
    await new Promise((r) => setTimeout(r, 10))
    assert.equal(waiters.length, 2)

    // Second (later) resume resolves first; first (earlier) resume resolves second.
    waiters[1]({})
    await second
    const afterSecond = client.loadedSessions.get('s-concurrent')?.loadedAt
    assert.ok(afterSecond >= beforeSecond)

    waiters[0]({})
    await first
    const afterFirst = client.loadedSessions.get('s-concurrent')?.loadedAt
    assert.ok(afterFirst >= beforeFirst && afterFirst < afterSecond)
    assert.equal(client.isSessionLoaded('s-concurrent'), true)
  })

  it('does not treat a usage_update shell entry as loaded when resume has not succeeded or fails', async () => {
    const client = new AgyAcpClient()
    client.proc = { pid: 505 }
    client.ready = true
    client.startedAt = Date.now() - 50
    client.ensureStarted = async () => {}

    client._onMessage({
      method: 'session/update',
      params: { sessionId: 's-usage-only', update: { sessionUpdate: 'usage_update', used: 10, size: 131072 } },
    }, client.proc)
    assert.equal(client.loadedSessions.get('s-usage-only')?.contextWindow, 131072)
    assert.equal(client.loadedSessions.get('s-usage-only')?.loadedAt, undefined)
    assert.equal(client.isSessionLoaded('s-usage-only'), false)
    assert.equal(client.hasLoadedSessions(), false)

    client.call = async () => { throw new Error('temporary transport error') }
    await assert.rejects(client.ensureSessionLoaded('s-usage-only', '/tmp', [], []), /temporary transport error/)
    assert.equal(client.isSessionLoaded('s-usage-only'), false)
    assert.equal(client.hasLoadedSessions(), false)
    assert.equal(client.loadedSessions.get('s-usage-only')?.loadedAt, undefined)
  })

  it('records loadedAt only after a resume with successful MCP preload', async () => {
    const client = new AgyAcpClient({ mcpPreloadRetryLimit: 1, mcpPreloadRecoveryBudgetMs: 5_000 })
    const proc = { pid: 606 }
    client.proc = proc
    client.ready = true
    client.startedAt = Date.now() - 50
    client.ensureStarted = async () => {}
    client._nativeLogOffset = () => 0
    let preloadTimedOut = true
    client._sawMcpPreloadTimeout = () => preloadTimedOut
    let resumeCalls = 0
    client._rawCall = async (method) => {
      if (method === 'session/resume') resumeCalls++
      return {}
    }

    const mcpServers = [{ name: 'persona', command: 'node', args: ['fake.js'], env: [] }]
    await assert.rejects(client.ensureSessionLoaded('s-mcp-exhaust', '/tmp', mcpServers, []), { code: 'agy_mcp_unavailable' })
    assert.equal(resumeCalls, 2)
    assert.equal(client.isSessionLoaded('s-mcp-exhaust'), false)

    preloadTimedOut = false
    const before = Date.now()
    await client.ensureSessionLoaded('s-mcp-exhaust', '/tmp', mcpServers, [])
    assert.equal(resumeCalls, 3)
    assert.equal(client.loadedSessions.get('s-mcp-exhaust')?.mcpKey, JSON.stringify(mcpServers))
    assert.ok(client.loadedSessions.get('s-mcp-exhaust')?.loadedAt >= before)
  })

  it('does not resurrect a closed session when closeSession races with MCP preload recovery', async () => {
    const client = new AgyAcpClient({ mcpPreloadRetryLimit: 2, mcpPreloadRecoveryBudgetMs: 5_000 })
    const proc = { pid: 707 }
    client.proc = proc
    client.ready = true
    client.startedAt = Date.now() - 50
    client.ensureStarted = async () => {}
    client._nativeLogOffset = () => 0
    let calls = 0
    let resolveRecovery
    client._sawMcpPreloadTimeout = () => calls === 1
    client._rawCall = (method) => {
      if (method !== 'session/resume') return Promise.resolve({})
      calls++
      if (calls === 1) return Promise.resolve({})
      return new Promise((resolve) => { resolveRecovery = resolve })
    }

    const mcpServers = [{ name: 'persona', command: 'node', args: ['fake.js'], env: [] }]
    const p = client.ensureSessionLoaded('s-mcp-close', '/tmp', mcpServers, [])
    await new Promise((r) => setTimeout(r, 15))
    assert.equal(calls, 2)
    await client.closeSession('s-mcp-close', { noSpawn: true })
    resolveRecovery({})
    await assert.rejects(p, { code: 'agy_mcp_unavailable' })
    assert.equal(client.loadedSessions.has('s-mcp-close'), false)
    assert.equal(client.isSessionLoaded('s-mcp-close'), false)
    assert.equal(client.sessionEvictedAt.size, 0)
    assert.equal(client.sessionInFlight.size, 0)
  })

  it('guards newSession MCP recovery availableModels, stale invalidSession errors, late rollbackLate, and cleans up eviction tokens without leaking', async () => {
    const client = new AgyAcpClient({ mcpPreloadRetryLimit: 2, mcpPreloadRecoveryBudgetMs: 5_000 })
    const proc = { pid: 808 }
    client.proc = proc
    client.ready = true
    client.startedAt = Date.now() - 100
    client.ensureStarted = async () => {}
    client._nativeLogOffset = () => 0
    client._rawCall = async () => ({})

    // 1. Repeated closeSession with no in-flight ops must never accumulate entries in sessionEvictedAt.
    for (let i = 0; i < 10; i++) await client.closeSession(`s-idle-${i}`, { noSpawn: true })
    assert.equal(client.sessionEvictedAt.size, 0)
    assert.equal(client.sessionInFlight.size, 0)
    assert.equal(client.newSessionInFlight, 0)

    // 2. closeSession during newSession MCP preload recovery must block both loadedSessions and availableModels writeback.
    let resolveNewRecovery
    let sawTimeout = false
    client._sawMcpPreloadTimeout = () => {
      const hit = !sawTimeout
      sawTimeout = true
      return hit
    }
    client._rawCall = (method) => {
      if (method === 'session/new') return Promise.resolve({ sessionId: 's-new-mcp', models: { availableModels: [{ id: 'm-initial' }] } })
      if (method === 'session/resume') return new Promise((resolve) => { resolveNewRecovery = resolve })
      return Promise.resolve({})
    }
    const mcpServers = [{ name: 'persona', command: 'node', args: ['fake.js'], env: [] }]
    const newPromise = client.newSession({ cwd: '/tmp', mcpServers })
    await new Promise((r) => setTimeout(r, 15))
    assert.equal(typeof resolveNewRecovery, 'function')
    assert.equal(client.availableModels, null)
    await client.closeSession('s-new-mcp', { noSpawn: true })
    resolveNewRecovery({ models: { availableModels: [{ id: 'm-stale-after-close' }] } })
    await assert.rejects(newPromise, { code: 'agy_mcp_unavailable' })
    assert.equal(client.isSessionLoaded('s-new-mcp'), false)
    assert.equal(client.availableModels, null)
    assert.equal(client.newSessionInFlight, 0)
    assert.equal(client.sessionEvictedAt.size, 0)

    // 3. closeSession during ensureStarted (before session/resume is even sent) blocks writeback and cleans up.
    let resolveStart
    client.ensureStarted = () => new Promise((resolve) => { resolveStart = resolve })
    let resumeSent = 0
    client._rawCall = async (method) => {
      if (method === 'session/resume') resumeSent++
      return {}
    }
    const startRace = client.ensureSessionLoaded('s-pre-start', '/tmp', [], [])
    await new Promise((r) => setTimeout(r, 10))
    await client.closeSession('s-pre-start', { noSpawn: true })
    resolveStart()
    await startRace
    assert.equal(resumeSent, 0)
    assert.equal(client.isSessionLoaded('s-pre-start'), false)
    assert.equal(client.sessionEvictedAt.size, 0)
    assert.equal(client.sessionInFlight.size, 0)

    // 4. Stale invalidSession error from an older call() must not evict a newer loaded generation on the same proc.
    client.ensureStarted = async () => {}
    let rejectOldPrompt
    client._rawCall = (method) => {
      if (method === 'session/prompt') return new Promise((_, reject) => { rejectOldPrompt = reject })
      return Promise.resolve({})
    }
    const oldPrompt = client.prompt('s-gen-guard', [])
    await new Promise((r) => setTimeout(r, 10))
    await client.ensureSessionLoaded('s-gen-guard', '/tmp', [], [])
    assert.equal(client.isSessionLoaded('s-gen-guard'), true)
    assert.equal(client.hasLoadedSessions(), true)
    rejectOldPrompt(new Error('Session not found'))
    await assert.rejects(oldPrompt, (err) => err.invalidSession === true)
    assert.equal(client.isSessionLoaded('s-gen-guard'), true, 'older invalidSession failure must not evict a newer loaded generation')
    assert.equal(client.sessionEvictedAt.size, 0)

    // 5. Late rollbackLate from an aborted newSession must not evict a newer loaded generation on the same proc.
    let resolveLateNew
    client._rawCall = (method) => {
      if (method === 'session/new') return new Promise((resolve) => { resolveLateNew = resolve })
      return Promise.resolve({})
    }
    const ac = new AbortController()
    const lateCallbacks = []
    const abortedNew = client.newSession({ cwd: '/tmp', mcpServers: [] }, {
      signal: ac.signal,
      onLateSession: (id) => lateCallbacks.push(id),
    })
    await new Promise((r) => setTimeout(r, 10))
    ac.abort(new Error('abort-late-new'))
    await assert.rejects(abortedNew, /abort-late-new/)
    await client.ensureSessionLoaded('s-reused', '/tmp', [], [])
    assert.equal(client.isSessionLoaded('s-reused'), true)
    resolveLateNew({ sessionId: 's-reused' })
    await new Promise((r) => setTimeout(r, 10))
    assert.equal(client.isSessionLoaded('s-reused'), true, 'stale rollbackLate must not evict a newer loaded generation')
    assert.deepEqual(lateCallbacks, [], 'stale rollbackLate must not invoke onLateSession for a superseded generation')
    assert.equal(client.newSessionInFlight, 0)
    assert.equal(client.sessionInFlight.size, 0)
    assert.equal(client.sessionEvictedAt.size, 0)
  })
})

it('cold-start gate is single flight and stop cancels it without spawning', TIMEOUT, async (t) => {
  const { waitForColdStart } = await import('../lib/start-gate.js')
  let entered = 0
  const { client, pids } = fakeClient(t, 'normal', {
    beforeStart: signal => {
      entered++
      return waitForColdStart({ busy: () => true, signal, maxMs: 1000, pollMs: 20 })
    },
  })
  const first = client.ensureStarted()
  const second = client.ensureStarted()
  const settled = Promise.allSettled([first, second])
  await waitFor(() => entered === 1, 500, 'single gate')
  assert.deepEqual(pids(), [])
  await client.stop()
  assert.ok((await settled).every(r => r.status === 'rejected'))
  assert.deepEqual(pids(), [])
  assert.equal(client.startFlight, null)
})

it('a failed gate can retry without leaking a startup flight', TIMEOUT, async (t) => {
  let fail = true
  const { client } = fakeClient(t, 'normal', { beforeStart: async () => {
    if (fail) throw new Error('gate failed')
  } })
  await assert.rejects(client.ensureStarted(), /gate failed/)
  fail = false
  await client.ensureStarted()
  assert.ok(client.proc?.pid)
})

it('attributes ACP exit logs for shutdown, idle, capacity, stale recycle, and unexpected SIGTERM (#26408)', TIMEOUT, async (t) => {
  // 1. recycle('idle', true) -> reason=idle
  const r1 = fakeClient(t, 'ok')
  await r1.client.ensureStarted()
  await r1.client.recycle('idle', true)
  assert.ok(
    r1.logs.some((line) => /agy acp exited \(code=null, sig=SIGTERM, reason=idle\)/.test(line)),
    `expected idle reason in logs: ${JSON.stringify(r1.logs)}`,
  )

  // 2. recycle with explicit stale kill reason -> reason=stale:...
  await r1.client.ensureStarted()
  await r1.client.recycle('the Antigravity CLI binary was updated', false, 'stale:the Antigravity CLI binary was updated')
  assert.ok(
    r1.logs.some((line) => line.includes('agy acp exited (code=null, sig=SIGTERM, reason=stale:the Antigravity CLI binary was updated)')),
    `expected stale reason in logs: ${JSON.stringify(r1.logs)}`,
  )

  // 3. stop() default -> reason=shutdown
  await r1.client.ensureStarted()
  await r1.client.stop()
  assert.ok(
    r1.logs.some((line) => line.includes('agy acp exited (code=null, sig=SIGTERM, reason=shutdown)')),
    `expected shutdown reason in logs: ${JSON.stringify(r1.logs)}`,
  )

  // 4. stop(undefined, 'capacity') -> reason=capacity
  const r2 = fakeClient(t, 'ok')
  await r2.client.ensureStarted()
  await r2.client.stop(undefined, 'capacity')
  assert.ok(
    r2.logs.some((line) => line.includes('agy acp exited (code=null, sig=SIGTERM, reason=capacity)')),
    `expected capacity reason in logs: ${JSON.stringify(r2.logs)}`,
  )

  // 5. External SIGTERM without _kill -> reason=unexpected (while preserving _forget Error message format)
  const r3 = fakeClient(t, 'ok')
  await r3.client.ensureStarted()
  const child = r3.client.proc
  const exited = once(child, 'exit')
  child.kill('SIGTERM')
  await exited
  assert.ok(
    r3.logs.some((line) => line.includes('agy acp exited (code=null, sig=SIGTERM, reason=unexpected)')),
    `expected unexpected reason in logs: ${JSON.stringify(r3.logs)}`,
  )
})
