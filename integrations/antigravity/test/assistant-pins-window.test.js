// #33405: every conversation under the assistant directory is pinned in the agy session list. Pinned
// assistant conversations are listed on top of the listDays / maxSessions window, so however many of
// them accumulate, ordinary coding sessions from the last listDays days still get maxSessions slots.
// All fixtures are synthetic temp directories and a fake node; no real Antigravity binary is touched.
import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, rmSync, utimesSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createAgyRuntime } from '../lib/runtime.js'

const DAY = 86_400_000
const HOUR = 3_600_000
// Deterministic synthetic UUIDs of the form the Antigravity readers accept.
const U = (n) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`

function writeTranscript(agyDir, id, ageMs) {
  const logs = join(agyDir, 'brain', id, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const file = join(logs, 'transcript.jsonl')
  const at = Date.now() - ageMs
  writeFileSync(file, [
    { step_index: 0, source: 'USER_EXPLICIT', type: 'USER_INPUT', status: 'DONE', content: 'synthetic request' },
    { step_index: 1, source: 'MODEL', type: 'PLANNER_RESPONSE', status: 'DONE', content: 'synthetic reply' },
  ].map((row) => JSON.stringify(row)).join('\n') + '\n')
  utimesSync(file, new Date(at), new Date(at))
}

// An assistant conversation: the runtime's persisted state places it in the assistant directory.
function writeAssistant(home, agyDir, id, ageMs) {
  writeTranscript(agyDir, id, ageMs)
  writeFileSync(join(agyDir, 'brain', id, '.persona-session.json'), JSON.stringify({
    version: 1, raw_id: id, runtime: 'agy', launcher: 'agy', prefix: 'agy-',
    created_at: Date.now() - ageMs - HOUR, cwd: join(home, '.persona', 'assistant'),
    awaiting_first_message: false, assistant: true, deferred: false, closed: false,
  }) + '\n')
}

async function listed(t, { assistants, coding, maxSessions }) {
  const home = mkdtempSync(join(tmpdir(), 'agy-assistant-pins-'))
  const agyDir = join(home, 'agy')
  const assistantDir = join(home, '.persona', 'assistant')
  mkdirSync(assistantDir, { recursive: true })
  mkdirSync(agyDir, { recursive: true })
  // Assistant conversations are the newest rows, so recency alone never favours the coding sessions.
  for (let i = 0; i < assistants; i++) writeAssistant(home, agyDir, U(1000 + i), (i + 1) * 60_000)
  for (const [i, ageMs] of coding.entries()) writeTranscript(agyDir, U(1 + i), ageMs)
  const n = await startFakeNode(t)
  const runtime = createAgyRuntime({
    home, agyDir, agyBin: join(home, 'missing-agy'), socketPath: n.path, refreshMs: 0,
    listDays: 14, maxSessions, log: () => {},
  })
  t.after(async () => { await runtime.stop(); rmSync(home, { recursive: true, force: true }) })
  runtime.start()
  await n.ready
  await until('sessions listed', () => (n.last('runtime.sessions')?.sessions?.length ?? 0) >= Math.max(assistants, 1), 30_000)
  const rows = n.last('runtime.sessions').sessions
  const inAssistantDir = (r) => r.cwd === assistantDir
  return {
    assistant: rows.filter(inAssistantDir).map((r) => r.session_id).sort(),
    coding: rows.filter((r) => !inAssistantDir(r)).map((r) => r.session_id).sort(),
  }
}

test('pinned assistant conversations beyond maxSessions leave recent coding sessions listed (#33405)', async (t) => {
  const got = await listed(t, {
    assistants: 90,
    coding: [2 * HOUR, 3 * DAY, 10 * DAY, 20 * DAY],
    maxSessions: 80,
  })
  assert.equal(got.assistant.length, 90, 'every assistant conversation stays listed')
  assert.deepEqual(got.coding, [U(1), U(2), U(3)].map((id) => 'agy-' + id),
    'coding sessions inside the 14-day window are listed; the 20-day-old one is not')
})

test('with a few assistant conversations, coding sessions still obey the 14-day window and maxSessions', async (t) => {
  const got = await listed(t, {
    assistants: 2,
    coding: [1 * HOUR, 2 * HOUR, 3 * DAY, 5 * DAY, 20 * DAY],
    maxSessions: 3,
  })
  assert.equal(got.assistant.length, 2)
  assert.deepEqual(got.coding, [U(1), U(2), U(3)].map((id) => 'agy-' + id),
    'the newest maxSessions coding sessions are listed and older ones are left out')
})

test('without assistant conversations the window is unchanged: the newest maxSessions inside 14 days', async (t) => {
  const got = await listed(t, {
    assistants: 0,
    coding: [1 * HOUR, 2 * HOUR, 3 * DAY, 5 * DAY, 20 * DAY],
    maxSessions: 3,
  })
  assert.deepEqual(got.assistant, [])
  assert.deepEqual(got.coding, [U(1), U(2), U(3)].map((id) => 'agy-' + id))
})
