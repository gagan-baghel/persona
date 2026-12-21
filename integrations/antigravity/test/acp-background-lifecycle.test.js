import assert from 'node:assert/strict'
import { appendFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, utimesSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { toAgyId } from '../lib/map.js'
import { createAgyRuntime } from '../lib/runtime.js'

const policyFake = fileURLToPath(new URL('./fake-acp-policy.mjs', import.meta.url))
const SLOW = 15_000

function isAlive(pid) {
  try {
    process.kill(pid, 0)
    return true
  } catch (error) {
    assert.equal(error.code, 'ESRCH')
    return false
  }
}

function writeTranscriptSteps(agyDir, rawId, steps, { append = false } = {}) {
  const logs = join(agyDir, 'brain', rawId, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const file = join(logs, 'transcript.jsonl')
  const payload = steps.map((step) => JSON.stringify(step)).join('\n') + '\n'
  if (append) appendFileSync(file, payload)
  else writeFileSync(file, payload)
}

function runningTaskSteps(rawId, tasks, startStepIndex = 0) {
  const planner = {
    step_index: startStepIndex,
    type: 'PLANNER_RESPONSE',
    status: 'DONE',
    created_at: tasks[0].startedAt,
    tool_calls: tasks.map((task) => ({
      name: task.tool || 'run_command',
      args: task.args || { CommandLine: JSON.stringify(task.command || 'sleep 60') },
    })),
  }
  const results = tasks.map((task, idx) => ({
    step_index: startStepIndex + 1 + idx,
    type: 'GENERIC',
    status: 'RUNNING',
    created_at: task.startedAt,
    content: `Created At: ${task.startedAt}\nTool is running as a background task with task id: ${rawId}/task-${task.num}\nTask Description: ${task.description || `Task ${task.num}`}`,
  }))
  return [planner, ...results]
}

function upsertSummary(agyDir, rawId, cwd, { status = 'CASCADE_RUN_STATUS_IDLE', killed = 0, stepCount = 2 } = {}) {
  const db = new DatabaseSync(join(agyDir, 'conversation_summaries.db'))
  try {
    db.exec('CREATE TABLE IF NOT EXISTS conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
    db.prepare('INSERT OR REPLACE INTO conversation_summaries VALUES (?, ?, 0, ?, ?, ?, ?, ?)')
      .run(rawId, status, killed, stepCount, 'Lifecycle test', JSON.stringify([pathToFileURL(cwd).href]), new Date().toISOString())
  } finally {
    db.close()
  }
}

async function createFixture(t, options = {}) {
  const home = mkdtempSync(join(tmpdir(), 'agy-bg-lifecycle-'))
  const agyDir = join(home, 'config')
  mkdirSync(agyDir, { recursive: true })
  const record = join(home, 'requests.jsonl')
  writeFileSync(record, '')
  const node = await startFakeNode(t, { features: ['assistant_pids'] })
  const runtime = createAgyRuntime({
    home,
    agyDir,
    agyBin: process.execPath,
    agyArgs: [policyFake, '--record', record, 'acp'],
    personadBin: '/missing',
    socketPath: node.path,
    log: () => {},
    ...options,
  })
  t.after(async () => {
    await runtime.stop()
    rmSync(home, { recursive: true, force: true })
  })
  await runtime.start()
  await node.ready
  const calls = () => readFileSync(record, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)
  const startedPids = () => calls().filter((entry) => entry.started).map((entry) => entry.started)
  const rowOf = (sid) => node.last('runtime.sessions')?.sessions.find((entry) => entry.session_id === sid)
  const start = async (params = {}) => (await node.peer.call('session.start', { cwd: home, ...params })).session.session_id
  const call = (method, session_id, params = {}) => node.peer.call(`session.${method}`, { session_id, ...params })
  const request = (method, session) => calls().findLast((entry) => entry.method === method && entry.params?.sessionId === toAgyId(session))
  return { home, agyDir, node, runtime, calls, startedPids, rowOf, start, call, request }
}

test('resuming a session after sharedAcp restart does not resurrect pre-restart background tasks, leak into agy_pane_background, or lock idle reaping', { timeout: 20_000 }, async (t) => {
  const { home, agyDir, startedPids, rowOf, start, call, request } = await createFixture(t, {
    sharedAcpIdleMs: 500,
    promptInactivityMs: 0,
  })

  const session = await start()
  const rawId = toAgyId(session)
  const firstPid = await until('initial sharedAcp worker started', () => startedPids()[0], SLOW)

  // Write a pre-restart unclosed background task dated well before the replacement ACP process.
  const staleStartedAt = new Date(Date.now() - 60_000).toISOString()
  writeTranscriptSteps(agyDir, rawId, runningTaskSteps(rawId, [{ num: 1, startedAt: staleStartedAt, description: 'Stale pre-restart task' }]))
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 2 })

  // Kill the first worker abruptly (simulating a crash or companion restart without a transcript stop notice).
  process.kill(firstPid, 'SIGKILL')
  await until('first sharedAcp worker exited', () => !isAlive(firstPid), SLOW)

  // Resume the session on a fresh sharedAcp worker via session.send (triggers session/resume).
  await call('send', session, { text: 'follow up after restart' })
  const resumed = await until('fresh sharedAcp resumed and prompted session', () => {
    const entry = request('session/prompt', session)
    return entry && entry.worker !== firstPid ? entry : null
  }, SLOW)
  const secondPid = resumed.worker
  assert.equal(request('session/resume', session)?.worker, secondPid)

  // Refresh listed rows while secondPid is still alive and verify the pre-restart task does NOT resurrect
  // or leak into agy_pane_background while ACP owns the resumed session.
  await call('rename', session, { title: 'Post-restart check' })
  const listed = await until('post-restart row published', () => {
    const row = rowOf(session)
    return row?.title === 'Post-restart check' ? row : null
  }, SLOW)
  assert.equal(isAlive(secondPid), true, 'replacement sharedAcp should still be alive during inspection')
  assert.equal(listed.background, undefined, 'pre-restart background task must not resurrect on session/resume')
  assert.equal(listed.agy_pane_background, undefined, 'resumed ACP-owned session must not leak stale pre-restart tasks into agy_pane_background')

  // Interrupting an idle resumed session with only stale pre-restart background tasks must not refuse with turn_over_background.
  await call('interrupt', session)

  // Because the stale task is ignored by ACP lifecycle alignment, sharedAcp must still retire after idle timeout.
  await until('replacement sharedAcp retires cleanly instead of self-locking', () => !isAlive(secondPid), SLOW)
})

test('post-restart live background tasks report on row.background, exclude co-existing stale tasks, and protect sharedAcp idle reaping until finished', { timeout: 20_000 }, async (t) => {
  const { home, agyDir, startedPids, rowOf, start, call, request } = await createFixture(t, {
    sharedAcpIdleMs: 500,
    promptInactivityMs: 0,
  })

  const session = await start()
  const rawId = toAgyId(session)
  const firstPid = await until('first sharedAcp worker started', () => startedPids()[0], SLOW)

  const staleStartedAt = new Date(Date.now() - 60_000).toISOString()
  writeTranscriptSteps(agyDir, rawId, runningTaskSteps(rawId, [{ num: 1, startedAt: staleStartedAt, description: 'Old stale task' }]))
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 2 })

  process.kill(firstPid, 'SIGKILL')
  await until('first sharedAcp exited', () => !isAlive(firstPid), SLOW)

  await call('send', session, { text: 'start fresh background work' })
  const resumed = await until('fresh sharedAcp ran prompt', () => {
    const entry = request('session/prompt', session)
    return entry && entry.worker !== firstPid ? entry : null
  }, SLOW)
  const secondPid = resumed.worker

  // Append two genuine tasks started inside the new ACP process, including one with whole-second RFC3339 precision.
  const freshMs = new Date().toISOString()
  const freshWholeSecond = new Date().toISOString().replace(/\.\d{3}Z$/, 'Z')
  writeTranscriptSteps(agyDir, rawId, runningTaskSteps(rawId, [
    { num: 2, startedAt: freshMs, description: 'Fresh live task (ms)' },
    { num: 3, startedAt: freshWholeSecond, description: 'Fresh live task (whole seconds)' },
  ], 2), { append: true })
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 5 })

  await call('rename', session, { title: 'Fresh tasks active' })
  const activeRow = await until('only post-restart live tasks appear in background', () => {
    const row = rowOf(session)
    return row?.title === 'Fresh tasks active' && row?.background?.length === 2 ? row : null
  }, SLOW)
  assert.deepEqual(activeRow.background.map((task) => task.id), [`${rawId}/task-2`, `${rawId}/task-3`])
  assert.equal(activeRow.agy_pane_background, undefined)

  // Genuine running tasks must protect sharedAcp from idle reaping well past sharedAcpIdleMs.
  await delay(1_100)
  assert.equal(isAlive(secondPid), true, 'sharedAcp must stay alive while genuine post-restart tasks are running')

  // Refresh the idle window on the same worker before completing the genuine tasks so the settled row
  // below is observed deterministically while secondPid still owns the loaded session.
  await call('modes', session, { model: 'test-model' })

  // Complete both genuine tasks (leaving only stale task-1 unclosed in the transcript).
  const endedAt = new Date(Date.now() + 1_000).toISOString()
  writeTranscriptSteps(agyDir, rawId, [
    { step_index: 5, type: 'SYSTEM_MESSAGE', created_at: endedAt, content: `Task id "${rawId}/task-2" finished with result: ok` },
    { step_index: 6, type: 'SYSTEM_MESSAGE', created_at: endedAt, content: `Task id "${rawId}/task-3" finished with result: ok` },
  ], { append: true })
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 7 })

  await call('rename', session, { title: 'Fresh tasks done' })
  const settledRow = await until('background clears once genuine tasks finish', () => {
    const row = rowOf(session)
    return row?.title === 'Fresh tasks done' && !row?.background ? row : null
  }, SLOW)
  assert.equal(isAlive(secondPid), true, 'replacement sharedAcp should still own the session before idle retirement')
  assert.equal(settledRow.agy_pane_background, undefined, 'stale pre-restart task must not leak into agy_pane_background once live tasks end')
  assert.deepEqual(settledRow.background_ended?.map((task) => task.id), [`${rawId}/task-2`, `${rawId}/task-3`])

  // Now that only stale pre-restart task-1 remains unclosed, sharedAcp retires cleanly.
  await until('sharedAcp retires after genuine tasks end', () => !isAlive(secondPid), SLOW)
})

test('resuming an Assistant session on a replacement worker does not resurrect stale tasks, leak agy_pane_background, or block Assistant idle reaping', { timeout: 20_000 }, async (t) => {
  const { home, agyDir, node, rowOf, start, call } = await createFixture(t, {
    assistantAcpIdleMs: 500,
    promptInactivityMs: 0,
  })
  const pids = () => node.last('runtime.assistant_pids')?.pids ?? {}

  const assistant = await start({ assistant: true })
  const rawId = toAgyId(assistant)
  const firstPid = await until('initial Assistant worker started', () => pids()[assistant], SLOW)

  const staleStartedAt = new Date(Date.now() - 60_000).toISOString()
  writeTranscriptSteps(agyDir, rawId, runningTaskSteps(rawId, [{ num: 1, startedAt: staleStartedAt, description: 'Stale assistant task' }]))
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 2 })

  process.kill(firstPid, 'SIGKILL')
  await until('first Assistant worker cleared', () => !pids()[assistant], SLOW)

  await call('send', assistant, { assistant: true, text: 'resume assistant after crash' })
  const secondPid = await until('replacement Assistant worker started', () => {
    const pid = pids()[assistant]
    return pid && pid !== firstPid ? pid : null
  }, SLOW)

  await call('rename', assistant, { title: 'Assistant post-restart' })
  const listed = await until('Assistant row published', () => {
    const row = rowOf(assistant)
    return row?.title === 'Assistant post-restart' ? row : null
  }, SLOW)
  assert.equal(listed.background, undefined)
  assert.equal(listed.agy_pane_background, undefined)

  await until('replacement Assistant worker retires after idle timeout', () => !pids()[assistant] && !isAlive(secondPid), SLOW)
})

test('same-process re-resume for supervision policy updates preserves genuine running background tasks', { timeout: 20_000 }, async (t) => {
  const { home, agyDir, node, calls, rowOf, start, call } = await createFixture(t, {
    assistantAcpIdleMs: 350,
    promptInactivityMs: 0,
  })
  const pids = () => node.last('runtime.assistant_pids')?.pids ?? {}

  const assistant = await start({ assistant: true })
  const rawId = toAgyId(assistant)
  const workerPid = await until('Assistant worker started', () => pids()[assistant], SLOW)

  const liveStartedAt = new Date().toISOString()
  writeTranscriptSteps(agyDir, rawId, runningTaskSteps(rawId, [{ num: 1, startedAt: liveStartedAt, description: 'Active task across policy reload' }]))
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 2 })

  await call('rename', assistant, { title: 'Before policy reload' })
  await until('live task reported before re-resume', () => rowOf(assistant)?.background?.length === 1, SLOW)

  const resumesBefore = calls().filter((entry) => entry.method === 'session/resume' && entry.params?.sessionId === rawId).length
  await call('send', assistant, {
    assistant: true,
    text: 'continue with policy',
    supervision_instructions: 'Keep replies concise.',
  })
  await until('same-process session/resume executed', () =>
    calls().filter((entry) => entry.method === 'session/resume' && entry.params?.sessionId === rawId).length > resumesBefore, SLOW)

  assert.equal(pids()[assistant], workerPid, 'policy update must reuse the same Assistant worker')
  await delay(500)
  assert.equal(isAlive(workerPid), true, 'live task must still protect worker after same-process re-resume')
  assert.deepEqual(rowOf(assistant)?.background?.map((task) => task.id), [`${rawId}/task-1`])
})

test('native terminal pane projection stays intact in agy_pane_background while unloaded and suppresses leaks when ACP owns the session or native.killed is set', { timeout: 20_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-pane-bg-'))
  const agyDir = join(home, 'config')
  mkdirSync(agyDir, { recursive: true })
  const record = join(home, 'requests.jsonl')
  writeFileSync(record, '')

  // Pre-seed a standalone on-disk conversation representing an independent terminal pane session.
  const paneRawId = '33333333-4444-4555-8666-777777777777'
  const paneSid = `agy-${paneRawId}`
  const paneStartedAt = new Date(Date.now() - 60_000).toISOString()
  writeTranscriptSteps(agyDir, paneRawId, runningTaskSteps(paneRawId, [{ num: 1, startedAt: paneStartedAt, description: 'Terminal pane background task' }]))
  upsertSummary(agyDir, paneRawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', killed: 0, stepCount: 2 })

  // Pre-seed a separate unloaded conversation whose native summary marks it killed.
  const killedDiskRawId = '44444444-5555-4666-8777-888888888888'
  const killedDiskSid = `agy-${killedDiskRawId}`
  writeTranscriptSteps(agyDir, killedDiskRawId, runningTaskSteps(killedDiskRawId, [{ num: 1, startedAt: paneStartedAt, description: 'Dead killed disk task' }]))
  upsertSummary(agyDir, killedDiskRawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', killed: 1, stepCount: 2 })

  const node = await startFakeNode(t, { features: ['assistant_pids'] })
  const runtime = createAgyRuntime({
    home,
    agyDir,
    agyBin: process.execPath,
    agyArgs: [policyFake, '--record', record, 'acp'],
    personadBin: '/missing',
    socketPath: node.path,
    sharedAcpIdleMs: 500,
    promptInactivityMs: 0,
    log: () => {},
  })
  t.after(async () => {
    await runtime.stop()
    rmSync(home, { recursive: true, force: true })
  })
  await runtime.start()
  await node.ready

  const rowOf = (sid) => node.last('runtime.sessions')?.sessions.find((entry) => entry.session_id === sid)
  const calls = () => readFileSync(record, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)

  // Standalone native terminal pane (not in acp.loadedSessions, not native.killed) preserves agy_pane_background.
  const unloadedRow = await until('standalone pane session listed', () => rowOf(paneSid), SLOW)
  assert.equal(unloadedRow.background, undefined)
  assert.deepEqual(unloadedRow.agy_pane_background?.map((task) => task.id), [`${paneRawId}/task-1`])

  // Unloaded session with native.killed === true must report neither background nor agy_pane_background.
  const killedDiskRow = await until('killed unloaded session listed', () => rowOf(killedDiskSid), SLOW)
  assert.equal(killedDiskRow.background, undefined)
  assert.equal(killedDiskRow.agy_pane_background, undefined)

  // While sharedAcp holds the conversation loaded (for example via session.modes), pre-load tasks neither
  // resurrect into row.background nor leak into agy_pane_background, and do not lock sharedAcp idle retirement.
  await node.peer.call('session.modes', { session_id: paneSid, model: 'test-model' })
  const sharedPid = await until('sharedAcp resumed standalone session', () =>
    calls().findLast((entry) => entry.method === 'session/resume' && entry.params?.sessionId === paneRawId)?.worker, SLOW)

  await node.peer.call('session.rename', { session_id: paneSid, title: 'Pane inspected by ACP' })
  const inspectedRow = await until('inspected pane row published', () => {
    const row = rowOf(paneSid)
    return row?.title === 'Pane inspected by ACP' ? row : null
  }, SLOW)
  assert.equal(inspectedRow.background, undefined)
  assert.equal(inspectedRow.agy_pane_background, undefined)
  await until('sharedAcp retires cleanly after inspecting standalone pane session', () => !isAlive(sharedPid), SLOW)

  // Once sharedAcp has retired (no longer in acp.loadedSessions), standalone pane projection returns.
  await node.peer.call('session.rename', { session_id: paneSid, title: 'Pane unloaded again' })
  const reloadedPaneRow = await until('unloaded pane row published again', () => {
    const row = rowOf(paneSid)
    return row?.title === 'Pane unloaded again' ? row : null
  }, SLOW)
  assert.equal(reloadedPaneRow.background, undefined)
  assert.deepEqual(reloadedPaneRow.agy_pane_background?.map((task) => task.id), [`${paneRawId}/task-1`])

  // When native summary marks an ACP-loaded session killed, even a fresh-timestamp task is omitted from both
  // row.background and agy_pane_background.
  const liveSession = (await node.peer.call('session.start', { cwd: home })).session.session_id
  const liveRawId = toAgyId(liveSession)
  const liveStartedAt = new Date().toISOString()
  writeTranscriptSteps(agyDir, liveRawId, runningTaskSteps(liveRawId, [{ num: 1, startedAt: liveStartedAt, description: 'Killed session task' }]))
  upsertSummary(agyDir, liveRawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', killed: 1, stepCount: 2 })
  await node.peer.call('session.rename', { session_id: liveSession, title: 'Native killed session' })
  const killedRow = await until('killed session row published', () => {
    const row = rowOf(liveSession)
    return row?.title === 'Native killed session' ? row : null
  }, SLOW)
  assert.equal(killedRow.background, undefined)
  assert.equal(killedRow.agy_pane_background, undefined)
})

test('tasks without a parseable started_at remain live while loaded, while tasks just outside the clock skew margin are filtered out', { timeout: 20_000 }, async (t) => {
  const { home, agyDir, rowOf, start, call } = await createFixture(t, {
    sharedAcpIdleMs: 5_000,
    promptInactivityMs: 0,
  })

  const session = await start()
  const rawId = toAgyId(session)
  const beforeCutoff = new Date(Date.now() - 5_000).toISOString()

  writeTranscriptSteps(agyDir, rawId, [
    {
      step_index: 0,
      type: 'PLANNER_RESPONSE',
      status: 'DONE',
      created_at: beforeCutoff,
      tool_calls: [
        { name: 'run_command', args: { CommandLine: JSON.stringify('echo old') } },
        { name: 'run_command', args: { CommandLine: JSON.stringify('echo untimestamped') } },
      ],
    },
    {
      step_index: 1,
      type: 'GENERIC',
      status: 'RUNNING',
      created_at: beforeCutoff,
      content: `Created At: ${beforeCutoff}\nTool is running as a background task with task id: ${rawId}/task-1\nTask Description: Outside skew window`,
    },
    {
      step_index: 2,
      type: 'GENERIC',
      status: 'RUNNING',
      content: `Tool is running as a background task with task id: ${rawId}/task-2\nTask Description: Missing timestamp`,
    },
  ])
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 3 })

  await call('rename', session, { title: 'Skew and missing timestamp check' })
  const listed = await until('only missing-timestamp task stays live', () => {
    const row = rowOf(session)
    return row?.title === 'Skew and missing timestamp check' && row?.background?.length === 1 ? row : null
  }, SLOW)
  assert.deepEqual(listed.background.map((task) => task.id), [`${rawId}/task-2`])
  assert.equal(listed.agy_pane_background, undefined)
})

test('50 stale pre-restart tasks do not crowd out a 51st post-restart live task from row.background, idle reaping, or interrupt protection', { timeout: 20_000 }, async (t) => {
  const { home, agyDir, startedPids, rowOf, start, call, request } = await createFixture(t, {
    sharedAcpIdleMs: 500,
    promptInactivityMs: 0,
  })

  const session = await start()
  const rawId = toAgyId(session)
  const firstPid = await until('initial sharedAcp worker started', () => startedPids()[0], SLOW)

  // Seed 50 stale unclosed pre-restart tasks (hitting the 50-row emission cap).
  const staleBase = Date.now() - 120_000
  const staleTasks = Array.from({ length: 50 }, (_, idx) => ({
    num: idx + 1,
    startedAt: new Date(staleBase + idx * 100).toISOString(),
    description: `Stale pre-restart task ${idx + 1}`,
  }))
  writeTranscriptSteps(agyDir, rawId, runningTaskSteps(rawId, staleTasks, 0))
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 51 })

  process.kill(firstPid, 'SIGKILL')
  await until('first sharedAcp worker exited', () => !isAlive(firstPid), SLOW)

  await call('send', session, { text: 'resume after 50 stale tasks' })
  const resumed = await until('fresh sharedAcp resumed session', () => {
    const entry = request('session/prompt', session)
    return entry && entry.worker !== firstPid ? entry : null
  }, SLOW)
  const secondPid = resumed.worker

  // Launch the 51st task inside the replacement ACP process.
  const freshStartedAt = new Date().toISOString()
  writeTranscriptSteps(agyDir, rawId, runningTaskSteps(rawId, [
    { num: 51, startedAt: freshStartedAt, description: 'Live 51st task after restart' },
  ], 51), { append: true })
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 53 })

  await call('rename', session, { title: 'Live 51st task active' })
  const activeRow = await until('51st live task reported despite 50 stale pre-restart tasks', () => {
    const row = rowOf(session)
    return row?.title === 'Live 51st task active' && row?.background?.length === 1 ? row : null
  }, SLOW)
  assert.deepEqual(activeRow.background.map((task) => task.id), [`${rawId}/task-51`])
  assert.equal(activeRow.agy_pane_background, undefined)

  // A subsequent list refresh hitting listedTranscriptCache (transcript unchanged) must still report task-51.
  await call('rename', session, { title: 'Live 51st task cached' })
  const cachedRow = await until('cached listed row still reports 51st live task', () => {
    const row = rowOf(session)
    return row?.title === 'Live 51st task cached' ? row : null
  }, SLOW)
  assert.deepEqual(cachedRow.background?.map((task) => task.id), [`${rawId}/task-51`])
  assert.equal(cachedRow.agy_pane_background, undefined)

  // Interrupt on an idle session with a live 51st background task must refuse with turn_over_background.
  await assert.rejects(call('interrupt', session), (err) => err?.code === 'turn_over_background')

  // The 51st live task must protect sharedAcp from idle reaping.
  await delay(1_100)
  assert.equal(isAlive(secondPid), true, 'sharedAcp must stay alive while 51st live task is running')

  // Complete task-51 while secondPid still owns the session, then verify clean retirement.
  await call('modes', session, { model: 'test-model' })
  const endedAt = new Date(Date.now() + 1_000).toISOString()
  writeTranscriptSteps(agyDir, rawId, [
    { step_index: 53, type: 'SYSTEM_MESSAGE', created_at: endedAt, content: `Task id "${rawId}/task-51" finished with result: ok` },
  ], { append: true })
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 54 })

  await call('rename', session, { title: 'Live 51st task done' })
  const settledRow = await until('background clears once 51st live task completes', () => {
    const row = rowOf(session)
    return row?.title === 'Live 51st task done' && !row?.background ? row : null
  }, SLOW)
  assert.equal(isAlive(secondPid), true)
  assert.equal(settledRow.agy_pane_background, undefined)
  assert.deepEqual(settledRow.background_ended?.map((task) => task.id), [`${rawId}/task-51`])

  await until('sharedAcp retires cleanly once only the 50 stale tasks remain', () => !isAlive(secondPid), SLOW)
})

test('background ownership tolerates export skew without holding the foreground interval', { timeout: 20_000 }, async (t) => {
  let elapsed = 0
  const { home, agyDir, rowOf, start, call, request } = await createFixture(t, {
    sharedAcpIdleMs: 5_000,
    workClock: () => elapsed,
  })

  const session = await start()
  const rawId = toAgyId(session)

  // Seed one stale task well outside the 2s floor plus one live task 1.5s behind loadedAt
  // (outside whole-second rounding but inside the worker ownership floor).
  const staleAt = new Date(Date.now() - 60_000).toISOString()
  const skewedLiveAt = new Date(Date.now() - 1_500).toISOString()
  writeTranscriptSteps(agyDir, rawId, runningTaskSteps(rawId, [
    { num: 1, startedAt: staleAt, description: 'Stale pre-floor task' },
    { num: 2, startedAt: skewedLiveAt, description: 'Skewed live task within 2s floor' },
  ], 0))
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 3 })

  await call('send', session, { text: 'hold while skewed background task runs' })
  await until('held prompt dispatched', () => request('session/prompt', session), SLOW)

  elapsed = 16 * 60_000
  await until('foreground releases while only the skewed task belongs to this worker', () =>
    rowOf(session)?.status === 'idle' && rowOf(session)?.turn_error, SLOW)
  assert.deepEqual(rowOf(session)?.background?.map((task) => task.id), [`${rawId}/task-2`])

  const endedAt = new Date(Date.now() + 1_000).toISOString()
  writeTranscriptSteps(agyDir, rawId, [
    { step_index: 3, type: 'SYSTEM_MESSAGE', created_at: endedAt, content: `Task id "${rawId}/task-2" finished with result: ok` },
  ], { append: true })
  upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 4 })

  await call('rename', session, { title: 'Background task ended' })
  await until('the remaining stale task stays outside the display', () =>
    rowOf(session)?.title === 'Background task ended' && !rowOf(session)?.background?.length, SLOW)
})

const INSPECT_FAKE_ACP_SOURCE = `
import { appendFileSync, existsSync, readFileSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { createInterface } from 'node:readline'

if (process.argv.includes('models')) { console.log('test-model\\tTest Model'); process.exit(0) }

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
  appendFileSync(callsFile, JSON.stringify({ worker: process.pid, method, params }) + '\\n')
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
  if (entry?.holdTrajectory) {
    writeFileSync(dir + '/trajectory-held', '')
    while (!existsSync(dir + '/release-trajectory')) {
      await new Promise((resolve) => setTimeout(resolve, 15))
    }
  }
  res.end(JSON.stringify({
    status: 'CASCADE_RUN_STATUS_IDLE',
    trajectory: { cascadeId: params.cascadeId, steps: entry?.steps || [] },
  }))
})

await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
writeFileSync(logFile, 'Language server listening on random port at ' + server.address().port + ' for HTTP\\n')

const rl = createInterface({ input: process.stdin })
rl.on('line', (line) => {
  const req = JSON.parse(line)
  appendFileSync(callsFile, JSON.stringify({ worker: process.pid, ...req }) + '\\n')
  if (req.id === undefined) return
  if (req.method === 'initialize') {
    send({ id: req.id, result: { protocolVersion: 1, agentInfo: { version: '1.6.0' } } })
    return
  }
  if (req.method === 'session/resume' && req.params?.sessionId) {
    loaded.add(req.params.sessionId)
  }
  send({ id: req.id, result: {} })
})
rl.on('close', () => server.close(() => process.exit(0)))
`

test('read-only ACP trajectory and tail inspection preserve agy_pane_background and keep agy_acp_active false until genuine takeover', { timeout: 20_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-readonly-inspect-'))
  const agyDir = join(home, 'config')
  mkdirSync(agyDir, { recursive: true })
  const callsFile = join(home, 'calls.jsonl')
  writeFileSync(callsFile, '')
  const fakeScript = join(home, 'fake-acp.mjs')
  writeFileSync(fakeScript, INSPECT_FAKE_ACP_SOURCE)

  const cutRawId = '55555555-6666-4777-8888-999999999999'
  const cutSid = `agy-${cutRawId}`
  const errRawId = '66666666-7777-4888-8999-aaaaaaaaaaaa'
  const errSid = `agy-${errRawId}`
  const startedAt = new Date(Date.now() - 120_000).toISOString()
  const oldMtime = new Date(Date.now() - 120_000)

  const seedPaneConversation = (rawId, stepCount) => {
    const steps = [
      { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: startedAt, content: 'Start server' },
      ...runningTaskSteps(rawId, [{ num: 1, startedAt, description: 'External terminal background shell' }], 1),
    ]
    writeTranscriptSteps(agyDir, rawId, steps)
    const transcriptFile = join(agyDir, 'brain', rawId, '.system_generated', 'logs', 'transcript.jsonl')
    utimesSync(transcriptFile, oldMtime, oldMtime)
    upsertSummary(agyDir, rawId, home, { status: 'CASCADE_RUN_STATUS_IDLE', killed: 0, stepCount })
    return steps
  }

  // cutRawId triggers maybeReconcileNativeCut because summary step_count (1) lags max step_index (2).
  const cutSteps = seedPaneConversation(cutRawId, 1)
  // errRawId triggers readNativeError because summary step_count (4) exceeds exported steps (0..2).
  const errSteps = seedPaneConversation(errRawId, 4)

  const toNativeStep = (step) => ({
    type: `CORTEX_STEP_TYPE_${step.type}`,
    status: step.status === 'RUNNING' ? 'CORTEX_STEP_STATUS_RUNNING' : 'CORTEX_STEP_STATUS_DONE',
    metadata: {
      source: step.type === 'USER_INPUT' ? 'CORTEX_STEP_SOURCE_USER_EXPLICIT' : 'MODEL',
      createdAt: step.created_at,
    },
    ...(step.type === 'USER_INPUT' ? { userInput: { items: [{ text: step.content }] } } : {}),
  })

  writeFileSync(join(home, 'native.json'), JSON.stringify({
    [cutRawId]: {
      holdTrajectory: true,
      steps: cutSteps.map(toNativeStep),
    },
    [errRawId]: {
      stepsRequireLoad: true,
      steps: [
        ...errSteps.map(toNativeStep),
        {
          type: 'CORTEX_STEP_TYPE_ERROR_MESSAGE',
          status: 'CORTEX_STEP_STATUS_DONE',
          metadata: { createdAt: startedAt },
          errorMessage: { error: { userErrorMessage: 'Rate limit exceeded' } },
        },
      ],
    },
  }))

  const node = await startFakeNode(t, { features: ['assistant_pids'] })
  const runtime = createAgyRuntime({
    home,
    agyDir,
    agyBin: process.execPath,
    agyArgs: [fakeScript, home],
    personadBin: '/missing',
    socketPath: node.path,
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

  const rowOf = (sid) => node.last('runtime.sessions')?.sessions.find((entry) => entry.session_id === sid)
  const calls = () => readFileSync(callsFile, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)
  const refreshRow = async (sid, title) => {
    const before = node.all('runtime.sessions').length
    await node.peer.call('session.rename', { session_id: sid, title })
    return until(`row ${sid} updated to ${title}`, () => {
      const row = rowOf(sid)
      return node.all('runtime.sessions').length > before && row?.title === title ? row : null
    }, SLOW)
  }

  // Baseline before any read-only inspection.
  const initialCut = await until('cut session listed', () => rowOf(cutSid), SLOW)
  assert.deepEqual(initialCut.agy_pane_background?.map((task) => task.id), [`${cutRawId}/task-1`])
  assert.equal(initialCut.agy_acp_active, false)

  // Trigger maybeReconcileNativeCut via session.items while GetCascadeTrajectory is held in flight.
  const itemsFlight = node.peer.call('session.items', { session_id: cutSid })
  await until('read-only cut probe loaded and held in GetCascadeTrajectory', () => existsSync(join(home, 'trajectory-held')), SLOW)
  const sharedPid = calls().find((c) => c.method === 'session/resume' && c.params?.sessionId === cutRawId)?.worker
  assert.ok(sharedPid, 'expected session/resume during read-only trajectory inspection')
  assert.equal(isAlive(sharedPid), true)

  // While the read-only trajectory probe is in flight, agy_pane_background must remain populated and agy_acp_active false.
  const duringCut = await refreshRow(cutSid, 'During read-only cut probe')
  assert.equal(duringCut.background, undefined)
  assert.deepEqual(duringCut.agy_pane_background?.map((task) => task.id), [`${cutRawId}/task-1`])
  assert.equal(duringCut.agy_acp_active, false)

  // Release GetCascadeTrajectory and verify the pane task survives after inspection while sharedAcp stays alive.
  writeFileSync(join(home, 'release-trajectory'), '')
  await itemsFlight
  const afterCut = await refreshRow(cutSid, 'After read-only cut probe')
  assert.equal(isAlive(sharedPid), true, 'sharedAcp should still be alive within sharedAcpIdleMs')
  assert.equal(afterCut.background, undefined)
  assert.deepEqual(afterCut.agy_pane_background?.map((task) => task.id), [`${cutRawId}/task-1`])
  assert.equal(afterCut.agy_acp_active, false)

  // Trigger readNativeError reload (404 -> session/resume -> GetCascadeTrajectorySteps) on errSid.
  const errPage = await node.peer.call('session.items', { session_id: errSid })
  assert.ok(errPage.items.some((item) => item.text?.includes('Rate limit exceeded')))
  assert.equal(calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === errRawId).length, 1)
  const afterErr = await refreshRow(errSid, 'After read-only tail error probe')
  assert.equal(isAlive(sharedPid), true)
  assert.equal(afterErr.background, undefined)
  assert.deepEqual(afterErr.agy_pane_background?.map((task) => task.id), [`${errRawId}/task-1`])
  assert.equal(afterErr.agy_acp_active, false)

  // Genuine ownership claim (session.modes) must resume the session for real, set agy_acp_active true,
  // and suppress stale pre-takeover tasks from agy_pane_background (#17138).
  const cutResumesBefore = calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === cutRawId).length
  await node.peer.call('session.modes', { session_id: cutSid, model: 'test-model' })
  assert.equal(
    calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === cutRawId).length,
    cutResumesBefore + 1,
    'genuine session.modes after read-only inspection must re-resume to claim ownership',
  )
  const ownedRow = await refreshRow(cutSid, 'After genuine modes takeover')
  assert.equal(ownedRow.background, undefined)
  assert.equal(ownedRow.agy_pane_background, undefined)
  assert.equal(ownedRow.agy_acp_active, true)
})
