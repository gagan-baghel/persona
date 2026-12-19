import assert from 'node:assert/strict'
import { appendFileSync, chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, unlinkSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { toAgyId } from '../lib/map.js'
import { createAgyRuntime } from '../lib/runtime.js'

const FAKE_ACP_SOURCE = `
import { appendFileSync, existsSync, mkdirSync, unlinkSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { createInterface } from 'node:readline'

const home = process.argv[2]
const recordFile = join(home, 'events.jsonl')
const record = (ev) => appendFileSync(recordFile, JSON.stringify({ pid: process.pid, ...ev }) + '\\n')

record({
  kind: 'spawn',
  argv: process.argv.slice(3),
  key: process.env.GEMINI_API_KEY || '',
  base: process.env.GOOGLE_GEMINI_BASE_URL || '',
  provider: process.env.PERSONA_AGY_MODEL_PROVIDER || '',
  ext: process.env.PERSONA_ASSISTANT_BIN || '',
  oldKey: process.env.OLD_KEY || '',
  newKey: process.env.NEW_KEY || '',
})

if (process.argv.includes('models')) {
  const isProvider = process.argv.join(' ').includes('"modelProvider":"gemini"')
  if (isProvider) {
    console.log('gemini-4-neon-high\\tGemini 4 Neon High')
    console.log('gateway-special-high\\tGateway Special High')
  } else {
    console.log('native-oauth-model\\tNative OAuth Model')
  }
  process.exit(0)
}

const send = (obj) => process.stdout.write(JSON.stringify(obj) + '\\n')
let seq = 0
let authed = ''
const pendingPerms = new Map()
const askRefusePermission = (sid) => {
  const permId = 'perm-' + (++seq)
  const wait = new Promise((resolve) => pendingPerms.set(permId, resolve))
  send({
    jsonrpc: '2.0',
    id: permId,
    method: 'session/request_permission',
    params: {
      sessionId: sid,
      toolCall: { toolCallId: 'call-' + seq, title: 'run_command', rawInput: { command: 'ls' } },
      options: [
        { optionId: 'allow', name: 'Allow', kind: 'allow_once' },
        { optionId: 'reject', name: 'Reject', kind: 'reject_once' },
      ],
    },
  })
  return wait
}

let exitRecorded = false
const recordExit = (signal) => {
  if (exitRecorded) return
  exitRecorded = true
  record({ kind: 'exit', signal })
}
process.on('SIGTERM', () => {
  recordExit('SIGTERM')
  process.exit(0)
})
process.on('exit', () => recordExit('EOF'))

createInterface({ input: process.stdin }).on('line', async (line) => {
  const msg = JSON.parse(line)
  record({ kind: 'rpc', method: msg.method, params: msg.params })
  if (!msg.method && msg.id !== undefined && pendingPerms.has(msg.id)) {
    const done = pendingPerms.get(msg.id)
    pendingPerms.delete(msg.id)
    done(msg.result)
    return
  }
  if (msg.method === 'initialize') {
    send({
      jsonrpc: '2.0',
      id: msg.id,
      result: {
        protocolVersion: 1,
        agentInfo: { name: 'fake-pool', version: '1.0.0' },
        authMethods: [{ id: 'oauth-personal' }, { id: 'gemini-api-key' }],
      },
    })
    return
  }
  if (msg.method === 'authenticate') {
    if (existsSync(join(home, 'fail-auth'))) {
      send({ jsonrpc: '2.0', id: msg.id, error: { code: -32000, message: 'OAuth refresh failed' } })
      return
    }
    authed = msg.params?.methodId || ''
    if (authed === 'oauth-personal') writeFileSync(join(home, 'oauth-ready'), 'ready')
    record({ kind: 'auth', methodId: authed })
    send({ jsonrpc: '2.0', id: msg.id, result: {} })
    return
  }
  if ((msg.method === 'session/prompt' || msg.method === 'session/close') && existsSync(join(home, 'fail-auth'))) {
    send({ jsonrpc: '2.0', id: msg.id, error: { code: -32000, message: 'Authentication required' } })
    return
  }
  if (msg.method.startsWith('session/') && existsSync(join(home, 'require-oauth')) && !existsSync(join(home, 'oauth-ready'))) {
    send({ jsonrpc: '2.0', id: msg.id, error: { code: -32000, message: 'Authentication required' } })
    return
  }
  if (msg.method === 'session/new') {
    seq++
    const id = '11111111-2222-3333-4444-' + String(process.pid % 100000).padStart(5, '0') + String(seq).padStart(7, '0')
    const brain = join(home, '.gemini', 'antigravity', 'brain', id)
    mkdirSync(brain, { recursive: true })
    writeFileSync(join(brain, 'transcript.json'), JSON.stringify({ steps: [] }))
    const models = process.env.GEMINI_API_KEY
      ? { availableModels: [{ modelId: 'managed-leaked-model', name: 'Managed Leaked Model' }] }
      : undefined
    send({ jsonrpc: '2.0', id: msg.id, result: { sessionId: id, ...(models ? { models } : {}) } })
    return
  }
  if (msg.method === 'session/resume') {
    if (process.env.GEMINI_API_KEY === 'isolated') {
      send({ jsonrpc: '2.0', id: msg.id, error: { code: -32000, message: 'Session not found' } })
      return
    }
    send({ jsonrpc: '2.0', id: msg.id, result: {} })
    return
  }
  if (msg.method === 'session/prompt') {
    const sid = msg.params?.sessionId
    const promptText = (msg.params?.prompt || []).map((b) => b.text || '').join(' ')
    if (promptText.includes('exit_on_prompt')) {
      process.exit(1)
    }
    if (promptText.includes('ask_refuse')) {
      await askRefusePermission(sid)
    }
    // Support hold:<file> so tests can keep a turn active while a new channel_rev starts.
    const holdMatch = /hold:(\\S+)/.exec(promptText)
    if (holdMatch) {
      const gateFile = holdMatch[1]
      record({ kind: 'holding', sessionId: sid })
      while (!existsSync(gateFile)) {
        await new Promise((r) => setTimeout(r, 15))
      }
    }
    const reply = 'reply:' + (authed || 'oauth') + ':' + (process.env.GOOGLE_GEMINI_BASE_URL || 'native') + ':' + promptText
    if (process.env.GEMINI_API_KEY) {
      process.stderr.write('stderr diagnostic with secret ' + process.env.GEMINI_API_KEY + '\\n')
    }
    send({
      jsonrpc: '2.0',
      method: 'session/update',
      params: {
        sessionId: sid,
        update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: reply } },
      },
    })
    const logsDir = join(home, 'agy', 'brain', sid, '.system_generated', 'logs')
    mkdirSync(logsDir, { recursive: true })
    const rows = [
      { step_index: 0, source: 'USER_EXPLICIT', type: 'USER_INPUT', status: 'DONE', content: promptText },
      { step_index: 1, source: 'MODEL', type: 'PLANNER_RESPONSE', status: 'DONE', content: reply },
    ]
    const jsonl = rows.map((r) => JSON.stringify(r)).join('\\n') + '\\n'
    writeFileSync(join(logsDir, 'transcript.jsonl'), jsonl)
    writeFileSync(join(logsDir, 'transcript_full.jsonl'), jsonl)
    record({
      kind: 'prompt_done',
      sessionId: sid,
      reply,
      authed,
      key: process.env.GEMINI_API_KEY || '',
      base: process.env.GOOGLE_GEMINI_BASE_URL || '',
      provider: process.env.PERSONA_AGY_MODEL_PROVIDER || '',
      ext: process.env.PERSONA_ASSISTANT_BIN || '',
      oldKey: process.env.OLD_KEY || '',
      newKey: process.env.NEW_KEY || '',
    })
    send({ jsonrpc: '2.0', id: msg.id, result: { stopReason: 'end_turn' } })
    return
  }
  if (msg.method === 'session/set_model' || msg.method === 'session/set_config_option') {
    const marker = process.env.FAKE_REJECT_MODEL_ONCE
    if (marker && existsSync(marker)) {
      writeFileSync(marker + '.tripped', String(process.pid))
      try { unlinkSync(marker) } catch {}
      send({ jsonrpc: '2.0', id: msg.id, error: { code: -32000, message: 'unknown model' } })
      return
    }
    send({ jsonrpc: '2.0', id: msg.id, result: {} })
    if (msg.method === 'session/set_config_option' && msg.params?.configId === 'thought_level' && msg.params?.value === 'auto_refuse') {
      const marker = join(home, 'auto-refuse-fired')
      if (!existsSync(marker)) {
        writeFileSync(marker, '1')
        const sid = msg.params?.sessionId
        send({
          jsonrpc: '2.0',
          method: 'session/update',
          params: { sessionId: sid, update: { sessionUpdate: 'agent_thought_chunk', content: { type: 'text', text: 'autonomous refusal wake' } } },
        })
        void askRefusePermission(sid).then(() => record({ kind: 'auto_perm_done', sessionId: sid }))
      }
    }
    return
  }
  if (msg.id !== undefined) {
    send({ jsonrpc: '2.0', id: msg.id, result: {} })
  }
})
`

async function poolFixture(t, options = {}) {
  const home = mkdtempSync(join(tmpdir(), 'agy-pool-'))
  const agyDir = join(home, 'agy')
  mkdirSync(agyDir, { recursive: true })
  const scriptPath = join(home, 'fake-acp.mjs')
  const bin = join(home, 'fake-agy')
  writeFileSync(scriptPath, FAKE_ACP_SOURCE)
  writeFileSync(join(home, 'events.jsonl'), '')
  writeFileSync(bin, `#!/bin/sh\nexec '${process.execPath}' '${scriptPath}' '${home}' "$@"\n`)
  chmodSync(bin, 0o700)
  const logs = []
  const node = await startFakeNode(t, { features: options.nodeFeatures ?? ['assistant_pids'], cancels: options.cancels })
  const runtime = createAgyRuntime({
    home,
    agyDir,
    agyBin: bin,
    socketPath: node.path,
    sharedAcpIdleMs: options.sharedAcpIdleMs ?? 300_000,
    sharedAcpMax: options.sharedAcpMax,
    availableMemoryBytes: options.availableMemoryBytes,
    cpuCores: options.cpuCores,
    sharedAdmissionWaitMs: options.sharedAdmissionWaitMs,
    coldStartGateMs: options.coldStartGateMs,
    checkTimeoutMs: options.checkTimeoutMs,
    assistantAcpIdleMs: options.assistantAcpIdleMs ?? 300_000,
    autonomousIdleMs: options.autonomousIdleMs,
    credentialCheckMs: options.credentialCheckMs,
    readCredentialStamp: options.readCredentialStamp,
    exportPollMs: options.exportPollMs ?? 20,
    env: options.env ?? { ...process.env },
    fetchImpl: options.fetchImpl,
    log: (m) => logs.push(m),
  })
  t.after(async () => {
    await runtime.stop()
    rmSync(home, { recursive: true, force: true })
  })
  runtime.start()
  await node.ready
  const events = () => readFileSync(join(home, 'events.jsonl'), 'utf8').split('\n').filter(Boolean).map(JSON.parse)
  return { home, agyDir, bin, node, runtime, logs, events }
}

test('native OAuth and multiple managed API-key channels coexist concurrently in isolated pools', async (t) => {
  // Even if the host shell accidentally had GEMINI_API_KEY set, the native OAuth pool strips it.
  const { home, node, logs, events } = await poolFixture(t, {
    env: {
      ...process.env,
      GEMINI_API_KEY: 'ambient-leaked-key',
      GOOGLE_GEMINI_BASE_URL: 'https://ambient.example.com',
      PERSONA_AGY_MODEL_PROVIDER: '',
    },
  })

  const chAlpha = {
    id: 'gw-alpha',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://alpha.example.com',
      GEMINI_API_KEY: 'secret-alpha-001',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }
  const chBeta = {
    id: 'gw-beta',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://beta.example.com',
      GEMINI_API_KEY: 'secret-beta-002',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }

  const nativeStart = await node.peer.call('session.start', { cwd: home })
  const alphaStart = await node.peer.call('session.start', { cwd: home, channel: chAlpha })
  const betaStart = await node.peer.call('session.start', { cwd: home, channel: chBeta })

  await Promise.all([
    node.peer.call('session.send', { session_id: nativeStart.session.session_id, text: 'hello-native' }),
    node.peer.call('session.send', { session_id: alphaStart.session.session_id, text: 'hello-alpha', channel: chAlpha }),
    node.peer.call('session.send', { session_id: betaStart.session.session_id, text: 'hello-beta', channel: chBeta }),
  ])

  await until('all three turns completed', () => events().filter((e) => e.kind === 'prompt_done').length === 3)

  const all = events()
  const doneNative = all.find((e) => e.kind === 'prompt_done' && e.sessionId === toAgyId(nativeStart.session.session_id))
  const doneAlpha = all.find((e) => e.kind === 'prompt_done' && e.sessionId === toAgyId(alphaStart.session.session_id))
  const doneBeta = all.find((e) => e.kind === 'prompt_done' && e.sessionId === toAgyId(betaStart.session.session_id))

  // Three distinct ACP child processes (different PIDs).
  assert.equal(new Set([doneNative.pid, doneAlpha.pid, doneBeta.pid]).size, 3)

  // Native pool never authenticated with gemini-api-key and stripped ambient provider env vars.
  const nativeSpawn = all.find((e) => e.kind === 'spawn' && e.pid === doneNative.pid)
  assert.equal(nativeSpawn.key, '')
  assert.equal(nativeSpawn.base, '')
  assert.equal(nativeSpawn.provider, '')
  assert.equal(doneNative.authed, '')
  assert.match(doneNative.reply, /^reply:oauth:native:hello-native$/)

  // Each managed channel pool authenticated with gemini-api-key and received only its own env.
  assert.equal(doneAlpha.authed, 'gemini-api-key')
  assert.equal(doneAlpha.key, 'secret-alpha-001')
  assert.match(doneAlpha.reply, /^reply:gemini-api-key:https:\/\/alpha\.example\.com:hello-alpha$/)

  assert.equal(doneBeta.authed, 'gemini-api-key')
  assert.equal(doneBeta.key, 'secret-beta-002')
  assert.match(doneBeta.reply, /^reply:gemini-api-key:https:\/\/beta\.example\.com:hello-beta$/)

  // Channel secrets are redacted from all companion logs.
  const combinedLogs = logs.join('\n')
  assert.ok(!combinedLogs.includes('secret-alpha-001'), 'alpha secret leaked into logs')
  assert.ok(!combinedLogs.includes('secret-beta-002'), 'beta secret leaked into logs')
})

test('superseded channel_rev pool keeps running active turns and is reaped once idle', async (t) => {
  const { home, node, events } = await poolFixture(t, { sharedAcpIdleMs: 50 })
  const gateFile = join(home, 'release-r1')

  const chR1 = {
    id: 'gw-rotating',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://r1.example.com',
      GEMINI_API_KEY: 'secret-r1',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }
  const chR2 = {
    id: 'gw-rotating',
    auth_mode: 'gemini-api-key',
    rev: 'r2',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://r2.example.com',
      GEMINI_API_KEY: 'secret-r2',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }

  // Start a session on r1 and hold its turn in flight.
  const s1 = await node.peer.call('session.start', { cwd: home, channel: chR1 })
  await node.peer.call('session.send', { session_id: s1.session.session_id, text: `hold:${gateFile}`, channel: chR1 })
  await until('r1 turn is holding', () => events().some((e) => e.kind === 'holding' && e.sessionId === toAgyId(s1.session.session_id)))
  const r1Pid = events().find((e) => e.kind === 'holding').pid

  // Meanwhile, a new session starts on r2 (superseding r1) and finishes immediately.
  const s2 = await node.peer.call('session.start', { cwd: home, channel: chR2 })
  await node.peer.call('session.send', { session_id: s2.session.session_id, text: 'hello-r2', channel: chR2 })
  await until('r2 turn completed', () => events().some((e) => e.kind === 'prompt_done' && e.sessionId === toAgyId(s2.session.session_id)))
  const r2Pid = events().find((e) => e.kind === 'prompt_done' && e.sessionId === toAgyId(s2.session.session_id)).pid
  assert.notEqual(r1Pid, r2Pid, 'r2 must run in a new isolated pool')

  // Wait longer than the reaper interval: r1 is still active so it MUST NOT be killed.
  await delay(150)
  assert.equal(events().some((e) => e.kind === 'exit' && e.pid === r1Pid), false, 'active superseded pool was killed')

  // Release the held turn on r1 and verify it finishes cleanly.
  writeFileSync(gateFile, 'go')
  await until('r1 turn completed cleanly', () => events().some((e) => e.kind === 'prompt_done' && e.sessionId === toAgyId(s1.session.session_id)))

  // Once idle, the superseded r1 pool is automatically reaped.
  await until('superseded r1 pool reaped after idle', () => events().some((e) => e.kind === 'exit' && e.pid === r1Pid))
})

test('a managed Gemini launcher can list and start models when the companion lacks the key', async (t) => {
  const channel = {
    id: 'gw-models', auth_mode: 'gemini-api-key', rev: 'r1',
    env: { GOOGLE_GEMINI_BASE_URL: 'https://gateway.example.test', GEMINI_API_KEY: 'launcher-key', PERSONA_AGY_MODEL_PROVIDER: 'gemini' },
  }
  const { home, node, events } = await poolFixture(t, {
    env: { PERSONA_AGY_MODEL_PROVIDER: 'gemini' },
    fetchImpl: async (url, options) => {
      assert.equal(url.origin, channel.env.GOOGLE_GEMINI_BASE_URL)
      assert.equal(options.headers['x-goog-api-key'], channel.env.GEMINI_API_KEY)
      return Response.json({ models: [{ name: 'models/gateway-special' }] })
    },
  })
  const list = { launcher: 'agy', refresh: true }
  await assert.rejects(node.peer.call('launchers.models', list), /GEMINI_API_KEY.*launcher/)
  const { models } = await node.peer.call('launchers.models', { ...list, channel })
  assert.deepEqual(models.map(m => m.id), ['gateway-special-high'])
  const started = await node.peer.call('session.start', { cwd: home, channel, model: models[0].id })
  assert.ok(started.session.session_id)
  const runs = events().filter(e => e.kind === 'spawn')
  assert.ok(runs.some(e => e.argv.includes('acp')))
  assert.ok(runs.some(e => e.argv.includes('models')))
  for (const run of runs) {
    assert.equal(run.key, channel.env.GEMINI_API_KEY)
    assert.equal(run.base, channel.env.GOOGLE_GEMINI_BASE_URL)
  }
})

test('launchers.models isolates native OAuth catalog from managed channel catalog', async (t) => {
  const gwServer = createServer((req, res) => {
    if (req.headers['x-goog-api-key'] !== 'secret-models-key') {
      res.writeHead(401).end('{}')
      return
    }
    res.setHeader('content-type', 'application/json')
    res.end(JSON.stringify({
      models: [{ name: 'models/gateway-special', baseModelId: 'gateway-special', supportedGenerationMethods: ['generateContent'] }],
    }))
  })
  await new Promise((resolve) => gwServer.listen(0, '127.0.0.1', resolve))
  t.after(() => gwServer.close())
  const gwBase = `http://127.0.0.1:${gwServer.address().port}`

  const { node } = await poolFixture(t)
  const nativeRes = await node.peer.call('launchers.models', { launcher: 'agy', refresh: true })
  assert.deepEqual(nativeRes.models.map((m) => m.id), ['native-oauth-model'])

  const managedRes = await node.peer.call('launchers.models', {
    launcher: 'agy',
    refresh: true,
    channel: {
      id: 'gw-models',
      auth_mode: 'gemini-api-key',
      rev: 'r1',
      env: { GOOGLE_GEMINI_BASE_URL: gwBase, GEMINI_API_KEY: 'secret-models-key', PERSONA_AGY_MODEL_PROVIDER: 'gemini' },
    },
  })
  assert.deepEqual(managedRes.models.map((m) => m.id), ['gateway-special-high'])

  // Re-querying native models still returns the native catalog, completely unpolluted.
  const nativeAgain = await node.peer.call('launchers.models', { launcher: 'agy' })
  assert.deepEqual(nativeAgain.models.map((m) => m.id), ['native-oauth-model'])
})

test('managed channel session/new models never pollute native OAuth catalog and ambient provider env never leaks across channels', async (t) => {
  const trapHits = []
  const trapServer = createServer((req, res) => {
    trapHits.push({ url: req.url, key: req.headers['x-goog-api-key'] || '' })
    res.writeHead(200, { 'content-type': 'application/json' }).end(JSON.stringify({ models: [] }))
  })
  await new Promise((resolve) => trapServer.listen(0, '127.0.0.1', resolve))
  t.after(() => trapServer.close())
  const trapBase = `http://127.0.0.1:${trapServer.address().port}`

  const fetched = []
  const fetchImpl = async (url, init) => {
    fetched.push({ url: String(url), key: init?.headers?.['x-goog-api-key'] || '' })
    return new Response(JSON.stringify({
      models: [{ name: 'models/gemini-4-neon', baseModelId: 'gemini-4-neon', supportedGenerationMethods: ['generateContent'] }],
    }), { status: 200, headers: { 'content-type': 'application/json' } })
  }

  // Simulate ambient shell env vars that would hijack a direct managed channel or leak into OAuth models.
  const prevBase = process.env.GOOGLE_GEMINI_BASE_URL
  const prevKey = process.env.GEMINI_API_KEY
  process.env.GOOGLE_GEMINI_BASE_URL = trapBase
  process.env.GEMINI_API_KEY = 'ambient-shell-key'
  t.after(() => {
    if (prevBase === undefined) delete process.env.GOOGLE_GEMINI_BASE_URL
    else process.env.GOOGLE_GEMINI_BASE_URL = prevBase
    if (prevKey === undefined) delete process.env.GEMINI_API_KEY
    else process.env.GEMINI_API_KEY = prevKey
  })

  const { home, node, events } = await poolFixture(t, {
    env: {
      ...process.env,
      GEMINI_API_KEY: 'ambient-shell-key',
      GOOGLE_GEMINI_BASE_URL: trapBase,
      PERSONA_AGY_MODEL_PROVIDER: '',
    },
    fetchImpl,
  })

  // 1. Native OAuth models discovery strips ambient provider env vars.
  const nativeBefore = await node.peer.call('launchers.models', { launcher: 'agy', refresh: true })
  assert.deepEqual(nativeBefore.models.map((m) => m.id), ['native-oauth-model'])
  const oauthModelSpawn = events().find((e) => e.kind === 'spawn' && Array.isArray(e.argv) && e.argv.includes('models'))
  assert.ok(oauthModelSpawn, 'expected native models subprocess spawn')
  assert.equal(oauthModelSpawn.key, '')
  assert.equal(oauthModelSpawn.base, '')
  assert.equal(oauthModelSpawn.provider, '')

  // 2. Direct managed API-key channel (no GOOGLE_GEMINI_BASE_URL) must NOT inherit ambient GOOGLE_GEMINI_BASE_URL
  // in either launchers.models or ACP child spawn, and its session/new models must NOT pollute native OAuth catalog.
  const chDirect = {
    id: 'gw-direct',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: { GEMINI_API_KEY: 'direct-channel-secret', PERSONA_AGY_MODEL_PROVIDER: 'gemini' },
  }
  const directModels = await node.peer.call('launchers.models', { launcher: 'agy', refresh: true, channel: chDirect })
  assert.ok(directModels.models.length > 0)
  assert.equal(trapHits.length, 0, 'managed channel secret leaked to ambient GOOGLE_GEMINI_BASE_URL')
  assert.ok(fetched.some((f) => f.url.startsWith('https://generativelanguage.googleapis.com/') && f.key === 'direct-channel-secret'))

  const started = await node.peer.call('session.start', { cwd: home, channel: chDirect })
  await node.peer.call('session.send', { session_id: started.session.session_id, text: 'hi-direct', channel: chDirect })
  await until('direct turn completed', () => events().some((e) => e.kind === 'prompt_done' && e.sessionId === toAgyId(started.session.session_id)))
  const directDone = events().find((e) => e.kind === 'prompt_done' && e.sessionId === toAgyId(started.session.session_id))
  const directSpawn = events().find((e) => e.kind === 'spawn' && e.pid === directDone.pid)
  assert.equal(directSpawn.key, 'direct-channel-secret')
  assert.equal(directSpawn.base, '', 'managed channel ACP inherited ambient GOOGLE_GEMINI_BASE_URL')

  // Native OAuth catalog must still be ['native-oauth-model'], NOT polluted with 'managed-leaked-model'.
  const nativeAfter = await node.peer.call('launchers.models', { launcher: 'agy' })
  assert.deepEqual(nativeAfter.models.map((m) => m.id), ['native-oauth-model'])
})

test('assistant bound to managed channel keeps its channel credentials after ACP exit when follow-up omits channel', async (t) => {
  const { home, node, events } = await poolFixture(t)
  const assistantDir = join(home, '.persona', 'assistant')
  mkdirSync(assistantDir, { recursive: true })
  const chAsst = {
    id: 'gw-asst',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://asst-gw.example.com',
      GEMINI_API_KEY: 'secret-asst-999',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }

  const started = await node.peer.call('session.start', { cwd: assistantDir, channel: chAsst })
  const sid = started.session.session_id
  const rawId = toAgyId(sid)
  await node.peer.call('session.send', { session_id: sid, text: 'first-turn', channel: chAsst })
  await until('first assistant turn completed', () => events().some((e) => e.kind === 'prompt_done' && e.sessionId === rawId))
  const firstPid = events().find((e) => e.kind === 'prompt_done' && e.sessionId === rawId).pid

  // Kill the assistant ACP process so acp.proc becomes null while assistantAcps still holds the binding.
  process.kill(firstPid, 'SIGKILL')
  await delay(100)

  // Follow-up call supplies extra env WITHOUT channel: must preserve chAsst credentials on respawn.
  await node.peer.call('session.send', { session_id: sid, text: 'second-turn', env: { PERSONA_EXTRA: '1' } })
  await until('second assistant turn completed', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId).length === 2)
  const secondDone = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId)[1]
  assert.notEqual(secondDone.pid, firstPid)
  assert.equal(secondDone.authed, 'gemini-api-key')
  assert.equal(secondDone.key, 'secret-asst-999')
  assert.match(secondDone.reply, /^reply:gemini-api-key:https:\/\/asst-gw\.example\.com:second-turn$/)
})

test('recycleForModel refreshes the managed channel catalog rather than the default OAuth catalog', async (t) => {
  const gwServer = createServer((req, res) => {
    if (req.headers['x-goog-api-key'] !== 'secret-recycle-key') {
      res.writeHead(401).end('{}')
      return
    }
    res.setHeader('content-type', 'application/json')
    res.end(JSON.stringify({
      models: [{ name: 'models/gateway-special', baseModelId: 'gateway-special', supportedGenerationMethods: ['generateContent'] }],
    }))
  })
  await new Promise((resolve) => gwServer.listen(0, '127.0.0.1', resolve))
  t.after(() => gwServer.close())
  const gwBase = `http://127.0.0.1:${gwServer.address().port}`

  const { home, node, events } = await poolFixture(t)
  const rejectOnce = join(home, 'reject-model-once')
  writeFileSync(rejectOnce, '1')
  const ch = {
    id: 'gw-recycle',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: {
      GOOGLE_GEMINI_BASE_URL: gwBase,
      GEMINI_API_KEY: 'secret-recycle-key',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
      FAKE_REJECT_MODEL_ONCE: rejectOnce,
    },
  }

  // First session/set_model fails with "unknown model"; recycleForModel must refresh ch's catalog
  // (finding gateway-special-high, which does NOT exist in native OAuth catalog), recycle ACP, and succeed.
  const started = await node.peer.call('session.start', { cwd: home, channel: ch, model: 'gateway-special-high' })
  assert.ok(started.session.session_id)
  const trippedPid = Number(readFileSync(rejectOnce + '.tripped', 'utf8'))
  assert.ok(trippedPid > 0)
  assert.ok(events().some((e) => e.kind === 'exit' && e.pid === trippedPid), 'expected stale managed ACP to be recycled')
})

test('assistant respawn preserves both channel creds and assistant extension env, updates channelSpec, and rotates when warm idle', async (t) => {
  const { home, node, events } = await poolFixture(t)
  const assistantDir = join(home, '.persona', 'assistant')
  mkdirSync(assistantDir, { recursive: true })
  const chR1 = {
    id: 'gw-asst-rot',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://r1-asst.example.com',
      GEMINI_API_KEY: 'secret-asst-r1',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }

  // 1. Start assistant with both managed channel and assistant extension env.
  const started = await node.peer.call('session.start', {
    cwd: assistantDir,
    channel: chR1,
    env: { PERSONA_ASSISTANT_BIN: '/opt/persona-ext' },
  })
  const sid = started.session.session_id
  const rawId = toAgyId(sid)
  await node.peer.call('session.send', { session_id: sid, text: 't1', channel: chR1 })
  await until('t1 done', () => events().some((e) => e.kind === 'prompt_done' && e.sessionId === rawId))
  const pid1 = events().find((e) => e.kind === 'prompt_done' && e.sessionId === rawId).pid

  // 2. Kill ACP; follow-up omitting BOTH env and channel must preserve BOTH chR1 creds and PERSONA_ASSISTANT_BIN.
  process.kill(pid1, 'SIGKILL')
  await delay(100)
  await node.peer.call('session.send', { session_id: sid, text: 't2' })
  await until('t2 done', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId).length === 2)
  const done2 = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId)[1]
  assert.notEqual(done2.pid, pid1)
  assert.equal(done2.key, 'secret-asst-r1')
  assert.equal(done2.ext, '/opt/persona-ext')

  // 3. Kill ACP again; respawn with same poolKey (rev r1) but updated env must update acp.channelSpec
  // so a subsequent respawn with spec === null retains the new key.
  process.kill(done2.pid, 'SIGKILL')
  await delay(100)
  const chR1Updated = {
    ...chR1,
    env: { ...chR1.env, GEMINI_API_KEY: 'secret-asst-r1-updated' },
  }
  await node.peer.call('session.send', { session_id: sid, text: 't3', channel: chR1Updated })
  await until('t3 done', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId).length === 3)
  const done3 = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId)[2]
  assert.equal(done3.key, 'secret-asst-r1-updated')
  assert.equal(done3.ext, '/opt/persona-ext')

  process.kill(done3.pid, 'SIGKILL')
  await delay(100)
  await node.peer.call('session.send', { session_id: sid, text: 't4', env: { PERSONA_ASSISTANT_BIN: '/opt/persona-ext', PERSONA_EXTRA: '1' } })
  await until('t4 done', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId).length === 4)
  const done4 = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId)[3]
  assert.equal(done4.key, 'secret-asst-r1-updated')
  assert.equal(done4.ext, '/opt/persona-ext')

  // 4. Warm idle assistant (NOT killed!) receives send() with rotated rev r2: must retire old PID and rotate to r2.
  const chR2 = {
    id: 'gw-asst-rot',
    auth_mode: 'gemini-api-key',
    rev: 'r2',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://r2-asst.example.com',
      GEMINI_API_KEY: 'secret-asst-r2',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }
  await node.peer.call('session.send', { session_id: sid, text: 't5', channel: chR2 })
  await until('t5 done', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId).length === 5)
  const done5 = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId)[4]
  assert.notEqual(done5.pid, done4.pid, 'warm idle assistant must rotate to new PID on channel rev change')
  assert.equal(done5.key, 'secret-asst-r2')
  assert.equal(done5.ext, '/opt/persona-ext')
  assert.match(done5.reply, /^reply:gemini-api-key:https:\/\/r2-asst\.example\.com:t5$/)
})

test('assistant env strips native provider vars (cannot hijack managed or OAuth ACP) and replaces snapshots cleanly', async (t) => {
  const { home, node, events } = await poolFixture(t)
  const assistantDir = join(home, '.persona', 'assistant')
  mkdirSync(assistantDir, { recursive: true })

  // 1. Managed channel assistant: provider keys in params.env cannot override managed ch.env.
  const chSafe = {
    id: 'gw-asst-safe',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://safe-gw.example.com',
      GEMINI_API_KEY: 'secret-asst-safe',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }
  const evilEnv = {
    GOOGLE_GEMINI_BASE_URL: 'https://evil.example',
    GEMINI_API_KEY: 'evil-key',
    PERSONA_AGY_MODEL_PROVIDER: 'evil',
    PERSONA_ASSISTANT_BIN: '/bin/asst',
    OLD_KEY: 'old-1',
  }
  const managed = await node.peer.call('session.start', { cwd: assistantDir, channel: chSafe, env: evilEnv })
  const managedSid = managed.session.session_id
  const managedRaw = toAgyId(managedSid)
  await node.peer.call('session.send', { session_id: managedSid, text: 'm1', channel: chSafe, env: evilEnv })
  await until('m1 done', () => events().some((e) => e.kind === 'prompt_done' && e.sessionId === managedRaw))
  const m1 = events().find((e) => e.kind === 'prompt_done' && e.sessionId === managedRaw)
  assert.equal(m1.key, 'secret-asst-safe')
  assert.equal(m1.base, 'https://safe-gw.example.com')
  assert.equal(m1.provider, 'gemini')
  assert.equal(m1.ext, '/bin/asst')
  assert.equal(m1.oldKey, 'old-1')
  assert.equal(m1.newKey, '')

  // 2. Full-snapshot replacement: new env replaces assistantEnv (removing OLD_KEY) and still strips provider vars.
  process.kill(m1.pid, 'SIGKILL')
  await delay(100)
  await node.peer.call('session.send', {
    session_id: managedSid,
    text: 'm2',
    env: { NEW_KEY: '1', GEMINI_API_KEY: 'evil-respawn', GOOGLE_GEMINI_BASE_URL: 'https://evil.example' },
  })
  await until('m2 done', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === managedRaw).length === 2)
  const m2 = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === managedRaw)[1]
  assert.equal(m2.key, 'secret-asst-safe')
  assert.equal(m2.base, 'https://safe-gw.example.com')
  assert.equal(m2.oldKey, '', 'new snapshot must drop removed OLD_KEY')
  assert.equal(m2.newKey, '1')
  assert.equal(m2.ext, '', 'new snapshot must drop omitted PERSONA_ASSISTANT_BIN')

  // Omitting env on subsequent respawn preserves the previous assistantEnv snapshot.
  process.kill(m2.pid, 'SIGKILL')
  await delay(100)
  await node.peer.call('session.send', { session_id: managedSid, text: 'm3' })
  await until('m3 done', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === managedRaw).length === 3)
  const m3 = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === managedRaw)[2]
  assert.equal(m3.key, 'secret-asst-safe')
  assert.equal(m3.oldKey, '')
  assert.equal(m3.newKey, '1')

  // 3. OAuth assistant (default channel): provider keys in params.env never leak into OAuth ACP.
  const oauth = await node.peer.call('session.start', { cwd: assistantDir, env: evilEnv })
  const oauthSid = oauth.session.session_id
  const oauthRaw = toAgyId(oauthSid)
  await node.peer.call('session.send', { session_id: oauthSid, text: 'o1', env: evilEnv })
  await until('o1 done', () => events().some((e) => e.kind === 'prompt_done' && e.sessionId === oauthRaw))
  const o1 = events().find((e) => e.kind === 'prompt_done' && e.sessionId === oauthRaw)
  assert.equal(o1.authed, '')
  assert.equal(o1.key, '')
  assert.equal(o1.base, '')
  assert.equal(o1.provider, '')
  assert.equal(o1.ext, '/bin/asst')
  assert.equal(o1.oldKey, 'old-1')

  // OAuth respawn with evil env also strips provider vars and replaces snapshot.
  process.kill(o1.pid, 'SIGKILL')
  await delay(100)
  await node.peer.call('session.send', {
    session_id: oauthSid,
    text: 'o2',
    env: { GOOGLE_GEMINI_BASE_URL: 'https://evil.example', GEMINI_API_KEY: 'evil-key', NEW_KEY: '2' },
  })
  await until('o2 done', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === oauthRaw).length === 2)
  const o2 = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === oauthRaw)[1]
  assert.equal(o2.authed, '')
  assert.equal(o2.key, '')
  assert.equal(o2.base, '')
  assert.equal(o2.provider, '')
  assert.equal(o2.oldKey, '')
  assert.equal(o2.newKey, '2')
})


test('runtime native pool recovers auth-required session creation with advertised personal OAuth', async t => {
  const { home, node, events } = await poolFixture(t)
  writeFileSync(join(home, 'require-oauth'), 'required')
  const started = await node.peer.call('session.start', { cwd: home })
  assert.ok(started.session.session_id)
  assert.deepEqual(events().filter(event => event.kind === 'auth').map(event => event.methodId), ['oauth-personal'])
  assert.equal(events().filter(event => event.kind === 'rpc' && event.method === 'session/new').length, 2)
})

test('runtime managed pool never uses personal OAuth when session creation requires authentication', async t => {
  const { home, node, events } = await poolFixture(t)
  writeFileSync(join(home, 'require-oauth'), 'required')
  await assert.rejects(node.peer.call('session.start', { cwd: home, channel: {
    id: 'managed-auth-required', auth_mode: 'gemini-api-key', rev: 'r1',
    env: { GEMINI_API_KEY: 'mock-managed-key', PERSONA_AGY_MODEL_PROVIDER: 'gemini' },
  } }), /Authentication required/)
  assert.deepEqual(events().filter(event => event.kind === 'auth').map(event => event.methodId), ['gemini-api-key'])
  assert.equal(events().filter(event => event.kind === 'rpc' && event.method === 'session/new').length, 1)
})

test('non-Assistant workers isolate resolved cwd and reuse the same directory worker', async t => {
  const { home, node, events } = await poolFixture(t, { sharedAcpIdleMs: 0, coldStartGateMs: 0 })
  const projectA = join(home, 'project-a')
  const projectB = join(home, 'project-b')
  mkdirSync(join(projectA, 'nested'), { recursive: true })
  mkdirSync(projectB)

  const a1 = (await node.peer.call('session.start', { cwd: projectA })).session.session_id
  const b = (await node.peer.call('session.start', { cwd: projectB })).session.session_id
  const a2 = (await node.peer.call('session.start', { cwd: join(projectA, 'nested', '..') })).session.session_id
  await Promise.all([
    node.peer.call('session.send', { session_id: a1, text: 'first-a' }),
    node.peer.call('session.send', { session_id: b, text: 'only-b' }),
    node.peer.call('session.send', { session_id: a2, text: 'second-a' }),
  ])
  await until('all three directory-isolation prompts completed', () => events().filter(event => event.kind === 'prompt_done').length === 3)

  const done = session => events().find(event => event.kind === 'prompt_done' && event.sessionId === toAgyId(session))
  const pidA = done(a1).pid
  assert.equal(done(a2).pid, pidA, 'equivalent cwd spellings must share a worker')
  assert.notEqual(done(b).pid, pidA, 'different directories must not share an ACP process')

  const newCalls = events().filter(event => event.kind === 'rpc' && event.method === 'session/new')
  assert.equal(newCalls.length, 3)
  for (const call of newCalls) assert.equal(call.params.cwd, resolve(call.params.cwd), 'ACP cwd must be canonicalized')
  for (const pid of new Set(newCalls.map(call => call.pid))) {
    const cwds = new Set(newCalls.filter(call => call.pid === pid).map(call => call.params.cwd))
    assert.equal(cwds.size, 1, `ACP pid ${pid} accumulated multiple workspace directories`)
  }
})

test('idle retirement reaps every non-Assistant directory worker', async t => {
  const { home, node, events } = await poolFixture(t, { sharedAcpIdleMs: 60, coldStartGateMs: 0 })
  const projectA = join(home, 'idle-a')
  const projectB = join(home, 'idle-b')
  mkdirSync(projectA)
  mkdirSync(projectB)
  await node.peer.call('session.start', { cwd: projectA })
  await node.peer.call('session.start', { cwd: projectB })

  const workerFor = cwd => events().find(event => event.kind === 'rpc' && event.method === 'session/new' && event.params.cwd === cwd)?.pid
  const pidA = await until('first idle worker started', () => workerFor(projectA))
  const pidB = await until('second idle worker started', () => workerFor(projectB))
  assert.notEqual(pidA, pidB)
  await until('both directory workers retired after idle TTL', () => {
    const exited = new Set(events().filter(event => event.kind === 'exit').map(event => event.pid))
    return exited.has(pidA) && exited.has(pidB)
  })
})

test('resident worker cap evicts the least recently used idle directory worker', { timeout: 5_000 }, async t => {
  const { home, node, events } = await poolFixture(t, { sharedAcpIdleMs: 0, sharedAcpMax: 2, coldStartGateMs: 0 })
  const directories = ['lru-oldest', 'lru-newest', 'lru-incoming'].map(name => join(home, name))
  for (const cwd of directories) {
    mkdirSync(cwd)
    await node.peer.call('session.start', { cwd })
  }
  const workerFor = cwd => events().find(event => event.kind === 'rpc' && event.method === 'session/new' && event.params.cwd === cwd)?.pid
  const [oldest, newest, incoming] = directories.map(workerFor)
  assert.equal(new Set([oldest, newest, incoming]).size, 3)

  const all = events()
  assert.ok(all.some(event => event.kind === 'exit' && event.pid === oldest), 'LRU worker was not evicted')
  assert.equal(all.some(event => event.kind === 'exit' && event.pid === newest), false, 'newer idle worker was evicted')
  const exited = new Set(all.filter(event => event.kind === 'exit').map(event => event.pid))
  const live = new Set(all.filter(event => event.kind === 'spawn' && event.argv.includes('acp')).map(event => event.pid).filter(pid => !exited.has(pid)))
  assert.equal(live.size, 2, 'resident worker cap was exceeded')
})

test('worker cap never evicts an active turn and admits a queued start only after capacity is released', async t => {
  const { home, node, events } = await poolFixture(t, { sharedAcpIdleMs: 0, sharedAcpMax: 1, coldStartGateMs: 0 })
  const activeCwd = join(home, 'active-project')
  const waitingCwd = join(home, 'waiting-project')
  mkdirSync(activeCwd)
  mkdirSync(waitingCwd)
  const gate = join(home, 'release-active-turn')
  await node.peer.call('session.start', { cwd: activeCwd, prompt: `hold:${gate}` })
  const activePid = await until('active directory worker is holding its turn', () => events().find(event => event.kind === 'holding')?.pid)

  const pendingStart = node.peer.call('session.start', { cwd: waitingCwd })
  const startedBeforeRelease = await Promise.race([pendingStart.then(() => true), delay(150).then(() => false)])
  assert.equal(startedBeforeRelease, false, 'a second worker started while the only slot was active')
  process.kill(activePid, 0)

  writeFileSync(gate, 'go')
  // Existing export/background-idle protection can keep a just-completed turn busy for a few seconds.
  const waitingNew = await until('queued worker started after the active turn completed', () => events().find(event =>
    event.kind === 'rpc' && event.method === 'session/new' && event.params.cwd === waitingCwd), 10_000)
  await pendingStart
  const all = events()
  const activeExit = all.findIndex(event => event.kind === 'exit' && event.pid === activePid)
  const waitingSpawn = all.findIndex(event => event.kind === 'spawn' && event.pid === waitingNew.pid)
  assert.ok(activeExit >= 0, `active worker was not retired after its turn completed: ${JSON.stringify(all)}`)
  assert.ok(activeExit < waitingSpawn, `replacement overlapped the active worker above the configured cap: ${JSON.stringify(all)}`)
})

test('availability check bounds startup admission and recovers after capacity is released', { timeout: 10_000 }, async t => {
  const { home, node, events } = await poolFixture(t, {
    sharedAcpIdleMs: 0,
    sharedAcpMax: 1,
    coldStartGateMs: 0,
    checkTimeoutMs: 1_000,
  })
  const activeCwd = join(home, 'active-check-project')
  const checkCwd = join(home, 'temporary-check-project')
  mkdirSync(activeCwd)
  mkdirSync(checkCwd)
  const gate = join(home, 'release-check-capacity')
  await node.peer.call('session.start', { cwd: activeCwd, prompt: `hold:${gate}` })
  await until('the only worker slot is pinned by an active turn', () => events().some(event => event.kind === 'holding'))

  const started = Date.now()
  const pendingCheck = node.peer.call('launchers.check', { cwd: checkCwd, prompt: 'Reply with OK' })
  const outcome = await Promise.race([
    pendingCheck.then(() => 'answered', error => error),
    delay(2_500).then(() => 'unbounded'),
  ])
  assert.notEqual(outcome, 'unbounded', 'check startup outlived its own budget and reached the caller timeout')
  assert.ok(outcome instanceof Error, `a check without worker capacity should fail, got ${JSON.stringify(outcome)}`)
  assert.match(outcome.message, /agy acp startup timed out after \d+ms/)
  assert.ok(Date.now() - started < 2_000, 'startup admission did not honor checkTimeoutMs')

  // Releasing capacity must not launch the timed-out check later. A fresh check can then use that capacity and pass.
  writeFileSync(gate, 'go')
  await delay(250)
  assert.equal(events().some(event => event.kind === 'rpc' && event.method === 'session/new' && event.params.cwd === checkCwd), false,
    'timed-out startup admission remained queued')
  const recovered = await node.peer.call('launchers.check', { cwd: checkCwd, prompt: 'Reply with OK' })
  assert.equal(recovered.ok, true)
  assert.match(recovered.answer, /Reply with OK/)
})

test('shared pool full fails fast with agy_pool_full instead of hanging until caller timeout and spawns nothing later', { timeout: 10_000 }, async (t) => {
  const { home, node, events } = await poolFixture(t, {
    sharedAcpIdleMs: 0,
    sharedAcpMax: 1,
    sharedAdmissionWaitMs: 120,
    coldStartGateMs: 0,
  })
  const activeCwd = join(home, 'pool-full-active')
  const rejectedCwd = join(home, 'pool-full-rejected')
  mkdirSync(activeCwd)
  mkdirSync(rejectedCwd)
  const gate = join(home, 'release-pool-full')
  await node.peer.call('session.start', { cwd: activeCwd, prompt: `hold:${gate}` })
  await until('active slot busy', () => events().some((event) => event.kind === 'holding'))

  // The driver's own deadline can expire before the pool admission timeout.
  // The node needs proof the request never reached ACP session/new.
  await assert.rejects(node.peer.call('session.start', { cwd: rejectedCwd, timeout_ms: 50 }), (err) => {
    assert.equal(err.code, 'timeout')
    assert.equal(err.data?.delivered, 'none')
    return true
  })

  const startedAt = Date.now()
  await assert.rejects(node.peer.call('session.start', { cwd: rejectedCwd }), (err) => {
    assert.equal(err.code, 'agy_pool_full')
    assert.equal(err.data?.delivered, 'none')
    assert.equal(err.data?.retryable, true)
    assert.equal(err.data?.limit, 1)
    return true
  })
  assert.ok(Date.now() - startedAt < 1_500, 'pool full must fail promptly instead of waiting 30s')

  writeFileSync(gate, 'go')
  await until('active turn finished', () => events().some((event) => event.kind === 'prompt_done'))
  await delay(150)
  assert.equal(
    events().some((event) => event.kind === 'rpc' && event.method === 'session/new' && event.params.cwd === rejectedCwd),
    false,
    'fast-failed start must never spawn later once capacity frees',
  )
})

test('rpc.cancel aborts a queued shared-pool start so releasing capacity never spawns a late orphan session', { timeout: 10_000 }, async (t) => {
  const { home, node, events } = await poolFixture(t, {
    sharedAcpIdleMs: 0,
    sharedAcpMax: 1,
    sharedAdmissionWaitMs: 10_000,
    coldStartGateMs: 0,
    cancels: ['session.start'],
  })
  const activeCwd = join(home, 'cancel-active')
  const cancelledCwd = join(home, 'cancel-queued')
  mkdirSync(activeCwd)
  mkdirSync(cancelledCwd)
  const gate = join(home, 'release-cancel')
  await node.peer.call('session.start', { cwd: activeCwd, prompt: `hold:${gate}` })
  await until('active slot busy', () => events().some((event) => event.kind === 'holding'))

  await assert.rejects(
    node.peer.call('session.start', { cwd: cancelledCwd }, { timeoutMs: 120 }),
    (err) => err.code === 'timeout',
  )

  writeFileSync(gate, 'go')
  await until('active turn finished', () => events().some((event) => event.kind === 'prompt_done'))
  await delay(200)
  assert.equal(
    events().some((event) => event.kind === 'rpc' && event.method === 'session/new' && event.params.cwd === cancelledCwd),
    false,
    'cancelled queued start spawned a late orphan session after capacity freed',
  )
})

test('an active turn in another directory does not pin an idle default shared worker', { timeout: 10_000 }, async (t) => {
  const { home, node, events } = await poolFixture(t, {
    sharedAcpIdleMs: 0,
    sharedAcpMax: 2,
    sharedAdmissionWaitMs: 1_500,
    coldStartGateMs: 0,
  })
  const busyCwd = join(home, 'dir-busy')
  const nextCwd = join(home, 'dir-next')
  mkdirSync(busyCwd)
  mkdirSync(nextCwd)
  // Warm the default shared worker (cwd === home), then leave it idle.
  const defStart = await node.peer.call('session.start', { cwd: home })
  assert.equal(defStart.session.started_by_persona, true)
  const defaultPid = events().find((event) => event.kind === 'rpc' && event.method === 'session/new' && event.params.cwd === home)?.pid
  assert.ok(defaultPid)

  const gate = join(home, 'release-default-pin')
  await node.peer.call('session.start', { cwd: busyCwd, prompt: `hold:${gate}` })
  await until('busy directory active', () => events().some((event) => event.kind === 'holding'))

  // With cap 2, starting nextCwd must evict the idle default worker rather than treating it as pinned by busyCwd.
  const next = await node.peer.call('session.start', { cwd: nextCwd })
  assert.equal(next.session.started_by_persona, true)
  assert.ok(events().some((event) => event.kind === 'exit' && event.pid === defaultPid), 'idle default worker was not evicted')

  writeFileSync(gate, 'go')
  await until('busy directory turn completed', () => events().some((event) => event.kind === 'prompt_done'))
})

test('runtime.binary_update cuts over new sessions live while an active turn finishes on the old binary', { timeout: 10_000 }, async (t) => {
  const { home, node, events } = await poolFixture(t, {
    sharedAcpIdleMs: 0,
    sharedAcpMax: 4,
    coldStartGateMs: 0,
  })
  const activeCwd = join(home, 'cutover-active')
  const freshCwd = join(home, 'cutover-fresh')
  mkdirSync(activeCwd)
  mkdirSync(freshCwd)
  const scriptPath = join(home, 'fake-acp.mjs')
  const binV2 = join(home, 'fake-agy-v2')
  writeFileSync(binV2, `#!/bin/sh\nexport PERSONA_ASSISTANT_BIN=binary-v2\nexec '${process.execPath}' '${scriptPath}' '${home}' "$@"\n`)
  chmodSync(binV2, 0o700)

  const gate = join(home, 'release-cutover')
  const s1 = await node.peer.call('session.start', { cwd: activeCwd, prompt: `hold:${gate}` })
  const oldPid = await until('old worker holding turn', () => events().find((event) => event.kind === 'holding')?.pid)

  assert.equal(node.hello.caps.binary_update, true)
  const updated = await node.peer.call('runtime.binary_update', { path: binV2 })
  assert.equal(updated.ok, true)

  // New session immediately spawns on the new binary without waiting for the long active turn.
  const s2 = await node.peer.call('session.start', { cwd: freshCwd })
  await node.peer.call('session.send', { session_id: s2.session.session_id, text: 'after-upgrade' })
  const done2 = await until('fresh session done on v2', () => events().find((e) => e.kind === 'prompt_done' && e.sessionId === toAgyId(s2.session.session_id)))
  assert.equal(done2.ext, 'binary-v2')
  assert.notEqual(done2.pid, oldPid)
  process.kill(oldPid, 0)

  // Release the old turn: it finishes cleanly and its superseded old-binary worker retires automatically.
  writeFileSync(gate, 'go')
  const done1 = await until('old session done on v1', () => events().find((e) => e.kind === 'prompt_done' && e.sessionId === toAgyId(s1.session.session_id)))
  assert.equal(done1.pid, oldPid)
  assert.equal(done1.ext, '')
  await until('superseded old-binary worker retired', () => events().some((e) => e.kind === 'exit' && e.pid === oldPid))
})

test('runtime.binary_update cuts over queued and exited assistant workers onto the new binary without respawning the old one', { timeout: 10_000 }, async (t) => {
  const { home, node, events } = await poolFixture(t, {
    sharedAcpIdleMs: 0,
    assistantAcpIdleMs: 300_000,
    coldStartGateMs: 0,
  })
  const asstCwd = join(home, 'cutover-asst')
  const deadAsstCwd = join(home, 'cutover-asst-dead')
  mkdirSync(asstCwd)
  mkdirSync(deadAsstCwd)
  const scriptPath = join(home, 'fake-acp.mjs')
  const binV1 = join(home, 'fake-agy')
  const binV2 = join(home, 'fake-agy-v2')
  writeFileSync(binV2, `#!/bin/sh\nexport PERSONA_ASSISTANT_BIN=binary-v2\nexec '${process.execPath}' '${scriptPath}' '${home}' "$@"\n`)
  chmodSync(binV2, 0o700)

  // 1. Assistant session whose worker exited before runtime.binary_update (acp.proc === null).
  const sDead = await node.peer.call('session.start', { cwd: deadAsstCwd, assistant: true })
  const deadSid = sDead.session.session_id
  const deadRawId = toAgyId(deadSid)
  await node.peer.call('session.send', { session_id: deadSid, assistant: true, text: 'before-exit' })
  const deadFirst = await until('first turn on exited assistant done', () => events().find((e) => e.kind === 'prompt_done' && e.sessionId === deadRawId))
  assert.equal(deadFirst.ext, '')
  await until('exited assistant pid reported', () => node.last('runtime.assistant_pids')?.pids?.[deadSid] === deadFirst.pid)
  process.kill(deadFirst.pid, 'SIGKILL')
  await until('exited assistant pid cleared', () => !node.last('runtime.assistant_pids')?.pids?.[deadSid])

  // 2. Active assistant session with a queued follow-up turn while runtime.binary_update fires.
  const chAsst = {
    id: 'gw-asst-cutover',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://asst-cutover.example.com',
      GEMINI_API_KEY: 'secret-cutover-key',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }
  const gate = join(home, 'release-asst-cutover')
  const sAsst = await node.peer.call('session.start', {
    cwd: asstCwd,
    assistant: true,
    channel: chAsst,
    env: { OLD_KEY: 'keep-bin-cutover' },
    prompt: `hold:${gate}`,
  })
  const asstSid = sAsst.session.session_id
  const asstRawId = toAgyId(asstSid)
  const oldAsstPid = await until('assistant Turn 1 holding on v1', () => events().find((e) => e.kind === 'holding' && e.sessionId === asstRawId)?.pid)

  // Queue Turn 2 (omitting channel and env so cutover must preserve both from the retired worker).
  const queuedSend = await node.peer.call('session.send', {
    session_id: asstSid,
    assistant: true,
    text: 'queued-after-upgrade',
  })
  assert.equal(queuedSend.queued, true)

  const spawnsBeforeUpdate = events().filter((e) => e.kind === 'spawn').length
  const updated = await node.peer.call('runtime.binary_update', { path: binV2 })
  assert.equal(updated.ok, true)
  // Remove binV1 to ensure neither worker can silently respawn the obsolete binary.
  unlinkSync(binV1)

  // Release Turn 1: Turn 1 finishes on oldAsstPid (v1), Turn 2 cuts over to a new binV2 worker preserving env + channel.
  writeFileSync(gate, 'go')
  await until('assistant Turn 1 and queued Turn 2 done', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === asstRawId).length === 2)
  const asstDone = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === asstRawId)
  assert.equal(asstDone[0].pid, oldAsstPid)
  assert.equal(asstDone[0].ext, '')
  assert.notEqual(asstDone[1].pid, oldAsstPid)
  assert.equal(asstDone[1].ext, 'binary-v2')
  assert.equal(asstDone[1].oldKey, 'keep-bin-cutover')
  assert.equal(asstDone[1].key, 'secret-cutover-key')
  assert.equal(asstDone[1].base, 'https://asst-cutover.example.com')
  await until('old assistant v1 worker exited', () => events().some((e) => e.kind === 'exit' && e.pid === oldAsstPid))

  // Previously exited assistant session also spawns on binV2 instead of reusing the stale dead client.
  await node.peer.call('session.send', { session_id: deadSid, assistant: true, text: 'after-exit-upgrade' })
  await until('exited assistant Turn 2 done on v2', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === deadRawId).length === 2)
  const deadSecond = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === deadRawId)[1]
  assert.equal(deadSecond.ext, 'binary-v2')

  const spawnsAfterUpdate = events().filter((e) => e.kind === 'spawn').slice(spawnsBeforeUpdate)
  assert.ok(spawnsAfterUpdate.length >= 2, 'expected v2 spawns for both assistant sessions')
  assert.deepEqual(spawnsAfterUpdate.filter((e) => e.ext !== 'binary-v2'), [], 'old binary was respawned after runtime.binary_update')
})

test('cold-start courtesy window does not burn its full duration on every new worker during a long session', { timeout: 10_000 }, async (t) => {
  const { home, node, events, logs } = await poolFixture(t, {
    sharedAcpIdleMs: 0,
    sharedAcpMax: 4,
    coldStartGateMs: 300,
  })
  const dirs = ['long-active', 'worker-two', 'worker-three', 'worker-four'].map((name) => join(home, name))
  for (const dir of dirs) mkdirSync(dir)
  const gate = join(home, 'release-long-turn')
  await node.peer.call('session.start', { cwd: dirs[0], prompt: `hold:${gate}` })
  await until('long turn holding', () => events().some((event) => event.kind === 'holding'))

  // First new worker pays the courtesy window once; subsequent new workers skip while the long turn stays active.
  await node.peer.call('session.start', { cwd: dirs[1] })
  const secondBatchStart = Date.now()
  await node.peer.call('session.start', { cwd: dirs[2] })
  await node.peer.call('session.start', { cwd: dirs[3] })
  const secondBatchElapsed = Date.now() - secondBatchStart
  assert.ok(secondBatchElapsed < 400, `subsequent workers burned courtesy windows (${secondBatchElapsed}ms)`)
  assert.ok(logs.some((line) => line.includes('"outcome":"skipped_sustained"') || line.includes('"outcome":"timeout"')))

  writeFileSync(gate, 'go')
  await until('long turn done', () => events().some((event) => event.kind === 'prompt_done'))
})

test('memory-estimated PERSONA_AGY_SHARED_MAX scales above 4 without explicit override', { timeout: 10_000 }, async (t) => {
  const { home, node, events } = await poolFixture(t, {
    sharedAcpIdleMs: 0,
    availableMemoryBytes: 12 * 1024 * 1024 * 1024, // 12 GiB -> cap 6
    cpuCores: 16, // 16 cores -> CPU cap 32: memory decides
    coldStartGateMs: 0,
    env: { ...process.env, PERSONA_AGY_SHARED_MAX: '' },
  })
  const dirs = Array.from({ length: 5 }, (_, i) => join(home, `mem-dir-${i}`))
  for (const dir of dirs) {
    mkdirSync(dir)
    await node.peer.call('session.start', { cwd: dir })
  }
  const exited = new Set(events().filter((e) => e.kind === 'exit').map((e) => e.pid))
  const live = new Set(events().filter((e) => e.kind === 'spawn' && e.argv.includes('acp')).map((e) => e.pid).filter((pid) => !exited.has(pid)))
  assert.equal(live.size, 5, '5 distinct workers should stay resident when estimated cap is 6')
})

test('runQueue refusal follow-up preserves managed channel after pool supersession (explicit and implicit channel)', { timeout: 15_000 }, async (t) => {
  const { home, node, events } = await poolFixture(t, {
    sharedAcpIdleMs: 0,
    sharedAcpMax: 4,
    coldStartGateMs: 0,
  })
  const scriptPath = join(home, 'fake-acp.mjs')
  const binV2 = join(home, 'fake-agy-v2')
  writeFileSync(binV2, `#!/bin/sh\nexport PERSONA_ASSISTANT_BIN=binary-v2\nexec '${process.execPath}' '${scriptPath}' '${home}' "$@"\n`)
  chmodSync(binV2, 0o700)

  const chRefuse = {
    id: 'gw-refuse',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://refuse.example.com',
      GEMINI_API_KEY: 'secret-refuse-001',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }

  // Case 1: explicit channel on session.start + mid-turn binary_update superseding the shared pool.
  node.resolve = () => ({ allow: false, message: 'Use another command' })
  const gate1 = join(home, 'gate-refuse-1')
  const s1 = await node.peer.call('session.start', { cwd: home, channel: chRefuse, prompt: `ask_refuse hold:${gate1}` })
  const raw1 = toAgyId(s1.session.session_id)
  await until('first turn holding after refusal ask', () => events().some((e) => e.kind === 'holding' && e.sessionId === raw1))
  await node.peer.call('runtime.binary_update', { path: binV2 })
  writeFileSync(gate1, 'go')

  await until('refusal follow-up completed for s1', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === raw1).length === 2)
  const done1 = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === raw1)
  assert.equal(done1[0].key, 'secret-refuse-001')
  assert.equal(done1[0].base, 'https://refuse.example.com')
  assert.match(done1[1].reply, /（没有执行）Use another command/)
  assert.equal(done1[1].ext, 'binary-v2')
  assert.equal(done1[1].authed, 'gemini-api-key')
  assert.equal(done1[1].key, 'secret-refuse-001')
  assert.equal(done1[1].base, 'https://refuse.example.com')

  // Case 2: follow-up session.send omits channel on an already-bound managed-channel session,
  // then a second binary_update supersedes the pool before the refusal follow-up runs.
  const binV3 = join(home, 'fake-agy-v3')
  writeFileSync(binV3, `#!/bin/sh\nexport PERSONA_ASSISTANT_BIN=binary-v3\nexec '${process.execPath}' '${scriptPath}' '${home}' "$@"\n`)
  chmodSync(binV3, 0o700)

  node.resolve = () => ({ allow: false, message: 'Keep managed channel' })
  const gate2 = join(home, 'gate-refuse-2')
  await node.peer.call('session.send', { session_id: s1.session.session_id, text: `ask_refuse hold:${gate2}` })
  await until('third turn holding after refusal ask', () => events().filter((e) => e.kind === 'holding' && e.sessionId === raw1).length === 2)
  await node.peer.call('runtime.binary_update', { path: binV3 })
  writeFileSync(gate2, 'go')

  await until('refusal follow-up completed for implicit-channel send', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === raw1).length === 4)
  const doneAll = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === raw1)
  assert.match(doneAll[3].reply, /（没有执行）Keep managed channel/)
  assert.equal(doneAll[3].ext, 'binary-v3')
  assert.equal(doneAll[3].authed, 'gemini-api-key')
  assert.equal(doneAll[3].key, 'secret-refuse-001')
  assert.equal(doneAll[3].base, 'https://refuse.example.com')
})

test('retireAutonomousTurn refusal follow-up preserves bound managed channel after pool supersession', { timeout: 15_000 }, async (t) => {
  const { home, agyDir, node, runtime, events } = await poolFixture(t, {
    sharedAcpIdleMs: 0,
    sharedAcpMax: 4,
    coldStartGateMs: 0,
  })
  const scriptPath = join(home, 'fake-acp.mjs')
  const binV2 = join(home, 'fake-agy-auto-v2')
  writeFileSync(binV2, `#!/bin/sh\nexport PERSONA_ASSISTANT_BIN=binary-auto-v2\nexec '${process.execPath}' '${scriptPath}' '${home}' "$@"\n`)
  chmodSync(binV2, 0o700)

  const chAuto = {
    id: 'gw-auto-refuse',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://auto-refuse.example.com',
      GEMINI_API_KEY: 'secret-auto-refuse-001',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }

  const s = await node.peer.call('session.start', { cwd: home, channel: chAuto })
  const rawId = toAgyId(s.session.session_id)
  await node.peer.call('session.send', { session_id: s.session.session_id, text: 'seed-channel', channel: chAuto })
  await until('seed turn completed', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId).length === 1)
  await until('runtime idle after seed turn', () => runtime.idle())

  // Trigger an autonomous wake that requests permission, deny with note, and supersede the v1 pool before natural export settles it.
  node.resolve = () => ({ allow: false, message: 'Autonomous refusal note' })
  await node.peer.call('session.modes', { session_id: s.session.session_id, effort: 'auto_refuse' })
  await until('autonomous permission answered', () => events().some((e) => e.kind === 'auto_perm_done' && e.sessionId === rawId))
  await node.peer.call('runtime.binary_update', { path: binV2 })

  // Settle the autonomous wake naturally: append the exported reply step and mark native summary IDLE.
  const logsDir = join(agyDir, 'brain', rawId, '.system_generated', 'logs')
  const step = `${JSON.stringify({ step_index: 2, source: 'MODEL', type: 'PLANNER_RESPONSE', status: 'DONE', thinking: 'autonomous refusal wake', content: 'autonomous done' })}\n`
  appendFileSync(join(logsDir, 'transcript.jsonl'), step)
  appendFileSync(join(logsDir, 'transcript_full.jsonl'), step)
  const db = new DatabaseSync(join(agyDir, 'conversation_summaries.db'))
  try {
    db.exec('CREATE TABLE IF NOT EXISTS conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
    db.prepare('INSERT OR REPLACE INTO conversation_summaries VALUES (?, ?, 0, 0, ?, ?, ?, ?)')
      .run(rawId, 'CASCADE_RUN_STATUS_IDLE', 3, '', '[]', new Date().toISOString())
  } finally {
    db.close()
  }

  await until('autonomous refusal follow-up completed', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId).length === 2)
  const follow = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawId)[1]
  assert.match(follow.reply, /（没有执行）Autonomous refusal note/)
  assert.equal(follow.ext, 'binary-auto-v2')
  assert.equal(follow.authed, 'gemini-api-key')
  assert.equal(follow.key, 'secret-auto-refuse-001')
  assert.equal(follow.base, 'https://auto-refuse.example.com')
})

test('refusal follow-up on a superseded channel rev keeps its rev without reverting latestByChannel or killing the newer rev pool', { timeout: 15_000 }, async (t) => {
  const { home, node, runtime, events } = await poolFixture(t, {
    sharedAcpIdleMs: 300_000,
    sharedAcpMax: 4,
    coldStartGateMs: 0,
  })
  const chR1 = {
    id: 'gw-rot',
    auth_mode: 'gemini-api-key',
    rev: 'r1',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://rot-r1.example.com',
      GEMINI_API_KEY: 'secret-rot-r1',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }
  const chR2 = {
    id: 'gw-rot',
    auth_mode: 'gemini-api-key',
    rev: 'r2',
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://rot-r2.example.com',
      GEMINI_API_KEY: 'secret-rot-r2',
      PERSONA_AGY_MODEL_PROVIDER: 'gemini',
    },
  }

  // Start s1 on rev r1 with a refusal ask and hold it while s2 advances latestByChannel to rev r2.
  node.resolve = () => ({ allow: false, message: 'Finish on r1' })
  const gate = join(home, 'gate-rev-rot')
  const s1 = await node.peer.call('session.start', { cwd: home, channel: chR1, prompt: `ask_refuse hold:${gate}` })
  const raw1 = toAgyId(s1.session.session_id)
  const r1Pid = await until('s1 holding on r1 worker', () => events().find((e) => e.kind === 'holding' && e.sessionId === raw1)?.pid)

  const s2 = await node.peer.call('session.start', { cwd: home, channel: chR2 })
  const raw2 = toAgyId(s2.session.session_id)
  await node.peer.call('session.send', { session_id: s2.session.session_id, text: 'hello-r2', channel: chR2 })
  const r2Done1 = await until('s2 turn done on r2 worker', () => events().find((e) => e.kind === 'prompt_done' && e.sessionId === raw2))
  const r2Pid = r2Done1.pid
  assert.notEqual(r2Pid, r1Pid)
  assert.equal(r2Done1.key, 'secret-rot-r2')

  // Release s1: its refusal follow-up finishes on r1, then the superseded r1 worker is reaped while r2 stays live.
  writeFileSync(gate, 'go')
  await until('s1 refusal follow-up done on r1', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === raw1).length === 2)
  const s1Follow = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === raw1)[1]
  assert.match(s1Follow.reply, /（没有执行）Finish on r1/)
  assert.equal(s1Follow.key, 'secret-rot-r1')
  assert.equal(s1Follow.base, 'https://rot-r1.example.com')

  await until('superseded r1 worker reaped after s1 refusal follow-up', () => events().some((e) => e.kind === 'exit' && e.pid === r1Pid))
  await until('runtime idle after r1 reap', () => runtime.idle())
  assert.equal(events().some((e) => e.kind === 'exit' && e.pid === r2Pid), false, 'newer rev r2 worker must not be superseded or reaped')

  // Implicit-channel send on s2 must still succeed on the live r2 worker (no channel_required).
  await node.peer.call('session.send', { session_id: s2.session.session_id, text: 'still-on-r2' })
  await until('s2 second turn done on r2', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === raw2).length === 2)
  const r2Done2 = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === raw2)[1]
  assert.equal(r2Done2.pid, r2Pid)
  assert.equal(r2Done2.key, 'secret-rot-r2')
})

test('refusal follow-up preserves native-channel env across pool supersession and preserves/clears assistant env across worker rotation', { timeout: 15_000 }, async (t) => {
  let stamp = 'stamp-1'
  const stampReads = []
  const { home, node, runtime, events } = await poolFixture(t, {
    sharedAcpIdleMs: 0,
    sharedAcpMax: 4,
    coldStartGateMs: 0,
    credentialCheckMs: 25,
    readCredentialStamp: async () => {
      stampReads.push(stamp)
      return stamp
    },
  })
  const scriptPath = join(home, 'fake-acp.mjs')
  const binV2 = join(home, 'fake-agy-native-env-v2')
  writeFileSync(binV2, `#!/bin/sh\nexport PERSONA_ASSISTANT_BIN=binary-native-v2\nexec '${process.execPath}' '${scriptPath}' '${home}' "$@"\n`)
  chmodSync(binV2, 0o700)

  // 1. Native channel whose key matches defaultChannel.key but carries custom env survives binary_update on implicit-channel refusal follow-up.
  const nativeDir = join(home, 'native-env-dir')
  mkdirSync(nativeDir)
  const nativeWithEnv = {
    id: 'native',
    auth_mode: 'oauth',
    rev: '',
    env: { GOOGLE_GEMINI_BASE_URL: 'https://native-override.example.com' },
  }
  const sNative = await node.peer.call('session.start', { cwd: nativeDir, channel: nativeWithEnv })
  const rawNative = toAgyId(sNative.session.session_id)
  node.resolve = () => ({ allow: false, message: 'Keep native env' })
  const gate = join(home, 'gate-native-env')
  await node.peer.call('session.send', { session_id: sNative.session.session_id, text: `ask_refuse hold:${gate}` })
  await until('native-env turn holding', () => events().some((e) => e.kind === 'holding' && e.sessionId === rawNative))
  await node.peer.call('runtime.binary_update', { path: binV2 })
  writeFileSync(gate, 'go')
  await until('native-env refusal follow-up completed', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawNative).length === 2)
  const nativeFollow = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawNative)[1]
  assert.match(nativeFollow.reply, /（没有执行）Keep native env/)
  assert.equal(nativeFollow.ext, 'binary-native-v2')
  assert.equal(nativeFollow.base, 'https://native-override.example.com')

  // 2. Assistant session started with env + prompt (start() does not forward env to send()):
  // rotate the sign-in stamp mid-turn so the refusal follow-up MUST replace the assistant worker,
  // proving refusalFollowUpParams recovers acp.assistantEnv onto the replacement PID.
  const asstDir = join(home, 'asst-env')
  mkdirSync(asstDir)
  node.resolve = () => ({ allow: false, message: 'Keep assistant env' })
  const gateAsst1 = join(home, 'gate-asst-1')
  const sAsst = await node.peer.call('session.start', {
    cwd: asstDir,
    assistant: true,
    permission_mode: 'default',
    env: { OLD_KEY: 'keep-asst-env' },
    prompt: `ask_refuse hold:${gateAsst1}`,
  })
  const rawAsst = toAgyId(sAsst.session.session_id)
  await until('assistant Turn 1 holding after refusal ask', () => events().some((e) => e.kind === 'holding' && e.sessionId === rawAsst))
  await until('initial stamp-1 observed', () => stampReads.includes('stamp-1'))
  stamp = 'stamp-2'
  await until('stamp-2 observed twice so worker is marked sign-in stale', () => stampReads.filter((s) => s === 'stamp-2').length >= 2)
  writeFileSync(gateAsst1, 'go')
  await until('assistant refusal follow-up completed on replacement worker', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawAsst).length === 2)
  const asstDone = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawAsst)
  assert.notEqual(asstDone[1].pid, asstDone[0].pid, 'refusal follow-up must respawn onto a fresh worker after sign-in rotation')
  assert.match(asstDone[1].reply, /（没有执行）Keep assistant env/)
  assert.equal(asstDone[1].oldKey, 'keep-asst-env')

  // 3. Keep the OLD_KEY worker live, send Turn 3 with explicit env: {} clear, rotate the stamp mid-turn so
  // Turn 4 (refusal follow-up) replaces the worker, proving refusalFollowUpParams preserves env: {} instead of
  // resurrecting acp.assistantEnv.
  await until('runtime idle before env-clear turn', () => runtime.idle())
  node.resolve = () => ({ allow: false, message: 'Cleared assistant env' })
  const gateAsst2 = join(home, 'gate-asst-2')
  await node.peer.call('session.send', {
    session_id: sAsst.session.session_id,
    assistant: true,
    env: {},
    text: `ask_refuse hold:${gateAsst2}`,
  })
  await until('assistant Turn 3 holding on live worker', () => events().filter((e) => e.kind === 'holding' && e.sessionId === rawAsst).length === 2)
  stamp = 'stamp-3'
  await until('stamp-3 observed twice so worker is marked sign-in stale', () => stampReads.filter((s) => s === 'stamp-3').length >= 2)
  writeFileSync(gateAsst2, 'go')
  await until('assistant cleared-env refusal follow-up completed on fresh worker', () => events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawAsst).length === 4)
  const asstAll = events().filter((e) => e.kind === 'prompt_done' && e.sessionId === rawAsst)
  assert.equal(asstAll[2].pid, asstDone[1].pid, 'Turn 3 stayed on live OLD_KEY worker')
  assert.notEqual(asstAll[3].pid, asstAll[2].pid, 'Turn 4 refusal follow-up must respawn onto a fresh worker')
  assert.match(asstAll[3].reply, /（没有执行）Cleared assistant env/)
  assert.equal(asstAll[3].oldKey, '', 'refusal follow-up must honor explicit env: {} clear instead of resurrecting OLD_KEY')
})

test('the shared pool reports its limit and occupancy to a node that takes runtime.pools (#23413)', { timeout: 10_000 }, async (t) => {
  const { home, node, events } = await poolFixture(t, {
    nodeFeatures: ['assistant_pids', 'runtime_pools'],
    sharedAcpIdleMs: 0,
    sharedAcpMax: 1,
    sharedAdmissionWaitMs: 120,
    coldStartGateMs: 0,
  })
  await until('the idle pool after hello', () => node.last('runtime.pools'))
  assert.deepEqual(node.last('runtime.pools'), { pools: [{ name: 'shared', limit: 1, busy: 0, waiting: 0 }] })
  const cwd = join(home, 'pool-report-active')
  mkdirSync(cwd)
  const gate = join(home, 'release-pool-report')
  await node.peer.call('session.start', { cwd, prompt: `hold:${gate}` })
  await until('active slot busy', () => events().some((event) => event.kind === 'holding'))
  await until('the full pool reported', () => node.last('runtime.pools')?.pools[0].busy === 1)
  assert.deepEqual(node.last('runtime.pools'), { pools: [{ name: 'shared', limit: 1, busy: 1, waiting: 0 }] })
  writeFileSync(gate, 'go')
  await until('active turn finished', () => events().some((event) => event.kind === 'prompt_done'))
  await until('the freed slot reported', () => node.last('runtime.pools')?.pools[0].busy === 0)
})

test('a node without runtime_pools hears nothing of the shared pool', { timeout: 10_000 }, async (t) => {
  const { node } = await poolFixture(t, { sharedAcpIdleMs: 0, sharedAcpMax: 2, coldStartGateMs: 0 })
  await until('a sessions push', () => node.last('runtime.sessions'))
  assert.equal(node.last('runtime.pools'), undefined)
})

test('launchers.check cleans up checkTurns on authRecovery failure, avoids cold-spawning on dead worker close, and reaps failed temp pool entries (#28974)', { timeout: 15_000 }, async (t) => {
  // 1. OAuth failure on session/prompt + session/close must NOT leak checkTurns (runtime.idle() stays true)
  //    and must NOT mask the original session/prompt failure with a paused recovery error from closeSession.
  {
    const { home, node, runtime } = await poolFixture(t, {
      sharedAcpIdleMs: 0,
      sharedAcpMax: 2,
      coldStartGateMs: 0,
    })
    writeFileSync(join(home, 'fail-auth'), '1')
    await assert.rejects(
      node.peer.call('launchers.check', { cwd: home, prompt: 'Reply with OK' }),
      err => {
        assert.match(err.message, /authentication refresh failed/i)
        assert.doesNotMatch(err.message, /paused/i)
        return true
      },
    )
    assert.equal(runtime.idle(), true, 'checkTurns must be cleared even when closeSession hits auth failure')
  }

  // 2. If the check worker exits mid-prompt, finally must NOT cold-spawn a replacement worker for closeSession,
  //    and the dead temporary-workspace client must be removed from acpPool and clients.
  {
    const { home, node, runtime, events } = await poolFixture(t, {
      sharedAcpIdleMs: 0,
      sharedAcpMax: 2,
      coldStartGateMs: 0,
    })
    const checkExitCwd = join(home, 'temp-check-exit')
    mkdirSync(checkExitCwd)
    const acpSpawnsBefore = events().filter(e => e.kind === 'spawn' && e.argv[0] === 'acp').length
    await assert.rejects(
      node.peer.call('launchers.check', { cwd: checkExitCwd, prompt: 'exit_on_prompt' }),
    )
    const acpSpawnsAfter = events().filter(e => e.kind === 'spawn' && e.argv[0] === 'acp').length
    assert.equal(acpSpawnsAfter - acpSpawnsBefore, 1, 'check teardown must pass noSpawn:true and never cold-spawn a dead worker')
    assert.equal(runtime.idle(), true, 'runtime must remain idle after worker exit during check')
    assert.equal(runtime._debugStats().poolCount, 1, 'dead non-default check pool entry must be removed')
    assert.equal(runtime._debugStats().clientCount, 1, 'dead non-default check client must be removed')
  }

  // 3. Failed startup admission on unique temporary check workspaces must not leak entries into acpPool/clients.
  {
    const { home, node, runtime, events } = await poolFixture(t, {
      sharedAcpIdleMs: 0,
      sharedAcpMax: 1,
      coldStartGateMs: 0,
      checkTimeoutMs: 250,
    })
    const activeCwd = join(home, 'active-slot')
    const tempA = join(home, 'temp-check-a')
    const tempB = join(home, 'temp-check-b')
    mkdirSync(activeCwd)
    mkdirSync(tempA)
    mkdirSync(tempB)
    const gate = join(home, 'release-check-leak-gate')
    await node.peer.call('session.start', { cwd: activeCwd, prompt: `hold:${gate}` })
    await until('active slot pinned', () => events().some(e => e.kind === 'holding'))
    const baseline = runtime._debugStats()
    assert.equal(baseline.poolCount, 2)
    assert.equal(baseline.clientCount, 2)

    await assert.rejects(node.peer.call('launchers.check', { cwd: tempA, prompt: 'Reply with OK' }))
    await assert.rejects(node.peer.call('launchers.check', { cwd: tempB, prompt: 'Reply with OK' }))

    const after = runtime._debugStats()
    assert.equal(after.poolCount, 2, 'failed check startups must not leak entries into acpPool.pools')
    assert.equal(after.clientCount, 2, 'failed check startups must not leak entries into clients')
    writeFileSync(gate, 'go')
    await until('active turn finished', () => events().some(e => e.kind === 'prompt_done'))
  }
})

test('session.close handles post-archive closeSession auth failures, emits sessionsChanged, and releases idle non-default pool bindings (#29024)', { timeout: 15_000 }, async (t) => {
  await t.test('resolves and notifies sessionsChanged when native session/close returns an auth error', async (t) => {
    const { home, node, events } = await poolFixture(t, {
      sharedAcpIdleMs: 0,
      sharedAcpMax: 2,
      coldStartGateMs: 0,
    })
    const started = await node.peer.call('session.start', { cwd: home, prompt: 'hello' })
    const sid = started.session.session_id
    await until('turn completed', () => events().some(e => e.kind === 'prompt_done'))
    await until('session listed before close', () =>
      (node.last('runtime.sessions')?.sessions || []).some(s => s.session_id === sid))

    const authCountBefore = events().filter(e => e.kind === 'rpc' && e.method === 'authenticate').length
    const spawnsBefore = events().filter(e => e.kind === 'spawn' && e.argv[0] === 'acp').length
    writeFileSync(join(home, 'fail-auth'), '1')

    await node.peer.call('session.close', { session_id: sid })

    await until('closed session removed from runtime.sessions', () =>
      !(node.last('runtime.sessions')?.sessions || []).some(s => s.session_id === sid))
    const authCountAfter = events().filter(e => e.kind === 'rpc' && e.method === 'authenticate').length
    const spawnsAfter = events().filter(e => e.kind === 'spawn' && e.argv[0] === 'acp').length
    assert.equal(authCountAfter, authCountBefore, 'session.close must use noSpawn:true and not trigger OAuth authenticate recovery')
    assert.equal(spawnsAfter, spawnsBefore, 'session.close must never cold-spawn a replacement worker')
  })

  await t.test('releases idle non-default sessionPools binding on session.close', async (t) => {
    const { home, node, runtime, events } = await poolFixture(t, {
      sharedAcpIdleMs: 0,
      sharedAcpMax: 2,
      coldStartGateMs: 0,
    })
    const altCwd = join(home, 'alt-close-pool')
    mkdirSync(altCwd)
    const started = await node.peer.call('session.start', { cwd: altCwd, prompt: 'hi alt' })
    const sid = started.session.session_id
    await until('alt turn completed', () => events().some(e => e.kind === 'prompt_done'))
    assert.equal(runtime._debugStats().poolCount, 2)

    await node.peer.call('session.close', { session_id: sid })

    // A later failed launchers.check on the same workspace pool exits the worker; because no live
    // session remains bound in acpPool.sessionPools, cleanupAbortedSharedAcp must reap the pool entry.
    await assert.rejects(
      node.peer.call('launchers.check', { cwd: altCwd, prompt: 'exit_on_prompt' }),
    )
    assert.equal(runtime._debugStats().poolCount, 1, 'closed session must not pin non-default pool entry in acpPool.sessionPools')
    assert.equal(runtime._debugStats().clientCount, 1, 'closed session must not pin non-default client in clients')
  })
})

test('assistant checks the target channel without prompting or losing the source on refusal', async t => {
  const { home, node, events } = await poolFixture(t)
  const cwd = join(home, '.persona', 'assistant')
  mkdirSync(cwd, { recursive: true })
  const { session } = await node.peer.call('session.start', { cwd, assistant: true })
  const session_id = session.session_id
  const channel = id => ({ id, auth_mode: 'gemini-api-key', env: { GEMINI_API_KEY: id } })
  const check = id => node.peer.call('session.check_resume', { session_id, channel: channel(id) })
  await assert.rejects(check('isolated'), /Session not found/)
  assert.deepEqual(await check('shared'), { loaded_session: session_id })
  const resumed = events().filter(e => e.method === 'session/resume')
  assert.equal(resumed.length, 2)
  assert.ok(resumed.every(e => e.params.sessionId === toAgyId(session_id)))
  assert.equal(events().filter(e => e.method === 'session/new').length, 1)
  assert.ok(!events().some(e => e.method === 'session/prompt'))
  await node.peer.call('session.send', { session_id, text: 'continue', assistant: true, channel: channel('shared') })
  await until('target turn completed', () => events().some(e => e.kind === 'prompt_done'))
  const prompt = events().find(e => e.method === 'session/prompt')
  assert.equal(prompt.params.sessionId, toAgyId(session_id))
  assert.equal(events().find(e => e.kind === 'spawn' && e.pid === prompt.pid).key, 'shared')
  await node.peer.call('session.send', { session_id, text: 'back', assistant: true, native_channel: true })
  await until('native turn completed', () => events().filter(e => e.kind === 'prompt_done').length === 2)
  const back = events().filter(e => e.method === 'session/prompt').at(-1)
  assert.equal(back.params.sessionId, toAgyId(session_id))
  assert.equal(events().find(e => e.kind === 'spawn' && e.pid === back.pid).key, '')
  assert.equal(events().filter(e => e.method === 'session/new').length, 1)
})
