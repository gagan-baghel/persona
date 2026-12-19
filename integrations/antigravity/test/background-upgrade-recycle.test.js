// #17200: stopping an agy acp process stops every background task its loaded sessions started ("All your subagents and
// background tasks have been stopped due to server restart"). Finite work (a command, a workflow, a subagent) holds the
// companion's self-update exit (until updateDrainMaxMs), a stale-worker replacement and an Assistant's channel switch;
// a standing schedule (kind monitor) holds none of them, and neither does a task from before the worker started.
import assert from 'node:assert/strict'
import { appendFileSync, mkdirSync, mkdtempSync, readFileSync, readlinkSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { PACKAGES, packageHash, readShipped } from '../../runtime-sdk/lib/package.js'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { PACKAGE_NAME } from '../install.mjs'
import { toAgyId } from '../lib/map.js'
import { createAgyRuntime } from '../lib/runtime.js'

const policyFake = fileURLToPath(new URL('./fake-acp-policy.mjs', import.meta.url))
const INTEGRATIONS_ROOT = join(dirname(fileURLToPath(import.meta.url)), '../..')
const SLOW = 15_000

function isAlive(pid) {
  try {
    process.kill(pid, 0)
    return true
  } catch {
    return false
  }
}

function offerOf(marker) {
  const files = readShipped(INTEGRATIONS_ROOT, PACKAGES[PACKAGE_NAME]).map((f) =>
    f.path === 'antigravity/companion.mjs' ? { path: f.path, data: Buffer.concat([f.data, Buffer.from(`\n// ${marker}\n`)]) } : f)
  return { name: PACKAGE_NAME, hash: packageHash(files), version: 'node-next', files: files.map((f) => ({ path: f.path, data: f.data.toString('base64') })) }
}

// One background task started now by run_command (kind shell, with its command line) or schedule (kind monitor).
function writeTask(agyDir, rawId, tool) {
  const logs = join(agyDir, 'brain', rawId, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const at = new Date(Date.now() + 50).toISOString()
  const args = tool === 'schedule' ? { Description: 'Check the build', Cron: '*/5 * * * *' } : { CommandLine: 'sleep 600' }
  const steps = [
    { step_index: 0, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: at, tool_calls: [{ name: tool, args }] },
    { step_index: 1, type: 'GENERIC', status: 'RUNNING', created_at: at, content: `Created At: ${at}\nTool is running as a background task with task id: ${rawId}/task-1\nTask Description: ${tool} task` },
  ]
  writeFileSync(join(logs, 'transcript.jsonl'), steps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  return () => appendFileSync(join(logs, 'transcript.jsonl'), JSON.stringify({ step_index: 2, type: 'SYSTEM_MESSAGE', created_at: new Date(Date.now() + 100).toISOString(), content: `Task id "${rawId}/task-1" finished with result: ok` }) + '\n')
}

function upsertSummary(agyDir, rawId, cwd) {
  const db = new DatabaseSync(join(agyDir, 'conversation_summaries.db'))
  try {
    db.exec('CREATE TABLE IF NOT EXISTS conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
    db.prepare('INSERT OR REPLACE INTO conversation_summaries VALUES (?, ?, 0, 0, 2, ?, ?, ?)')
      .run(rawId, 'CASCADE_RUN_STATUS_IDLE', 'Background test', JSON.stringify([pathToFileURL(cwd).href]), new Date().toISOString())
  } finally {
    db.close()
  }
}

async function fixture(t, options = {}) {
  const home = mkdtempSync(join(tmpdir(), 'agy-bg-upgrade-'))
  const agyDir = join(home, 'config')
  const store = join(home, 'store')
  const record = join(home, 'requests.jsonl')
  mkdirSync(agyDir, { recursive: true })
  writeFileSync(record, '')
  const node = await startFakeNode(t, { features: ['assistant_pids'] })
  const exits = []
  const runtime = createAgyRuntime({
    home,
    agyDir,
    agyBin: process.execPath,
    agyArgs: [policyFake, '--record', record, 'acp'],
    personadBin: '/missing',
    socketPath: node.path,
    log: () => {},
    retryMs: 20,
    idleCheckMs: 25,
    coldStartGateMs: 0,
    sharedAcpIdleMs: 600_000,
    assistantAcpIdleMs: 600_000,
    update: { name: PACKAGE_NAME, hash: 'running-v1', store, exit: (h) => exits.push(h) },
    ...options,
  })
  t.after(async () => {
    await runtime.stop()
    rmSync(home, { recursive: true, force: true })
  })
  await runtime.start()
  await node.ready
  const calls = () => readFileSync(record, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)
  const start = async (params = {}) => (await node.peer.call('session.start', { cwd: home, ...params })).session.session_id
  const send = (sid, text, params = {}) => node.peer.call('session.send', { session_id: sid, text, ...params })
  const prompted = (sid, n) => until(`prompt ${n} reached agy`, () => calls().filter((e) => e.method === 'session/prompt' && e.params?.sessionId === toAgyId(sid))[n - 1], SLOW)
  const settled = () => until('the companion is idle', () => runtime.idle(), SLOW)
  const task = (sid, tool) => {
    const done = writeTask(agyDir, toAgyId(sid), tool)
    upsertSummary(agyDir, toAgyId(sid), home)
    return done
  }
  // The node upgrades and reconnects carrying a new companion package, which the companion installs before draining.
  const offerUpdate = async () => {
    const v2 = offerOf(`v2-${Math.random()}`)
    node.offer = v2
    node.peer.close(new Error('node upgraded'))
    await until('v2 installed', () => {
      try { return readlinkSync(join(store, 'current')) === v2.hash } catch { return false }
    }, SLOW)
    return v2
  }
  const rowOf = (sid) => node.last('runtime.sessions')?.sessions.find((row) => row.session_id === sid)
  return { home, agyDir, runtime, exits, start, send, prompted, settled, task, offerUpdate, rowOf }
}

test('a running background command holds the self-update exit until it finishes (#17200)', { timeout: 30_000 }, async (t) => {
  const f = await fixture(t)
  const sid = await f.start()
  await f.send(sid, 'hi')
  await f.prompted(sid, 1)
  await f.settled()

  const finish = f.task(sid, 'run_command')
  assert.equal(f.runtime.idle(), true, 'no turn, card or request is running: only the command holds the exit')
  const v2 = await f.offerUpdate()
  await delay(500)
  assert.deepEqual(f.exits, [], 'no exit while the command runs')

  finish()
  await until('exits once the command finished', () => f.exits.length === 1, SLOW)
  assert.equal(f.exits[0], v2.hash)
})

test('a standing schedule does not hold the self-update exit (#17200)', { timeout: 30_000 }, async (t) => {
  const f = await fixture(t)
  const sid = await f.start()
  await f.send(sid, 'hi')
  await f.prompted(sid, 1)
  await f.settled()

  f.task(sid, 'schedule')
  const v2 = await f.offerUpdate()
  await until('exits onto v2: a schedule never finishes by itself, so it does not count', () => f.exits.length === 1, SLOW)
  assert.equal(f.exits[0], v2.hash)
})

test('updateDrainMaxMs still bounds a drain held by background work (#17200)', { timeout: 30_000 }, async (t) => {
  const f = await fixture(t, { updateDrainMaxMs: 300 })
  const sid = await f.start()
  await f.send(sid, 'hi')
  await f.prompted(sid, 1)
  await f.settled()

  f.task(sid, 'run_command')
  const v2 = await f.offerUpdate()
  await until('exits at the drain limit although the command still runs', () => f.exits.length === 1, SLOW)
  assert.equal(f.exits[0], v2.hash)
})

test('an unreadable summary database counts as background work, as in the stalled-prompt recovery (#17200)', { timeout: 30_000 }, async (t) => {
  const f = await fixture(t)
  const sid = await f.start()
  await f.send(sid, 'hi')
  await f.prompted(sid, 1)
  await f.settled()

  const db = join(f.agyDir, 'conversation_summaries.db')
  rmSync(db, { force: true })
  mkdirSync(db)
  const v2 = await f.offerUpdate()
  await delay(500)
  assert.deepEqual(f.exits, [], 'no exit while the loaded session cannot be checked')
  rmSync(db, { recursive: true, force: true })
  await until('exits once the database reads again', () => f.exits.length === 1, SLOW)
  assert.equal(f.exits[0], v2.hash)
})

test('a quota refusal keeps the worker and its other loaded sessions', async (t) => {
  const f = await fixture(t)
  const first = await f.start()
  const other = await f.start()
  await f.send(first, 'hi')
  const { worker } = await f.prompted(first, 1)
  await f.settled()
  await f.send(other, 'quota')
  await until('quota refusal', () => /quota/i.test(f.rowOf(other)?.turn_error || '') && f.rowOf(other).status !== 'working', SLOW)
  await f.send(other, 'again')
  assert.equal((await f.prompted(other, 2)).worker, worker)
  assert.equal(isAlive(worker), true)
})

for (const [tool, kept] of [['run_command', true], ['schedule', false]]) {
  test(`a stale Agents worker is ${kept ? 'kept while another loaded session runs a command' : 'replaced when only a schedule runs'} (#17200)`, { timeout: 30_000 }, async (t) => {
    const f = await fixture(t)
    const busy = await f.start()
    const other = await f.start()
    await f.send(busy, 'hi')
    const worker = (await f.prompted(busy, 1)).worker
    await f.settled()
    f.task(busy, tool)

    // A sign-in error still retires the worker once its finite background work ends.
    await f.send(other, 'signed-out')
    await f.prompted(other, 1)
    await until('the sign-in error settles', () => /sign in/i.test(f.rowOf(other)?.turn_error || '') && f.rowOf(other).status !== 'working', SLOW)
    await f.send(other, 'again')
    const next = await f.prompted(other, 2)
    if (kept) {
      assert.equal(next.worker, worker, 'the worker running the command is not replaced')
      assert.equal(isAlive(worker), true)
    } else {
      assert.notEqual(next.worker, worker, 'a schedule does not hold the replacement')
    }
  })

  test(`an Assistant's channel switch ${kept ? 'waits for a running command' : 'is not held by a schedule'} (#17200)`, { timeout: 30_000 }, async (t) => {
    const f = await fixture(t)
    const sid = await f.start({ assistant: true })
    await f.send(sid, 'hi')
    const worker = (await f.prompted(sid, 1)).worker
    await f.settled()
    f.task(sid, tool)

    const channel = { id: 'gw-bg', auth_mode: 'gemini-api-key', rev: 'r1', env: { GEMINI_API_KEY: 'test-key', PERSONA_AGY_MODEL_PROVIDER: 'gemini' } }
    await f.send(sid, 'next', { channel })
    const next = await f.prompted(sid, 2)
    if (kept) {
      assert.equal(next.worker, worker, 'the Assistant keeps the worker running its command')
      assert.equal(isAlive(worker), true)
    } else {
      assert.notEqual(next.worker, worker, 'the switch retires the worker when only a schedule runs')
    }
  })
}
