import assert from 'node:assert/strict'
import childProcess from 'node:child_process'
import { EventEmitter, once } from 'node:events'
import { chmodSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { syncBuiltinESMExports } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { Duplex, PassThrough } from 'node:stream'
import { test } from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { Peer } from '../../runtime-sdk/index.js'
import { until } from '../../runtime-sdk/testing/fake-node.js'
import { discoverModels, SIGNIN_TIMEOUT } from '../lib/models.js'
import { createAgyRuntime } from '../lib/runtime.js'

function fixture(t, mode = 'good') {
  const directory = mkdtempSync(join(tmpdir(), 'agy-discovery-'))
  t.after(() => rmSync(directory, { recursive: true, force: true }))
  const received = join(directory, 'received.json')
  const control = join(directory, 'mode')
  const started = join(directory, 'started')
  const calls = join(directory, 'calls')
  writeFileSync(control, mode)
  const fake = join(directory, 'models.mjs')
  writeFileSync(fake, `
    import { appendFileSync, readFileSync, writeFileSync, writeSync } from 'node:fs'
    const mode = readFileSync(process.env.DISCOVERY_TEST_CONTROL || ${JSON.stringify(control)}, 'utf8')
    appendFileSync(${JSON.stringify(calls)}, mode + '\\n')
    writeFileSync(${JSON.stringify(received)}, JSON.stringify({
      args: process.argv.slice(2),
      autoUpdate: process.env.AGY_CLI_DISABLE_AUTO_UPDATE,
      marker: process.env.DISCOVERY_TEST_MARKER,
    }))
    switch (mode) {
      case 'silent-exit':
        console.log('partial\\tDo not publish this model')
        process.exitCode = 17
        break
      case 'stderr':
        writeSync(2, 'discard this prefix\\n' + 'x'.repeat(800) + '\\n\\x1b[31mnetwork unavailable\\x1b[0m\\n' + (process.env.GEMINI_API_KEY || ''))
        process.exitCode = 18
        break
      case 'signal':
        process.kill(process.pid, 'SIGTERM')
        break
      case 'overflow':
        process.stderr.write('x'.repeat(1024 * 1024 + 1024))
        break
      case 'hang':
        process.on('SIGTERM', () => {})
        writeSync(2, 'waiting for sign-in service\\n')
        writeFileSync(${JSON.stringify(started)}, String(process.pid))
        setTimeout(() => { process.exitCode = 99 }, 4000)
        break
      case 'empty':
        console.log('No data available')
        break
      case 'recovered':
        console.log('recovered-high\\tRecovered Model')
        break
      default:
        console.log('Fetching available models...')
        console.log('gemini-4-neon-xhigh\\tGemini 4 Neon (XHigh)')
        console.log('gemini-4-neon-medium\\tGemini 4 Neon (Medium)')
        console.log('gemini-4-hydrogen-max\\tGemini 4 Hydrogen (Max)')
        console.log('gemini-4-hydrogen-xhigh\\tGemini 4 Hydrogen (XHigh)')
    }
  `)
  const bin = join(directory, 'agy')
  writeFileSync(bin, `#!/bin/sh\nexec '${process.execPath}' '${fake}' "$@"\n`)
  chmodSync(bin, 0o755)
  return {
    bin, directory, started, received: () => JSON.parse(readFileSync(received, 'utf8')),
    mode: (value) => writeFileSync(control, value),
    calls: () => existsSync(calls) ? readFileSync(calls, 'utf8').trim().split('\n') : [],
  }
}

for (const value of [undefined, '1', 'false']) {
  test(`discovery disables child updates without changing caller env (${value ?? 'unset'})`, async (t) => {
    const f = fixture(t)
    const env = { ...process.env, DISCOVERY_TEST_MARKER: 'inherited' }
    delete env.AGY_CLI_DISABLE_AUTO_UPDATE
    if (value !== undefined) env.AGY_CLI_DISABLE_AUTO_UPDATE = value
    const before = { ...env }
    Object.freeze(env)

    const models = await discoverModels(f.bin, { env })

    assert.deepEqual(f.received(), { args: ['models'], autoUpdate: 'true', marker: 'inherited' })
    assert.deepEqual(models, [
      { id: 'gemini-4-neon-xhigh', name: 'Gemini 4 Neon (XHigh)', default: false, efforts: ['medium', 'xhigh'], default_effort: 'xhigh' },
      { id: 'gemini-4-neon-medium', name: 'Gemini 4 Neon (Medium)', default: false, efforts: ['medium', 'xhigh'], default_effort: 'medium' },
      { id: 'gemini-4-hydrogen-max', name: 'Gemini 4 Hydrogen (Max)', default: false, efforts: ['xhigh', 'max'], default_effort: 'max' },
      { id: 'gemini-4-hydrogen-xhigh', name: 'Gemini 4 Hydrogen (XHigh)', default: false, efforts: ['xhigh', 'max'], default_effort: 'xhigh' },
    ])
    assert.deepEqual(env, before)
  })
}

test('discovery leaves process.env unchanged when no env is supplied', async (t) => {
  const f = fixture(t)
  const original = process.env.AGY_CLI_DISABLE_AUTO_UPDATE
  t.after(() => {
    if (original === undefined) delete process.env.AGY_CLI_DISABLE_AUTO_UPDATE
    else process.env.AGY_CLI_DISABLE_AUTO_UPDATE = original
  })
  process.env.AGY_CLI_DISABLE_AUTO_UPDATE = '1'
  const before = { ...process.env }

  await discoverModels(f.bin)

  assert.equal(f.received().autoUpdate, 'true')
  assert.deepEqual({ ...process.env }, before)
})

test('a silent failure reports its exit code even after writing partial stdout', async (t) => {
  const { bin } = fixture(t, 'silent-exit')
  await assert.rejects(discoverModels(bin), /agy models.*exit code 17/)
})

test('an exit failure includes a bounded, single-line stderr excerpt', async (t) => {
  const { bin } = fixture(t, 'stderr')
  const key = 'fixture-gemini-key'
  await assert.rejects(discoverModels(bin, { env: { ...process.env, GEMINI_API_KEY: key } }), (err) => {
    assert.match(err.message, /exit code 18.*stderr:.*network unavailable/)
    assert.doesNotMatch(err.message, /[\r\n\x1b]|discard this prefix|fixture-gemini-key/)
    assert.ok(err.message.length < 300, `diagnostic length: ${err.message.length}`)
    return true
  })
})

test('a process ended by a signal reports the signal', async (t) => {
  const { bin } = fixture(t, 'signal')
  await assert.rejects(discoverModels(bin), /agy models.*signal SIGTERM/)
})

test('exceeding the subprocess output limit is distinct from a sign-in timeout', async (t) => {
  const { bin } = fixture(t, 'overflow')
  await assert.rejects(discoverModels(bin), (err) => {
    assert.equal(err.code, 'ERR_CHILD_PROCESS_STDIO_MAXBUFFER')
    assert.match(err.message, /^agy models failed \(ERR_CHILD_PROCESS_STDIO_MAXBUFFER\)/)
    assert.ok(err.message.length < 300)
    return true
  })
})

test('a Windows-style killed child reports a sign-in timeout', async (t) => {
  const execFile = childProcess.execFile
  childProcess.execFile = (_bin, _args, _options, callback) => {
    callback(Object.assign(new Error('Command failed'), { killed: true, signal: null, code: 1 }))
  }
  syncBuiltinESMExports()
  t.after(() => {
    childProcess.execFile = execFile
    syncBuiltinESMExports()
  })
  const { discoverModels: discover } = await import('../lib/models.js?windows-timeout')
  await assert.rejects(discover('agy'), { code: SIGNIN_TIMEOUT })
})

async function waitForProbeExit(started) {
  const pid = Number(readFileSync(started, 'utf8'))
  await until('probe subprocess exits', () => {
    try {
      process.kill(pid, 0)
      return false
    } catch (err) {
      if (err.code !== 'ESRCH') throw err
      return true
    }
  }, 1000)
}

test('a deadline stops a CLI that ignores SIGTERM and retains stderr', async (t) => {
  const { bin, started } = fixture(t, 'hang')
  await assert.rejects(discoverModels(bin, { timeout: 1000 }), {
    code: SIGNIN_TIMEOUT,
    message: /did not answer within 1 s.*sign-in may have expired.*stderr: waiting for sign-in service/,
  })
  await waitForProbeExit(started)
})

test('caller cancellation is distinct from a sign-in timeout', async (t) => {
  const { bin, started } = fixture(t, 'hang')
  const controller = new AbortController()
  const aborted = assert.rejects(discoverModels(bin, { signal: controller.signal }), { name: 'AbortError' })
  await until('model subprocess started', () => existsSync(started))
  controller.abort()
  await aborted
  await waitForProbeExit(started)
})

function runtimeFixture(t, mode, options = {}) {
  const f = fixture(t, mode)
  const toRuntime = new PassThrough()
  const toNode = new PassThrough()
  const client = Duplex.from({ readable: toRuntime, writable: toNode })
  const server = Duplex.from({ readable: toNode, writable: toRuntime })
  const events = new EventEmitter()
  const hello = once(events, 'hello')
  let advertised = []
  const peer = new Peer(server, {
    onRequest(method) {
      assert.equal(method, 'runtime.hello')
      events.emit('hello')
      return { protocol: 1, hub: false }
    },
    onEvent(event, params) {
      if (event !== 'runtime.launchers') return
      advertised = params.launchers[0].models.map((model) => model.id)
      events.emit(`models:${advertised[0]}`)
    },
  })
  const failures = []
  const runtime = createAgyRuntime({
    home: f.directory, agyDir: f.directory, agyBin: f.bin, personadBin: '/missing', env: { HOME: f.directory },
    connect() {
      queueMicrotask(() => client.emit('connect'))
      return client
    },
    log(message) {
      if (!message.startsWith('agy model discovery error:')) return
      failures.push(message)
      events.emit('failure', message)
    },
    ...options,
  })
  t.after(async () => { await runtime.stop(); peer.close() })
  runtime.start()
  return {
    ...f, hello, failures, events, advertised: () => advertised,
    list: (params = {}) => peer.call('launchers.models', params),
  }
}

test('failed refreshes preserve the last good models and concurrent refreshes share a probe', { timeout: 5000 }, async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: 10_000 })
  const f = runtimeFixture(t, 'good', { catalogTtlMs: 100 })
  await f.hello
  const initial = await f.list()
  assert.equal(initial.models.length, 4)

  f.mode('silent-exit')
  t.mock.timers.tick(100)
  assert.deepEqual(await f.list(), initial, 'past the TTL the last good models answer at once')
  await until('the background refresh fails', () => f.failures.length === 1)
  assert.deepEqual(await f.list(), initial, 'a failed background refresh keeps the last good models')
  assert.deepEqual(f.calls(), ['good', 'silent-exit'])
  assert.deepEqual(f.advertised(), initial.models.map((model) => model.id))

  await Promise.all([
    assert.rejects(f.list({ refresh: true }), /exit code 17/),
    assert.rejects(f.list({ refresh: true }), /exit code 17/),
  ])
  assert.deepEqual(f.calls(), ['good', 'silent-exit', 'silent-exit'])
  assert.equal(f.failures.length, 1)

  f.mode('empty')
  await assert.rejects(f.list({ refresh: true }), /returned no models/)
  assert.deepEqual(await f.list(), initial)
  assert.equal(f.failures.length, 2)

  f.mode('recovered')
  const refreshed = await f.list({ refresh: true })
  assert.deepEqual(refreshed.models.map((model) => model.id), ['recovered-high'])
  assert.deepEqual(await f.list(), refreshed)
  f.mode('empty')
  await assert.rejects(f.list({ refresh: true }), /returned no models/)
  assert.equal(f.failures.length, 3, 'a successful probe resets log suppression')
})

test('automatic retries back off to a ceiling and resume their normal cadence after recovery', { timeout: 5000 }, async (t) => {
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: 10_000 })
  const f = runtimeFixture(t, 'silent-exit', { catalogEveryMs: 100, catalogMaxMs: 300 })
  await f.hello
  await assert.rejects(f.list(), /exit code 17/)

  f.mode('stderr')
  t.mock.timers.tick(199)
  await assert.rejects(f.list(), /exit code 17/)
  assert.deepEqual(f.calls(), ['silent-exit'])
  const secondFailure = once(f.events, 'failure')
  t.mock.timers.tick(1)
  assert.match((await secondFailure)[0], /exit code 18/)
  await setImmediate()

  f.mode('recovered')
  t.mock.timers.tick(299)
  await assert.rejects(f.list(), /exit code 18/)
  assert.deepEqual(f.calls(), ['silent-exit', 'stderr'])
  const recovered = once(f.events, 'models:recovered-high')
  t.mock.timers.tick(1)
  await recovered
  await setImmediate()
  assert.deepEqual(f.advertised(), ['recovered-high'])

  f.mode('good')
  t.mock.timers.tick(99)
  assert.deepEqual(f.calls(), ['silent-exit', 'stderr', 'recovered'])
  const good = once(f.events, 'models:gemini-4-neon-xhigh')
  t.mock.timers.tick(1)
  await good
  assert.deepEqual(f.calls(), ['silent-exit', 'stderr', 'recovered', 'good'])
})

test('an expired catalog answers at once while discovery refreshes it in the background (#35382)', { timeout: 5000 }, async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: 10_000 })
  const f = runtimeFixture(t, 'good', { catalogTtlMs: 100, modelsTimeoutMs: 2000 })
  await f.hello
  const initial = await f.list()

  f.mode('hang')
  t.mock.timers.tick(100)
  const begun = performance.now()
  assert.deepEqual(await f.list(), initial)
  assert.ok(performance.now() - begun < 1000, 'the first lookup past the TTL must not wait for agy models')
  await until('the background discovery started', () => existsSync(f.started))
  assert.deepEqual(await f.list(), initial, 'lookups while the refresh runs keep answering the last good models')
  assert.deepEqual(f.calls(), ['good', 'hang'])

  await until('the background discovery times out', () => f.failures.length === 1, 4000)
  assert.deepEqual(await f.list(), initial, 'a failed background refresh keeps the last good models')
  assert.deepEqual(f.calls(), ['good', 'hang'], 'the failure backs off instead of starting another discovery')
  await waitForProbeExit(f.started)
})

test('a failed channel probe serves its own last good catalog', { timeout: 5000 }, async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: 10_000 })
  const f = runtimeFixture(t, 'good', { catalogTtlMs: 100 })
  await f.hello
  const native = await f.list()
  const control = join(f.directory, 'channel-mode')
  const channel = { id: 'other', env: { DISCOVERY_TEST_CONTROL: control } }

  writeFileSync(control, 'silent-exit')
  await assert.rejects(f.list({ channel }), /exit code 17/)
  assert.deepEqual(await f.list(), native)

  writeFileSync(control, 'recovered')
  const channelGood = await f.list({ channel, refresh: true })
  assert.deepEqual(channelGood.models.map((model) => model.id), ['recovered-high'])
  t.mock.timers.tick(100)
  writeFileSync(control, 'silent-exit')
  assert.deepEqual(await f.list({ channel }), channelGood)
  assert.deepEqual(f.advertised(), native.models.map((model) => model.id))
})

test('cached native models still require an available proxy during discovery backoff', { timeout: 5000 }, async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: 10_000 })
  let available = true
  const nativeProxy = {
    check() {
      if (!available) throw new Error('The configured native AGY proxy is unavailable.')
    },
    command: (bin, args, env) => ({ bin, args, env }),
  }
  const f = runtimeFixture(t, 'good', { catalogTtlMs: 100, nativeProxy })
  await f.hello
  const initial = await f.list()

  f.mode('silent-exit')
  t.mock.timers.tick(100)
  assert.deepEqual(await f.list(), initial)
  await until('the background refresh fails', () => f.failures.length === 1)

  available = false
  await assert.rejects(f.list(), /configured native AGY proxy is unavailable/)
  available = true
  assert.deepEqual(await f.list(), initial)
  assert.deepEqual(f.calls(), ['good', 'silent-exit'])
})

test('a long Google sign-in stderr preserves sign-in detection across tail truncation', async (t) => {
  const directory = mkdtempSync(join(tmpdir(), 'agy-signin-stderr-'))
  t.after(() => rmSync(directory, { recursive: true, force: true }))
  const script = join(directory, 'models.mjs')
  const url = `https://accounts.google.com/o/oauth2/v2/auth?client_id=${'a'.repeat(160)}&continue=https://developers.google.com/gemini-code-assist/auth/auth_success_gemini&sarp=1&scc=1&flowName=GlifWebSignIn`
  writeFileSync(script, `process.stderr.write(${JSON.stringify(`Please sign in at ${url}\n`)}); process.exit(1)\n`)
  const bin = join(directory, 'agy')
  writeFileSync(bin, `#!/bin/sh\nexec '${process.execPath}' '${script}' "$@"\n`)
  chmodSync(bin, 0o755)

  await assert.rejects(discoverModels(bin), (err) => {
    assert.equal(err.authRequired, true)
    assert.match(err.message, /agy models failed \(exit code 1\): sign-in required; stderr: …/)
    assert.match(err.message, /flowName=GlifWebSignIn/)
    return true
  })
})

test('a long refresh-token expiry stderr preserves sign-in detection across tail truncation', async (t) => {
  const directory = mkdtempSync(join(tmpdir(), 'agy-signin-refresh-stderr-'))
  t.after(() => rmSync(directory, { recursive: true, force: true }))
  const script = join(directory, 'models.mjs')
  const detail = `invalid refresh token: ${'x'.repeat(220)}`
  writeFileSync(script, `process.stderr.write(${JSON.stringify(`${detail}\n`)}); process.exit(1)\n`)
  const bin = join(directory, 'agy')
  writeFileSync(bin, `#!/bin/sh\nexec '${process.execPath}' '${script}' "$@"\n`)
  chmodSync(bin, 0o755)

  await assert.rejects(discoverModels(bin), (err) => {
    assert.equal(err.authRequired, true)
    assert.match(err.message, /agy models failed \(exit code 1\): sign-in required; stderr: …/)
    return true
  })
})
