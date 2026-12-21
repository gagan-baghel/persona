import assert from 'node:assert/strict'
import { appendFileSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { describe, it } from 'node:test'
import { AgyAcpClient } from '../lib/acp.js'

const TIMEOUT = { timeout: 15_000 }
const PRELOAD_WARN =
  "W1205 02:10:30.355213 120 session_handlers.go:401] Failed to preload the session's MCP servers: context deadline exceeded\n"
const MCP_SERVERS = [{ name: 'persona', command: 'node', args: ['mcp.mjs'], env: [] }]

function makeFakeAgyScript(dir) {
  const scriptPath = join(dir, 'fake-agy-session-load.mjs')
  writeFileSync(
    scriptPath,
    `#!/usr/bin/env node
import { appendFileSync, readFileSync } from 'node:fs'
import { createInterface } from 'node:readline'

const args = process.argv.slice(2)
const logIdx = args.indexOf('--log-file')
const logFile = logIdx >= 0 ? args[logIdx + 1] : ''
const cfgPath = process.env.FAKE_AGY_CFG
const callsPath = process.env.FAKE_AGY_CALLS
const pidsPath = process.env.FAKE_AGY_PIDS

if (pidsPath) appendFileSync(pidsPath, String(process.pid) + '\\n')

if (args[0] === 'usage') {
  if (callsPath) appendFileSync(callsPath, JSON.stringify({ pid: process.pid, method: 'usage', args }) + '\\n')
  process.stdout.write('{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[]}}}\\n')
  process.exit(0)
}

let resumeCount = 0

function cfg() {
  try { return JSON.parse(readFileSync(cfgPath, 'utf8')) } catch { return {} }
}
function record(entry) {
  if (callsPath) appendFileSync(callsPath, JSON.stringify({ pid: process.pid, ...entry }) + '\\n')
}
function send(msg) {
  process.stdout.write(JSON.stringify(msg) + '\\n')
}

createInterface({ input: process.stdin, crlfDelay: Infinity }).on('line', (line) => {
  const trimmed = line.trim()
  if (!trimmed) return
  const msg = JSON.parse(trimmed)
  record({ method: msg.method, params: msg.params })
  const c = cfg()
  if (msg.method === 'initialize') {
    send({ jsonrpc: '2.0', id: msg.id, result: { protocolVersion: 1, agentInfo: { version: c.agentVersion ?? '1.5.20' }, authMethods: [] } })
    return
  }
  if (msg.method === 'session/resume') {
    resumeCount++
    const warnCount = Number(c.warnOnResumeCount || 0)
    if (logFile && resumeCount <= warnCount) appendFileSync(logFile, ${JSON.stringify(PRELOAD_WARN)})
    send({
      jsonrpc: '2.0',
      id: msg.id,
      result: { models: { availableModels: [{ id: 'm-resume-' + resumeCount }] } },
    })
    return
  }
  if (msg.id !== undefined) send({ jsonrpc: '2.0', id: msg.id, result: {} })
})
`,
    { mode: 0o755 },
  )
  return scriptPath
}

function makeHarness(t, cfg, clientOpts = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'agy-session-load-test-'))
  const scriptPath = makeFakeAgyScript(dir)
  const cfgPath = join(dir, 'cfg.json')
  const callsPath = join(dir, 'calls.jsonl')
  const pidsPath = join(dir, 'pids.txt')
  writeFileSync(cfgPath, JSON.stringify(cfg))
  writeFileSync(callsPath, '')
  writeFileSync(pidsPath, '')
  const logs = []
  const client = new AgyAcpClient({
    bin: process.execPath,
    args: [scriptPath, 'acp'],
    env: { FAKE_AGY_CFG: cfgPath, FAKE_AGY_CALLS: callsPath, FAKE_AGY_PIDS: pidsPath },
    log: (m) => logs.push(m),
    ...clientOpts,
  })
  const calls = () =>
    readFileSync(callsPath, 'utf8')
      .split('\n')
      .filter(Boolean)
      .map((l) => JSON.parse(l))
  const pids = () =>
    readFileSync(pidsPath, 'utf8')
      .split('\n')
      .filter(Boolean)
      .map(Number)
  t.after(async () => {
    await client.stop()
    rmSync(dir, { recursive: true, force: true })
  })
  return { dir, scriptPath, client, logs, calls, pids }
}

function makeProxy(onCheck) {
  let checks = 0
  return {
    get checks() {
      return checks
    },
    async check() {
      checks++
      if (onCheck) await onCheck(checks)
    },
    command(bin, args, env) {
      return { bin, args, env }
    },
  }
}

describe('AgyAcpClient session load, preload recovery fencing, and usageCli abort handling', () => {
  it('records loaded session and models on replacement ACP child when proc recycles before session/resume sends', TIMEOUT, async (t) => {
    let clientRef = null
    let recycledOnce = false
    const proxy = makeProxy(async (checkNum) => {
      // check 1: ensureStarted in test setup
      // check 2: ensureStarted inside ensureSessionLoaded
      // check 3: call("session/resume") -> recycle proc1 so call spawns proc2
      if (checkNum === 3 && !recycledOnce) {
        recycledOnce = true
        await clientRef.recycle('test proxy recycle')
      }
    })
    const { dir, client, calls, pids } = makeHarness(t, { warnOnResumeCount: 0 }, { proxy })
    clientRef = client

    await client.ensureStarted()
    const firstPid = client.proc.pid

    let onSentCalls = 0
    const res = await client.ensureSessionLoaded('s-recycle', dir, [], [], { onSent: () => { onSentCalls++ } })
    assert.equal(recycledOnce, true)
    assert.equal(onSentCalls, 1, 'caller opts.onSent must still be invoked')
    assert.equal(pids().length, 2, 'should have spawned a replacement child after recycle')
    assert.notEqual(client.proc?.pid, firstPid)
    assert.equal(client.isSessionLoaded('s-recycle'), true, 'replacement child must record session as loaded')
    assert.equal(client.availableModels?.[0]?.id, 'm-resume-1')
    assert.equal(res?.models?.availableModels?.[0]?.id, 'm-resume-1')

    // Subsequent call must reuse cached loadedSessions entry instead of issuing a redundant session/resume.
    await client.ensureSessionLoaded('s-recycle', dir, [])
    assert.equal(calls().filter((c) => c.method === 'session/resume').length, 1)
  })

  it('detects MCP preload timeout from byte 0 on replacement ACP child when prior child had a larger native log', TIMEOUT, async (t) => {
    let clientRef = null
    let recycledOnce = false
    const proxy = makeProxy(async (checkNum) => {
      if (checkNum === 3 && !recycledOnce) {
        recycledOnce = true
        await clientRef.recycle('test mcp recycle')
      }
    })
    const { dir, client, calls, pids } = makeHarness(t, { warnOnResumeCount: 1 }, { proxy, mcpPreloadRetryLimit: 2 })
    clientRef = client

    await client.ensureStarted()
    // Pad proc1's native.log well past PRELOAD_WARN length so a stale logOffset would miss proc2's log from byte 0.
    const oldLogFile = client.nativeLogs.get(client.proc).file
    appendFileSync(oldLogFile, 'x'.repeat(1024) + '\n')

    const res = await client.ensureSessionLoaded('s-mcp-recycle', dir, MCP_SERVERS)
    assert.equal(recycledOnce, true)
    assert.equal(pids().length, 2)
    const proc2Pid = client.proc.pid
    const resumesOnProc2 = calls().filter((c) => c.method === 'session/resume' && c.pid === proc2Pid)
    assert.equal(resumesOnProc2.length, 2, 'replacement child must detect preload timeout from offset 0 and retry once')
    assert.equal(client.isSessionLoaded('s-mcp-recycle'), true)
    assert.equal(client.loadedSessions.get('s-mcp-recycle')?.mcpKey, JSON.stringify(MCP_SERVERS))
    assert.equal(client.availableModels?.[0]?.id, 'm-resume-2')
    assert.equal(res?.models?.availableModels?.[0]?.id, 'm-resume-2')
  })

  it('fails preload recovery on a recycled child without spawning a new one', TIMEOUT, async (t) => {
    let clientRef = null
    let recycledDuringRetry = false
    const proxy = makeProxy(async (checkNum) => {
      // check 1: ensureStarted inside ensureSessionLoaded
      // check 2: initial call("session/resume")
      // check 3: first retry call("session/resume") inside _recoverMcpPreload
      if (checkNum === 3 && !recycledDuringRetry) {
        recycledDuringRetry = true
        await clientRef.recycle('recycle during preload retry')
      }
    })
    const { dir, client, calls, pids } = makeHarness(t, { warnOnResumeCount: 5 }, { proxy, mcpPreloadRetryLimit: 2 })
    clientRef = client

    await assert.rejects(client.ensureSessionLoaded('s-retry-recycle', dir, MCP_SERVERS), { code: 'agy_mcp_unavailable' })
    assert.equal(recycledDuringRetry, true)
    assert.equal(pids().length, 1, 'preload recovery retry must not spawn a replacement child when activeChild is gone')
    assert.equal(calls().filter((c) => c.method === 'session/resume').length, 1, 'no retry session/resume should be sent to a new child')
    assert.equal(client.isSessionLoaded('s-retry-recycle'), false)
  })

  it("hands agy's reported version to the persona MCP server, whose proxy keeps the whole tool list for agy 1.5.26+", TIMEOUT, async (t) => {
    for (const [agentVersion, servers] of [
      ['1.5.29', [{ ...MCP_SERVERS[0], env: [{ name: 'PERSONA_AGY_VERSION', value: '1.5.29' }] }]],
      ['', MCP_SERVERS],
    ]) {
      await t.test(agentVersion || '(not reported)', async (t) => {
        const { dir, client, calls } = makeHarness(t, { agentVersion })
        await client.ensureSessionLoaded('s-agy-version', dir, MCP_SERVERS)
        const [resume] = calls().filter((c) => c.method === 'session/resume')
        assert.deepEqual(resume.params.mcpServers, servers)
        assert.deepEqual(MCP_SERVERS[0].env, [], "the caller's server list stays unchanged")
      })
    }
  })

  it('usageCli rejects immediately on an already-aborted signal without checking proxy or spawning a process', TIMEOUT, async (t) => {
    const dir = mkdtempSync(join(tmpdir(), 'agy-usage-abort-pre-'))
    t.after(() => rmSync(dir, { recursive: true, force: true }))
    const spawnedMarker = join(dir, 'spawned')
    const wrapper = join(dir, 'agy-usage-wrapper.mjs')
    writeFileSync(
      wrapper,
      `import { writeFileSync } from 'node:fs'\nwriteFileSync(${JSON.stringify(spawnedMarker)}, 'spawned')\n`,
    )
    const proxy = makeProxy()
    proxy.command = (_bin, args, env) => ({ bin: process.execPath, args: [wrapper, ...args], env })
    const client = new AgyAcpClient({ bin: '/nonexistent/agy', proxy })

    const ac = new AbortController()
    ac.abort()
    await assert.rejects(client.usageCli({ signal: ac.signal }), { name: 'AbortError' })
    assert.equal(proxy.checks, 0, 'must not call proxy.check() when already aborted')
    assert.equal(existsSync(spawnedMarker), false, 'must not spawn usage binary when already aborted')

    // Also verify without proxy (a missing binary would reject with ENOENT if spawn were attempted).
    const noProxyClient = new AgyAcpClient({ bin: '/nonexistent/agy' })
    await assert.rejects(noProxyClient.usageCli({ signal: ac.signal }), { name: 'AbortError' })
  })

  it('usageCli aborts promptly while proxy.check() is pending without spawning a process', TIMEOUT, async (t) => {
    const dir = mkdtempSync(join(tmpdir(), 'agy-usage-abort-mid-'))
    t.after(() => rmSync(dir, { recursive: true, force: true }))
    const spawnedMarker = join(dir, 'spawned')
    const wrapper = join(dir, 'agy-usage-wrapper.mjs')
    writeFileSync(
      wrapper,
      `import { writeFileSync } from 'node:fs'\nwriteFileSync(${JSON.stringify(spawnedMarker)}, 'spawned')\n`,
    )

    let enteredResolve
    const entered = new Promise((resolve) => { enteredResolve = resolve })
    let releaseCheck
    const checkBlocked = new Promise((resolve) => { releaseCheck = resolve })
    const proxy = makeProxy(async () => {
      enteredResolve()
      await checkBlocked
    })
    proxy.command = (_bin, args, env) => ({ bin: process.execPath, args: [wrapper, ...args], env })

    const client = new AgyAcpClient({ bin: '/nonexistent/agy', proxy })
    const ac = new AbortController()
    const pending = client.usageCli({ signal: ac.signal })
    await entered
    ac.abort(new Error('usage cancelled mid-proxy'))
    await assert.rejects(pending, /usage cancelled mid-proxy/)
    releaseCheck()
    await checkBlocked
    // Yield a microtask turn to verify no delayed spawn occurs after proxy.check() resolves.
    await Promise.resolve()
    assert.equal(existsSync(spawnedMarker), false, 'must not spawn usage binary after abort during proxy.check()')
  })
})
