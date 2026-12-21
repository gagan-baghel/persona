import assert from 'node:assert/strict'
import {
  closeSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  openSync,
  rmSync,
  statSync,
  utimesSync,
  writeFileSync,
  writeSync,
} from 'node:fs'
import fsPromises from 'node:fs/promises'
import { syncBuiltinESMExports } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { readTranscriptAsync } from '../lib/map.js'
import { createAgyRuntime } from '../lib/runtime.js'

const SLOW = 15_000

function writeTranscriptSteps(agyDir, rawId, steps) {
  const logs = join(agyDir, 'brain', rawId, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const file = join(logs, 'transcript_full.jsonl')
  writeFileSync(file, steps.map((step) => JSON.stringify(step)).join('\n') + '\n')
  const past = new Date(Date.now() - 120_000)
  utimesSync(file, past, past)
  return file
}

function upsertSummary(agyDir, rawId, home, { status = 'CASCADE_RUN_STATUS_IDLE', stepCount }) {
  const db = new DatabaseSync(join(agyDir, 'conversation_summaries.db'))
  try {
    db.exec('CREATE TABLE IF NOT EXISTS conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
    db.prepare('INSERT OR REPLACE INTO conversation_summaries VALUES (?, ?, 0, 0, ?, ?, ?, ?)')
      .run(rawId, status, stepCount, 'Foreground latency', JSON.stringify([`file://${home}`]), new Date().toISOString())
  } finally {
    db.close()
  }
}

// A fake agy whose native trajectory needs session/resume (ensureSessionLoaded) before
// GetCascadeTrajectorySteps returns the unexported native ERROR_MESSAGE step, and whose
// session/resume is held until the test releases it.
const SLOW_LOAD_FAKE_ACP = `
import { appendFileSync, existsSync, readFileSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { createInterface } from 'node:readline'

if (process.argv.includes('models')) { console.log('test-model\\\\tTest Model'); process.exit(0) }

const dir = process.argv[2]
const logFile = process.argv[process.argv.indexOf('--log-file') + 1]
const callsFile = dir + '/calls.jsonl'
const send = (msg) => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...msg }) + '\\n')
const loaded = new Set()

const server = createServer(async (req, res) => {
  const method = req.method === 'POST' && req.url.split('/').at(-1)
  if (method !== 'GetCascadeTrajectorySteps' && method !== 'GetCascadeTrajectory') {
    res.writeHead(404).end(JSON.stringify({ message: 'Unknown method' }))
    return
  }
  const chunks = []
  for await (const chunk of req) chunks.push(chunk)
  const params = JSON.parse(Buffer.concat(chunks).toString())
  appendFileSync(callsFile, JSON.stringify({ method, params }) + '\\n')
  const state = JSON.parse(readFileSync(dir + '/native.json', 'utf8'))
  const entry = state[params.cascadeId]
  if (method === 'GetCascadeTrajectorySteps') {
    if (entry?.stepsRequireLoad && !loaded.has(params.cascadeId)) {
      res.writeHead(404).end(JSON.stringify({ code: 'not_found', message: 'trajectory not found' }))
      return
    }
    const offset = params.stepOffset ?? 0
    res.end(JSON.stringify({ steps: (entry?.steps || []).slice(offset, offset + 8) }))
    return
  }
  res.end(JSON.stringify({
    status: 'CASCADE_RUN_STATUS_IDLE',
    trajectory: { cascadeId: params.cascadeId, steps: entry?.steps || [] },
  }))
})

await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
writeFileSync(logFile, 'Language server listening on random port at ' + server.address().port + ' for HTTP\\n')

const rl = createInterface({ input: process.stdin })
rl.on('line', async (line) => {
  const req = JSON.parse(line)
  appendFileSync(callsFile, JSON.stringify({ method: 'acp:' + req.method, params: req.params }) + '\\n')
  if (req.id === undefined) return
  if (req.method === 'initialize') {
    send({ id: req.id, result: { protocolVersion: 1, agentInfo: { version: '1.6.0' } } })
    return
  }
  if (req.method === 'session/resume' && req.params?.sessionId) {
    writeFileSync(dir + '/resume-held', '')
    while (!existsSync(dir + '/release-resume')) await new Promise((resolve) => setTimeout(resolve, 15))
    loaded.add(req.params.sessionId)
  }
  send({ id: req.id, result: {} })
})
rl.on('close', () => server.close(() => process.exit(0)))
`

function makeStep(index, content, extra = {}) {
  return {
    step_index: index,
    type: 'PLANNER_RESPONSE',
    source: 'MODEL',
    status: 'DONE',
    created_at: `2026-12-16T10:00:${String(index % 60).padStart(2, '0')}Z`,
    content,
    ...extra,
  }
}

function writeHugeTranscript(agyDir, rawId, count = 4200, padSize = 4200) {
  const logs = join(agyDir, 'brain', rawId, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const file = join(logs, 'transcript_full.jsonl')
  const pad = 'h'.repeat(padSize)
  const fd = openSync(file, 'w')
  try {
    let chunk = ''
    for (let i = 0; i < count; i++) {
      const step = i % 100 === 0
        ? makeStep(i, `<USER_REQUEST>\nPrompt ${i}\n</USER_REQUEST>`, { type: 'USER_INPUT', source: 'USER_EXPLICIT' })
        : makeStep(i, `Reply ${i} ${pad}`)
      chunk += `${JSON.stringify(step)}\n`
      if (chunk.length >= 1 << 20) {
        writeSync(fd, chunk)
        chunk = ''
      }
    }
    if (chunk) writeSync(fd, chunk)
  } finally {
    closeSync(fd)
  }
  assert.ok(statSync(file).size > 16 * 1024 * 1024, 'test transcript must exceed the 16 MiB huge-read threshold')
  return file
}

test('slow native error ensureSessionLoaded does not stall foreground items past the bounded wait and pushes the error asynchronously', { timeout: 20_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-native-error-wait-'))
  const agyDir = join(home, 'config')
  mkdirSync(agyDir, { recursive: true })
  const rawId = '88888888-7777-4666-8555-444444444444'
  const sid = `agy-${rawId}`
  const baseSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: '2026-12-16T10:00:00Z', content: 'Please answer.' },
    makeStep(1, 'First answer.', { created_at: '2026-12-16T10:00:01Z' }),
    makeStep(2, 'Second answer.', { created_at: '2026-12-16T10:00:02Z' }),
  ]
  writeTranscriptSteps(agyDir, rawId, baseSteps)
  // Summary step_count (4) exceeds exported steps (0..2): readNativeError must fetch native step 3.
  upsertSummary(agyDir, rawId, home, { stepCount: 4 })

  const nativeStep = (step) => ({
    type: `CORTEX_STEP_TYPE_${step.type}`,
    status: 'CORTEX_STEP_STATUS_DONE',
    metadata: {
      source: step.type === 'USER_INPUT' ? 'CORTEX_STEP_SOURCE_USER_EXPLICIT' : 'MODEL',
      createdAt: step.created_at,
    },
    ...(step.type === 'USER_INPUT' ? { userInput: { items: [{ text: step.content }] } } : {}),
    ...(step.type === 'PLANNER_RESPONSE' ? { plannerResponse: { response: step.content } } : {}),
  })
  writeFileSync(join(home, 'native.json'), JSON.stringify({
    [rawId]: {
      stepsRequireLoad: true,
      steps: [
        ...baseSteps.map(nativeStep),
        {
          type: 'CORTEX_STEP_TYPE_ERROR_MESSAGE',
          status: 'CORTEX_STEP_STATUS_DONE',
          metadata: { createdAt: '2026-12-16T10:00:03Z' },
          errorMessage: { error: { userErrorMessage: 'Rate limit exceeded' } },
        },
      ],
    },
  }))
  writeFileSync(join(home, 'calls.jsonl'), '')
  const fakeScript = join(home, 'fake-acp.mjs')
  writeFileSync(fakeScript, SLOW_LOAD_FAKE_ACP)

  const node = await startFakeNode(t, { features: ['assistant_pids'] })
  const runtime = createAgyRuntime({
    home,
    agyDir,
    agyBin: process.execPath,
    agyArgs: [fakeScript, home],
    personadBin: '/missing',
    socketPath: node.path,
    nativeErrorWaitMs: 120,
    sharedAcpIdleMs: 5_000,
    promptInactivityMs: 0,
    log: () => {},
  })
  t.after(async () => {
    await runtime.stop()
    rmSync(home, { recursive: true, force: true })
  })
  await runtime.start()
  await node.ready
  await until('session listed', () => node.last('runtime.sessions')?.sessions?.some((s) => s.session_id === sid), SLOW)

  const startedAt = performance.now()
  const itemsRequest = node.peer.call('session.items', { session_id: sid })
  itemsRequest.catch(() => {})
  const outcome = await Promise.race([
    itemsRequest.then((page) => ({ page })),
    new Promise((resolve) => setTimeout(() => resolve({ timedOut: true }), 2000)),
  ])
  if (outcome.timedOut) writeFileSync(join(home, 'release-resume'), 'released after timeout')
  assert.ok(!outcome.timedOut, 'foreground session.items must not wait for slow readNativeError/ensureSessionLoaded')
  const elapsed = performance.now() - startedAt
  assert.ok(elapsed < 1500, `session.items must return near nativeErrorWaitMs instead of stalling, took ${elapsed.toFixed(1)}ms`)
  assert.equal(outcome.page.items.some((item) => item.text === 'API Error: Rate limit exceeded'), false,
    'the bounded foreground response returns the current exported transcript before the native error resolves')
  await until('readNativeError reached the slow ensureSessionLoaded', () => existsSync(join(home, 'resume-held')), 5000)

  const pushesBefore = node.all('session.items').length
  const sessionsBefore = node.all('runtime.sessions').length
  await node.peer.call('session.watch', { session_id: sid, since_seq: 0 })

  writeFileSync(join(home, 'release-resume'), 'go')
  await until('native error pushed asynchronously to the watched session', () =>
    node.all('session.items').slice(pushesBefore).some((batch) =>
      (batch.items ?? []).some((item) => item.text === 'API Error: Rate limit exceeded')), 5000)
  await until('runtime.sessions refreshed after the async native error', () =>
    node.all('runtime.sessions').length > sessionsBefore, 5000)

  const strict = await node.peer.call('session.items', { session_id: sid, strict_read: true })
  assert.ok(strict.items.some((item) => item.text === 'API Error: Rate limit exceeded'),
    'later strict reads include the recovered native error')
})

test('foreground high-priority huge transcript read is not starved behind an in-flight low-priority huge read', { timeout: 30_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-huge-preempt-'))
  const agyDir = join(home, 'agy')
  const bgId = '91919191-9191-4191-8191-000000000001'
  const fgId = '91919191-9191-4191-8191-000000000002'
  const bgFile = writeHugeTranscript(agyDir, bgId)
  const fgFile = writeHugeTranscript(agyDir, fgId)
  const bgBrain = join(agyDir, 'brain', bgId)
  const fgBrain = join(agyDir, 'brain', fgId)

  const bgEntered = Promise.withResolvers()
  const releaseBg = Promise.withResolvers()
  let bgReleased = false
  let holdBg = true
  let bgAttempts = 0
  let activeHuge = 0
  let peakHuge = 0
  let fgEnteredBeforeBgRelease = false
  const origReadFile = fsPromises.readFile
  fsPromises.readFile = async function (p, ...args) {
    const signal = args[0] && typeof args[0] === 'object' ? args[0].signal : undefined
    const huge = p === bgFile || p === fgFile
    if (p === bgFile) bgAttempts++
    if (huge) {
      activeHuge++
      peakHuge = Math.max(peakHuge, activeHuge)
    }
    try {
      if (p === bgFile && holdBg) {
        holdBg = false
        bgEntered.resolve()
        await new Promise((resolve, reject) => {
          let done = false
          const finish = (err) => {
            if (done) return
            done = true
            signal?.removeEventListener('abort', onAbort)
            if (err) reject(err)
            else resolve()
          }
          const onAbort = () => finish(signal.reason instanceof Error
            ? signal.reason
            : Object.assign(new Error('aborted'), { name: 'AbortError' }))
          if (signal?.aborted) return onAbort()
          signal?.addEventListener('abort', onAbort, { once: true })
          releaseBg.promise.then(() => finish())
        })
        if (signal?.aborted) throw signal.reason
      }
      if (p === fgFile && !bgReleased) fgEnteredBeforeBgRelease = true
      return await origReadFile.call(this, p, ...args)
    } finally {
      if (huge) activeHuge--
    }
  }
  syncBuiltinESMExports()
  t.after(() => {
    releaseBg.resolve()
    fsPromises.readFile = origReadFile
    syncBuiltinESMExports()
    rmSync(home, { recursive: true, force: true })
  })

  const bgRead = readTranscriptAsync(bgBrain, true, { priority: 'low' })
  bgRead.catch(() => {})
  let fgRead
  try {
    await bgEntered.promise
    fgRead = readTranscriptAsync(fgBrain, true, { priority: 'interactive' })
    const outcome = await Promise.race([
      fgRead.then((transcript) => ({ transcript })),
      new Promise((resolve) => setTimeout(() => resolve({ timedOut: true }), 3000)),
    ])
    assert.ok(!outcome.timedOut, 'foreground interactive huge read must preempt the low-priority background huge read')
    assert.equal(outcome.transcript.steps.length, 4200)
    assert.equal(fgEnteredBeforeBgRelease, true, 'foreground huge read must start before the held background read is released')
    assert.equal(peakHuge, 1, 'at most one huge transcript read may be active at a time')
  } finally {
    bgReleased = true
    releaseBg.resolve()
  }
  const [bgTranscript] = await Promise.all([bgRead, fgRead])
  assert.equal(bgTranscript.steps.length, 4200, 'the preempted background read must resume transparently and return full data')
  assert.ok(bgAttempts >= 2, `background read should retry after preemption (attempts: ${bgAttempts})`)
})
