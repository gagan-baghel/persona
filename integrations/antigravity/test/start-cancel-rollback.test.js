import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { AgyAcpClient } from '../lib/acp.js'
import { toAgyId } from '../lib/map.js'
import { createAgyRuntime } from '../lib/runtime.js'

const fake = fileURLToPath(new URL('./fake-acp-policy.mjs', import.meta.url))

async function startFixture(t, options = {}) {
  const home = mkdtempSync(join(tmpdir(), 'agy-start-cancel-'))
  const binary = join(home, 'agy')
  const record = join(home, 'requests.jsonl')
  const logs = []
  writeFileSync(record, '')
  writeFileSync(binary, `#!/bin/sh\nexec '${process.execPath}' '${fake}' --record '${record}' "$@"\n`, { mode: 0o700 })
  const node = await startFakeNode(t, { features: ['assistant_pids'], cancels: ['session.start'] })
  const runtime = createAgyRuntime({
    home,
    agyBin: binary,
    personadBin: binary,
    socketPath: node.path,
    coldStartGateMs: 0,
    sharedAcpIdleMs: 0,
    log: (line) => logs.push(line),
    ...options,
  })
  t.after(async () => {
    await runtime.stop()
    rmSync(home, { recursive: true, force: true })
  })
  await runtime.start()
  await node.ready
  await until('initial catalog settled', () => {
    const list = node.last('runtime.launchers')?.launchers ?? node.hello?.launchers
    return list?.[0]?.models?.length > 0
  })
  logs.length = 0
  const calls = () => readFileSync(record, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)
  return { home, binary, node, runtime, logs, calls }
}

test('ensureStarted refcounts concurrent callers (caller 1 abort spares caller 2), synchronously unbinds when last caller leaves, and leaks zero clients/pools', async (t) => {
  // 1. Direct AgyAcpClient check: Caller 1 aborting while Caller 2 is still waiting MUST NOT abort startupAbort.
  {
    const dir = mkdtempSync(join(tmpdir(), 'agy-refcount-'))
    t.after(() => rmSync(dir, { recursive: true, force: true }))
    const record = join(dir, 'record.jsonl')
    const initGate = join(dir, 'init-gate')
    const bin = join(dir, 'agy')
    writeFileSync(record, '')
    writeFileSync(bin, `#!/bin/sh\nexec '${process.execPath}' '${fake}' --record '${record}' --init-gate '${initGate}' "$@"\n`, { mode: 0o700 })
    const client = new AgyAcpClient({ bin, args: ['acp'] })
    t.after(() => client.stop())

    const ac1 = new AbortController()
    const ac2 = new AbortController()
    const p1 = client.ensureStarted(5000, ac1.signal)
    const p2 = client.ensureStarted(5000, ac2.signal)
    const readCalls = () => readFileSync(record, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)
    await until('shared flight holding initialize', () => readCalls().some((c) => c.initHolding))
    const pid = readCalls().find((c) => c.initHolding).worker

    // Abort caller 1: caller 2 keeps the flight alive on the exact same process.
    ac1.abort(new Error('caller-1-cancelled'))
    await assert.rejects(p1, /caller-1-cancelled/)
    writeFileSync(initGate, 'go')
    const initRes = await p2
    assert.equal(initRes?.agentInfo?.name, 'fake-agy')
    assert.equal(client.proc?.pid, pid)
    assert.equal(readCalls().filter((c) => c.started).length, 1)
    await client.stop()
  }

  // 2. When the last caller aborts, startFlightState unbinds synchronously so a same-turn next caller succeeds cleanly.
  {
    const dir = mkdtempSync(join(tmpdir(), 'agy-unbind-'))
    t.after(() => rmSync(dir, { recursive: true, force: true }))
    const record = join(dir, 'record.jsonl')
    const initGate = join(dir, 'init-gate')
    const bin = join(dir, 'agy')
    writeFileSync(record, '')
    writeFileSync(bin, `#!/bin/sh\nexec '${process.execPath}' '${fake}' --record '${record}' --init-gate '${initGate}' "$@"\n`, { mode: 0o700 })
    const client = new AgyAcpClient({ bin, args: ['acp'] })
    t.after(() => client.stop())

    const ac1 = new AbortController()
    const p1 = client.ensureStarted(5000, { signal: ac1.signal })
    const readCalls = () => readFileSync(record, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)
    await until('caller 1 holding initialize', () => readCalls().some((c) => c.initHolding))

    ac1.abort(new Error('caller-1-abort'))
    const p2 = client.ensureStarted(5000)
    await assert.rejects(p1, /caller-1-abort/)
    writeFileSync(initGate, 'go')
    const initRes = await p2
    assert.equal(initRes?.agentInfo?.name, 'fake-agy')
    await client.stop()
  }

  // 3. Aborting a non-default directory start during initialize cleans up clients & acpPool.pools completely.
  {
    const gateDir = mkdtempSync(join(tmpdir(), 'agy-init-leak-'))
    t.after(() => rmSync(gateDir, { recursive: true, force: true }))
    const rtInitGate = join(gateDir, 'init-gate')
    const { home, node, runtime, calls } = await startFixture(t, {
      sharedAcpMax: 2,
      agyArgs: ['acp', '--init-gate', rtInitGate],
    })
    const dirAborted = join(home, 'init-aborted')
    mkdirSync(dirAborted)

    const ac = new AbortController()
    const s = node.peer.call('session.start', { cwd: dirAborted }, { timeoutMs: 10_000, signal: ac.signal })
    await until('runtime init holding', () => calls().some((c) => c.initHolding))
    ac.abort(new Error('abort-during-init'))
    await assert.rejects(s, /abort-during-init/)

    await until('aborted non-default client and pool entry cleaned up', () => {
      const stats = runtime._debugStats()
      return stats.sharedResidentCount === 0 && stats.clientCount === 1 && stats.poolCount === 1
    })
  }
})

test('race-window cancel during in-flight acp.newSession rolls back undelivered session and frees idle shared slot', async (t) => {
  const gateDir = mkdtempSync(join(tmpdir(), 'agy-new-gate-'))
  t.after(() => rmSync(gateDir, { recursive: true, force: true }))
  const newGate = join(gateDir, 'release-new')

  const { home, node, runtime, calls } = await startFixture(t, {
    sharedAcpMax: 1,
    agyArgs: ['acp', '--new-session-gate', newGate],
  })
  const dirFresh = join(home, 'fresh-rollback')
  mkdirSync(dirFresh)

  const ac = new AbortController()
  const starting = node.peer.call('session.start', { cwd: dirFresh }, { timeoutMs: 10_000, signal: ac.signal })
  const held = await until('session/new in flight inside fake agy', () => calls().find((c) => c.newSessionHolding))
  const orphanRawId = held.newSessionHolding

  ac.abort(new Error('caller-timed-out'))
  await assert.rejects(starting, /caller-timed-out/)

  writeFileSync(newGate, 'go')
  await until(
    'late orphan session cancelled and closed',
    () => calls().some((c) => c.method === 'session/cancel' && c.params?.sessionId === orphanRawId) &&
      calls().some((c) => c.method === 'session/close' && c.params?.sessionId === orphanRawId),
  )
  await until('idle shared slot and pool entry released after rollback', () => {
    const stats = runtime._debugStats()
    return stats.sharedResidentCount === 0 && stats.clientCount === 1 && stats.poolCount === 1
  })
  const listed = node.last('runtime.sessions')?.sessions ?? []
  assert.equal(listed.some((s) => toAgyId(s.session_id) === orphanRawId), false)

  const dirNext = join(home, 'after-rollback')
  mkdirSync(dirNext)
  const next = await node.peer.call('session.start', { cwd: dirNext })
  assert.ok(next.session?.session_id)
})

test('race-window cancel during in-flight newSession on a warm shared worker preserves existing sessions', async (t) => {
  const gateDir = mkdtempSync(join(tmpdir(), 'agy-warm-gate-'))
  t.after(() => rmSync(gateDir, { recursive: true, force: true }))
  const newGate = join(gateDir, 'release-new')
  writeFileSync(newGate, 'go')

  const { home, node, calls } = await startFixture(t, {
    sharedAcpMax: 2,
    agyArgs: ['acp', '--new-session-gate', newGate],
  })
  const dirShared = join(home, 'shared-warm')
  mkdirSync(dirShared)

  const first = (await node.peer.call('session.start', { cwd: dirShared })).session.session_id
  const workerPid = calls().find((c) => c.method === 'session/new')?.worker
  assert.ok(workerPid > 0)

  rmSync(newGate)
  const ac = new AbortController()
  const second = node.peer.call('session.start', { cwd: dirShared }, { timeoutMs: 10_000, signal: ac.signal })
  const held = await until('second session/new in flight', () => calls().find((c) => c.newSessionHolding))
  const lateId = held.newSessionHolding
  ac.abort(new Error('cancel-second'))
  await assert.rejects(second, /cancel-second/)
  writeFileSync(newGate, 'go')

  await until(
    'only the late undelivered session is closed',
    () => calls().some((c) => c.method === 'session/close' && c.params?.sessionId === lateId),
  )
  process.kill(workerPid, 0)
  await node.peer.call('session.send', { session_id: first, text: 'still alive' })
  await until('first session completed prompt on same worker', () => calls().some((c) => c.ended === toAgyId(first) && c.worker === workerPid))
})

test('caller abort after admission rolls back a session/new returned after the ACP request timeout', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-late-new-timeout-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const record = join(dir, 'record.jsonl')
  const newGate = join(dir, 'release-new')
  writeFileSync(newGate, 'go')
  writeFileSync(record, '')
  const bin = join(dir, 'agy')
  writeFileSync(bin, `#!/bin/sh\nexec '${process.execPath}' '${fake}' --record '${record}' --new-session-gate '${newGate}' "$@"\n`, { mode: 0o700 })
  const client = new AgyAcpClient({ bin, args: ['acp'] })
  t.after(() => client.stop())
  const calls = () => readFileSync(record, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)

  const first = await client.newSession({ cwd: dir })
  const worker = client.proc
  rmSync(newGate)
  const ac = new AbortController()
  const late = []
  const second = client.newSession({ cwd: dir }, {
    timeoutMs: 25,
    signal: ac.signal,
    onLateSession: (id) => {
      late.push(id)
      if (id) void client.cancel(id, 'test_abandoned_start').then(() => client.closeSession(id, { noSpawn: true }))
    },
  })
  const held = await until('second session/new held after worker startup', () => calls().find((c) => c.newSessionHolding))
  const lateId = held.newSessionHolding
  ac.abort(new Error('caller-timeout'))
  await assert.rejects(second, /caller-timeout/)

  // The ACP-side timeout has expired too, not merely the outer caller wait.
  await until('ACP session/new request timeout elapsed', () => client.pending.size === 0)
  assert.equal(client.proc, worker)
  writeFileSync(newGate, 'go')
  await until('late session ID reaches rollback after the ACP timeout', () => late.includes(lateId))
  await until('late session is cancelled and closed', () =>
    calls().some((c) => c.method === 'session/cancel' && c.params?.sessionId === lateId) &&
    calls().some((c) => c.method === 'session/close' && c.params?.sessionId === lateId))
  assert.equal(client.loadedSessions.has(first.sessionId), true)
  assert.equal(client.loadedSessions.has(lateId), false)
  assert.equal(client.proc, worker)
  await client.closeSession(first.sessionId, { noSpawn: true })
})

test('race-window cancel on a dedicated Assistant start retires its process without leaking an orphan', async (t) => {
  const gateDir = mkdtempSync(join(tmpdir(), 'agy-asst-gate-'))
  t.after(() => rmSync(gateDir, { recursive: true, force: true }))
  const newGate = join(gateDir, 'release-new')

  const { home, node, calls } = await startFixture(t, {
    agyArgs: ['acp', '--new-session-gate', newGate],
  })

  const ac = new AbortController()
  const starting = node.peer.call('session.start', { cwd: home, assistant: true }, { timeoutMs: 10_000, signal: ac.signal })
  const held = await until('assistant session/new in flight', () => calls().find((c) => c.newSessionHolding))
  const asstPid = held.worker

  ac.abort(new Error('cancel-assistant'))
  await assert.rejects(starting, /cancel-assistant/)
  writeFileSync(newGate, 'go')

  await until('dedicated assistant worker exited', () => {
    try { process.kill(asstPid, 0); return false } catch (err) { return err.code === 'ESRCH' }
  })
  const listed = node.last('runtime.sessions')?.sessions ?? []
  assert.equal(listed.some((s) => toAgyId(s.session_id) === held.newSessionHolding), false)
})

test('closeSession({ noSpawn: true }) never cold-spawns when child exits during rollback cancel', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-nospawn-unit-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const record = join(dir, 'record.jsonl')
  const bin = join(dir, 'agy')
  writeFileSync(record, '')
  writeFileSync(bin, `#!/bin/sh\nexec '${process.execPath}' '${fake}' --record '${record}' "$@"\n`, { mode: 0o700 })
  const client = new AgyAcpClient({ bin, args: ['acp'] })
  t.after(() => client.stop())
  assert.deepEqual(await client.closeSession('never-spawned', { noSpawn: true }), {})
  assert.equal(client.proc, null)
  assert.equal(readFileSync(record, 'utf8').trim(), '')

  const gateDir = mkdtempSync(join(tmpdir(), 'agy-nospawn-rt-'))
  t.after(() => rmSync(gateDir, { recursive: true, force: true }))
  const newGate = join(gateDir, 'release-new')
  const { home, node, runtime, calls } = await startFixture(t, {
    sharedAcpMax: 1,
    agyArgs: ['acp', '--new-session-gate', newGate, '--exit-on-cancel'],
  })
  const dirFresh = join(home, 'exit-on-cancel-dir')
  mkdirSync(dirFresh)

  const ac = new AbortController()
  const starting = node.peer.call('session.start', { cwd: dirFresh }, { timeoutMs: 10_000, signal: ac.signal })
  const held = await until('session/new held', () => calls().find((c) => c.newSessionHolding))
  const firstPid = held.worker
  ac.abort(new Error('cancel-before-exit'))
  await assert.rejects(starting, /cancel-before-exit/)
  writeFileSync(newGate, 'go')

  await until('cancel sent and original worker exited', () => {
    if (!calls().some((c) => c.method === 'session/cancel' && c.params?.sessionId === held.newSessionHolding)) return false
    try { process.kill(firstPid, 0); return false } catch (err) { return err.code === 'ESRCH' }
  })
  await until('no leaked clients or pools after exit-on-cancel rollback', () => {
    const stats = runtime._debugStats()
    return stats.sharedResidentCount === 0 && stats.clientCount === 1 && stats.poolCount === 1
  })
  const startedPids = calls().filter((c) => c.started).map((c) => c.started)
  assert.deepEqual(startedPids, [firstPid], `rollback must not cold-spawn a second agy acp: ${JSON.stringify(startedPids)}`)
})

test('cleanupAbortedSharedAcp keeps dying client tracked until exit and wakes waiting starts cleanly', async (t) => {
  const gateDir = mkdtempSync(join(tmpdir(), 'agy-dying-guard-'))
  t.after(() => rmSync(gateDir, { recursive: true, force: true }))
  const initGate = join(gateDir, 'init-gate')
  const termGate = join(gateDir, 'term-gate')

  const { home, node, runtime, calls } = await startFixture(t, {
    sharedAcpMax: 1,
    agyArgs: ['acp', '--init-gate', initGate, '--term-gate', termGate],
  })
  const dir1 = join(home, 'dying-1')
  const dir2 = join(home, 'dying-2')
  mkdirSync(dir1)
  mkdirSync(dir2)

  const ac1 = new AbortController()
  const s1 = node.peer.call('session.start', { cwd: dir1 }, { timeoutMs: 10_000, signal: ac1.signal })
  const held = await until('dir1 init holding', () => calls().find((c) => c.initHolding))
  ac1.abort(new Error('abort-dying-1'))
  await assert.rejects(s1, /abort-dying-1/)

  await until('dir1 child received SIGTERM', () => calls().some((c) => c.term === held.worker))
  await delay(50)
  const mid = runtime._debugStats()
  assert.equal(mid.sharedResidentCount, 1, 'dying child must still count toward sharedResidentCount')
  assert.equal(mid.clientCount, 2, 'dying client must NOT be deleted from clients before exit')

  writeFileSync(initGate, 'go')
  const s2 = node.peer.call('session.start', { cwd: dir2 }, { timeoutMs: 10_000 })
  await until('dir2 queued behind dying child', () => runtime._debugStats().pendingSharedStarts === 1)

  writeFileSync(termGate, 'go')
  const res2 = await s2
  assert.ok(res2.session?.session_id)
  await until('dir1 removed and only default + dir2 remain', () => {
    const stats = runtime._debugStats()
    return stats.sharedResidentCount === 1 && stats.clientCount === 2 && stats.poolCount === 2 && stats.pendingSharedStarts === 0
  })
})

test('waitingLeases protects recycling worker and retired / binary-updated workers leave zero leaked zombies', async (t) => {
  const gateDir = mkdtempSync(join(tmpdir(), 'agy-recycle-wait-'))
  t.after(() => rmSync(gateDir, { recursive: true, force: true }))
  const termGate = join(gateDir, 'term-gate')

  const { home, binary, node, runtime, calls } = await startFixture(t, {
    sharedAcpMax: 2,
    sharedAcpIdleMs: 150,
    agyArgs: ['acp', '--term-gate', termGate],
  })
  const sDefault = (await node.peer.call('session.start', { cwd: home })).session.session_id
  const pid1 = calls().find((c) => c.method === 'session/new')?.worker
  await until('default worker entered idle retirement', () => calls().some((c) => c.term === pid1))
  const sending = node.peer.call('session.send', { session_id: sDefault, text: 'after-wait' })
  await delay(50)
  writeFileSync(termGate, 'go')
  await sending
  await until('send completed on replacement worker', () => calls().some((c) => c.ended === toAgyId(sDefault) && c.worker !== pid1))

  // Live binary update + aborted start on a non-default directory cleanly retires old & aborted workers.
  const dirExtra = join(home, 'extra-retire')
  mkdirSync(dirExtra)
  await node.peer.call('session.start', { cwd: dirExtra })
  const upd = await node.peer.call('runtime.binary_update', { path: binary })
  assert.equal(upd.ok, true)
  await until('superseded workers retired cleanly', () => {
    const stats = runtime._debugStats()
    return stats.poolCount === 1 && stats.clientCount === 1 && stats.sharedResidentCount === 0
  })
})

test('aborting start after rememberPersonaSession persists closed:true (no resurrection on restart) and cleans up shared worker', async (t) => {
  const gateDir = mkdtempSync(join(tmpdir(), 'agy-persist-rollback-'))
  t.after(() => rmSync(gateDir, { recursive: true, force: true }))
  const setModeGate2 = join(gateDir, 'release-mode-2')

  const home = mkdtempSync(join(tmpdir(), 'agy-restart-home-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const binary = join(home, 'agy')
  const record = join(home, 'requests.jsonl')
  writeFileSync(record, '')
  writeFileSync(binary, `#!/bin/sh\nexec '${process.execPath}' '${fake}' --record '${record}' --set-mode-gate-2 '${setModeGate2}' "$@"\n`, { mode: 0o700 })

  const node1 = await startFakeNode(t, { features: ['assistant_pids'], cancels: ['session.start'] })
  const rt1 = createAgyRuntime({
    home, agyBin: binary, personadBin: binary, socketPath: node1.path,
    coldStartGateMs: 0, sharedAcpIdleMs: 0, sharedAcpMax: 1, log: () => {},
  })
  await rt1.start()
  await node1.ready
  await until('rt1 catalog settled', () => {
    const list = node1.last('runtime.launchers')?.launchers ?? node1.hello?.launchers
    return list?.[0]?.models?.length > 0
  })

  const dirNonDefault = join(home, 'rollback-persist-dir')
  mkdirSync(dirNonDefault)
  const readCalls = () => readFileSync(record, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)

  const ac = new AbortController()
  const starting = node1.peer.call(
    'session.start',
    { cwd: dirNonDefault, prompt: 'hold', permission_mode: 'acceptEdits' },
    { timeoutMs: 10_000, signal: ac.signal },
  )
  const held = await until('send runTurn holding at 2nd set_mode', () => readCalls().find((c) => c.setModeHolding))
  const rolledBackRawId = held.setModeHolding

  ac.abort(new Error('abort-during-start-send'))
  writeFileSync(setModeGate2, 'go')
  await assert.rejects(starting, /abort-during-start-send/)

  await until('non-default worker retired after start send abort', () => {
    const stats = rt1._debugStats()
    return stats.sharedResidentCount === 0 && stats.clientCount === 1 && stats.poolCount === 1
  })
  await rt1.stop()

  const node2 = await startFakeNode(t, { features: ['assistant_pids'], cancels: ['session.start'] })
  const rt2 = createAgyRuntime({
    home, agyBin: binary, personadBin: binary, socketPath: node2.path,
    coldStartGateMs: 0, sharedAcpIdleMs: 0, sharedAcpMax: 1, log: () => {},
  })
  t.after(() => rt2.stop())
  await rt2.start()
  await node2.ready
  await until('rt2 published sessions', () => node2.last('runtime.sessions') !== undefined)
  const listed = node2.last('runtime.sessions')?.sessions ?? []
  assert.equal(
    listed.some((s) => toAgyId(s.session_id) === rolledBackRawId),
    false,
    `rolled-back session ${rolledBackRawId} resurrected after companion restart: ${JSON.stringify(listed)}`,
  )
})

test('aborting during openSession loadSession (session/resume) or applySessionOptions (session/set_model) interrupts immediately and rolls back', async (t) => {
  const unhandled = []
  const onUnhandled = (err) => unhandled.push(err)
  process.on('unhandledRejection', onUnhandled)
  t.after(() => process.off('unhandledRejection', onUnhandled))

  {
    const gateDir = mkdtempSync(join(tmpdir(), 'agy-resume-abort-'))
    t.after(() => rmSync(gateDir, { recursive: true, force: true }))
    const resumeGate = join(gateDir, 'resume-gate')
    const { home, node, runtime, calls } = await startFixture(t, {
      sharedAcpMax: 1,
      agyArgs: ['acp', '--resume-gate', resumeGate],
    })
    const dir = join(home, 'abort-resume')
    mkdirSync(dir)

    const ac = new AbortController()
    const starting = node.peer.call('session.start', { cwd: dir }, { timeoutMs: 10_000, signal: ac.signal })
    const held = await until('session/resume held', () => calls().find((c) => c.resumeHolding))
    const abortAt = Date.now()
    ac.abort(new Error('cancel-during-resume'))
    await assert.rejects(starting, /cancel-during-resume/)
    assert.ok(Date.now() - abortAt < 1000, 'abort during loadSession must reject immediately without waiting for resumeGate')

    await until('session rolled back and idle worker retired', () => {
      const stats = runtime._debugStats()
      return calls().some((c) => c.method === 'session/cancel' && c.params?.sessionId === held.resumeHolding) &&
        stats.sharedResidentCount === 0 && stats.clientCount === 1 && stats.poolCount === 1
    })
    writeFileSync(resumeGate, 'go')
  }

  {
    const gateDir = mkdtempSync(join(tmpdir(), 'agy-model-abort-'))
    t.after(() => rmSync(gateDir, { recursive: true, force: true }))
    const setModelGate = join(gateDir, 'set-model-gate')
    const { home, node, runtime, calls } = await startFixture(t, {
      sharedAcpMax: 1,
      agyArgs: ['acp', '--set-model-gate', setModelGate],
    })
    const dir = join(home, 'abort-model')
    mkdirSync(dir)

    const ac = new AbortController()
    const starting = node.peer.call('session.start', { cwd: dir, model: 'test-model' }, { timeoutMs: 10_000, signal: ac.signal })
    const held = await until('session/set_model held', () => calls().find((c) => c.setModelHolding))
    const abortAt = Date.now()
    ac.abort(new Error('cancel-during-set-model'))
    await assert.rejects(starting, /cancel-during-set-model/)
    assert.ok(Date.now() - abortAt < 1000, 'abort during applySessionOptions must reject immediately without waiting for setModelGate')

    await until('session rolled back and idle worker retired', () => {
      const stats = runtime._debugStats()
      return calls().some((c) => c.method === 'session/cancel' && c.params?.sessionId === held.setModelHolding) &&
        stats.sharedResidentCount === 0 && stats.clientCount === 1 && stats.poolCount === 1
    })
    writeFileSync(setModelGate, 'go')
  }

  await delay(50)
  assert.deepEqual(unhandled, [], `unexpected unhandled rejections: ${unhandled}`)
})

test('coldStartBusy never blocks a cold start on an idle pending permission prompt (permissionRequests > 0)', async (t) => {
  const { home, node, logs } = await startFixture(t, {
    coldStartGateMs: 3000,
    sharedAcpMax: 4,
  })
  const pending = Promise.withResolvers()
  node.resolve = () => pending.promise

  const dirPerm = join(home, 'perm-dir')
  const dirCold = join(home, 'cold-dir')
  mkdirSync(dirPerm)
  mkdirSync(dirCold)

  // Open a session on dirPerm and trigger an idle permission prompt (permissionRequests === 1, no active turn).
  const permSession = (await node.peer.call('session.start', { cwd: dirPerm })).session.session_id
  await node.peer.call('session.modes', { session_id: permSession, effort: 'ask-idle' })
  await until('permission card pending on dirPerm', () => node.asked.some((card) => card.session_id === permSession))
  logs.length = 0

  // A cold start on dirCold must NOT wait 3000ms behind the idle permission prompt.
  const startedAt = Date.now()
  const cold = await node.peer.call('session.start', { cwd: dirCold })
  const elapsed = Date.now() - startedAt
  assert.ok(cold.session?.session_id)
  assert.ok(elapsed < 1500, `cold start should not wait behind idle permission prompt, took ${elapsed}ms`)
  assert.equal(logs.some((m) => m.includes('agy_cold_start_gate') && m.includes('"outcome":"waiting"')), false)

  pending.resolve({ allow: true })
})
