import assert from 'node:assert/strict'
import { appendFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createDesktopRuntime } from '../lib/desktop.js'

const assigned = 'You are Quill Scout (`example-2-quill-scout`) doing a **FINAL DIFF-ONLY REVIEW** of the patch.'
const bounded = 'You are Quill Scout performing a strict, 1-turn audit of proposed changes.'
const signoff = 'FINAL QUICK READ-ONLY SIGNOFF for `tools/library !83` at this revision.'
const review = 'Quill Scout Patch inspection'
const final = 'Quill Scout Final Signoff: library !83 (aef98fc)'
const user = (content, step_index = 0) => ({ step_index, type: 'USER_INPUT', source: 'USER_EXPLICIT', content: '<USER_REQUEST>\n' + content + '\n</USER_REQUEST>' })
const done = step_index => ({ step_index, type: 'PLANNER_RESPONSE', status: 'DONE', content: 'Checks complete.' })

test('Desktop emits only corroborated dispatch evidence and revokes it after a follow-up', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'desktop-dispatch-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const db = new DatabaseSync(join(dir, 'conversation_summaries.db'))
  db.exec(`CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER,
    killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT, last_user_input_step_index INTEGER)`)
  const insert = db.prepare('INSERT INTO conversation_summaries VALUES (?, ?, 0, 0, 2, ?, ?, ?, ?)')
  const trajectorySummaries = {}
  const rows = []
  function add(title, prompt, want = false, index = -1, steps = [user(prompt), done(1)]) {
    const id = '12345678-1234-4234-8234-' + String(rows.length + 1).padStart(12, '0')
    const folder = join(dir, 'brain', id, '.system_generated', 'logs')
    mkdirSync(folder, { recursive: true })
    const path = join(folder, 'transcript.jsonl')
    writeFileSync(path, steps.map(s => JSON.stringify(s)).join('\n') + '\n')
    const lastModifiedTime = new Date().toISOString()
    insert.run(id, 'IDLE', title, '[]', lastModifiedTime, index)
    trajectorySummaries[id] = { summary: title, lastModifiedTime, stepCount: steps.length }
    rows.push({ id: 'desktop-agy-' + id, path, want })
  }
  add(review, assigned, true)
  add(review, bounded, true)
  add(final, signoff, true)
  add(review, 'You are Quill Scout (`example-2-quill-scout`) doing a strict cross-model independent audit.', true)
  add(review, assigned.replace('FINAL DIFF-ONLY REVIEW', 'DIFF-ONLY RE-REVIEW'), true)
  add(review, assigned.replace('FINAL DIFF-ONLY REVIEW', 'cross-model independent code & doc review'), true)
  add(review, assigned.replace('FINAL DIFF-ONLY REVIEW', 'cross-model independent code and doc review'), true)
  add(review, 'You are Quill Scout performing the focused Phase 3 interface review.', true)
  add(review, 'You are Quill Scout performing a strict Phase 12 compatibility audit.', true)
  add(review, 'You are Quill Scout performing Phase 4 release sign-off.', true)
  add(review, 'You are Quill Scout performing a focused Phase 3 migration.')
  add(review, 'You are Quill Scout performing a focused phase review.')
  add(review, 'You are Quill Scout performing a focused Phase 3 review. Can you help?')
  add('Quill Scout Handover: human review', bounded)
  add(review, 'You are Quill Scout. Do not use any tools.')
  add('Other role review', assigned)
  add('Quill Scouting notes', bounded)
  add(review, 'You are Quill Scout. Please help me with this task.')
  add(review, 'You are Quill Scout (`example-2-other`) doing a diff-only review.')
  add(review, '<persona-context kind="message-source">ordinary</persona-context>\nPlease explain the tests.')
  add(review, 'You are Quill Scout performing a 1-turn conversation.')
  add(review, 'You are Quill Scout performing a regular review.')
  add(final.replace('83', '830'), signoff)
  add(final.replace('library', 'different'), signoff)
  add(final, 'Please sign off on tools/library !83.')
  add(review, bounded, false, null)
  add(review, bounded, false, 2)
  add(review, bounded, false, -1, [user(bounded), done(1), user('Wait for me', 2), done(3)])
  add(review, bounded, false, -1, [user(bounded, 4), done(5)])
  // A long initial request may end in the native truncation notice instead of its closing tag.
  const open = '<USER_REQUEST>\n'
  const notice = 'NOTE: The output was truncated because it was too long.'
  const marker = '<truncated 8192 bytes>'
  const clipped = open + bounded.replace('audit', 'diff-only signoff review') + '\n' + marker + '\n' + notice
  const raw = content => ({ ...user(''), content })
  const addRaw = (content, want = false, title = review) => add(title, '', want, -1, [raw(content), done(1)])
  addRaw(clipped, true)
  const clippedId = rows.at(-1).id
  addRaw(clipped + '\n' + 'x'.repeat(180))
  addRaw(clipped, false, 'Quill Scout Handover: human review')
  addRaw(clipped.replace(marker, ''))
  addRaw(clipped.replace(notice, ''))
  addRaw(' ' + clipped)
  addRaw('Quoted example:\n' + clipped)
  addRaw('> ' + clipped)
  addRaw(open + clipped)
  addRaw(clipped.replace(marker, open + marker))
  addRaw(open + '\n' + clipped.slice(open.length))
  addRaw(open + '<persona-context>\n' + clipped.slice(open.length))
  addRaw(clipped, false, 'Different worker review')
  addRaw(clipped.replace('1-turn', 'ordinary'))
  addRaw(clipped.replace('signoff review', 'conversation'))
  addRaw(clipped.replace('strict', 'strict?'))
  add(review, '', false, -1, [raw(clipped), done(1), user('Continue interactively', 2), done(3)])
  db.close()
  const node = await startFakeNode(t)
  const runtime = createDesktopRuntime({ dir, socketPath: node.path, refreshMs: 0, workingPollMs: 0,
    discover: async () => ({}),
    call: async (_, method) => method === 'GetAllCascadeTrajectories' ? { trajectorySummaries } : {} })
  t.after(() => runtime.stop())
  await runtime.start()
  const inventory = () => node.last('runtime.sessions')?.sessions ?? []
  await until('Desktop inventory', () => inventory().length === rows.length)
  const get = id => inventory().find(r => r.session_id === id)
  for (const { id, want } of rows) {
    const row = get(id)
    assert.equal(row?.status, 'done', id)
    assert.equal(row.runtime_dispatch, want || undefined, id)
    assert.equal(row.started_by_persona, undefined)
    assert.equal(row.agent_introduced, undefined)
    assert.equal(row.is_subagent, undefined)
  }
  assert.ok(!JSON.stringify(inventory()).includes('example-2-quill-scout'))
  assert.ok(!JSON.stringify(inventory()).includes(notice))
  const history = await node.peer.call('session.items', { session_id: clippedId })
  assert.equal(history.items[0].text, clipped)
  appendFileSync(rows[0].path, [user('Continue with me', 2), done(3)].map(s => JSON.stringify(s)).join('\n') + '\n')
  runtime.sessionsChanged(0)
  await until('later input veto', () => get(rows[0].id)?.runtime_followup === true)
  assert.equal(get(rows[0].id).runtime_dispatch, undefined)
})
