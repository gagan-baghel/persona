import assert from 'node:assert/strict'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, utimesSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { isPidDead } from '../lib/acp.js'
import { createAgyRuntime } from '../lib/runtime.js'

const FAKE = fileURLToPath(new URL('./fake-acp-rewind.mjs', import.meta.url))
const RAW = '11111111-2222-4333-8444-555555555555'
const EMPTY_RAW = '22222222-3333-4444-8555-666666666666'
const HEALTHY_RAW = '33333333-4444-4555-8666-777777777777'
const SESSION = `agy-${RAW}`
const EMPTY_SESSION = `agy-${EMPTY_RAW}`
const HEALTHY_SESSION = `agy-${HEALTHY_RAW}`
const AT = '2026-01-02T12:00:00Z'

function createSummaryDb(configDir, rows = []) {
  const db = new DatabaseSync(join(configDir, 'conversation_summaries.db'))
  db.exec('CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
  const insert = db.prepare('INSERT INTO conversation_summaries VALUES (?, ?, 0, 0, ?, ?, ?, ?)')
  for (const r of rows) {
    insert.run(r.id, r.status ?? 'CASCADE_RUN_STATUS_IDLE', r.stepCount ?? 1, r.title ?? 'Session', JSON.stringify([`file://${r.cwd}`]), r.updatedAt ?? new Date().toISOString())
  }
  return db
}

function writeTranscript(configDir, rawId, text = 'Prior prompt.') {
  const logs = join(configDir, 'brain', rawId, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  writeFileSync(join(logs, 'transcript_full.jsonl'), [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: AT, content: text },
    { step_index: 1, type: 'PLANNER_RESPONSE', source: 'MODEL', status: 'DONE', created_at: AT, content: 'Prior answer.' },
  ].map((s) => JSON.stringify(s)).join('\n') + '\n')
}

function writePersonaState(configDir, rawId, overrides = {}) {
  const dir = join(configDir, 'brain', rawId)
  mkdirSync(dir, { recursive: true })
  writeFileSync(join(dir, '.persona-session.json'), JSON.stringify({
    version: 1,
    raw_id: rawId,
    runtime: 'agy',
    launcher: 'agy',
    prefix: 'agy-',
    created_at: Date.now() - 120_000,
    cwd: overrides.cwd || dir,
    awaiting_first_message: false,
    assistant: false,
    deferred: false,
    ...overrides,
  }) + '\n')
}

async function setupEnv(t, options = {}) {
  const home = mkdtempSync(join(tmpdir(), 'agy-unreadable-'))
  const config = join(home, 'config')
  const workDir = join(home, 'workspace')
  mkdirSync(config, { recursive: true })
  mkdirSync(workDir, { recursive: true })
  writeFileSync(join(home, 'calls.jsonl'), '')
  const nativeFile = join(home, 'trajectory.json')
  const writeSnapshot = (snap) => writeFileSync(nativeFile, JSON.stringify({
    lazyService: true,
    status: 'CASCADE_RUN_STATUS_IDLE',
    trajectory: { cascadeId: RAW, steps: [] },
    ...snap,
  }))
  writeSnapshot(options.snapshot || {})

  const binary = join(home, 'agy')
  writeFileSync(binary, `#!/bin/sh\nexec '${process.execPath}' '${FAKE}' '${home}' "$@"\n`)
  chmodSync(binary, 0o700)

  let db = null
  if (options.summaryMode === 'corrupt') {
    writeFileSync(join(config, 'conversation_summaries.db'), 'not-a-sqlite-database')
  } else if (options.summaryMode !== 'absent') {
    db = createSummaryDb(config, (options.summaryRows || []).map((r) => ({ cwd: workDir, ...r })))
  }

  options.prepare?.({ home, config, workDir, db })

  const node = await startFakeNode(t, { features: ['assistant_pids'] })
  const runtime = createAgyRuntime({
    home,
    agyDir: config,
    agyBin: binary,
    personadBin: binary,
    socketPath: node.path,
    log: () => {},
    coldStartGateMs: 0,
    exportPollMs: 20,
    refreshMs: 0,
    ...(options.runtimeOptions || {}),
  })
  t.after(async () => {
    await runtime.stop()
    try { db?.close() } catch {}
    rmSync(home, { recursive: true, force: true })
  })
  runtime.start()
  await node.ready
  await until('initial sessions pushed', () => node.all('runtime.sessions').length >= 1, 10_000)

  const rows = () => node.last('runtime.sessions')?.sessions || []
  const rowOf = (sid) => rows().find((r) => r.session_id === sid)
  const calls = () => readFileSync(join(home, 'calls.jsonl'), 'utf8').split('\n').filter(Boolean).map(JSON.parse)
  const pids = () => node.last('runtime.assistant_pids')?.pids || {}
  let refreshSeq = 0
  const refresh = async (sid = SESSION) => {
    const before = node.all('runtime.sessions').length
    await node.peer.call('session.rename', { session_id: sid, title: `Refresh ${++refreshSeq}` })
    await until('sessions refreshed', () => node.all('runtime.sessions').length > before, 10_000)
  }
  return { home, config, workDir, db, node, runtime, rows, rowOf, calls, pids, refresh, writeSnapshot }
}

test('missing local DB + absent summary row fast-fails on attempt 0 with retryable:false, retires inbox ACP child, and marks historical transcript read-only', async (t) => {
  const unreadable = `Failed to read session ${RAW}; retry, or load it with session/load`
  const { config, workDir, node, runtime, rowOf, calls, pids } = await setupEnv(t, {
    snapshot: { resumePlan: [{ error: unreadable }, { error: unreadable }] },
    runtimeOptions: { missingDbGraceMs: 0 },
    prepare: ({ config, workDir }) => {
      writeTranscript(config, RAW)
      writePersonaState(config, RAW, { cwd: workDir, assistant: true, origin: 'inbox' })
    },
  })

  // Historical transcript without local DB or summary row is already listed read-only.
  const initial = rowOf(SESSION)
  assert.ok(initial, 'transcript zombie stays listed for history viewing')
  assert.equal(initial.capabilities?.read, true)
  assert.equal(initial.capabilities?.send, false)
  assert.equal(initial.capabilities?.rewind, false, 'preserves inbox capabilities alongside read-only')
  assert.equal(initial.read_only_reason, 'session_unreadable')

  // Direct send fast-fails on attempt 0 (single session/resume), retires the inbox ACP child before rejecting.
  await assert.rejects(
    node.peer.call('session.send', {
      session_id: SESSION,
      text: 'Hello?',
      assistant: true,
      origin: 'inbox',
      origin_token: 'inbox-tok-unreadable',
    }),
    (err) => err.code === 'not_found' &&
      err.message === unreadable &&
      err.data?.delivered === 'none' &&
      err.data?.reason === 'session_unreadable' &&
      err.data?.retryable === false,
  )

  const resumes = calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === RAW)
  assert.equal(resumes.length, 1, 'must fast-fail on 1st session/resume without a 2nd retry')
  assert.equal(calls().filter((c) => c.method === 'session/prompt').length, 0)

  const workerPid = resumes[0].worker
  assert.ok(Number.isInteger(workerPid) && workerPid > 0)
  assert.equal(isPidDead(workerPid), true, 'zombie inbox ACP child must be dead before session.send rejects')
  assert.equal(pids()[SESSION], undefined, 'assistant PID must be cleared after retirement')
  assert.equal(runtime._debugStats().clientCount, 1, 'only the default shared client remains in clients')

  // Temporary inbox policy directory must be cleaned up on retirement.
  const policyEntries = existsSync(join(config, 'inbox-policy')) ? readdirSync(join(config, 'inbox-policy')) : []
  assert.deepEqual(policyEntries, [], 'temporary inbox settings directory must be removed')

  await until('read-only row stays published after failed send', () => {
    const r = rowOf(SESSION)
    return r?.capabilities?.read === true && r?.capabilities?.send === false && r?.read_only_reason === 'session_unreadable'
  })
})

test('empty DB-less zombie sessions are excluded from listSessions and empty sessions that fail session_unreadable disappear', async (t) => {
  const unreadable = `Failed to read session ${RAW}; retry, or load it with session/load`
  const { node, rowOf, calls, pids } = await setupEnv(t, {
    summaryRows: [
      { id: HEALTHY_RAW, title: 'Healthy' },
      { id: RAW, title: 'Stale empty' },
    ],
    snapshot: { resumePlan: [{ error: unreadable }, { error: unreadable }] },
    runtimeOptions: { missingDbGraceMs: 0 },
    prepare: ({ config, workDir }) => {
      writeTranscript(config, HEALTHY_RAW, 'Healthy prompt')
      // EMPTY_RAW has .persona-session.json + cache metadata, NO transcript, NO .db, NO summary row.
      writePersonaState(config, EMPTY_RAW, { cwd: workDir, assistant: true, awaiting_first_message: true })
      mkdirSync(join(config, 'cache'), { recursive: true })
      writeFileSync(join(config, 'cache', 'conversation_metadata.json'), JSON.stringify({
        conversations: { [EMPTY_RAW]: { last_modified_time: AT, summary: { Title: 'Ghost' } } },
      }))
      // RAW has .persona-session.json + stale summary row, NO transcript, NO .db.
      writePersonaState(config, RAW, { cwd: workDir, assistant: true, awaiting_first_message: true })
    },
  })

  assert.ok(rowOf(HEALTHY_SESSION), 'healthy session stays listed')
  assert.equal(rowOf(EMPTY_SESSION), undefined, 'empty DB-less zombie must be excluded from listSessions')
  assert.ok(rowOf(SESSION), 'session with summary row is initially listed')

  await assert.rejects(
    node.peer.call('session.send', { session_id: SESSION, text: 'Wake up', assistant: true }),
    (err) => err.code === 'not_found' && err.data?.reason === 'session_unreadable' && err.data?.retryable === false,
  )
  const resumes = calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === RAW)
  assert.equal(resumes.length, 2, 'summary row present -> retries once before marking unreadable')
  assert.equal(isPidDead(resumes[0].worker), true, 'assistant ACP child must be retired after attempt 1 failure')
  assert.equal(pids()[SESSION], undefined)

  await until('empty unreadable session omitted from listSessions', () => rowOf(SESSION) === undefined)
  assert.ok(rowOf(HEALTHY_SESSION), 'healthy session remains unaffected')
})

test('brand-new session within createdAt grace window stays sendable and preserves 1 retry on session/resume', async (t) => {
  const unreadable = `Failed to read session ${RAW}; retry, or load it with session/load`
  const { node, rowOf, calls, runtime } = await setupEnv(t, {
    snapshot: {
      resumePlan: [{ error: unreadable }, {}],
      promptPlan: [{ reply: 'Recovered inside grace window.' }],
    },
    runtimeOptions: { missingDbGraceMs: 60_000 },
    prepare: ({ config, workDir }) => {
      writePersonaState(config, RAW, { cwd: workDir, created_at: Date.now(), awaiting_first_message: true })
    },
  })

  const row = rowOf(SESSION)
  assert.ok(row, 'brand-new empty session within grace window must remain listed')
  assert.notEqual(row.capabilities?.send, false)
  assert.equal(row.read_only_reason, undefined)

  await node.peer.call('session.send', { session_id: SESSION, text: 'First turn' })
  await until('recovered reply published', () => rowOf(SESSION)?.last_text === 'Recovered inside grace window.' && runtime.idle())
  assert.equal(calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === RAW).length, 2)
  assert.equal(calls().filter((c) => c.method === 'session/prompt').length, 1)
})

test('corrupt conversation_summaries.db fails closed in listSessions and keeps 1 retry in runTurn', async (t) => {
  const unreadable = `Failed to read session ${RAW}; retry, or load it with session/load`
  const { node, rowOf, calls, runtime } = await setupEnv(t, {
    summaryMode: 'corrupt',
    snapshot: {
      resumePlan: [{ error: unreadable }, {}],
      promptPlan: [{ reply: 'Fail-closed retry succeeded.' }],
    },
    runtimeOptions: { missingDbGraceMs: 0 },
    prepare: ({ config, workDir }) => {
      writeTranscript(config, RAW)
      writePersonaState(config, EMPTY_RAW, { cwd: workDir, awaiting_first_message: true })
    },
  })

  const transcriptRow = rowOf(SESSION)
  assert.ok(transcriptRow, 'transcript session remains listed under corrupt summary DB')
  assert.notEqual(transcriptRow.capabilities?.send, false)
  assert.equal(transcriptRow.read_only_reason, undefined)

  const emptyRow = rowOf(EMPTY_SESSION)
  assert.ok(emptyRow, 'empty session fails closed and stays listed under corrupt summary DB')
  assert.notEqual(emptyRow.capabilities?.send, false)
  assert.equal(emptyRow.read_only_reason, undefined)

  await node.peer.call('session.send', { session_id: SESSION, text: 'Try again' })
  await until('retry succeeded under corrupt summary DB', () => rowOf(SESSION)?.last_text === 'Fail-closed retry succeeded.' && runtime.idle())
  assert.equal(calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === RAW).length, 2)
})

test('restoring conversations/<id>.db self-heals unreadableSessions and restores send capability', async (t) => {
  const unreadable = `Failed to read session ${RAW}; retry, or load it with session/load`
  const staleUnreadable = `Failed to read session ${HEALTHY_RAW}; retry, or load it with session/load`
  const { config, node, rowOf, refresh, writeSnapshot } = await setupEnv(t, {
    summaryRows: [{ id: HEALTHY_RAW, title: 'Stale summary' }],
    snapshot: { resumePlan: [{ error: unreadable }, { error: staleUnreadable }, { error: staleUnreadable }] },
    runtimeOptions: { missingDbGraceMs: 0 },
    prepare: ({ config, workDir }) => {
      writeTranscript(config, RAW)
      writePersonaState(config, RAW, { cwd: workDir })
      writeTranscript(config, HEALTHY_RAW, 'Stale summary transcript')
      writePersonaState(config, HEALTHY_RAW, { cwd: workDir })
    },
  })

  // 1) DB-less + summary-less session fails send and marks unreadable.
  await assert.rejects(
    node.peer.call('session.send', { session_id: SESSION, text: 'Ping' }),
    (err) => err.code === 'not_found' && err.data?.reason === 'session_unreadable' && err.data?.retryable === false,
  )
  await until('DB-less session read-only', () => rowOf(SESSION)?.capabilities?.send === false && rowOf(SESSION)?.read_only_reason === 'session_unreadable')

  // 2) Stale-summary session fails twice -> stays read-only across refreshes (does not self-heal on unchanged stale summary).
  await assert.rejects(
    node.peer.call('session.send', { session_id: HEALTHY_SESSION, text: 'Ping stale' }),
    (err) => err.code === 'not_found' && err.data?.reason === 'session_unreadable' && err.data?.retryable === false,
  )
  await until('stale-summary session read-only', () => rowOf(HEALTHY_SESSION)?.capabilities?.send === false && rowOf(HEALTHY_SESSION)?.read_only_reason === 'session_unreadable')
  await refresh(HEALTHY_SESSION)
  assert.equal(rowOf(HEALTHY_SESSION)?.capabilities?.send, false, 'unchanged stale summary row must not falsely clear unreadableSessions')
  assert.equal(rowOf(HEALTHY_SESSION)?.read_only_reason, 'session_unreadable')

  // 3) Restoring conversations/<id>.db clears unreadableSessions and restores send capability for both.
  mkdirSync(join(config, 'conversations'), { recursive: true })
  writeFileSync(join(config, 'conversations', `${RAW}.db`), 'restored-db')
  writeFileSync(join(config, 'conversations', `${HEALTHY_RAW}.db`), 'restored-db')
  writeSnapshot({ resumePlan: [{}], promptPlan: [{ reply: 'Back online.' }] })
  await refresh(SESSION)

  for (const sid of [SESSION, HEALTHY_SESSION]) {
    const healed = rowOf(sid)
    assert.ok(healed, `${sid} remains listed after DB restore`)
    assert.notEqual(healed.capabilities?.send, false, `${sid} send capability must be restored`)
    assert.equal(healed.read_only_reason, undefined, `${sid} read_only_reason must be cleared`)
  }
})

test('synthetic fixture without conversation_summaries.db keeps sessions sendable in listSessions', async (t) => {
  const { rowOf } = await setupEnv(t, {
    summaryMode: 'absent',
    runtimeOptions: { missingDbGraceMs: 0 },
    prepare: ({ config, workDir }) => {
      writeTranscript(config, RAW)
      writePersonaState(config, RAW, { cwd: workDir })
      writePersonaState(config, EMPTY_RAW, { cwd: workDir, awaiting_first_message: true })
    },
  })

  for (const sid of [SESSION, EMPTY_SESSION]) {
    const r = rowOf(sid)
    assert.ok(r, `${sid} stays listed when conversation_summaries.db is absent`)
    assert.notEqual(r.capabilities?.send, false)
    assert.equal(r.read_only_reason, undefined)
  }
})

test('shared ACP worker stays alive when a non-assistant session fast-fails with session_unreadable', async (t) => {
  const unreadable = `Failed to read session ${RAW}; retry, or load it with session/load`
  const { node, runtime, rowOf, calls, writeSnapshot } = await setupEnv(t, {
    summaryRows: [{ id: HEALTHY_RAW, title: 'Healthy coding session' }],
    snapshot: { promptPlan: [{ reply: 'Healthy reply.' }] },
    runtimeOptions: { missingDbGraceMs: 0 },
    prepare: ({ config, workDir }) => {
      writeTranscript(config, HEALTHY_RAW, 'Healthy coding prompt')
      writeTranscript(config, RAW, 'Dead coding prompt')
      writePersonaState(config, RAW, { cwd: workDir, assistant: false })
    },
  })

  // Warm the shared worker on HEALTHY_RAW.
  await node.peer.call('session.send', { session_id: HEALTHY_SESSION, text: 'Run healthy turn' })
  await until('healthy turn completes', () => rowOf(HEALTHY_SESSION)?.last_text === 'Healthy reply.' && runtime.idle())
  const sharedPid = calls().find((c) => c.method === 'session/resume' && c.params?.sessionId === HEALTHY_RAW)?.worker
  assert.ok(Number.isInteger(sharedPid) && sharedPid > 0)
  assert.equal(isPidDead(sharedPid), false)

  // Now send to DB-less dead non-assistant RAW on the shared worker.
  writeSnapshot({ resumePlan: [{ error: unreadable }, { error: unreadable }] })
  await assert.rejects(
    node.peer.call('session.send', { session_id: SESSION, text: 'Run dead turn' }),
    (err) => err.code === 'not_found' && err.data?.reason === 'session_unreadable' && err.data?.retryable === false,
  )
  assert.equal(calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === RAW).length, 1)
  assert.equal(isPidDead(sharedPid), false, 'shared ACP worker must stay alive for other sessions')
  await until('dead coding session read-only', () => rowOf(SESSION)?.capabilities?.send === false && rowOf(SESSION)?.read_only_reason === 'session_unreadable')
})

test('sendTurn fast-fails repeated sends on known unreadable sessions with zero ACP spawns, and self-heals directly on DB restore without listSessions', async (t) => {
  const unreadable = `Failed to read session ${RAW}; retry, or load it with session/load`
  const { config, node, runtime, rowOf, calls, writeSnapshot } = await setupEnv(t, {
    snapshot: { resumePlan: [{ error: unreadable }] },
    runtimeOptions: { missingDbGraceMs: 0 },
    prepare: ({ config, workDir }) => {
      writeTranscript(config, RAW)
      writePersonaState(config, RAW, { cwd: workDir, assistant: true, origin: 'inbox' })
    },
  })

  // 1st send hits ACP once, marks unreadable, and retires inbox ACP child.
  await assert.rejects(
    node.peer.call('session.send', {
      session_id: SESSION,
      text: 'First attempt',
      assistant: true,
      origin: 'inbox',
      origin_token: 'inbox-tok-repeat-1',
    }),
    (err) => err.code === 'not_found' && err.data?.reason === 'session_unreadable' && err.data?.retryable === false,
  )
  const callsAfterFirst = calls().length
  const resumesAfterFirst = calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === RAW).length
  assert.equal(resumesAfterFirst, 1)

  // 2nd send fast-fails immediately inside sendTurn: 0 new ACP calls, 0 new child spawns, 0 new inbox policy dirs.
  await assert.rejects(
    node.peer.call('session.send', {
      session_id: SESSION,
      text: 'Second attempt',
      assistant: true,
      origin: 'inbox',
      origin_token: 'inbox-tok-repeat-2',
    }),
    (err) => err.code === 'not_found' && err.message === unreadable && err.data?.delivered === 'none' && err.data?.reason === 'session_unreadable' && err.data?.retryable === false,
  )
  assert.equal(calls().length, callsAfterFirst, '2nd send must not spawn or call ACP at all')
  const policyEntries = existsSync(join(config, 'inbox-policy')) ? readdirSync(join(config, 'inbox-policy')) : []
  assert.deepEqual(policyEntries, [], '2nd fast-failed send must not leave inbox settings dirs behind')

  // Restoring conversations/<id>.db and calling session.send DIRECTLY (without listSessions/refresh first) self-heals immediately.
  mkdirSync(join(config, 'conversations'), { recursive: true })
  writeFileSync(join(config, 'conversations', `${RAW}.db`), 'restored-db')
  writeSnapshot({ resumePlan: [{}], promptPlan: [{ reply: 'Direct self-heal succeeded.' }] })
  await node.peer.call('session.send', {
    session_id: SESSION,
    text: 'After backup restore',
    assistant: true,
    origin: 'inbox',
    origin_token: 'inbox-tok-repeat-3',
  })
  await until('direct self-heal reply published', () => rowOf(SESSION)?.last_text === 'Direct self-heal succeeded.' && runtime.idle())
  assert.equal(calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === RAW).length, 2)
  assert.equal(calls().filter((c) => c.method === 'session/prompt').length, 1)
  assert.notEqual(rowOf(SESSION)?.capabilities?.send, false)
  assert.equal(rowOf(SESSION)?.read_only_reason, undefined)
})

test('brand-new external session without .persona-session.json honors missingDbGraceMs while aged external session fast-fails', async (t) => {
  const unreadableFresh = `Failed to read session ${RAW}; retry, or load it with session/load`
  const unreadableOld = `Failed to read session ${EMPTY_RAW}; retry, or load it with session/load`
  const { node, runtime, rowOf, calls, writeSnapshot } = await setupEnv(t, {
    snapshot: {
      resumePlan: [{ error: unreadableFresh }, {}],
      promptPlan: [{ reply: 'Fresh external recovered.' }],
    },
    runtimeOptions: { missingDbGraceMs: 60_000 },
    prepare: ({ config }) => {
      // Fresh external IDE/CLI session: NO .persona-session.json, fresh transcript mtime.
      writeTranscript(config, RAW, 'Fresh external prompt')
      // Aged external IDE/CLI session: NO .persona-session.json, transcript mtime aged past grace window.
      writeTranscript(config, EMPTY_RAW, 'Old external prompt')
      const oldTime = new Date(Date.now() - 120_000)
      utimesSync(join(config, 'brain', EMPTY_RAW, '.system_generated', 'logs', 'transcript_full.jsonl'), oldTime, oldTime)
      utimesSync(join(config, 'brain', EMPTY_RAW), oldTime, oldTime)
    },
  })

  // Fresh external session stays listed and writable inside grace window.
  const freshRow = rowOf(SESSION)
  assert.ok(freshRow, 'brand-new external session stays listed')
  assert.notEqual(freshRow.capabilities?.send, false)
  assert.equal(freshRow.read_only_reason, undefined)

  // Aged external session is already marked read-only.
  const oldRow = rowOf(EMPTY_SESSION)
  assert.ok(oldRow, 'aged external transcript session stays listed read-only')
  assert.equal(oldRow.capabilities?.send, false)
  assert.equal(oldRow.read_only_reason, 'session_unreadable')

  // Fresh external session retries once on transient invalidSession and succeeds.
  await node.peer.call('session.send', { session_id: SESSION, text: 'Continue fresh external' })
  await until('fresh external reply published', () => rowOf(SESSION)?.last_text === 'Fresh external recovered.' && runtime.idle())
  assert.equal(calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === RAW).length, 2)

  // Aged external session fast-fails on attempt 0 even after markPersonaDriven touches brain/<id>.
  writeSnapshot({ resumePlan: [{ error: unreadableOld }, { error: unreadableOld }] })
  await assert.rejects(
    node.peer.call('session.send', { session_id: EMPTY_SESSION, text: 'Continue old external' }),
    (err) => err.code === 'not_found' && err.data?.reason === 'session_unreadable' && err.data?.retryable === false,
  )
  assert.equal(calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === EMPTY_RAW).length, 1)
})

test('active loaded session.start session remains listed and writable past missingDbGraceMs before first message', async (t) => {
  const { node, workDir, rowOf, refresh, writeSnapshot } = await setupEnv(t, {
    runtimeOptions: { missingDbGraceMs: 0 },
    snapshot: { newSessionId: RAW },
  })

  const startedShared = await node.peer.call('session.start', { cwd: workDir })
  assert.equal(startedShared.session.session_id, SESSION)

  writeSnapshot({ newSessionId: EMPTY_RAW })
  const startedAsst = await node.peer.call('session.start', { cwd: workDir, assistant: true })
  assert.equal(startedAsst.session.session_id, EMPTY_SESSION)

  await refresh(SESSION)
  for (const sid of [SESSION, EMPTY_SESSION]) {
    const row = rowOf(sid)
    assert.ok(row, `${sid} loaded on live ACP must stay listed even past missingDbGraceMs with no DB yet`)
    assert.notEqual(row.capabilities?.send, false, `${sid} must stay writable while loaded on live ACP`)
    assert.equal(row.read_only_reason, undefined)
  }
})

test('0-byte and whitespace/non-step transcript DB-less zombies are excluded from listSessions', async (t) => {
  const ZERO_RAW = '44444444-5555-4666-8777-888888888888'
  const WS_RAW = '55555555-6666-4777-8888-999999999999'
  const { rowOf } = await setupEnv(t, {
    summaryRows: [{ id: HEALTHY_RAW, title: 'Healthy' }],
    runtimeOptions: { missingDbGraceMs: 0 },
    prepare: ({ config, workDir }) => {
      writeTranscript(config, HEALTHY_RAW, 'Healthy prompt')

      // 0-byte transcript.jsonl DB-less zombie.
      const zeroLogs = join(config, 'brain', ZERO_RAW, '.system_generated', 'logs')
      mkdirSync(zeroLogs, { recursive: true })
      writeFileSync(join(zeroLogs, 'transcript.jsonl'), '')
      writePersonaState(config, ZERO_RAW, { cwd: workDir, assistant: true })

      // Whitespace/non-step transcript.jsonl DB-less zombie (size > 0, steps === 0).
      const wsLogs = join(config, 'brain', WS_RAW, '.system_generated', 'logs')
      mkdirSync(wsLogs, { recursive: true })
      writeFileSync(join(wsLogs, 'transcript.jsonl'), '   \n\n  ')
      writePersonaState(config, WS_RAW, { cwd: workDir, assistant: true })
    },
  })

  assert.ok(rowOf(HEALTHY_SESSION), 'healthy session remains listed')
  assert.equal(rowOf(`agy-${ZERO_RAW}`), undefined, '0-byte transcript DB-less zombie must be excluded')
  assert.equal(rowOf(`agy-${WS_RAW}`), undefined, 'whitespace/0-step transcript DB-less zombie must be excluded')
})

test('invalidSession during applySessionOptions after loadSession still retries once on DB-less session', async (t) => {
  const { node, runtime, rowOf, calls } = await setupEnv(t, {
    snapshot: {
      invalidSessionOnModelOnce: true,
      promptPlan: [{ reply: 'Recovered after set_model invalidSession.' }],
    },
    runtimeOptions: { missingDbGraceMs: 0 },
    prepare: ({ config, workDir }) => {
      writeTranscript(config, RAW)
      writePersonaState(config, RAW, { cwd: workDir })
    },
  })

  await node.peer.call('session.send', { session_id: SESSION, text: 'Apply model', model: 'test-model' })
  await until('post-resume invalidSession retried and completed', () => rowOf(SESSION)?.last_text === 'Recovered after set_model invalidSession.' && runtime.idle())
  assert.equal(calls().filter((c) => c.method === 'session/set_model' && c.params?.sessionId === RAW).length, 2)
  assert.equal(calls().filter((c) => c.method === 'session/prompt').length, 1)
})

test('session marked unreadable while conversation_summaries.db was corrupt backfills sum without false self-heal on recovery', async (t) => {
  const unreadable = `Failed to read session ${RAW}; retry, or load it with session/load`
  const { config, workDir, node, rowOf, calls, refresh } = await setupEnv(t, {
    summaryMode: 'corrupt',
    snapshot: { resumePlan: [{ error: unreadable }, { error: unreadable }] },
    runtimeOptions: { missingDbGraceMs: 0 },
    prepare: ({ config, workDir }) => {
      writeTranscript(config, RAW)
      writePersonaState(config, RAW, { cwd: workDir })
    },
  })

  // Under corrupt summary DB, attempt 0 -> 1 both fail -> recorded with sum: null.
  await assert.rejects(
    node.peer.call('session.send', { session_id: SESSION, text: 'Fail under corrupt summary DB' }),
    (err) => err.code === 'not_found' && err.data?.reason === 'session_unreadable' && err.data?.retryable === false,
  )
  assert.equal(calls().filter((c) => c.method === 'session/resume' && c.params?.sessionId === RAW).length, 2)

  // Restore conversation_summaries.db with an existing stale row for RAW (no conversations/<id>.db).
  rmSync(join(config, 'conversation_summaries.db'), { force: true })
  const restoredDb = createSummaryDb(config, [{ id: RAW, cwd: workDir, title: 'Stale row', updatedAt: AT }])
  t.after(() => { try { restoredDb.close() } catch {} })

  // Refresh must backfill prev.sum without false self-healing: row stays read-only!
  await refresh(SESSION)
  assert.equal(rowOf(SESSION)?.capabilities?.send, false, 'backfilling prev.sum after summary recovery must not falsely self-heal')
  assert.equal(rowOf(SESSION)?.read_only_reason, 'session_unreadable')

  // Repeated send must fast-fail in sendTurn with 0 new ACP calls.
  const callsBefore = calls().length
  await assert.rejects(
    node.peer.call('session.send', { session_id: SESSION, text: 'Still unreadable after summary backfill' }),
    (err) => err.code === 'not_found' && err.data?.reason === 'session_unreadable' && err.data?.retryable === false,
  )
  assert.equal(calls().length, callsBefore, 'sendTurn must fast-fail using backfilled summary fingerprint')

  // Now actually updating the summary row (new timestamp/step_count) DOES self-heal!
  restoredDb.prepare('UPDATE conversation_summaries SET step_count = 3, last_modified_time = ? WHERE conversation_id = ?')
    .run(new Date().toISOString(), RAW)
  await refresh(SESSION)
  assert.notEqual(rowOf(SESSION)?.capabilities?.send, false, 'genuinely updated summary row must self-heal')
  assert.equal(rowOf(SESSION)?.read_only_reason, undefined)
})
