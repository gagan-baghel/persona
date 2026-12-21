import assert from 'node:assert/strict'
import { appendFileSync, chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { FOREGROUND_LIMIT_MS, PROBE_MS, unknownOutcomeText } from '../lib/work-progress.js'
import { readTranscript } from '../lib/map.js'
import { createAgyRuntime } from '../lib/runtime.js'

const RAW = '11111111-2222-4333-8444-555555555555'
const SESSION = `agy-${RAW}`
const AT = '2026-11-27T01:00:00Z'
const POLL_MS = 20
const QUIET_MS = 600_000
const REPLY = 'All checks passed. The build is still running.'
const PREFIX = 'All checks passed.'

async function setupRuntime(t, { promptHandler, scenario = {}, rewound = false, options = {} }) {
  const dir = mkdtempSync(join(tmpdir(), 'agy-quiet-settle-'))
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
  const callsPath = join(dir, 'calls.jsonl')
  writeFileSync(callsPath, '')
  const initialSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: '<USER_REQUEST>\nhi\n</USER_REQUEST>' },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: 'Earlier reply.', input_tokens: 4000, cache_read_tokens: 246000, output_tokens: 100 },
  ]
  const initialExport = initialSteps.map((s) => JSON.stringify(s)).join('\n') + '\n'
  writeFileSync(transcriptPath, initialExport)
  if (rewound) {
    appendFileSync(transcriptPath, JSON.stringify({ ...initialSteps[1], created_at: '2026-11-28T01:00:00Z', content: 'Replacement reply.' }) + '\n')
  }

  const dbPath = join(agyDir, 'conversation_summaries.db')
  const db = new DatabaseSync(dbPath)
  db.exec('CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle NUMERIC, killed NUMERIC, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
  db.prepare('INSERT INTO conversation_summaries VALUES (?, ?, 0, 0, ?, ?, ?, ?)').run(RAW, 'CASCADE_RUN_STATUS_IDLE', initialSteps.length, 'Quiet Test', JSON.stringify([`file://${cwd}`]), AT)
  db.close()

  writeFileSync(join(cacheDir, 'conversation_metadata.json'), JSON.stringify({
    conversations: { [RAW]: { title: 'Quiet Test', workspace: cwd, last_modified: AT } },
  }))

  const fakeScriptPath = join(dir, 'fake-agy.mjs')
  const fakeBin = join(dir, 'fake-agy')
  const fakeScript = `import { appendFileSync, existsSync } from 'node:fs'
import { createInterface } from 'node:readline'

if (process.argv.includes('models')) { console.log('test-model\\tTest Model'); process.exit(0) }
const send = (msg) => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...msg }) + '\\n')
const rl = createInterface({ input: process.stdin })
let promptIndex = 0
const ctx = { rawId: ${JSON.stringify(RAW)}, transcriptPath: ${JSON.stringify(transcriptPath)}, scenario: ${JSON.stringify(scenario)}, appendFileSync,
  waitForRelease: (reply) => {
    const check = setInterval(() => {
      if (!existsSync(ctx.transcriptPath + '.release')) return
      clearInterval(check)
      reply()
    }, 20)
  },
}
rl.on('line', (line) => {
  if (!line.trim()) return
  const msg = JSON.parse(line)
  if (msg.method) appendFileSync(${JSON.stringify(callsPath)}, JSON.stringify(msg.method) + '\\n')
  if (msg.method === 'initialize') return send({ id: msg.id, result: { protocolVersion: 1 } })
  if (msg.method === 'session/load') return send({ id: msg.id, result: { currentModeId: 'bypassPermissions' } })
  if (msg.method === 'session/prompt') {
    const idx = promptIndex++
    const text = (msg.params?.prompt || []).map((b) => b.text || '').join('\\n').trim()
    const handle = ${promptHandler.toString()}
    return handle({ msg, idx, text, send, ctx })
  }
  send({ id: msg.id, result: {} })
})
`
  writeFileSync(fakeScriptPath, fakeScript)
  writeFileSync(fakeBin, `#!/bin/sh\nexec "${process.execPath}" "${fakeScriptPath}" "$@"\n`)
  chmodSync(fakeBin, 0o755)

  const node = await startFakeNode(t)
  const runtimeOptions = {
    home: dir,
    agyDir,
    agyBin: fakeBin,
    socketPath: node.path,
    exportPollMs: POLL_MS,
    transient401RetryDelayMs: 20,
    retryMs: 50,
    promptInactivityMs: 600_000,
    ...options,
  }
  const startRuntime = () => {
    const runtime = createAgyRuntime(runtimeOptions)
    runtime.start()
    t.after(() => runtime.stop())
    return runtime
  }
  const runtime = startRuntime()
  await node.ready
  const row = () => node.last('runtime.sessions')?.sessions?.find((s) => s.session_id === SESSION)
  await until('runtime registered', () => !!row())
  return {
    node, row, brainDir, transcriptPath, completionPath, initialExport,
    calls: () => readFileSync(callsPath, 'utf8').split('\n').filter(Boolean).map(JSON.parse),
    release: () => writeFileSync(transcriptPath + '.release', ''),
    restart: async () => {
      await runtime.stop()
      const before = node.all('runtime.sessions').length
      startRuntime()
      await until('a fresh runtime published its session list', () => node.all('runtime.sessions').length > before)
    },
  }
}

// The native prompt stays open for the entire test, including when a second input is steered into it.
function holdPrompt({ msg, idx, send, ctx }) {
  const sessionId = msg.params.sessionId
  const { chunk, thought, ask, heartbeat } = ctx.scenario
  if (idx !== 0) {
    if (heartbeat) send({ method: 'session/update', params: {
      sessionId, update: { sessionUpdate: 'session_info_update', title: 'Heartbeat received' },
    } })
    return
  }
  if (thought) send({ method: 'session/update', params: {
    sessionId, update: { sessionUpdate: 'agent_thought_chunk', content: { type: 'text', text: thought } },
  } })
  if (chunk) send({ method: 'session/update', params: {
    sessionId, update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: chunk } },
  } })
  if (ask === 'permission') send({ id: 'perm-1', method: 'session/request_permission', params: {
    sessionId,
    toolCall: { toolCallId: 'call-1', title: 'Read notes', kind: 'read', rawInput: { path: 'notes.txt' } },
    options: [{ optionId: 'allow', kind: 'allow_once', name: 'Allow' }, { optionId: 'reject', kind: 'reject_once', name: 'Reject' }],
  } })
  if (ask === 'question') send({ id: 'question-1', method: 'elicitation/create', params: {
    sessionId, toolCallId: 'call-1', mode: 'form',
    requestedSchema: { type: 'object', properties: { answer: { type: 'string', title: 'Which check?' } } },
  } })
}

// The first turn starts a background command and ends; the second streams its reply while that command still runs.
function backgroundFromEarlierTurn({ msg, idx, send, ctx }) {
  const at = new Date().toISOString()
  const step = (s) => ctx.appendFileSync(ctx.transcriptPath, JSON.stringify({ created_at: at, ...s }) + '\n')
  const chunk = (text) => send({ method: 'session/update', params: { sessionId: msg.params.sessionId, update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text } } } })
  if (idx === 0) {
    step({ step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', content: '<USER_REQUEST>\nstart the build\n</USER_REQUEST>' })
    step({ step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', tool_calls: [{ name: 'run_command', args: { CommandLine: 'make build' } }] })
    step({ step_index: 4, type: 'GENERIC', source: 'MODEL', status: 'RUNNING', content: `Created At: ${at}\nTool is running as a background task with task id: ${ctx.rawId}/task-4\nTask Description: build` })
    chunk('The build is running.')
    step({ step_index: 5, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', content: 'The build is running.' })
    return send({ id: msg.id, result: { stopReason: 'end_turn' } })
  }
  if (idx === 1) {
    step({ step_index: 6, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', content: '<USER_REQUEST>\nanything else?\n</USER_REQUEST>' })
    chunk('Nothing else for now.')
    step({ step_index: 7, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', content: 'Nothing else for now.' })
    return ctx.waitForRelease(() => send({ id: msg.id, result: { stopReason: 'end_turn' } }))
  }
  send({ id: msg.id, result: { stopReason: 'end_turn' } })
}

const input = (step_index, content = 'check') => ({ step_index, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', content })
const reply = (step_index, content = REPLY) => ({ step_index, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', content })

async function startHeldPrompt(t, { chunk, thought, ask, heartbeat, rewound, quietSettleMs = QUIET_MS, probe = 0, log, promptHandler = holdPrompt } = {}) {
  let elapsed = 0
  const fx = await setupRuntime(t, {
    promptHandler, scenario: { chunk, thought, ask, heartbeat }, rewound,
    options: { bgWaitGraceMs: 5_000, quietSettleMs, promptInactivityMs: probe, workClock: () => elapsed, ...(log && { log }) },
  })
  const { node, row, calls, transcriptPath, completionPath } = fx
  if (ask) node.resolve = () => new Promise(() => {})
  await node.peer.call('session.watch', { session_id: SESSION, since_seq: 0 })
  // Drive the export poll and silence threshold after ACP has accepted the input and delivered any stream or ask.
  t.mock.timers.enable({ apis: ['setInterval'] })
  const send = (text, steer = false) => node.peer.call('session.send', { session_id: SESSION, text, steer })
  await send('check')
  await until('ACP is holding the first prompt', () => calls().includes('session/prompt'))
  if (chunk) await until('runtime published the stream', () => node.last('session.delta')?.text === chunk)
  if (ask) {
    await until('open interaction', () => node.asked[0]?.kind === ask)
    await until('interaction is blocked', () => row()?.status === 'blocked')
  } else {
    await until('turn is working', () => row()?.status === 'working')
  }
  const firstRow = node.all('runtime.sessions').length - 1
  const statuses = () => node.all('runtime.sessions').slice(firstRow)
    .map(({ sessions }) => sessions.find((s) => s.session_id === SESSION)?.status)
    .filter((status, index, all) => status !== all[index - 1])
  const poll = (advanceMs) => {
    elapsed += advanceMs
    t.mock.timers.tick(POLL_MS)
  }
  const exportSteps = (...steps) => {
    const created_at = new Date().toISOString()
    appendFileSync(transcriptPath, steps.map((s) => JSON.stringify({ created_at, ...s })).join('\n') + '\n')
  }
  const exportReply = (step = reply(5)) => exportSteps(
    input(2),
    { step_index: 3, type: 'PLANNER_RESPONSE', status: 'DONE', tool_calls: [{ name: 'run_command', args: { CommandLine: 'make build' } }] },
    { step_index: 4, type: 'GENERIC', status: 'RUNNING', content: `Created At: ${new Date().toISOString()}\nTool is running as a background task with task id: ${RAW}/task-4\nTask Description: build` },
    step,
  )
  const receipt = () => readFileSync(completionPath, 'utf8').trim()
  const assertWaiting = (status = 'working') => {
    poll(QUIET_MS)
    assert.equal(receipt(), '', 'the candidate must not write a completion receipt')
    assert.equal(row()?.status, status)
    assert.deepEqual(statuses(), [status])
    assert.ok(!calls().includes('session/cancel'))
  }
  return { ...fx, send, statuses, poll, exportSteps, exportReply, receipt, assertWaiting }
}

function shellStart(fx, stepIndex, task, bytes = '', daemon = false) {
  const tasks = join(fx.brainDir, '.system_generated', 'tasks')
  mkdirSync(tasks, { recursive: true })
  const log = join(tasks, task + '.log')
  writeFileSync(log, bytes)
  fx.exportSteps(
    { step_index: stepIndex, type: 'PLANNER_RESPONSE', status: 'DONE',
      tool_calls: [{ name: 'run_command', args: { CommandLine: 'example-check', IsDaemon: daemon } }] },
    { step_index: stepIndex + 1, type: 'GENERIC', status: 'RUNNING',
      content: `Tool is running as a background task with task id: ${RAW}/${task}\nTask logs are available at: ${log}` },
  )
  return log
}

test('two ten-minute idle timeouts release the turn without feeding queued work to the stalled prompt (#31201)', async (t) => {
  const fx = await startHeldPrompt(t)
  const timeout = step_index => ({ step_index, type: 'ERROR_MESSAGE', status: 'DONE',
    error: 'API error (attempt 1): request failed: stream idle timeout (10m0s): context deadline exceeded' })
  fx.exportSteps(input(2), timeout(3), timeout(4))
  assert.equal((await fx.send('pending follow-up')).queued, true)
  fx.poll(FOREGROUND_LIMIT_MS)
  await until('the stalled conversation offers recovery', () => fx.row()?.turn_error_code === 'context_stalled')
  assert.equal(fx.row().turn_error_kind, 'user')
  assert.equal(fx.row().status, 'idle')
  assert.equal(fx.receipt(), '')
  assert.deepEqual((await fx.node.peer.call('session.queue.edit', { session_id: SESSION, keep: [] })).queue, ['pending follow-up'])
  assert.equal(fx.calls().filter(method => method === 'session/prompt').length, 1)
  assert.ok(!fx.calls().includes('session/cancel'))
})

test('a retry can time out after the foreground was already released (#31201)', async (t) => {
  const fx = await startHeldPrompt(t)
  const error = { type: 'ERROR_MESSAGE', status: 'DONE', error: 'API error (attempt 1): request failed: stream idle timeout (10m0s)' }
  fx.exportSteps(input(2), { ...error, step_index: 3 })
  fx.poll(FOREGROUND_LIMIT_MS)
  await until('first deadline', () => fx.row()?.turn_error === unknownOutcomeText())
  assert.equal(fx.row().turn_error_code, undefined)
  fx.exportSteps({ ...error, step_index: 4, error: error.error.replace('attempt 1', 'attempt 2') })
  fx.poll(4 * 60_000)
  await until('the second timeout ends the retry', () => fx.row()?.turn_error_code === 'context_stalled')
  assert.equal(fx.calls().filter(method => method === 'session/prompt').length, 1)
})

test('a second foreground deadline without a confirmed reply offers a fresh context (#31201)', async (t) => {
  const fx = await startHeldPrompt(t)
  fx.exportSteps(input(2))
  fx.poll(FOREGROUND_LIMIT_MS)
  await until('first deadline', () => fx.row()?.turn_error === unknownOutcomeText())
  assert.equal(fx.row().turn_error_code, undefined)
  fx.poll(FOREGROUND_LIMIT_MS)
  assert.equal(fx.row().turn_error_code, undefined, 'polling one expired request is not a second failure')
  await fx.send('try again')
  await until('second prompt', () => fx.calls().filter(method => method === 'session/prompt').length === 2)
  fx.exportSteps(input(3, 'try again'))
  fx.poll(FOREGROUND_LIMIT_MS)
  await until('second deadline', () => fx.row()?.turn_error_code === 'context_stalled')
  assert.equal(fx.row().turn_error_kind, 'user')
  assert.equal(fx.receipt(), '')
})

test('a late reply separates two foreground deadlines on the same session (#31201)', async (t) => {
  const fx = await startHeldPrompt(t)
  fx.exportSteps(input(2))
  fx.poll(FOREGROUND_LIMIT_MS)
  await until('first deadline', () => fx.row()?.turn_error === unknownOutcomeText())
  fx.exportSteps(reply(3))
  await fx.send('next question')
  await until('next prompt', () => fx.calls().filter(method => method === 'session/prompt').length === 2)
  fx.exportSteps(input(4, 'next question'))
  fx.poll(FOREGROUND_LIMIT_MS)
  await until('another unknown outcome', () => fx.row()?.turn_error === unknownOutcomeText() && fx.row()?.status === 'idle')
  assert.equal(fx.row().turn_error_code, undefined)
})

test('112 identical silent-shell observations release the foreground at 16 minutes without a cancel', async (t) => {
  const logs = []
  const fx = await startHeldPrompt(t, { probe: PROBE_MS, log: line => logs.push(line) })
  fx.exportSteps(input(2))
  const log = shellStart(fx, 3, 'task-4140')
  fx.poll(PROBE_MS)
  assert.equal(fx.receipt(), '')
  assert.equal(fx.row()?.status, 'working')
  await until('the owned shell is sampled once', () => logs.some(line => line.includes('"bytes":0')))
  const probe = logs.map(line => line.includes('"event":"agy_prompt_wait"') ? JSON.parse(line) : null).find(Boolean)
  assert.equal(probe.task, RAW + '/task-4140')
  fx.poll(PROBE_MS)
  await until('the unknown result releases the foreground', () => fx.row()?.status === 'idle' && fx.row().turn_error)
  assert.equal(fx.row().turn_error, unknownOutcomeText())
  assert.equal(fx.row().turn_error_kind, 'user', 'the manager cannot automatically retry an unknown result')
  assert.equal(fx.receipt(), '', 'an unknown result cannot be recorded as a reply')
  for (let sample = 2; sample < 112; sample++) fx.poll(PROBE_MS)
  assert.equal(statSync(log).size, 0)
  assert.deepEqual(fx.statuses(), ['working', 'idle'])
  assert.equal(logs.filter(line => line.includes('"event":"agy_prompt_wait"')).length, 1)
  assert.equal(fx.calls().filter(method => method === 'initialize').length, 1)
  assert.ok(!fx.calls().includes('session/cancel'))
})

test('with probes disabled, log growth, a steer write and a transport heartbeat leave the hard limit in place', async (t) => {
  const fx = await startHeldPrompt(t, { probe: 0, quietSettleMs: 0, heartbeat: true })
  fx.exportSteps(input(2))
  const log = shellStart(fx, 3, 'task-4140')
  fx.poll(FOREGROUND_LIMIT_MS - 1)
  appendFileSync(log, 'background output\n')
  await fx.send('steer near deadline', true)
  await until('the ACP heartbeat was processed', () => fx.row()?.title === 'Heartbeat received')
  assert.equal(fx.row()?.status, 'working')
  fx.poll(1)
  await until('the prompt releases with an unknown result', () => fx.row()?.status === 'idle' && fx.row().turn_error)
  assert.ok(!fx.calls().includes('session/cancel'))
})

// The first ACP prompt never returns. The native process records later inputs only after they arrive over ACP.
function deliverAfterSilentShell({ msg, idx, text, send, ctx }) {
  if (!idx) return
  const step = (step_index, type, content) => ctx.appendFileSync(ctx.transcriptPath, JSON.stringify({
    step_index, type, content, status: 'DONE', created_at: new Date().toISOString(),
  }) + '\n')
  step(6 + idx * 2, 'USER_INPUT', text)
  const response = 'Received ' + text
  step(7 + idx * 2, 'PLANNER_RESPONSE', response)
  send({ method: 'session/update', params: { sessionId: ctx.rawId,
    update: { sessionUpdate: 'agent_message_chunk', content: { text: response } } } })
  ctx.appendFileSync(ctx.transcriptPath.replace('logs/transcript_full.jsonl', 'tasks/task-2.log'), 'still running\n')
  send({ id: msg.id, result: { stopReason: 'end_turn' } })
}

test('verified reply releases ordinary and supervision messages on the same ACP with healthy background work', async (t) => {
  const fx = await startHeldPrompt(t, { probe: PROBE_MS, promptHandler: deliverAfterSilentShell })
  fx.exportSteps(input(2))
  shellStart(fx, 3, 'task-4140')
  const healthy = shellStart(fx, 5, 'task-2', 'started\n', true)
  const send = (text, id) => fx.node.peer.call('session.send', { session_id: SESSION, text, client_msg_id: id })
  assert.equal((await send('ordinary relay', 'ordinary-receipt')).queued, true)
  fx.exportSteps(reply(7))
  fx.poll(QUIET_MS)
  assert.ok(fx.receipt(), 'verified final export settles the original foreground')
  await until('the queued input is processed by native ACP', () => fx.row()?.last_text === 'Received ordinary relay')
  assert.equal(fx.row().status, 'done')
  assert.equal((await send('supervision digest', 'supervision-receipt')).queued, undefined)
  await until('the supervision input is processed by native ACP', () => fx.row()?.last_text === 'Received supervision digest')
  const { items } = await fx.node.peer.call('session.items', { session_id: SESSION })
  for (const [id, text] of [['ordinary-receipt', 'ordinary relay'], ['supervision-receipt', 'supervision digest']]) {
    assert.deepEqual(items.filter(item => item.client_msg_id === id).map(item => item.text), [text])
  }
  assert.match(readFileSync(healthy, 'utf8'), /started\nstill running\nstill running\n/)
  assert.equal(fx.calls().filter(method => method === 'initialize').length, 1)
  assert.equal(fx.calls().filter(method => method === 'session/prompt').length, 3)
  assert.ok(!fx.calls().includes('session/cancel'))
})

const truncated = `${REPLY.slice(0, 12)}<truncated ${Buffer.byteLength(REPLY.slice(12, -12))} bytes>${REPLY.slice(-12)}`
const section = 'x'.repeat(2048)
for (const { name, chunk, thought, exported = reply(5), quick = false } of [
  { name: 'complete stream', chunk: REPLY, quick: true },
  { name: 'no stream' },
  { name: 'partial stream', chunk: PREFIX },
  { name: 'complete stream and truncated export', chunk: REPLY, quick: true,
    exported: { ...reply(5, truncated), truncated_fields: ['content'] } },
  { name: 'thinking followed by a long reply and compact export', thought: 'Checking the build.', quick: true,
    chunk: section + REPLY + section,
    exported: { ...reply(5, `${section}\n<truncated ${Buffer.byteLength(REPLY)} bytes>\n${section}`), truncated_fields: ['content'] } },
]) test(`a held prompt with ${name} reaches done once`, { timeout: 15_000 }, async (t) => {
  const fx = await startHeldPrompt(t, { chunk, thought, quietSettleMs: quick ? 0 : QUIET_MS })
  const beforeClose = fx.node.all('session.delta').length
  fx.exportReply(exported)
  fx.poll(quick ? 5_000 : QUIET_MS)
  const firstReceipt = fx.receipt()
  assert.ok(firstReceipt, 'the export poll wrote a completion receipt')
  const writtenAt = statSync(fx.completionPath, { bigint: true }).mtimeNs
  try {
    await until('settled row', () => fx.row()?.status === 'done')
  } catch {
    assert.equal(fx.row()?.status, 'done', 'a held prompt with a persisted receipt must project as done')
  }
  const turns = await fx.node.peer.call('session.items', { session_id: SESSION })
  if (!exported.truncated_fields) assert.equal(turns.items.at(-1)?.text, REPLY)
  assert.deepEqual(fx.row()?.background?.map((task) => task.id), [`${RAW}/task-4`])
  fx.poll(QUIET_MS)
  await fx.node.peer.call('session.items', { session_id: SESSION })
  assert.deepEqual(fx.statuses(), ['working', 'done'])
  assert.equal(fx.receipt(), firstReceipt)
  assert.equal(statSync(fx.completionPath, { bigint: true }).mtimeNs, writtenAt, 'one receipt write')
  if (chunk) assert.deepEqual(fx.node.all('session.delta').slice(beforeClose).map(({ text }) => text), [''])
  assert.ok(!fx.calls().includes('session/cancel'))
  if (chunk === PREFIX) {
    // With the native summary still behind, a fresh runtime needs the receipt to confirm the full export.
    await fx.restart()
    assert.equal(fx.row()?.status, 'done')
    assert.equal(fx.receipt(), firstReceipt)
  }
})

test('a newer steered input keeps the held prompt working until that input reaches the export', { timeout: 15_000 }, async (t) => {
  const fx = await startHeldPrompt(t, { chunk: REPLY })
  await fx.send('check again', true)
  await until('second prompt written to ACP', () => fx.calls().filter((method) => method === 'session/prompt').length === 2)
  fx.exportReply()
  fx.assertWaiting()
  fx.exportSteps(input(6, 'check again'), reply(7, 'Still running.'))
  fx.poll(QUIET_MS)
  await until('the new input and final reply settled', () => fx.row()?.status === 'done')
  assert.equal(fx.row()?.last_text, 'Still running.')
  assert.ok(!fx.calls().includes('session/cancel'))
})

test('a final reply from an abandoned export branch cannot settle the held prompt', { timeout: 15_000 }, async (t) => {
  const fx = await startHeldPrompt(t, { chunk: REPLY, rewound: true })
  assert.ok(readTranscript(fx.brainDir, true).branch, 'the prompt started on the replacement branch')
  writeFileSync(fx.transcriptPath, fx.initialExport)
  fx.exportReply()
  assert.equal(readTranscript(fx.brainDir, true).branch, '', 'the candidate came from the abandoned branch')
  fx.assertWaiting()
})

for (const ask of ['permission', 'question']) test(`an open ${ask} keeps a held prompt blocked`, { timeout: 15_000 }, async (t) => {
  const fx = await startHeldPrompt(t, { chunk: REPLY, ask })
  fx.exportReply()
  fx.poll(FOREGROUND_LIMIT_MS * 2)
  await fx.node.peer.call('session.items', { session_id: SESSION })
  assert.equal(fx.row()?.status, 'blocked')
  assert.equal(fx.receipt(), '')
  assert.ok(!fx.calls().includes('session/cancel'))
})

test('new tool work after the candidate reply keeps the held prompt working', { timeout: 15_000 }, async (t) => {
  const fx = await startHeldPrompt(t, { chunk: REPLY })
  fx.exportReply()
  fx.exportSteps({ step_index: 6, type: 'PLANNER_RESPONSE', status: 'RUNNING', tool_calls: [{ name: 'run_command', args: { CommandLine: 'make test' } }] })
  fx.assertWaiting()
})

test('a background command left by an earlier turn lets the next turn settle within the background grace', { timeout: 20_000 }, async (t) => {
  const { node, row, release } = await setupRuntime(t, { promptHandler: backgroundFromEarlierTurn, options: { bgWaitGraceMs: 100 } })
  await node.peer.call('session.send', { session_id: SESSION, text: 'start the build' })
  await until('first turn over', () => row()?.status !== 'working' && row()?.last_text === 'The build is running.')
  await node.peer.call('session.send', { session_id: SESSION, text: 'anything else?' })
  await until('second turn running', () => row()?.status === 'working')
  // quietSettleMs is the default ten minutes: only the background-only settle can end this turn here.
  await until('second turn settled on the earlier background command', () => row()?.status === 'done', 5_000)
  assert.deepEqual(row()?.background?.map((task) => task.id), [`${RAW}/task-4`])
  release()
})

test('unclosed live tool with a streamed DONE reply settles at 16 minutes and releases queued messages', async (t) => {
  const logs = []
  function staleToolThenReply({ msg, idx, text, send, ctx }) {
    if (idx === 0) {
      send({ method: 'session/update', params: { sessionId: ctx.rawId,
        update: { sessionUpdate: 'tool_call', toolCallId: 'bg-tool-1', name: 'run_command', status: 'in_progress' } } })
      setTimeout(() => {
        send({ method: 'session/update', params: { sessionId: ctx.rawId,
          update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: ctx.scenario.chunk } } } })
      }, 30)
      return
    }
    const step = (step_index, type, content) => ctx.appendFileSync(ctx.transcriptPath, JSON.stringify({
      step_index, type, content, status: 'DONE', created_at: new Date().toISOString(),
    }) + '\n')
    step(6 + idx * 2, 'USER_INPUT', text)
    const response = 'Recovered ' + text
    step(7 + idx * 2, 'PLANNER_RESPONSE', response)
    send({ method: 'session/update', params: { sessionId: ctx.rawId,
      update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: response } } } })
    send({ id: msg.id, result: { stopReason: 'end_turn' } })
  }

  const fx = await startHeldPrompt(t, { chunk: REPLY, probe: PROBE_MS, promptHandler: staleToolThenReply, log: line => logs.push(line) })
  fx.exportSteps(input(2))
  shellStart(fx, 3, 'task-598', 'old output\n')
  await until('streamed reply chunk received after unclosed tool', () => fx.node.all('session.delta').some(d => d.text.includes(REPLY)))
  // Export the DONE reply with created_at slightly after tool_call started, before the message chunk finished.
  const exportedAt = new Date(Date.now() - 10).toISOString()
  fx.exportSteps({ step_index: 5, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: exportedAt, content: REPLY })
  const send = (text, id) => fx.node.peer.call('session.send', { session_id: SESSION, text, client_msg_id: id })
  assert.equal((await send('queued after stale tool', 'queued-1')).queued, true)
  fx.poll(FOREGROUND_LIMIT_MS)
  assert.ok(fx.receipt(), 'reply after stale live tool must settle as done instead of unknown')
  await until('queued message delivered without parking queue', () => fx.row()?.last_text === 'Recovered queued after stale tool')
  assert.equal(fx.row()?.status, 'done')
  assert.equal(logs.some(line => line.includes('"event":"agy_queue_paused"')), false)
  assert.equal(logs.some(line => line.includes('"event":"agy_foreground_deadline"')), false)
})

test('consecutive foreground deadlines park the queue with logs and send_now resumes all queued turns intact', async (t) => {
  const logs = []
  function recoverOnThirdPrompt({ msg, idx, text, send, ctx }) {
    if (idx < 2) return
    const step = (step_index, type, content) => ctx.appendFileSync(ctx.transcriptPath, JSON.stringify({
      step_index, type, content, status: 'DONE', created_at: new Date().toISOString(),
    }) + '\n')
    step(4 + idx * 2, 'USER_INPUT', text)
    const response = 'Resumed ' + text
    step(5 + idx * 2, 'PLANNER_RESPONSE', response)
    send({ method: 'session/update', params: { sessionId: ctx.rawId,
      update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: response } } } })
    send({ id: msg.id, result: { stopReason: 'end_turn' } })
  }

  const fx = await startHeldPrompt(t, { promptHandler: recoverOnThirdPrompt, log: line => logs.push(line) })
  fx.exportSteps(input(2))
  fx.poll(FOREGROUND_LIMIT_MS)
  await until('first deadline', () => fx.row()?.turn_error === unknownOutcomeText())

  await fx.send('second attempt')
  await until('second prompt sent', () => fx.calls().filter(m => m === 'session/prompt').length === 2)
  fx.exportSteps(input(3, 'second attempt'))
  const send = (text, id) => fx.node.peer.call('session.send', { session_id: SESSION, text, client_msg_id: id })
  assert.equal((await send('queued item 1', 'q-1')).queued, true)
  assert.equal((await send('queued item 2', 'q-2')).queued, true)

  fx.poll(FOREGROUND_LIMIT_MS)
  await until('second deadline parks queue', () => fx.row()?.turn_error_code === 'context_stalled')
  const parsed = () => logs.flatMap(line => { try { return [JSON.parse(line)] } catch { return [] } })
  assert.ok(parsed().some(e => e.event === 'agy_foreground_deadline' && e.reason === 'no_completed_reply'))
  assert.ok(parsed().some(e => e.event === 'agy_queue_paused' && e.reason === 'consecutive_foreground_deadline' && e.queued === 2))

  await fx.node.peer.call('session.queue.send_now', { session_id: SESSION })
  await until('both queued turns finished in order', () => fx.row()?.last_text === 'Resumed queued item 2' && fx.row()?.status === 'done')
  assert.ok(parsed().some(e => e.event === 'agy_queue_resumed' && e.reason === 'send_now' && e.remaining === 1))
  const { items } = await fx.node.peer.call('session.items', { session_id: SESSION })
  assert.deepEqual(items.filter(item => item.client_msg_id === 'q-1').map(item => item.text), ['queued item 1'])
  assert.deepEqual(items.filter(item => item.client_msg_id === 'q-2').map(item => item.text), ['queued item 2'])
  assert.equal(fx.calls().filter(m => m === 'session/prompt').length, 4)
})
