import assert from 'node:assert/strict'
import { appendFileSync, chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createAgyRuntime } from '../lib/runtime.js'

const RAW = '33333333-4444-4555-8666-777777777777'
const SESSION = `agy-${RAW}`
const AT = '2026-12-01T01:00:00Z'
const POLL_MS = 20
const DEFAULT_QUIET_MS = 600_000

async function setupFixture(t, { promptHandler, summaryStepCount = 2, runtimeOptions = {} }) {
  const dir = mkdtempSync(join(tmpdir(), 'agy-turn-completion-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const agyDir = join(dir, 'agy')
  const cwd = join(dir, 'work')
  const brainDir = join(agyDir, 'brain', RAW)
  const logsDir = join(brainDir, '.system_generated', 'logs')
  const cacheDir = join(agyDir, 'cache')
  mkdirSync(logsDir, { recursive: true })
  mkdirSync(cacheDir, { recursive: true })
  mkdirSync(cwd, { recursive: true })

  const transcriptPath = join(logsDir, 'transcript_full.jsonl')
  const completionPath = join(brainDir, '.persona-turn-completion')
  const steeredPath = join(brainDir, '.persona-steered-inputs')
  const promptsLogPath = join(dir, 'prompts.jsonl')
  const initialSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: '<USER_REQUEST>\nhi\n</USER_REQUEST>' },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: 'Before compaction.', input_tokens: 4000, cache_read_tokens: 246000, output_tokens: 100 },
  ]
  writeFileSync(transcriptPath, initialSteps.map((s) => JSON.stringify(s)).join('\n') + '\n')

  const dbPath = join(agyDir, 'conversation_summaries.db')
  const db = new DatabaseSync(dbPath)
  db.exec('CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle NUMERIC, killed NUMERIC, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
  db.prepare('INSERT INTO conversation_summaries VALUES (?, ?, 0, 0, ?, ?, ?, ?)').run(
    RAW, 'CASCADE_RUN_STATUS_IDLE', summaryStepCount, 'Turn Completion Test', JSON.stringify([`file://${cwd}`]), AT,
  )
  db.close()

  writeFileSync(join(cacheDir, 'conversation_metadata.json'), JSON.stringify({
    conversations: { [RAW]: { title: 'Turn Completion Test', workspace: cwd, last_modified: AT } },
  }))

  const fakeScriptPath = join(dir, 'fake-agy.mjs')
  const fakeBin = join(dir, 'fake-agy')
  const fakeScript = `import { appendFileSync, existsSync } from 'node:fs'
import { createInterface } from 'node:readline'
import { DatabaseSync } from 'node:sqlite'

if (process.argv.includes('models')) { console.log('test-model\\tTest Model'); process.exit(0) }
const send = (msg) => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...msg }) + '\\n')
const rl = createInterface({ input: process.stdin })
let promptIndex = 0
let firstPromptId
let firstCancelled = false
const ctx = {
  rawId: ${JSON.stringify(RAW)},
  transcriptPath: ${JSON.stringify(transcriptPath)},
  promptsLogPath: ${JSON.stringify(promptsLogPath)},
  dbPath: ${JSON.stringify(dbPath)},
  appendFileSync,
  existsSync,
  DatabaseSync,
  onceFlag: (suffix, fn) => {
    const timer = setInterval(() => {
      if (!existsSync(ctx.transcriptPath + suffix)) return
      clearInterval(timer)
      fn()
    }, 15)
  },
}
rl.on('line', (line) => {
  if (!line.trim()) return
  const msg = JSON.parse(line)
  if (msg.method === 'initialize') return send({ id: msg.id, result: { protocolVersion: 1 } })
  if (msg.method === 'session/load' || msg.method === 'session/resume') {
    return send({ id: msg.id, result: { currentModeId: 'bypassPermissions' } })
  }
  if (msg.method === 'session/prompt') {
    const idx = promptIndex++
    if (idx === 0) firstPromptId = msg.id
    const text = (msg.params?.prompt || []).filter((b) => b.type === 'text').map((b) => b.text || '').join('\\n').trim()
    const handle = ${promptHandler.toString()}
    return handle({ msg, idx, text, send, ctx })
  }
  if (msg.method === 'session/cancel') {
    if (firstPromptId !== undefined && !firstCancelled) {
      firstCancelled = true
      return send({ id: firstPromptId, result: { stopReason: 'cancelled' } })
    }
    return send({ id: msg.id, result: {} })
  }
  send({ id: msg.id, result: {} })
})
`
  writeFileSync(fakeScriptPath, fakeScript)
  writeFileSync(fakeBin, `#!/bin/sh\nexec "${process.execPath}" "${fakeScriptPath}" "$@"\n`)
  chmodSync(fakeBin, 0o755)

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    home: dir,
    agyDir,
    agyBin: fakeBin,
    socketPath: node.path,
    exportPollMs: POLL_MS,
    quietSettleMs: DEFAULT_QUIET_MS,
    promptInactivityMs: 0,
    transient401RetryDelayMs: 20,
    retryMs: 50,
    ...runtimeOptions,
  })
  runtime.start()
  t.after(async () => { await runtime.stop() })
  await node.ready

  const row = () => node.last('runtime.sessions')?.sessions?.find((s) => s.session_id === SESSION)
  await until('runtime registered', () => !!row())
  const flag = (suffix) => writeFileSync(transcriptPath + suffix, '')
  const receipt = () => (existsSync(completionPath) ? readFileSync(completionPath, 'utf8').trim() : '')
  const steeredEntries = () => (existsSync(steeredPath) ? JSON.parse(readFileSync(steeredPath, 'utf8')) : [])
  const loggedPrompts = () => (existsSync(promptsLogPath)
    ? readFileSync(promptsLogPath, 'utf8').trim().split('\n').filter(Boolean).map((l) => JSON.parse(l))
    : [])
  return {
    node, runtime, row, brainDir, transcriptPath, completionPath, steeredPath, dbPath,
    flag, receipt, steeredEntries, loggedPrompts,
  }
}

function compactHeldPromptHandler({ msg, idx, text, send, ctx }) {
  const at = () => new Date().toISOString()
  const step = (s) => ctx.appendFileSync(ctx.transcriptPath, JSON.stringify({ created_at: at(), ...s }) + '\n')
  if (idx === 0) {
    globalThis.nextStep = 2
    globalThis.compactAnswered = false
    if (!ctx.existsSync(ctx.transcriptPath + '.skip-compact-input')) {
      step({ step_index: globalThis.nextStep++, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', content: `<USER_REQUEST>\n${text}\n</USER_REQUEST>` })
    }
    ctx.onceFlag('.checkpoint', () => {
      step({ step_index: globalThis.nextStep++, type: 'CHECKPOINT', source: 'SYSTEM', status: 'DONE', content: '# Resuming from compaction', input_tokens: 3000, cache_read_tokens: 2000, output_tokens: 500 })
      ctx.onceFlag('.work', () => {
        // Post-checkpoint tool work completes with zero running background tasks, while /compact stays open.
        step({ step_index: globalThis.nextStep++, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', content: '', tool_calls: [{ name: 'run_command', args: { CommandLine: 'pwd' } }] })
        step({ step_index: globalThis.nextStep++, type: 'GENERIC', source: 'MODEL', status: 'DONE', content: '/tmp/work' })
      })
      ctx.onceFlag('.release', () => {
        globalThis.compactAnswered = true
        send({ id: msg.id, result: { stopReason: 'end_turn' } })
      })
    })
    return
  }
  ctx.appendFileSync(ctx.promptsLogPath, JSON.stringify({ idx, text, compactOpen: !globalThis.compactAnswered }) + '\n')
  step({ step_index: globalThis.nextStep++, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', content: `<USER_REQUEST>\n${text}\n</USER_REQUEST>` })
  const reply = `Reply ${idx}: ${text}`
  step({ step_index: globalThis.nextStep++, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', content: reply })
  if (idx === 1 || !ctx.existsSync(ctx.transcriptPath + '.no-stream-cont')) {
    send({
      method: 'session/update',
      params: { sessionId: msg.params.sessionId, update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: reply } } },
    })
  }
  send({ id: msg.id, result: { stopReason: 'end_turn' } })
}

test('silent /compact omitting USER_INPUT is cancelled at its checkpoint and later messages open fresh turns', async (t) => {
  const fx = await setupFixture(t, { promptHandler: compactHeldPromptHandler })
  fx.flag('.skip-compact-input')
  fx.flag('.no-stream-cont')

  await fx.node.peer.call('session.send', { session_id: SESSION, text: '/compact', silent_compaction: true })
  await until('compaction running', () => fx.row()?.compaction?.state === 'running')
  assert.equal(fx.receipt(), '', 'starting compaction clears the old completion receipt')

  fx.flag('.checkpoint')
  await until('checkpoint observed', () => fx.node.all('session.compaction.checkpoint').length === 1)
  // A standalone silent compaction is cancelled at its checkpoint (upstream #32955).
  await until('maintenance prompt cancelled at checkpoint', () => fx.node.all('session.compaction.settled').length === 1)

  const first = await fx.node.peer.call('session.send', {
    session_id: SESSION, text: 'first follow-up', client_msg_id: 'msg-1',
  })
  assert.notEqual(first.queued, true, 'after the standalone compaction ends the follow-up opens its own turn')
  await until('first follow-up settles with completion receipt', () =>
    fx.row()?.status === 'done' && fx.receipt().length > 64 && fx.row()?.last_text === 'Reply 1: first follow-up',
  )
  const firstReceipt = fx.receipt()
  assert.deepEqual(fx.steeredEntries(), [], 'a fresh turn must not be recorded as a queued steer')

  const second = await fx.node.peer.call('session.send', {
    session_id: SESSION, text: 'second message', client_msg_id: 'msg-2',
  })
  assert.notEqual(second.queued, true)
  await until('second turn settles with a new receipt even without streamed text chunks', () =>
    fx.row()?.status === 'done' && fx.receipt() && fx.receipt() !== firstReceipt && fx.row()?.last_text === 'Reply 2: second message',
  )
  const secondReceipt = fx.receipt()

  const third = await fx.node.peer.call('session.send', {
    session_id: SESSION, text: 'third message', client_msg_id: 'msg-3',
  })
  assert.notEqual(third.queued, true)
  await until('third turn settles with a distinct receipt', () =>
    fx.row()?.status === 'done' && fx.receipt() && fx.receipt() !== secondReceipt && fx.row()?.last_text === 'Reply 3: third message',
  )
  assert.deepEqual(fx.steeredEntries(), [], 'no fresh turn may be appended to .persona-steered-inputs')

  const page = await fx.node.peer.call('session.items', { session_id: SESSION, limit: 50 })
  assert.equal(page.items.find((it) => it.client_msg_id === 'msg-1')?.queued, undefined)
  assert.equal(page.items.find((it) => it.client_msg_id === 'msg-2')?.queued, undefined)
  assert.equal(page.items.find((it) => it.client_msg_id === 'msg-3')?.queued, undefined)
  const turnEnds = page.items.filter((it) => it.kind === 'turn_duration' && it.turn_duration?.source === 'agy_turn_end')
  assert.ok(turnEnds.length >= 3, `expected separate turn_duration boundaries for each reply, got ${turnEnds.length}`)

  await until('runtime drains after the standalone compaction', () => fx.runtime.idle())
  assert.equal(fx.node.all('session.compaction.settled').length, 1)
})

test('explicit /compact exporting USER_INPUT with held prompt settles steered reply under 10-minute default quietSettleMs', async (t) => {
  const fx = await setupFixture(t, { promptHandler: compactHeldPromptHandler })

  await fx.node.peer.call('session.send', { session_id: SESSION, text: '/compact keep decisions' })
  await until('compaction running', () => fx.row()?.compaction?.state === 'running')

  fx.flag('.checkpoint')
  await until('explicit compaction settled at checkpoint', () => fx.node.all('session.compaction.settled').length === 1)

  fx.flag('.work')
  await fx.node.peer.call('session.send', {
    session_id: SESSION, text: 'after checkpoint', client_msg_id: 'exp-1',
  })
  await until('steered reply settles immediately with default 10-minute quietSettleMs', () =>
    fx.row()?.status === 'done' && fx.receipt().length > 64 && fx.row()?.last_text === 'Reply 1: after checkpoint',
  )
  const firstReceipt = fx.receipt()

  const msg2 = await fx.node.peer.call('session.send', {
    session_id: SESSION, text: 'fresh turn', client_msg_id: 'exp-2',
  })
  assert.notEqual(msg2.queued, true)
  await until('fresh turn settles and refreshes completion receipt', () =>
    fx.row()?.status === 'done' && fx.receipt() && fx.receipt() !== firstReceipt && fx.row()?.last_text === 'Reply 2: fresh turn',
  )
  assert.deepEqual(fx.steeredEntries().map((e) => e.clientMsgId), ['exp-1'])

  const page = await fx.node.peer.call('session.items', { session_id: SESSION, limit: 50 })
  assert.equal(page.items.find((it) => it.client_msg_id === 'exp-2')?.queued, undefined)

  fx.flag('.release')
  await until('runtime drains after held compaction ends', () => fx.runtime.idle())
})

test('held prompt settles within bgWaitGraceMs after all background tasks end once native summary is idle', async (t) => {
  let virtualNow = 0
  const fx = await setupFixture(t, {
    promptHandler: ({ msg, idx, text, send, ctx }) => {
      if (idx === 0) {
        // Never answer the first session/prompt; stream the reply after background task finishes.
        ctx.onceFlag('.stream', () => {
          send({
            method: 'session/update',
            params: { sessionId: msg.params.sessionId, update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'All background tasks finished.' } } },
          })
        })
        return
      }
      const at = new Date().toISOString()
      const step = (s) => ctx.appendFileSync(ctx.transcriptPath, JSON.stringify({ created_at: at, ...s }) + '\n')
      step({ step_index: 8, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', content: `<USER_REQUEST>\n${text}\n</USER_REQUEST>` })
      step({ step_index: 9, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', content: 'Fresh continuation reply.' })
      send({
        method: 'session/update',
        params: { sessionId: msg.params.sessionId, update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'Fresh continuation reply.' } } },
      })
      send({ id: msg.id, result: { stopReason: 'end_turn' } })
    },
    runtimeOptions: { bgWaitGraceMs: 5_000, quietSettleMs: DEFAULT_QUIET_MS, workClock: () => virtualNow },
  })

  await fx.node.peer.call('session.watch', { session_id: SESSION, since_seq: 0 })
  t.mock.timers.enable({ apis: ['setInterval'] })

  await fx.node.peer.call('session.send', { session_id: SESSION, text: 'run task and report' })
  await until('turn is working', () => fx.row()?.status === 'working')

  const at = new Date().toISOString()
  const taskId = `${RAW}/task-4`
  const steps = [
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: at, content: '<USER_REQUEST>\nrun task and report\n</USER_REQUEST>' },
    { step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: at, tool_calls: [{ name: 'run_command', args: { CommandLine: 'check' } }] },
    { step_index: 4, type: 'GENERIC', source: 'MODEL', status: 'RUNNING', created_at: at, content: `Created At: ${at}\nTool is running as a background task with task id: ${taskId}\nTask Description: check` },
    { step_index: 5, type: 'SYSTEM_MESSAGE', source: 'SYSTEM', status: 'DONE', created_at: at, content: `<SYSTEM_MESSAGE>\n[Message] timestamp=${at} sender=${taskId} priority=MESSAGE_PRIORITY_HIGH content=Task id "${taskId}" finished with result: OK\n</SYSTEM_MESSAGE>` },
    { step_index: 6, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: at, content: 'All background tasks finished.' },
  ]
  appendFileSync(fx.transcriptPath, steps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  fx.flag('.stream')
  await until('streamed reply arrived', () => fx.node.last('session.delta')?.text === 'All background tasks finished.')

  // Update native summary to CASCADE_RUN_STATUS_IDLE past step 6; runningAll is empty.
  const db = new DatabaseSync(fx.dbPath)
  db.exec('PRAGMA busy_timeout = 5000')
  db.prepare('UPDATE conversation_summaries SET status = ?, not_fully_idle = 0, step_count = ?, last_modified_time = ? WHERE conversation_id = ?')
    .run('CASCADE_RUN_STATUS_IDLE', 7, at, RAW)
  db.close()

  // Advance only bgWaitGraceMs (5s), nowhere near quietSettleMs (10m).
  virtualNow += 5_000
  t.mock.timers.tick(POLL_MS)

  await until('settled via idle native summary within bgWaitGraceMs', () =>
    fx.row()?.status === 'done' && fx.receipt().length > 64,
  )
  assert.equal(fx.row()?.background, undefined, 'no running background tasks remain')

  // Next normal message opens a fresh turn without creating .persona-steered-inputs.
  const next = await fx.node.peer.call('session.send', {
    session_id: SESSION, text: 'next question', client_msg_id: 'after-bg-idle',
  })
  assert.notEqual(next.queued, true)
  await until('continuation turn finishes cleanly', () => fx.row()?.status === 'done' && fx.row()?.last_text === 'Fresh continuation reply.')
  assert.equal(existsSync(fx.steeredPath), false, 'continuation after settled foreground must not write .persona-steered-inputs')
  const page = await fx.node.peer.call('session.items', { session_id: SESSION, limit: 50 })
  assert.equal(page.items.find((it) => it.client_msg_id === 'after-bg-idle')?.queued, undefined)
})

test('early end_turn on a steered request does not settle prematurely when ACP resumes streaming', async (t) => {
  let virtualNow = 0
  const fx = await setupFixture(t, {
    promptHandler: ({ msg, idx, send, ctx }) => {
      if (idx === 0) return // Held prompt.
      // Answer steered prompt immediately as an early ack, then emit a thought chunk before the real answer.
      send({ id: msg.id, result: { stopReason: 'end_turn' } })
      ctx.onceFlag('.resume-stream', () => {
        send({
          method: 'session/update',
          params: { sessionId: msg.params.sessionId, update: { sessionUpdate: 'agent_thought_chunk', content: { type: 'text', text: 'Still working on steer...' } } },
        })
      })
    },
    runtimeOptions: { bgWaitGraceMs: 5_000, quietSettleMs: DEFAULT_QUIET_MS, workClock: () => virtualNow },
  })

  await fx.node.peer.call('session.watch', { session_id: SESSION, since_seq: 0 })
  t.mock.timers.enable({ apis: ['setInterval'] })

  await fx.node.peer.call('session.send', { session_id: SESSION, text: 'initial request' })
  await until('initial turn working', () => fx.row()?.status === 'working')
  const at = new Date().toISOString()
  appendFileSync(fx.transcriptPath, [
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: at, content: '<USER_REQUEST>\ninitial request\n</USER_REQUEST>' },
    { step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: at, content: 'Partial reply.' },
  ].map((s) => JSON.stringify(s)).join('\n') + '\n')

  await fx.node.peer.call('session.send', { session_id: SESSION, text: 'mid-turn steer', steer: true })
  // Advance virtual clock before ACP emits a resumed thought chunk so markForeground clears latestPromptEndedAt.
  virtualNow += 10
  fx.flag('.resume-stream')
  await until('resumed thought arrives', () =>
    fx.node.all('session.items').some((ev) => ev?.items?.some((it) => it.kind === 'thinking' && it.text.includes('Still working on steer'))),
  )

  appendFileSync(fx.transcriptPath, [
    { step_index: 4, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: at, content: '<USER_REQUEST>\nmid-turn steer\n</USER_REQUEST>' },
    { step_index: 5, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: at, content: 'Intermediate exported reply.' },
  ].map((s) => JSON.stringify(s)).join('\n') + '\n')

  virtualNow += 100
  t.mock.timers.tick(POLL_MS)
  assert.equal(fx.receipt(), '', 'renewed foreground activity must cancel early latestPromptEndedAt settlement')
  assert.equal(fx.row()?.status, 'working')
})
