import assert from 'node:assert/strict'
import { chmodSync, existsSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createAgyRuntime } from '../lib/runtime.js'

// Which rows say agy_native (#21257): a conversation Persona neither started nor continued. The node lists such a
// conversation as offline once its agy CLI has exited, so one Persona sends a message to becomes Persona's, and stays
// so after a restart through .persona-driven in its directory.

const FAKE = fileURLToPath(new URL('./fake-acp-stream.mjs', import.meta.url))
const STARTED = '11111111-2222-4333-8444-555555555555' // the fake ACP's session/new
const CONTINUED = 'aaaaaaaa-1111-4222-8333-444444444444'
const LEFT_ALONE = 'bbbbbbbb-1111-4222-8333-444444444444'

function writeTranscript(configDir, rawId, text) {
  const logs = join(configDir, 'brain', rawId, '.system_generated/logs')
  mkdirSync(logs, { recursive: true })
  writeFileSync(join(logs, 'transcript.jsonl'), [
    { step_index: 0, source: 'USER_EXPLICIT', type: 'USER_INPUT', status: 'DONE', content: text },
    { step_index: 1, source: 'MODEL', type: 'PLANNER_RESPONSE', status: 'DONE', content: 'Done.' },
  ].map((row) => JSON.stringify(row)).join('\n') + '\n')
}

function fixture(t) {
  const directory = mkdtempSync(join(tmpdir(), 'agy-native-ownership-'))
  writeFileSync(join(directory, 'updates.jsonl'), '')
  writeFileSync(join(directory, 'calls.jsonl'), '')
  const binary = join(directory, 'agy')
  writeFileSync(binary, `#!/bin/sh\nexec '${process.execPath}' '${FAKE}' '${directory}' "$@"\n`)
  chmodSync(binary, 0o700)
  const configDir = join(directory, 'config')
  mkdirSync(join(configDir, 'brain', STARTED), { recursive: true })
  writeTranscript(configDir, CONTINUED, 'Look at the failing build.')
  writeTranscript(configDir, LEFT_ALONE, 'Summarize the logs.')
  const runtimes = []
  t.after(async () => {
    for (const runtime of runtimes) await runtime.stop()
    rmSync(directory, { recursive: true, force: true })
  })
  const start = async () => {
    const node = await startFakeNode(t)
    const runtime = createAgyRuntime({ agyBin: binary, agyDir: configDir, home: directory, socketPath: node.path, exportPollMs: 40, log: () => {} })
    runtimes.push(runtime)
    runtime.start()
    await node.ready
    return { node, runtime }
  }
  const calls = () => readFileSync(join(directory, 'calls.jsonl'), 'utf8').split('\n').filter(Boolean).map(JSON.parse)
  const prompts = (count) => until(`${count} prompts reached agy`, () => calls().filter((call) => call.method === 'session/prompt').length === count, 10_000)
  const rows = (node) => new Map((node.last('runtime.sessions')?.sessions ?? []).map((row) => [row.session_id, row]))
  return { directory, configDir, start, prompts, rows }
}

test('AGY rows say agy_native until Persona continues the conversation, across a restart', { timeout: 30_000 }, async (t) => {
  const f = fixture(t)
  let { node, runtime } = await f.start()
  await node.peer.call('session.start', { cwd: f.directory })
  const before = await until('the three conversations listed', () => {
    const rows = f.rows(node)
    return rows.has(`agy-${STARTED}`) && rows.has(`agy-${CONTINUED}`) && rows.has(`agy-${LEFT_ALONE}`) && rows
  })
  assert.equal(before.get(`agy-${CONTINUED}`).agy_native, true)
  assert.equal(before.get(`agy-${LEFT_ALONE}`).agy_native, true)
  assert.equal(before.get(`agy-${STARTED}`).agy_native, undefined, 'a conversation Persona started is its own')
  assert.equal(before.get(`agy-${STARTED}`).started_by_persona, true)

  await node.peer.call('session.send', { session_id: `agy-${CONTINUED}`, text: 'Go on.' })
  await f.prompts(1)
  const after = await until('the continued row no longer says agy_native', () => {
    const rows = f.rows(node)
    return rows.get(`agy-${CONTINUED}`)?.agy_native === undefined && rows
  })
  assert.equal(after.get(`agy-${CONTINUED}`).started_by_persona, undefined, 'continuing is not starting')
  assert.equal(after.get(`agy-${CONTINUED}`).agy_acp_active, true)
  assert.equal(after.get(`agy-${LEFT_ALONE}`).agy_native, true)
  const marker = join(f.configDir, 'brain', CONTINUED, '.persona-driven')
  assert.ok(lstatSync(marker).isFile())
  if (process.platform !== 'win32') assert.equal(lstatSync(marker).mode & 0o777, 0o600)
  assert.equal(existsSync(join(f.configDir, 'brain', LEFT_ALONE, '.persona-driven')), false)

  await runtime.stop();
  ({ node, runtime } = await f.start())
  const restarted = await until('listed after a restart', () => {
    const rows = f.rows(node)
    return rows.has(`agy-${STARTED}`) && rows.has(`agy-${CONTINUED}`) && rows.has(`agy-${LEFT_ALONE}`) && rows
  })
  assert.equal(restarted.get(`agy-${CONTINUED}`).agy_native, undefined, 'the record outlives the companion')
  assert.equal(restarted.get(`agy-${LEFT_ALONE}`).agy_native, true)
  assert.equal(restarted.get(`agy-${STARTED}`).agy_native, undefined)
  // Persona's own rows say it too: what ran in the agy acp that ended with the last companion ended with it (#34430).
  for (const id of [STARTED, CONTINUED, LEFT_ALONE]) assert.equal(restarted.get(`agy-${id}`).agy_acp_active, false)
  assert.equal(restarted.get(`agy-${STARTED}`).started_by_persona, true)
})

test('AGY keeps a continued conversation its own when the record cannot be written, and writes it with the next message', {
  timeout: 30_000,
  skip: process.platform === 'win32' || process.getuid?.() === 0,
}, async (t) => {
  const f = fixture(t)
  const { node } = await f.start()
  await until('listed', () => f.rows(node).get(`agy-${CONTINUED}`)?.agy_native === true)
  const dir = join(f.configDir, 'brain', CONTINUED)
  const marker = join(dir, '.persona-driven')
  chmodSync(dir, 0o500)
  try {
    await node.peer.call('session.send', { session_id: `agy-${CONTINUED}`, text: 'Go on.' })
    await f.prompts(1)
    assert.equal(existsSync(marker), false)
    await until('Persona continued it, written or not', () => f.rows(node).get(`agy-${CONTINUED}`)?.agy_native === undefined)
  } finally {
    chmodSync(dir, 0o700)
  }
  // The turn is still running, so this one waits in the queue; it is Persona's message all the same.
  const queued = await node.peer.call('session.send', { session_id: `agy-${CONTINUED}`, text: 'And the tests.' })
  assert.equal(queued.queued, true)
  assert.ok(lstatSync(marker).isFile())
})
