import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, renameSync, rmSync, utimesSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createAgyRuntime } from '../lib/runtime.js'
import { createSummaryStateStore, interactionModeOf } from '../lib/summary-db.js'

// agy's InteractionMode values: its terminal UI and `agy acp` record INTERACTIVE, print mode (`agy -p`) NON_INTERACTIVE.
const INTERACTIVE = 1
const PRINT = 2

const varint = (n) => {
  const out = []
  for (; n >= 0x80; n = Math.floor(n / 128)) out.push((n % 128) | 0x80)
  return [...out, n]
}
const bytesField = (field, bytes) => [...varint(field * 8 + 2), ...varint(bytes.length), ...bytes]
const varintField = (field, value) => [...varint(field * 8), ...varint(value)]
const text = (s) => [...Buffer.from(s)]

// summaryBlob is a raw_summary shaped like agy's CascadeTrajectorySummary: the first prompt (1), the step count (2),
// trajectory_metadata (17) and trajectory_type (22). The metadata holds a workspace URI (7), a fixed64 and a fixed32
// field a reader has to step over, and interaction_mode (25) when mode is given.
function summaryBlob(mode) {
  const metadata = [
    ...bytesField(7, text('file:///work/project')),
    ...varint(26 * 8 + 1), 1, 2, 3, 4, 5, 6, 7, 8,
    ...varint(27 * 8 + 5), 1, 2, 3, 4,
    ...(mode === undefined ? [] : varintField(25, mode)),
  ]
  return Uint8Array.from([...bytesField(1, text('Summarize the diff')), ...varintField(2, 3), ...bytesField(17, metadata), ...varintField(22, 4)])
}

test('interactionModeOf reads the interaction mode agy recorded in a conversation summary', () => {
  assert.equal(interactionModeOf(summaryBlob(PRINT)), PRINT)
  assert.equal(interactionModeOf(summaryBlob(INTERACTIVE)), INTERACTIVE)
  // An agy that records no mode, a summary without metadata, a cut or foreign value: not known.
  assert.equal(interactionModeOf(summaryBlob(undefined)), undefined)
  assert.equal(interactionModeOf(Uint8Array.from([...bytesField(1, text('Summarize the diff')), ...varintField(2, 3)])), undefined)
  assert.equal(interactionModeOf(summaryBlob(PRINT).subarray(0, 30)), undefined)
  assert.equal(interactionModeOf(Uint8Array.from([0x0f, 0x01])), undefined)
  assert.equal(interactionModeOf(null), undefined)
  assert.equal(interactionModeOf('print'), undefined)
})

test('the summary store reads a conversation mode once per summary update and never guesses', () => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-print-mode-store-'))
  try {
    const modern = join(dir, 'modern.db')
    const db = new DatabaseSync(modern)
    db.exec('CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT, raw_summary BLOB)')
    const put = db.prepare('INSERT OR REPLACE INTO conversation_summaries VALUES (?, ?, 0, 0, 1, ?, ?, ?, ?)')
    put.run('print', 'CASCADE_RUN_STATUS_IDLE', '', '[]', '2026-12-01T00:00:00Z', summaryBlob(PRINT))
    put.run('chat', 'CASCADE_RUN_STATUS_IDLE', 'Chat', '[]', '2026-12-01T00:00:00Z', summaryBlob(INTERACTIVE))
    put.run('bare', 'CASCADE_RUN_STATUS_IDLE', '', '[]', '2026-12-01T00:00:00Z', null)
    const store = createSummaryStateStore(modern)
    const modified = (id) => store.states().get(id)?.last_modified_time
    // A conversation without a summary row ('missing') has no mode and costs no read.
    assert.deepEqual(['print', 'chat', 'bare', 'missing'].map((id) => store.printMode(id, modified(id))), [true, false, false, false])
    assert.equal(store.stats.modeReads, 3)
    // The next list pass reads nothing again, and the full scan does not carry the blob.
    assert.deepEqual(['print', 'chat', 'bare'].map((id) => store.printMode(id, modified(id))), [true, false, false])
    assert.equal(store.stats.modeReads, 3)
    assert.equal(store.states().get('print').raw_summary, undefined)
    // A summary agy updates is read again.
    put.run('print', 'CASCADE_RUN_STATUS_IDLE', '', '[]', '2026-12-01T00:05:00Z', summaryBlob(INTERACTIVE))
    assert.equal(store.printMode('print', modified('print')), false)
    assert.equal(store.stats.modeReads, 4)
    store.close()
    db.close()

    // An agy database without raw_summary lists every conversation as before.
    const legacy = join(dir, 'legacy.db')
    const ldb = new DatabaseSync(legacy)
    ldb.exec('CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
    ldb.prepare('INSERT INTO conversation_summaries VALUES (?, ?, 0, 0, 1, ?, ?, ?)').run('print', 'CASCADE_RUN_STATUS_IDLE', '', '[]', '2026-12-01T00:00:00Z')
    ldb.close()
    const old = createSummaryStateStore(legacy)
    assert.equal(old.printMode('print', '2026-12-01T00:00:00Z'), false)
    assert.equal(old.stats.modeReads, 0)
    old.close()
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

test('summary store clears cached printMode on invalidate() and on DB file replacement', () => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-print-mode-reopen-'))
  try {
    const dbPath = join(dir, 'summaries.db')
    const stamp = '2026-12-01T00:00:00Z'
    const schema = 'CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT, raw_summary BLOB)'
    const writeDb = (file, mode) => {
      const conn = new DatabaseSync(file)
      conn.exec(schema)
      conn.prepare('INSERT OR REPLACE INTO conversation_summaries VALUES (?, ?, 0, 0, 1, ?, ?, ?, ?)').run(
        'conv1', 'CASCADE_RUN_STATUS_IDLE', '', '[]', stamp, summaryBlob(mode),
      )
      conn.close()
    }
    writeDb(dbPath, PRINT)
    const store = createSummaryStateStore(dbPath)
    assert.equal(store.states().get('conv1')?.last_modified_time, stamp)
    assert.equal(store.printMode('conv1', stamp), true)
    assert.equal(store.stats.modeReads, 1)

    // Explicit invalidate() must drop cached printMode even if last_modified_time stayed identical.
    const edit = new DatabaseSync(dbPath)
    edit.prepare('UPDATE conversation_summaries SET raw_summary = ? WHERE conversation_id = ?').run(summaryBlob(INTERACTIVE), 'conv1')
    edit.close()
    store.invalidate()
    assert.equal(store.printMode('conv1', stamp), false)
    assert.equal(store.stats.modeReads, 2)

    // Replacing the DB file on disk (new inode) must clear cached printMode when reopened.
    const replacement = join(dir, 'replacement.db')
    writeDb(replacement, PRINT)
    renameSync(replacement, dbPath)
    assert.equal(store.states().get('conv1')?.last_modified_time, stamp)
    assert.equal(store.stats.reopens, 1)
    assert.equal(store.printMode('conv1', stamp), true)
    assert.equal(store.stats.modeReads, 3)
    store.close()
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

const id = (n) => `${String(n).repeat(8)}-2222-3333-4444-555555555555`

// listed starts the companion on an agy directory holding the given conversations and returns the session ids of its
// first non-empty list. Each conversation has a finished transcript and a summary row; persona writes Persona's start
// marker, driven the marker of a conversation Persona sent a message to.
async function listed(t, conversations, options = {}) {
  const home = mkdtempSync(join(tmpdir(), 'persona-agy-print-mode-'))
  const agyDir = join(home, 'agy')
  mkdirSync(agyDir, { recursive: true })
  const db = new DatabaseSync(join(agyDir, 'conversation_summaries.db'))
  db.exec('CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle NUMERIC, killed NUMERIC, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT, raw_summary BLOB)')
  const put = db.prepare('INSERT INTO conversation_summaries VALUES (?, ?, 0, 0, 1, ?, ?, ?, ?)')
  for (const c of conversations) {
    const brain = join(agyDir, 'brain', c.id)
    const logs = join(brain, '.system_generated', 'logs')
    mkdirSync(logs, { recursive: true })
    const transcript = join(logs, 'transcript.jsonl')
    writeFileSync(transcript, JSON.stringify({ step_index: 0, type: 'PLANNER_RESPONSE', status: 'DONE', content: 'Done' }) + '\n')
    const at = new Date(Date.now() - (c.ageMs ?? 0))
    utimesSync(transcript, at, at) // the list orders conversations by their transcript's time too
    put.run(c.id, 'CASCADE_RUN_STATUS_IDLE', c.title ?? '', JSON.stringify([`file://${home}`]), at.toISOString(), c.mode === undefined ? null : summaryBlob(c.mode))
    if (c.persona) {
      writeFileSync(join(brain, '.persona-session.json'), JSON.stringify({
        version: 1, raw_id: c.id, runtime: 'agy', launcher: 'agy', prefix: 'agy-', created_at: at.getTime(), cwd: home,
        awaiting_first_message: false, assistant: false, deferred: false,
      }))
    }
    if (c.driven) writeFileSync(join(brain, '.persona-driven'), '1')
  }
  db.close()
  const binary = join(home, 'fake-agy.mjs')
  writeFileSync(binary, `#!/usr/bin/env node
if (process.argv.includes('models')) { console.log('test-model\\tTest Model'); process.exit(0) }
import { createInterface } from 'node:readline'
createInterface({ input: process.stdin }).on('line', (line) => {
  const request = JSON.parse(line)
  if (request.id === undefined || request.method === 'session/prompt') return
  process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: request.id, result: {} }) + '\\n')
})
`, { mode: 0o700 })
  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ home, agyDir, agyBin: binary, socketPath: node.path, listDays: 1, maxSessions: options.maxSessions ?? 20, log: () => {} })
  t.after(async () => {
    await runtime.stop()
    rmSync(home, { recursive: true, force: true })
  })
  runtime.start()
  await node.ready
  await until('conversations listed', () => node.last('runtime.sessions')?.sessions?.length > 0)
  return node.last('runtime.sessions').sessions.map((s) => s.session_id).sort()
}

test('print-mode runs are left out of the list while Persona\'s and the user\'s conversations stay', { timeout: 15_000 }, async (t) => {
  const got = await listed(t, [
    { id: id(1), mode: PRINT }, // a program's `agy -p` run
    { id: id(2), mode: INTERACTIVE, title: 'Interactive chat' }, // agy's terminal UI or `agy acp`
    { id: id(3), mode: PRINT, persona: true }, // Persona started it
    { id: id(4), mode: PRINT, driven: true }, // Persona sent it a message
    { id: id(5), mode: PRINT, title: 'Went on in the terminal' }, // agy titled it: it also ran interactively
    { id: id(6) }, // an agy that records no mode
  ])
  assert.deepEqual(got, [2, 3, 4, 5, 6].map((n) => `agy-${id(n)}`))
})

test('print-mode runs do not take the places of older conversations', { timeout: 15_000 }, async (t) => {
  const got = await listed(t, [
    { id: id(1), mode: PRINT },
    { id: id(7), mode: PRINT, ageMs: 60_000 },
    { id: id(2), mode: INTERACTIVE, title: 'Older chat', ageMs: 3_600_000 },
  ], { maxSessions: 1 })
  assert.deepEqual(got, [`agy-${id(2)}`])
})
