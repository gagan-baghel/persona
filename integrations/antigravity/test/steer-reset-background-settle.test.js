import assert from 'node:assert/strict'
import { appendFileSync, chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createAgyRuntime } from '../lib/runtime.js'

// Integration coverage for issue #35511 (PR 1).
//
// Drives the REAL lib/runtime.js executor against a fake `agy` binary and the in-process
// fake Persona node. It proves the user-visible contract the pure turn-machine and its
// property suite guarantee at the transition level:
//   * a foreground turn that settled on a still-running background task does not leave
//     the session stuck when the next input arrives (steered / continued);
//   * a follow-up message queued behind that interleaving is delivered and settles, so
//     the queue can never be starved by a stale settle latch.
//
// The narrow same-closure "steer races the background-settle callback" ordering is pinned
// deterministically by test/turn-machine-property.test.js with minimized counterexamples;
// the real runner.steer closure wiring is additionally exercised by the held-prompt steer
// cases in test/quiet-settle.test.js. Here we verify the end-to-end runtime outcome.

const RAW = '11111111-2222-4333-8444-555555555555'
const SESSION = `agy-${RAW}`
const AT = '2026-11-27T01:00:00Z'
const POLL_MS = 20

async function setup(t, { handler, options = {} } = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'agy-steer-reset-'))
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
  writeFileSync(transcriptPath, initialSteps.map((s) => JSON.stringify(s)).join('\n') + '\n')

  const dbPath = join(agyDir, 'conversation_summaries.db')
  const db = new DatabaseSync(dbPath)
  db.exec('CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle NUMERIC, killed NUMERIC, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
  db.prepare('INSERT INTO conversation_summaries VALUES (?, ?, 0, 0, ?, ?, ?, ?)').run(RAW, 'CASCADE_RUN_STATUS_IDLE', initialSteps.length, 'Steer Reset', JSON.stringify([`file://${cwd}`]), AT)
  db.close()

  writeFileSync(join(cacheDir, 'conversation_metadata.json'), JSON.stringify({
    conversations: { [RAW]: { title: 'Steer Reset', workspace: cwd, last_modified: AT } },
  }))

  const fakeScriptPath = join(dir, 'fake-agy.mjs')
  const fakeBin = join(dir, 'fake-agy')
  const fakeScript = `import { appendFileSync, existsSync } from 'node:fs'
import { createInterface } from 'node:readline'
if (process.argv.includes('models')) { console.log('test-model\\tTest Model'); process.exit(0) }
const send = (msg) => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...msg }) + '\\n')
const rl = createInterface({ input: process.stdin })
let promptIndex = 0
const ctx = { rawId: ${JSON.stringify(RAW)}, transcriptPath: ${JSON.stringify(transcriptPath)}, appendFileSync }
rl.on('line', (line) => {
  if (!line.trim()) return
  const msg = JSON.parse(line)
  if (msg.method) appendFileSync(${JSON.stringify(callsPath)}, JSON.stringify(msg.method) + '\\n')
  if (msg.method === 'initialize') return send({ id: msg.id, result: { protocolVersion: 1 } })
  if (msg.method === 'session/load') return send({ id: msg.id, result: { currentModeId: 'bypassPermissions' } })
  if (msg.method === 'session/prompt') {
    const idx = promptIndex++
    const handle = ${handler.toString()}
    return handle({ msg, idx, send, ctx, existsSync })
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
    transient401RetryDelayMs: 20,
    retryMs: 50,
    bgWaitGraceMs: 100,
    quietSettleMs: 600_000,
    promptInactivityMs: 600_000,
    ...options,
  })
  runtime.start()
  t.after(async () => {
    await runtime.stop().catch(() => {})
    rmSync(dir, { recursive: true, force: true })
  })
  await node.ready
  const row = () => node.last('runtime.sessions')?.sessions?.find((s) => s.session_id === SESSION)
  await until('runtime registered the session', () => !!row())
  return {
    node, row, completionPath, transcriptPath,
    calls: () => readFileSync(callsPath, 'utf8').split('\n').filter(Boolean).map(JSON.parse),
    releaseGate: (name) => writeFileSync(join(transcriptPath + `.${name}.release`), ''),
  }
}

// Fully self-contained fake ACP prompt handler (serialized into the fake binary).
// Turn 1 finishes its foreground reply while a background task keeps running. Turn 2
// replies while that task is still live and stays open until the test releases it so a
// follower can be queued behind an active turn. Turn 3 is the queued follower.
function backgroundThenTwoReplies({ msg, idx, send, ctx, existsSync }) {
  const at = new Date().toISOString()
  const step = (s) => ctx.appendFileSync(ctx.transcriptPath, JSON.stringify({ created_at: at, ...s }) + '\n')
  const chunk = (text) => send({ method: 'session/update', params: {
    sessionId: msg.params.sessionId, update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text } },
  } })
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
    chunk('Second reply.')
    step({ step_index: 7, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', content: 'Second reply.' })
    const check = setInterval(() => {
      if (!existsSync(ctx.transcriptPath + '.t2.release')) return
      clearInterval(check)
      send({ id: msg.id, result: { stopReason: 'end_turn' } })
    }, 20)
    check.unref?.()
    return
  }
  step({ step_index: 8, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', content: '<USER_REQUEST>\none more\n</USER_REQUEST>' })
  chunk('Third reply.')
  step({ step_index: 9, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', content: 'Third reply.' })
  return send({ id: msg.id, result: { stopReason: 'end_turn' } })
}

test('background-settled turn accepts the next input and drains a queued follower without sticking', { timeout: 20_000 }, async (t) => {
  const fx = await setup(t, { handler: backgroundThenTwoReplies })
  const { node, row } = fx

  await node.peer.call('session.send', { session_id: SESSION, text: 'start the build' })
  await until('turn 1 settles with the background reply', () =>
    row()?.last_text === 'The build is running.' && row()?.status !== 'working')
  assert.deepEqual(row()?.background?.map((task) => task.id), [`${RAW}/task-4`])
  const receiptAfterTurn1 = readFileSync(fx.completionPath, 'utf8').trim()

  // Explicitly request a steer into the open ACP prompt. Once Turn 1 is released the
  // runtime routes it as a compatible continuation; it must still settle against the
  // live background task instead of being blocked by the prior settle latch.
  await node.peer.call('session.send', { session_id: SESSION, text: 'anything else?', steer: true })
  await until('turn 2 is active', () => row()?.status === 'working')

  // Queue Turn 3 while Turn 2 is still open: the exact message the stale latch blocked.
  const queued = await node.peer.call('session.send', { session_id: SESSION, text: 'one more', client_msg_id: 'follower-1' })
  assert.equal(queued.queued, true, 'the follower is accepted into the queue')

  // The decisive liveness/queue invariant: the follower is delivered and settles. Reaching
  // Turn 3 means Turn 2 was allowed to settle and release the queue (a stale latch would
  // leave the row permanently working and the follower undelivered).
  await until('queued turn 3 is delivered and settles', () =>
    row()?.status === 'done' && row()?.last_text === 'Third reply.', 8_000)

  assert.equal(fx.calls().filter((m) => m === 'session/prompt').length, 3,
    'all three inputs reached native, proving the queue drained')

  // Reaching Turn 3 already implies Turn 2 settled and released the queue (a stale latch
  // would leave the row working and Turn 3 undelivered). Assert both turns' durable
  // replies and the input ordering to pin that Turn 2 was not skipped.
  const { items } = await node.peer.call('session.items', { session_id: SESSION })
  const texts = items.map((i) => i.text || '').join('\n')
  assert.match(texts, /Second reply\./, 'Turn 2 reply is durable')
  assert.match(texts, /Third reply\./, 'Turn 3 reply is durable')

  // The completion marker stores a digest receipt (history/reply hashes), not plain text.
  const receipt = readFileSync(fx.completionPath, 'utf8').trim()
  assert.match(receipt, /^[0-9a-f]{64}:[0-9a-f]{64}$/, `expected a digest completion receipt, got ${receipt.slice(0, 32)}…`)
  assert.notEqual(receipt, receiptAfterTurn1, 'the receipt must be rewritten for the later settled turn, not left at Turn 1')
  assert.ok(!fx.calls().includes('session/cancel'), 'the interleaving must not cancel the native prompt')

  fx.releaseGate('t2')
})
