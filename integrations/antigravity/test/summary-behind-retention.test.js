import assert from 'node:assert/strict'
import { appendFileSync, existsSync, mkdirSync, mkdtempSync, renameSync, rmSync, statSync, utimesSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createAgyRuntime } from '../lib/runtime.js'

const ID1 = '11111111-2222-4333-8444-555555555551'
const ID2 = '11111111-2222-4333-8444-555555555552'
const ID3 = '11111111-2222-4333-8444-555555555553'
const ID4 = '11111111-2222-4333-8444-555555555554'
const ID5 = '11111111-2222-4333-8444-555555555555'
const AT = '2026-12-01T10:00:00Z'
const AT2 = '2026-12-01T10:01:00Z'
const AT3 = '2026-12-01T10:02:00Z'

const line = (step) => JSON.stringify(step) + '\n'

async function setupRuntime(t, { sessions, runtimeOptions = {} }) {
  const home = mkdtempSync(join(tmpdir(), 'agy-summary-lag-'))
  const agyDir = join(home, 'agy')
  mkdirSync(agyDir, { recursive: true })

  const dbPath = join(agyDir, 'conversation_summaries.db')
  const db = new DatabaseSync(dbPath)
  db.exec('CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')

  const upsert = (rawId, fields) => {
    db.prepare('INSERT OR REPLACE INTO conversation_summaries VALUES (?, ?, ?, ?, ?, ?, ?, ?)')
      .run(
        rawId,
        fields.status ?? 'CASCADE_RUN_STATUS_IDLE',
        fields.not_fully_idle ?? 0,
        fields.killed ?? 0,
        fields.step_count ?? 0,
        fields.title ?? 'Test',
        fields.workspace_uris ?? '[]',
        fields.last_modified_time ?? AT,
      )
  }

  const removeSummary = (rawId) => {
    db.prepare('DELETE FROM conversation_summaries WHERE conversation_id = ?').run(rawId)
  }

  const transcriptPath = (rawId, full = true) =>
    join(agyDir, 'brain', rawId, '.system_generated', 'logs', full ? 'transcript_full.jsonl' : 'transcript.jsonl')

  const writeSteps = (rawId, steps, full = true) => {
    const file = transcriptPath(rawId, full)
    mkdirSync(join(file, '..'), { recursive: true })
    writeFileSync(file, steps.map(line).join(''))
  }

  for (const s of sessions) {
    if (s.steps) writeSteps(s.rawId, s.steps, s.full !== false)
    if (s.summary) upsert(s.rawId, s.summary)
  }

  const binary = join(home, 'fake-agy.mjs')
  const ctrlDir = join(home, 'ctrl')
  mkdirSync(ctrlDir, { recursive: true })
  writeFileSync(
    binary,
    `#!/usr/bin/env node
import { existsSync, writeFileSync } from 'node:fs'
import { createInterface } from 'node:readline'
if (process.argv.includes('models')) { console.log('test-model\\tTest Model'); process.exit(0) }
const ctrl = ${JSON.stringify(ctrlDir)}
const send = (obj) => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...obj }) + '\\n')
const cancelled = new Set()
createInterface({ input: process.stdin }).on('line', async (l) => {
  const req = JSON.parse(l)
  if (req.method === 'session/cancel') { cancelled.add(req.params.sessionId); return }
  if (req.id === undefined) return
  if (req.method === 'session/prompt') {
    const sid = req.params.sessionId
    send({ method: 'session/update', params: { sessionId: sid, update: { sessionUpdate: 'agent_thought_chunk', content: { text: 'Thinking' } } } })
    if (existsSync(ctrl + '/hold-prompt')) {
      writeFileSync(ctrl + '/prompt-held', '1')
      while (!existsSync(ctrl + '/release-prompt') && !cancelled.has(sid)) await new Promise((r) => setTimeout(r, 15))
    }
    if (cancelled.has(sid)) {
      send({ id: req.id, result: { stopReason: 'cancelled' } })
      return
    }
    send({ method: 'session/update', params: { sessionId: sid, update: { sessionUpdate: 'agent_message_chunk', content: { text: 'Live reply' } } } })
    send({ id: req.id, result: { stopReason: 'end_turn' } })
    return
  }
  send({ id: req.id, result: {} })
})
`,
    { mode: 0o700 },
  )

  const node = await startFakeNode(t)
  const logs = []
  const runtime = createAgyRuntime({
    home,
    agyDir,
    agyBin: binary,
    socketPath: node.path,
    log: (m) => logs.push(m),
    orphanSweep: false,
    ...runtimeOptions,
  })
  t.after(async () => {
    await runtime.stop()
    try {
      db.close()
    } catch {}
    rmSync(home, { recursive: true, force: true })
  })
  runtime.start()
  await node.ready

  const rowOf = (rawId) => node.last('runtime.sessions')?.sessions?.find((s) => s.session_id === `agy-${rawId}`)
  await until('initial sessions listed', () => sessions.every((s) => !!rowOf(s.rawId)))

  const refresh = async (rawId, title) => {
    const before = node.all('runtime.sessions').length
    await node.peer.call('session.rename', { session_id: `agy-${rawId}`, title })
    await until('inventory refreshed', () => node.all('runtime.sessions').length > before)
    return rowOf(rawId)
  }

  return { home, agyDir, ctrlDir, dbPath, db, node, runtime, logs, upsert, removeSummary, transcriptPath, writeSteps, rowOf, refresh }
}

test('retains last known valid status and context_tokens during transient summary_behind and auto-refreshes when DB catches up', { timeout: 15_000 }, async (t) => {
  const initialSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'First' },
    {
      step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT,
      content: 'Initial reply', model: 'gemini-4-neon-high', input_tokens: 40000, cache_read_tokens: 80000, output_tokens: 200,
    },
  ]
  const fx = await setupRuntime(t, {
    sessions: [{ rawId: ID1, steps: initialSteps, summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } }],
    runtimeOptions: { summaryBehindGraceMs: 2500, summaryBehindRetryMs: 40 },
  })

  assert.equal(fx.rowOf(ID1).status, 'done')
  assert.equal(fx.rowOf(ID1).context_tokens, 120000)

  // Simulate transient write lag: full transcript temporarily replaced by compact transcript without token usage,
  // with a new completed turn at step 3 while conversation_summaries.db still lags at step_count = 2.
  rmSync(fx.transcriptPath(ID1, true))
  fx.writeSteps(ID1, [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'First' },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: 'Initial reply' },
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'Second' },
    { step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT2, content: 'Second reply' },
  ], false)

  const duringLag = await fx.refresh(ID1, 'Lagging')
  assert.equal(duringLag.status, 'done', 'status must not flicker to unknown during transient summary_behind')
  assert.equal(duringLag.context_tokens, 120000, 'context_tokens must not drop to 0k during transient summary_behind')
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 1, 'bounded retry timer armed while DB lags')

  // Verify watch / items / history stay protocol-compatible during lag.
  const page = await fx.node.peer.call('session.items', { session_id: `agy-${ID1}` })
  assert.equal(page.to_seq, 4)
  assert.equal(typeof page.history, 'string')
  assert.equal(page.items.filter((it) => it.kind === 'text').at(-1).text, 'Second reply')
  await fx.node.peer.call('session.watch', { session_id: `agy-${ID1}`, since_seq: 4 })
  await fx.node.peer.call('session.unwatch', { session_id: `agy-${ID1}` })

  // Now DB catches up and full transcript lands with new token usage (no manual refresh call!).
  fx.writeSteps(ID1, [
    ...initialSteps,
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'Second' },
    {
      step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT2,
      content: 'Second reply', model: 'gemini-4-neon-high', input_tokens: 55000, cache_read_tokens: 90000, output_tokens: 300,
    },
  ], true)
  fx.upsert(ID1, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 4, last_modified_time: AT2 })

  await until('bounded retry detects DB catch-up and refreshes context_tokens', () => {
    const row = fx.rowOf(ID1)
    return row?.status === 'done' && row?.context_tokens === 145000
  })
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 0, 'retry timer cleared once DB catches up')
  // Confirm no unknown flicker occurred across all emitted snapshots.
  const statuses = fx.node.all('runtime.sessions')
    .map((ev) => ev.sessions.find((s) => s.session_id === `agy-${ID1}`)?.status)
    .filter(Boolean)
  assert.equal(statuses.includes('unknown'), false, `unexpected unknown status flicker: ${JSON.stringify(statuses)}`)
})

test('retains working across native_working -> summary_behind and handles same-mtime DB updates via point lookup', { timeout: 15_000 }, async (t) => {
  const steps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Run' },
    {
      step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT,
      content: 'Progress', input_tokens: 30000, cache_read_tokens: 50000, output_tokens: 100,
    },
  ]
  const fx = await setupRuntime(t, {
    sessions: [{ rawId: ID1, steps, summary: { status: 'CASCADE_RUN_STATUS_RUNNING', step_count: 2 } }],
    runtimeOptions: { summaryBehindGraceMs: 2500, summaryBehindRetryMs: 40 },
  })
  assert.equal(fx.rowOf(ID1).status, 'working')
  assert.equal(fx.rowOf(ID1).context_tokens, 80000)

  // DB flips to IDLE while step_count still lags behind step 2 (GENERIC tool output).
  appendFileSync(fx.transcriptPath(ID1, true), line({
    step_index: 2, type: 'GENERIC', source: 'MODEL', status: 'DONE', created_at: AT2, content: 'tool done',
  }))
  fx.upsert(ID1, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2, last_modified_time: AT })

  const held = await fx.refresh(ID1, 'Transitioning')
  assert.equal(held.status, 'working', 'working status preserved while summary DB briefly lags behind tool step')
  assert.equal(held.context_tokens, 80000)

  // Update DB step_count in-place and restore the previous mtime to verify point()+invalidate() fallback.
  const beforeSt = statSync(fx.dbPath)
  fx.upsert(ID1, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 3, last_modified_time: AT })
  utimesSync(fx.dbPath, beforeSt.atime, beforeSt.mtime)

  await until('same-mtime DB catch-up refreshes status to idle', () => fx.rowOf(ID1)?.status === 'idle')
  assert.equal(fx.rowOf(ID1).context_tokens, 80000)
})

test('falls back cleanly to unknown after grace window expires without getting stuck on stale state', { timeout: 15_000 }, async (t) => {
  const initialSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Q1' },
    {
      step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT,
      content: 'A1', input_tokens: 90000, output_tokens: 100,
    },
  ]
  const fx = await setupRuntime(t, {
    sessions: [{ rawId: ID1, steps: initialSteps, summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } }],
    runtimeOptions: { summaryBehindGraceMs: 220, summaryBehindRetryMs: 40 },
  })
  assert.equal(fx.rowOf(ID1).status, 'done')
  assert.equal(fx.rowOf(ID1).context_tokens, 90000)

  // Lag without usage tokens; DB never updates within grace window.
  rmSync(fx.transcriptPath(ID1, true))
  fx.writeSteps(ID1, [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Q1' },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: 'A1' },
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'Q2' },
    { step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT2, content: 'A2' },
  ], false)

  const held = await fx.refresh(ID1, 'Within grace')
  assert.equal(held.status, 'done')
  assert.equal(held.context_tokens, 90000)

  // After grace window expires, must fall back to unknown and drop stale retained tokens.
  await until('grace expiry falls back to unknown', () => fx.rowOf(ID1)?.status === 'unknown')
  assert.equal(fx.rowOf(ID1).context_tokens, undefined, 'stale context_tokens must not stick after grace expiry')
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 0)

  // Subsequent refresh must stay unknown and not re-arm retries while DB remains stuck.
  const stillStuck = await fx.refresh(ID1, 'Still stuck')
  assert.equal(stillStuck.status, 'unknown')
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 0)

  // Once DB finally catches up later, normal status resumes.
  fx.upsert(ID1, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 4, last_modified_time: AT2 })
  const recovered = await fx.refresh(ID1, 'Recovered')
  assert.equal(recovered.status, 'done')
})

test('cross-session DB update before same-mtime catch-up still invalidates snapshot without deadlocking', { timeout: 15_000 }, async (t) => {
  const s1Initial = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'A1' },
    {
      step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT,
      content: 'R1', input_tokens: 40000, cache_read_tokens: 60000, output_tokens: 100,
    },
  ]
  const s2Initial = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'B1' },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: 'BR1', input_tokens: 10000 },
  ]
  const fx = await setupRuntime(t, {
    sessions: [
      { rawId: ID1, steps: s1Initial, summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } },
      { rawId: ID2, steps: s2Initial, summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } },
    ],
    runtimeOptions: { summaryBehindGraceMs: 2500, summaryBehindRetryMs: 40 },
  })
  assert.equal(fx.rowOf(ID1).context_tokens, 100000)

  // Session 1 enters summary_behind at DB stamp S1.
  rmSync(fx.transcriptPath(ID1, true))
  fx.writeSteps(ID1, [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'A1' },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: 'R1' },
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'A2' },
    { step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT2, content: 'R2' },
  ], false)
  const lag1 = await fx.refresh(ID1, 'S1 Lagging')
  assert.equal(lag1.status, 'done')
  assert.equal(lag1.context_tokens, 100000)

  // Session 2 writes DB (advancing stamp S1 -> S2) and triggers listSessions(), caching snapshot at S2 while ID1 still has step_count=2.
  const st1 = statSync(fx.dbPath)
  fx.upsert(ID2, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2, title: 'B-updated', last_modified_time: AT2 })
  const bumpedMtime = new Date(st1.mtimeMs + 5000)
  utimesSync(fx.dbPath, bumpedMtime, bumpedMtime)
  await fx.refresh(ID2, 'B-trigger')
  const st2 = statSync(fx.dbPath)

  // Now Session 1 catches up in the SAME mtime tick (S2) as Session 2's cached snapshot.
  fx.writeSteps(ID1, [
    ...s1Initial,
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'A2' },
    {
      step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT2,
      content: 'R2', input_tokens: 70000, cache_read_tokens: 60000, output_tokens: 150,
    },
  ], true)
  fx.upsert(ID1, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 4, last_modified_time: AT2 })
  utimesSync(fx.dbPath, st2.atime, st2.mtime)

  // Unconditional db.invalidate() on lagNativeKey change must break out of S2 snapshot without waiting for timeout.
  await until('same-mtime cross-session catch-up refreshes ID1', () => {
    const row = fx.rowOf(ID1)
    return row?.status === 'done' && row?.context_tokens === 130000
  })
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 0)
})

test('preserves context_tokens during live Persona turn (isLive) and settledTurns + summary_behind, auto-refreshing or expiring cleanly', { timeout: 15_000 }, async (t) => {
  const initialSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Q1' },
    {
      step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT,
      content: 'A1', input_tokens: 40000, cache_read_tokens: 80000, output_tokens: 100,
    },
  ]
  const fx = await setupRuntime(t, {
    sessions: [{ rawId: ID1, steps: initialSteps, summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } }],
    runtimeOptions: { summaryBehindGraceMs: 600, summaryBehindRetryMs: 40 },
  })
  assert.equal(fx.rowOf(ID1).status, 'done')
  assert.equal(fx.rowOf(ID1).context_tokens, 120000)

  // Hold the live turn so we can inspect status + context_tokens while isLive === true and full transcript is absent.
  writeFileSync(join(fx.ctrlDir, 'hold-prompt'), '1')
  await fx.node.peer.call('session.send', { session_id: `agy-${ID1}`, text: 'Second turn' })
  await until('prompt held in flight', () => existsSync(join(fx.ctrlDir, 'prompt-held')))

  rmSync(fx.transcriptPath(ID1, true))
  fx.writeSteps(ID1, [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Q1' },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: 'A1' },
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'Second turn' },
  ], false)
  const duringLive = await fx.refresh(ID1, 'Live Turn')
  assert.equal(duringLive.status, 'working')
  assert.equal(duringLive.context_tokens, 120000, 'isLive working turn must not flash 0k when full transcript is absent')

  // Complete Turn 2 while DB still lags at step_count = 2 and full transcript is still absent -> settledTurns resolves "done".
  fx.writeSteps(ID1, [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Q1' },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: 'A1' },
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'Second turn' },
    { step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT2, content: 'Live reply' },
  ], false)
  writeFileSync(join(fx.ctrlDir, 'release-prompt'), '1')

  await until('settledTurns resolves done while preserving context_tokens during summary_behind', () => {
    const row = fx.rowOf(ID1)
    return row?.status === 'done' && row?.context_tokens === 120000 && fx.runtime._debugStats().summaryLagTimerCount === 1
  })

  // DB and full transcript catch up -> auto-refreshes to 150000 and clears timer.
  fx.writeSteps(ID1, [
    ...initialSteps,
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'Second turn' },
    {
      step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT2,
      content: 'Live reply', input_tokens: 60000, cache_read_tokens: 90000, output_tokens: 150,
    },
  ], true)
  fx.upsert(ID1, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 4, last_modified_time: AT2 })
  await until('settledTurns summary_behind auto-refreshes to new context_tokens', () => {
    const row = fx.rowOf(ID1)
    return row?.status === 'done' && row?.context_tokens === 150000
  })
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 0)

  // Turn 3: settle under summary_behind without DB ever catching up -> must expire context_tokens cleanly after grace window.
  rmSync(join(fx.ctrlDir, 'prompt-held'))
  rmSync(join(fx.ctrlDir, 'release-prompt'))
  await fx.node.peer.call('session.send', { session_id: `agy-${ID1}`, text: 'Third turn' })
  await until('turn 3 prompt held in flight', () => existsSync(join(fx.ctrlDir, 'prompt-held')))
  rmSync(fx.transcriptPath(ID1, true))
  fx.writeSteps(ID1, [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Q1' },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: 'A1' },
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'Second turn' },
    { step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT2, content: 'Live reply' },
    { step_index: 4, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT3, content: 'Third turn' },
    { step_index: 5, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT3, content: 'Live reply' },
  ], false)
  writeFileSync(join(fx.ctrlDir, 'release-prompt'), '1')

  await until('settledTurns initially retains context_tokens on turn 3', () => {
    const row = fx.rowOf(ID1)
    return row?.status === 'done' && row?.context_tokens === 150000 && fx.runtime._debugStats().summaryLagTimerCount === 1
  })
  await until('grace expiry drops retained context_tokens while keeping settledTurns done status', () => {
    const row = fx.rowOf(ID1)
    return row?.status === 'done' && row?.context_tokens === undefined && fx.runtime._debugStats().summaryLagTimerCount === 0
  })
  const afterExpiry = await fx.refresh(ID1, 'After settled expiry')
  assert.equal(afterExpiry.status, 'done')
  assert.equal(afterExpiry.context_tokens, undefined)
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 0, 'expired settledTurns token lag must not re-arm')
})

// A person stops a turn while conversation_summaries.db still lags the transcript. The cancelled turn left a reply
// nobody expects: its boundary says the turn is over, so the row must read idle, not stay unknown until a new message.
test('a cancelled turn resolves summary_behind as idle instead of unknown', { timeout: 15_000 }, async (t) => {
  const initialSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Q1' },
    {
      step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT,
      content: 'A1', input_tokens: 40000, cache_read_tokens: 80000, output_tokens: 100,
    },
  ]
  const fx = await setupRuntime(t, {
    sessions: [{ rawId: ID1, steps: initialSteps, summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } }],
    runtimeOptions: { summaryBehindGraceMs: 2500, summaryBehindRetryMs: 40 },
  })
  assert.equal(fx.rowOf(ID1).status, 'done')

  writeFileSync(join(fx.ctrlDir, 'hold-prompt'), '1')
  await fx.node.peer.call('session.send', { session_id: `agy-${ID1}`, text: 'Second turn' })
  await until('the second prompt is held in flight', () => existsSync(join(fx.ctrlDir, 'prompt-held')))
  // The compact transcript has the new user input while the summary still says step_count 2: summary_behind.
  rmSync(fx.transcriptPath(ID1, true))
  fx.writeSteps(ID1, [
    ...initialSteps,
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'Second turn' },
  ], false)

  const res = await fx.node.peer.call('session.interrupt', { session_id: `agy-${ID1}` })
  assert.equal(res?.settled, true, 'the fake agy ended the cancelled turn')
  await until('the cancelled turn reads idle under summary_behind', () => fx.rowOf(ID1)?.status === 'idle')
  const statuses = fx.node.all('runtime.sessions')
    .map((ev) => ev.sessions.find((s) => s.session_id === `agy-${ID1}`)?.status)
    .filter(Boolean)
  assert.equal(statuses.includes('unknown'), false, `unexpected unknown status: ${JSON.stringify(statuses)}`)
})

test('real CHECKPOINT compaction clears context_tokens during true summary_behind and post-compact lower valid tokens overwrite cache', { timeout: 15_000 }, async (t) => {
  const initialSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Big turn' },
    {
      step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT,
      content: 'Big reply', input_tokens: 50000, cache_read_tokens: 200000, output_tokens: 200,
    },
  ]
  const fx = await setupRuntime(t, {
    sessions: [{ rawId: ID1, steps: initialSteps, summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } }],
    runtimeOptions: { summaryBehindGraceMs: 2500, summaryBehindRetryMs: 50 },
  })
  assert.equal(fx.rowOf(ID1).context_tokens, 250000)

  // Real CHECKPOINT followed by a completed reply without token fields while DB still lags at step_count = 2.
  // Because step_index 4 >= step_count (2), this genuinely enters summary_behind with parsed.compacted === true.
  appendFileSync(fx.transcriptPath(ID1, true), [
    { step_index: 2, type: 'CHECKPOINT', source: 'SYSTEM', status: 'DONE', created_at: AT2, content: '# Compacted' },
    { step_index: 3, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'Post compact Q' },
    { step_index: 4, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT2, content: 'Compact ack' },
  ].map(line).join(''))
  const compacted = await fx.refresh(ID1, 'After checkpoint')
  assert.equal(compacted.status, 'done', 'completed post-checkpoint reply retains done status during summary_behind')
  assert.equal(compacted.context_tokens, undefined, 'real CHECKPOINT must clear context_tokens during summary_behind')
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 1, 'confirmed entry into summary_behind path')

  // Subsequent turn produces a lower valid context_tokens (32000) while DB still lags -> must immediately publish 32000.
  appendFileSync(fx.transcriptPath(ID1, true), [
    { step_index: 5, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT3, content: 'Follow up' },
    {
      step_index: 6, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT3,
      content: 'Fresh reply', input_tokens: 12000, cache_read_tokens: 20000, output_tokens: 80,
    },
  ].map(line).join(''))
  const postCompact = await fx.refresh(ID1, 'Post compact turn')
  assert.equal(postCompact.status, 'done')
  assert.equal(postCompact.context_tokens, 32000, 'new lower valid context_tokens must overwrite prior cached value')
})

test('does not mask idle -> new USER_INPUT, clears on native rewind step_count drop, does not extend grace on statesFailed, and clears stale cache on no_summary / summary_not_idle', { timeout: 15_000 }, async (t) => {
  const idleSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Tool turn' },
    {
      step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT,
      content: 'Calling tool', input_tokens: 50000, output_tokens: 50,
    },
    { step_index: 2, type: 'GENERIC', source: 'MODEL', status: 'DONE', created_at: AT, content: 'tool result' },
  ]
  const doneSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Q1' },
    {
      step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT,
      content: 'A1', input_tokens: 120000, output_tokens: 50,
    },
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'Q2' },
    {
      step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT,
      content: 'A2', input_tokens: 120000, output_tokens: 50,
    },
  ]
  const fx = await setupRuntime(t, {
    sessions: [
      { rawId: ID1, steps: idleSteps, summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 3 } },
      { rawId: ID2, steps: doneSteps, summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 4 } },
      { rawId: ID3, steps: doneSteps.slice(0, 2), summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } },
      { rawId: ID4, steps: doneSteps.slice(0, 2), summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } },
    ],
    runtimeOptions: { summaryBehindGraceMs: 320, summaryBehindRetryMs: 40 },
  })
  assert.equal(fx.rowOf(ID1).status, 'idle')
  assert.equal(fx.rowOf(ID2).status, 'done')
  assert.equal(fx.rowOf(ID2).context_tokens, 120000)
  assert.equal(fx.rowOf(ID3).status, 'done')
  assert.equal(fx.rowOf(ID4).status, 'done')

  // 1. idle -> new unanswered USER_INPUT while DB lags must NOT mask status as idle.
  appendFileSync(fx.transcriptPath(ID1, true), line({
    step_index: 3, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'New prompt',
  }))
  const afterNewUser = await fx.refresh(ID1, 'New User Turn')
  assert.equal(afterNewUser.status, 'unknown', 'new USER_INPUT on idle session must not be masked as idle')

  // 2. Native rewind (step_count decreases from 4 -> 2) must NOT retain stale done status or tokens.
  rmSync(fx.transcriptPath(ID2, true))
  fx.writeSteps(ID2, doneSteps.map(({ input_tokens, output_tokens, ...rest }) => rest), false)
  fx.upsert(ID2, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2, last_modified_time: AT2 })
  const rewoundRow = await fx.refresh(ID2, 'Rewound')
  assert.equal(rewoundRow.status, 'unknown', 'decreased step_count must not hold stale done status')
  assert.equal(rewoundRow.context_tokens, undefined, 'decreased step_count must drop stale context_tokens')

  // 3. summary_not_idle and no_summary must clear stale source="summary" so later summary_behind cannot resurrect it.
  fx.upsert(ID3, { status: 'CASCADE_RUN_STATUS_UNRECOGNIZED', step_count: 2, last_modified_time: AT2 })
  assert.equal((await fx.refresh(ID3, 'Unrecognized')).status, 'unknown')
  rmSync(fx.transcriptPath(ID3, true))
  fx.writeSteps(ID3, doneSteps.map(({ input_tokens, output_tokens, ...rest }) => rest), false)
  fx.upsert(ID3, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2, last_modified_time: AT3 })
  const afterNotIdle = await fx.refresh(ID3, 'After Not Idle')
  assert.equal(afterNotIdle.status, 'unknown', 'summary_not_idle must clear stale summary cache')
  assert.equal(afterNotIdle.context_tokens, undefined)

  fx.removeSummary(ID4)
  assert.equal((await fx.refresh(ID4, 'No Summary')).status, 'unknown')
  rmSync(fx.transcriptPath(ID4, true))
  fx.writeSteps(ID4, doneSteps.map(({ input_tokens, output_tokens, ...rest }) => rest), false)
  fx.upsert(ID4, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2, last_modified_time: AT3 })
  const afterNoSummary = await fx.refresh(ID4, 'After No Summary')
  assert.equal(afterNoSummary.status, 'unknown', 'no_summary must clear stale summary cache')
  assert.equal(afterNoSummary.context_tokens, undefined)

  // 4. Transient statesFailed during grace window must NOT reset lagDeadline and extend grace.
  fx.upsert(ID3, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 4, last_modified_time: AT3 })
  assert.equal((await fx.refresh(ID3, 'Baseline')).status, 'done')
  appendFileSync(fx.transcriptPath(ID3, false), [
    { step_index: 4, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT3, content: 'Q3' },
    { step_index: 5, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT3, content: 'A3' },
  ].map(line).join(''))
  assert.equal((await fx.refresh(ID3, 'Lagging')).status, 'done')
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 1)

  // Mid-grace, temporarily break DB open (rename DB aside and place a corrupt file) to trigger statesFailed,
  // then let the original 320ms grace window elapse before restoring DB.
  // If statesFailed had zeroed lagSince/lagDeadline, the post-restore refresh would erroneously start a fresh grace window ("done").
  await delay(140)
  const backupPath = fx.dbPath + '.bak'
  renameSync(fx.dbPath, backupPath)
  writeFileSync(fx.dbPath, 'not-a-sqlite-db')
  try {
    assert.equal((await fx.refresh(ID3, 'Transient DB fail')).status, 'unknown')
    await delay(220)
  } finally {
    rmSync(fx.dbPath, { force: true })
    renameSync(backupPath, fx.dbPath)
  }
  const afterRestore = await fx.refresh(ID3, 'DB back still behind')
  assert.equal(afterRestore.status, 'unknown', 'transient statesFailed must not reset grace deadline')
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 0, 'expired lag after statesFailed must not re-arm')
})

test('close releases summary lag cache and timer, cache size is bounded by maxSummaryLagEntries, and watched older session is protected', { timeout: 15_000 }, async (t) => {
  const mkSteps = (label, tokens) => [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: label },
    {
      step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT,
      content: `${label} reply`, input_tokens: tokens, output_tokens: 50,
    },
  ]
  const allIds = [ID1, ID2, ID3, ID4, ID5]
  const fx = await setupRuntime(t, {
    sessions: allIds.map((rawId, idx) => ({
      rawId,
      steps: mkSteps(`S${idx}`, 10000 * (idx + 1)),
      summary: {
        status: 'CASCADE_RUN_STATUS_IDLE',
        step_count: 2,
        last_modified_time: `2026-12-01T10:0${idx}:00Z`,
      },
    })),
    runtimeOptions: {
      summaryBehindGraceMs: 5000,
      summaryBehindRetryMs: 100,
      maxSummaryLagEntries: 3,
      maxSessions: 10,
    },
  })

  // Cache must never exceed maxSummaryLagEntries = 3 even with 5 active sessions.
  assert.equal(fx.runtime._debugStats().summaryLagCount, 3, 'cache must cap at maxSummaryLagEntries')

  // Watch the oldest session (index 4 >= maxSummaryLagEntries = 3) so it is tracked and protected from eviction.
  const listed = fx.node.last('runtime.sessions').sessions
  const oldestSession = listed.at(-1).session_id
  const oldestRaw = oldestSession.slice('agy-'.length)
  const oldestInitialTokens = fx.rowOf(oldestRaw).context_tokens
  await fx.node.peer.call('session.watch', { session_id: oldestSession, since_seq: 2 })
  await fx.refresh(oldestRaw, 'Watched oldest')
  assert.equal(fx.runtime._debugStats().summaryLagCount, 3, 'cache remains bounded at maxSummaryLagEntries')

  rmSync(fx.transcriptPath(oldestRaw, true))
  fx.writeSteps(oldestRaw, [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: 'S0' },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: 'S0 reply' },
    { step_index: 2, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT2, content: 'More' },
    { step_index: 3, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT2, content: 'More reply' },
  ], false)
  const watchedLag = await fx.refresh(oldestRaw, 'Watched lagging')
  assert.equal(watchedLag.status, 'done', 'watched older session must be protected from summaryLagCache eviction')
  assert.equal(watchedLag.context_tokens, oldestInitialTokens)
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 1)

  await fx.node.peer.call('session.unwatch', { session_id: oldestSession })
  await fx.node.peer.call('session.close', { session_id: oldestSession })
  await until('closed session removed from inventory', () => !fx.rowOf(oldestRaw))
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 0, 'closing session must clear its retry timer')
  assert.ok(fx.runtime._debugStats().summaryLagCount <= 3)

  // Brief wait to verify no stray timer fires after close.
  await delay(150)
  assert.equal(fx.runtime._debugStats().summaryLagTimerCount, 0)
})

test('throttles repeated and minor-oscillation summary_behind unknown-status logs while reporting significant jumps, other reasons, recovery, and post-throttle updates (#26408)', { timeout: 15_000 }, async (t) => {
  const ID6 = '11111111-2222-4333-8444-555555555556'
  const behindSteps = (label) => [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: label },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: `${label} reply` },
  ]
  const fx = await setupRuntime(t, {
    sessions: [
      { rawId: ID1, steps: behindSteps('S1'), summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 1 } },
      { rawId: ID2, steps: behindSteps('S2'), summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } },
      { rawId: ID3, steps: behindSteps('S3'), summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } },
      { rawId: ID4, steps: behindSteps('S4'), summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } },
      { rawId: ID5, steps: behindSteps('S5'), summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } },
      { rawId: ID6, steps: behindSteps('S6'), summary: { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 } },
    ],
    runtimeOptions: { summaryBehindGraceMs: 0, unknownReportThrottleMs: 2000 },
  })
  const unknownLogs = () => fx.logs.filter((m) => m.startsWith('agy unknown status:'))

  // Initial persistent summary_behind logs once.
  assert.deepEqual(unknownLogs(), ['agy unknown status: summary_behind 1'])

  // Unchanged repeated poll emits nothing.
  await fx.refresh(ID1, 'Poll 1')
  assert.deepEqual(unknownLogs(), ['agy unknown status: summary_behind 1'])

  // Minor ±1 oscillation (1 -> 2 -> 1 -> 2) within the throttle window is suppressed.
  fx.upsert(ID2, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 1 })
  await fx.refresh(ID2, 'Lag 2')
  fx.upsert(ID2, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 })
  await fx.refresh(ID2, 'Back to 1')
  fx.upsert(ID2, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 1 })
  await fx.refresh(ID2, 'Lag 2 again')
  assert.deepEqual(unknownLogs(), ['agy unknown status: summary_behind 1'], 'minor ±1 summary_behind oscillations must be throttled')

  // After throttle window elapses while count differs (still 2), it logs once.
  await delay(2100)
  await fx.refresh(ID2, 'After throttle')
  assert.deepEqual(unknownLogs(), [
    'agy unknown status: summary_behind 1',
    'agy unknown status: summary_behind 2',
  ])

  // Non-summary_behind reason change (e.g. no_summary) logs immediately without waiting for throttle.
  fx.removeSummary(ID3)
  await fx.refresh(ID3, 'Missing summary')
  assert.equal(unknownLogs().at(-1), 'agy unknown status: no_summary 1, summary_behind 2')

  // Restoring ID3 clears no_summary and logs immediately.
  fx.upsert(ID3, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 })
  await fx.refresh(ID3, 'Restored summary')
  assert.equal(unknownLogs().at(-1), 'agy unknown status: summary_behind 2')

  // Significant jump in summary_behind (2 -> 6, delta 4 >= max(4, ceil(2*0.5))) logs immediately within throttle window.
  for (const id of [ID3, ID4, ID5, ID6]) fx.upsert(id, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 1 })
  await fx.refresh(ID6, 'Spike to 6')
  assert.equal(unknownLogs().at(-1), 'agy unknown status: summary_behind 6')

  // Full recovery to none logs immediately even within throttle window.
  for (const id of [ID1, ID2, ID3, ID4, ID5, ID6]) fx.upsert(id, { status: 'CASCADE_RUN_STATUS_IDLE', step_count: 2 })
  await fx.refresh(ID1, 'All recovered')
  assert.equal(unknownLogs().at(-1), 'agy unknown status: none')
})
