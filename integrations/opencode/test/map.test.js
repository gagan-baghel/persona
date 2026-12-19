import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import {
  COMPACTED_NOTICE,
  COMPACT_NOTICE,
  acpPermissionCard,
  compactionNotice,
  contextTokens,
  fromRow,
  hydrateSessionParts,
  imageOf,
  isCompactCommand,
  isProcessAlive,
  lastText,
  liveText,
  loadBackgroundShells,
  messageItems,
  permissionCard,
  probeOpencodePtyPipes,
  promptWithContext,
  resultText,
  toolInput,
  toolName,
  v1ImageOf,
  v1SessionItems,
  visibleUserText,
} from '../lib/map.js'

const T = 1_790_000_000_000

test('tools get the names and arguments the apps draw', () => {
  assert.deepEqual(['shell', 'read', 'write', 'edit', 'grep', 'glob', 'subagent', 'websearch', 'webfetch', 'skill', 'patch'].map(toolName),
    ['Bash', 'Read', 'Write', 'Edit', 'Grep', 'Glob', 'Agent', 'WebSearch', 'WebFetch', 'Skill', 'patch'])
  assert.deepEqual(toolInput('shell', { command: 'ls', description: 'list', timeout: 5, extra: 1 }), { command: 'ls', description: 'list', timeout: 5 })
  assert.deepEqual(toolInput('read', { path: '/a', offset: 2, limit: 10 }), { file_path: '/a', offset: 2, limit: 10 })
  assert.deepEqual(toolInput('write', { path: '/a', content: 'x' }), { file_path: '/a', content: 'x' })
  assert.deepEqual(toolInput('edit', { path: '/a', oldString: 'o', newString: 'n' }), { file_path: '/a', old_string: 'o', new_string: 'n' })
  assert.deepEqual(toolInput('grep', { pattern: 'x', path: '.' }), { pattern: 'x', path: '.' })
  assert.deepEqual(toolInput('subagent', { description: 'd', prompt: 'p', agent: 'explore', background: false }), { description: 'd', prompt: 'p', subagent_type: 'explore' })
  assert.deepEqual(toolInput('weird', { a: 1 }), { a: 1 })
})

test('a user message gives its text and its attachments', () => {
  const items = messageItems({ type: 'user', time: { created: T }, text: 'look', files: [{ mime: 'image/png', name: 'a.png', data: 'AAAA' }, { mime: 'text/plain', name: 'n.txt', data: 'x' }] }, 7)
  assert.deepEqual(items.map((i) => [i.id, i.role, i.kind, i.text ?? i.image?.mime]), [
    ['7#0', 'user', 'text', 'look'], ['7#1', 'user', 'image', 'image/png'], ['7#2', 'user', 'text', '［附件 n.txt］']])
  assert.deepEqual(items[1].image, { mime: 'image/png', data: '', lazy: true }, 'a placeholder in Item.image: the bytes come from session.image')
  assert.equal(items[0].seq, 7)
  assert.deepEqual(imageOf({ type: 'user', files: [{ mime: 'image/png', data: 'AAAA' }] }, 1), { mime: 'image/png', data: 'AAAA' })
  assert.equal(imageOf({ type: 'user', files: [{ mime: 'image/png', data: 'AAAA' }] }, 2), undefined)
})

test('an assistant message: reasoning, text, tool calls with their results, ids that do not move when a result arrives', () => {
  const part = (extra) => ({ type: 'tool', id: 'call_1', name: 'shell', state: { status: 'pending', input: { command: 'ls' } }, ...extra })
  const running = { type: 'assistant', time: { created: T }, content: [{ type: 'reasoning', text: 'hmm' }, { type: 'text', text: 'Looking.' }, part(), part({ id: 'call_2', name: 'read', state: { status: 'running', input: { path: '/a' } } })] }
  const a = messageItems(running, 9)
  assert.deepEqual(a.map((i) => [i.id, i.kind]), [['9#0', 'thinking'], ['9#2', 'text'], ['9#4', 'tool_use'], ['9#6', 'tool_use']])
  const done = structuredClone(running)
  done.content[2].state = { status: 'completed', input: { command: 'ls' }, content: [{ type: 'text', text: 'a\nb' }] }
  done.content[3].state = { status: 'error', input: { path: '/a' }, error: { message: 'no such file' } }
  const b = messageItems(done, 9)
  assert.deepEqual(b.map((i) => [i.id, i.kind]), [['9#0', 'thinking'], ['9#2', 'text'], ['9#4', 'tool_use'], ['9#5', 'tool_result'], ['9#6', 'tool_use'], ['9#7', 'tool_result']])
  assert.deepEqual(b.filter((i) => i.kind === 'tool_use').map((i) => i.id), a.filter((i) => i.kind === 'tool_use').map((i) => i.id))
  assert.equal(b[3].text, 'a\nb')
  assert.equal(b[3].tool_use_id, 'call_1')
  assert.equal(b[3].is_error, false)
  assert.equal(b[5].is_error, true)
  assert.equal(b[5].text, 'no such file')
  assert.equal(b[2].tool_name, 'Bash')
  assert.deepEqual(b[2].tool_input, { command: 'ls' })
})

test('failures, interruptions, compactions and user shell commands', () => {
  assert.deepEqual(messageItems({ type: 'assistant', content: [], finish: 'error', error: { type: 'provider.auth', message: 'not available' } }, 3).map((i) => i.text), ['出错了：not available'])
  assert.deepEqual(messageItems({ type: 'assistant', content: [{ type: 'text', text: 'partial' }], finish: 'error', error: { type: 'aborted', message: 'Step interrupted' } }, 3).map((i) => i.text), ['partial', '已中断'])
  assert.deepEqual(messageItems({ type: 'assistant', content: [{ type: 'text', text: 'half' }], finish: 'length' }, 3).map((i) => i.text), ['half', '输出达到上限，这一轮停了'])
  assert.deepEqual(messageItems({ type: 'assistant', content: [], finish: 'content-filter' }, 3).map((i) => i.text), ['这一轮被拦下了'])
  assert.deepEqual(messageItems({ type: 'assistant', content: [{ type: 'text', text: 'done' }], finish: 'stop' }, 3).map((i) => i.text), ['done'])
  assert.deepEqual(messageItems({ type: 'idle', outcome: 'interrupted' }, 4).map((i) => i.text), ['已中断'])
  assert.deepEqual(messageItems({ type: 'idle', outcome: 'succeeded' }, 4), [])
  const cmp = messageItems({ type: 'compaction', status: 'completed' }, 5)
  assert.deepEqual(cmp.map((i) => [i.role, i.kind, i.text, i.compact]), [['system', 'notice', COMPACTED_NOTICE, {}]])
  const cmpManual = messageItems({ type: 'compaction', status: 'completed', reason: 'manual' }, 5)
  assert.deepEqual(cmpManual.map((i) => [i.role, i.kind, i.text, i.compact]), [['system', 'notice', COMPACTED_NOTICE, { trigger: 'manual' }]])
  const cmpAuto = messageItems({ type: 'compaction', status: 'completed', reason: 'auto' }, 5)
  assert.deepEqual(cmpAuto.map((i) => [i.role, i.kind, i.text, i.compact]), [['system', 'notice', COMPACTED_NOTICE, { trigger: 'auto' }]])
  assert.deepEqual(messageItems({ type: 'compaction', status: 'pending' }, 5), [])
  const cmpFailed = messageItems({ type: 'compaction', status: 'failed', error: { message: 'template mismatch' } }, 5)
  assert.deepEqual(cmpFailed.map((i) => [i.role, i.kind, i.text, i.compact]), [['system', 'notice', '出错了：template mismatch', undefined]])
  const sh = messageItems({ id: 'msg_x', type: 'shell', command: 'echo hi', status: 'completed', exit: 1, output: { output: 'hi\n' } }, 6)
  assert.deepEqual(sh.map((i) => [i.kind, i.tool_name ?? i.text, i.is_error]), [['tool_use', 'Bash', undefined], ['tool_result', 'hi\n', true]])
  for (const type of ['system', 'synthetic', 'model-switched', 'agent-switched', 'location-switched']) assert.deepEqual(messageItems({ type, text: 'x' }, 1), [])
})

test('rows, list helpers and cards', () => {
  assert.deepEqual(fromRow({ id: 'm1', type: 'user', data: '{"text":"hi","time":{"created":1}}' }), { text: 'hi', time: { created: 1 }, id: 'm1', type: 'user' })
  assert.deepEqual(fromRow({ id: 'm2', type: 'user', data: '{oops' }), { id: 'm2', type: 'user' })
  assert.equal(lastText([{ type: 'assistant', content: [{ type: 'text', text: 'first' }] }, { type: 'user', text: 'q' }, { type: 'assistant', content: [{ type: 'tool', name: 'shell' }, { type: 'text', text: 'last  words' }] }]), 'last words')
  assert.equal(contextTokens({ tokens: { input: 100, output: 50, reasoning: 5, cache: { read: 400, write: 10 } } }), 510)
  assert.equal(contextTokens({}), 0)
  assert.equal(liveText(new Map([[1, 'B'], [0, 'A']])), 'AB')
  assert.equal(resultText({ status: 'error', error: 'boom' }), 'boom')
  assert.deepEqual(permissionCard({ action: 'shell', resources: ['rm -rf build'] }), { tool_name: 'Bash', tool_input: { command: 'rm -rf build' }, summary: 'rm -rf build' })
  assert.deepEqual(permissionCard({ action: 'edit', resources: ['/a/b.js'] }).tool_input, { file_path: '/a/b.js' })
  assert.deepEqual(permissionCard({ action: 'mcp_x', resources: ['a', 'b'] }).tool_input, { resources: ['a', 'b'] })
})

test('context snapshot stripping hides attribute-less persona-context while preserving forwarded blocks', () => {
  const wrapped = promptWithContext('帮我看下今天的日程', '当前时间：2026-11-20')
  assert.match(wrapped, /^<persona-context>\n当前时间：2026-11-20\n<\/persona-context>\n\n帮我看下今天的日程$/)
  assert.equal(visibleUserText(wrapped), '帮我看下今天的日程')
  assert.equal(visibleUserText('<jarvis-context>\nlegacy\n</jarvis-context>\n\nhi'), 'hi')

  const forwarded = '<persona-context kind="forward" author="alice">\nquoted text\n</persona-context>\n\n请总结'
  assert.equal(visibleUserText(forwarded), forwarded)

  const items = messageItems({ type: 'user', time: { created: T }, text: wrapped }, 12)
  assert.equal(items.length, 1)
  assert.equal(items[0].text, '帮我看下今天的日程')
})

test('v1SessionItems, v1ImageOf, and acpPermissionCard map opencode 1.x DB and ACP permissions', () => {
  const messages = [
    { id: 'm1', time_created: T, data: JSON.stringify({ role: 'user', time: { created: T } }) },
    {
      id: 'm2',
      time_created: T + 1,
      data: JSON.stringify({
        role: 'assistant',
        modelID: 'claude-sonnet-4-6',
        providerID: 'opencode-go',
        tokens: { input: 200, cache: { read: 800 } },
        time: { created: T + 1, completed: T + 2 },
      }),
    },
  ]
  const parts = new Map([
    ['m1', [
      { id: 'p1', data: JSON.stringify({ type: 'text', text: promptWithContext('看这张图', 'ctx') }) },
      { id: 'p2', data: JSON.stringify({ type: 'file', mime: 'image/png', filename: 'a.png', url: 'data:image/png;base64,QUFB' }) },
      { id: 'p3', data: JSON.stringify({ type: 'file', mime: 'text/plain', filename: 'note.txt' }) },
    ]],
    ['m2', [
      { id: 'p4', data: JSON.stringify({ type: 'reasoning', text: 'thinking...' }) },
      { id: 'p5', data: JSON.stringify({ type: 'tool', callID: 'call_1', tool: 'bash', state: { status: 'completed', input: { command: 'pwd' }, output: '/tmp\n' } }) },
      { id: 'p6', data: JSON.stringify({ type: 'text', text: 'Done.' }) },
    ]],
  ])
  const res = v1SessionItems(messages, parts, { clientMsgIdFor: (ordinal, txt) => (ordinal === 1 && txt === '看这张图' ? 'cm_1' : undefined) })
  assert.equal(res.toSeq, 2)
  assert.equal(res.model, 'claude-sonnet-4-6')
  assert.equal(res.provider, 'opencode-go')
  assert.equal(res.tokens, 1000)
  assert.equal(res.lastText, 'Done.')
  assert.equal(res.items[0].text, '看这张图')
  assert.equal(res.items[0].client_msg_id, 'cm_1')
  assert.deepEqual(res.items[1].image, { mime: 'image/png', data: '', lazy: true })
  assert.equal(res.items[2].text, '［附件 note.txt］')
  assert.deepEqual(res.items.slice(3).map((i) => i.kind), ['thinking', 'tool_use', 'tool_result', 'text'])
  assert.deepEqual(v1ImageOf(parts.get('m1').map((p) => JSON.parse(p.data)), 1), { mime: 'image/png', data: 'QUFB' })

  const card = acpPermissionCard({
    toolCall: { title: 'bash', kind: 'execute', rawInput: { command: 'rm -rf dist' } },
    options: [{ optionId: 'always', kind: 'allow_always', name: 'Always allow' }],
  })
  assert.equal(card.tool_name, 'Bash')
  assert.equal(card.raw_name, 'bash')
  assert.equal(card.summary, 'rm -rf dist')
  assert.equal(card.always_label, '总是允许 Bash')
})

test('assistant preview filters standalone botmux lines in both database formats', () => {
  const marker = 'BOTMUX_NOTHING_TO_SEND'
  const words = 'The manual calls it ' + marker
  const texts = [words + '\n  ' + marker + '\r\nDetails.', marker]
  const messages = texts.map((text, i) => ({ id: 'm' + i, type: 'assistant', content: [{ type: 'text', text }] }))
  assert.equal(lastText(messages), words + ' Details.')
  const rows = messages.map(({ id }) => ({ id, data: JSON.stringify({ role: 'assistant' }) }))
  const parts = new Map(messages.map(({ id, content }) => [id, content.map(p => ({ data: JSON.stringify(p) }))]))
  const result = v1SessionItems(rows, parts)
  assert.equal(result.lastText, words + ' Details.')
  assert.deepEqual(result.items.map(i => i.text), texts)
})

test('hydrateSessionParts fills empty assistant content from session_part in ordinal order and preserves legacy inline rows', async () => {
  const queries = []
  const queryRows = async (sql, ...params) => {
    queries.push({ sql, params })
    return [
      { message_id: 'm_v24', ordinal: 2, type: 'text', data: JSON.stringify({ text: 'final answer' }) },
      { message_id: 'm_v24', ordinal: 0, type: 'reasoning', data: JSON.stringify({ type: 'reasoning', text: 'plan' }) },
      { message_id: 'm_v24', ordinal: 1, type: 'tool', data: JSON.stringify({ type: 'tool', id: 'call_1', name: 'shell', state: { status: 'completed', input: { command: 'ls' }, content: [{ type: 'text', text: 'ok' }] } }) },
      { message_id: 'm_v24', ordinal: 3, type: 'text', data: '{corrupt' },
      { message_id: 'm_inline', ordinal: 0, type: 'text', data: JSON.stringify({ type: 'text', text: 'must not overwrite' }) },
    ]
  }
  const input = [
    { id: 'u1', type: 'user', text: 'hi' },
    { id: 'm_inline', type: 'assistant', content: [{ type: 'text', text: 'legacy inline' }] },
    { id: 'm_v24', type: 'assistant', content: [] },
    { id: 'm_empty', type: 'assistant', content: [] },
  ]
  const out = await hydrateSessionParts(queryRows, 'ses_1', input, async () => true)
  assert.equal(queries.length, 1)
  assert.deepEqual(queries[0].params, ['ses_1', 'm_v24', 'm_empty'])
  assert.deepEqual(out[1].content, [{ type: 'text', text: 'legacy inline' }])
  assert.deepEqual(out[2].content.map((p) => p.type), ['reasoning', 'tool', 'text'])
  assert.equal(out[2].content[2].text, 'final answer')
  assert.deepEqual(out[3].content, [])

  // Pre-2.4 DBs without session_part skip the part query completely.
  let called = 0
  const skipped = await hydrateSessionParts(async () => { called++; return [] }, 'ses_1', input, async () => false)
  assert.equal(called, 0)
  assert.deepEqual(skipped[2].content, [])

  // Chunks large batches when wholeSession is false and uses a single query when wholeSession is true.
  const many = Array.from({ length: 450 }, (_, i) => ({ id: `m_${i}`, type: 'assistant', content: [] }))
  const chunkCalls = []
  await hydrateSessionParts(async (sql, ...params) => { chunkCalls.push({ sql, params }); return [] }, 'ses_big', many, async () => true)
  assert.equal(chunkCalls.length, 2)
  assert.equal(chunkCalls[0].params.length, 401)
  assert.equal(chunkCalls[1].params.length, 51)

  const wholeCalls = []
  await hydrateSessionParts(async (sql, ...params) => { wholeCalls.push({ sql, params }); return [] }, 'ses_big', many, async () => true, { wholeSession: true })
  assert.equal(wholeCalls.length, 1)
  assert.deepEqual(wholeCalls[0].params, ['ses_big'])
})

test('loadBackgroundShells maps OpenCode 2.x job rows, enforces 24h cutoff and caps, and skips missing tables', async () => {
  const nowMs = Date.parse('2026-12-14T12:00:00.000Z')
  const h = 60 * 60 * 1000
  let skippedCalls = 0
  const absent = await loadBackgroundShells(async () => { skippedCalls++; return [] }, ['ses_1'], async () => false, nowMs)
  assert.equal(skippedCalls, 0)
  assert.equal(absent.size, 0)

  const queries = []
  const rows = [
    {
      id: 'sh_run_titled',
      notification_id: 'msg_1',
      session_id: 'ses_1',
      title: 'Run test suite',
      status: 'running',
      recovery: JSON.stringify({ kind: 'shell', sessionID: 'ses_1', shellID: 'sh_run_titled', command: 'npm test' }),
      time_created: nowMs - 2 * h,
      time_updated: nowMs - 2 * h,
    },
    {
      id: 'sh_run_same_title',
      notification_id: 'msg_2',
      session_id: 'ses_1',
      title: 'make watch',
      status: 'running',
      recovery: JSON.stringify({ kind: 'shell', sessionID: 'ses_1', shellID: 'sh_run_same_title', command: 'make watch' }),
      time_created: nowMs - 30 * h, // >24h old but still running
      time_updated: nowMs - 30 * h,
    },
    {
      id: 'sh_done',
      notification_id: 'msg_3',
      session_id: 'ses_1',
      title: 'Build',
      status: 'completed',
      recovery: JSON.stringify({ kind: 'shell', command: 'npm run build' }),
      time_created: nowMs - 3 * h,
      time_updated: nowMs - 2 * h,
    },
    {
      id: 'sh_err',
      notification_id: 'msg_4',
      session_id: 'ses_1',
      title: 'Lint',
      status: 'error',
      recovery: '{invalid json',
      time_created: nowMs - 4 * h,
      time_updated: nowMs - 1 * h,
    },
    {
      id: 'sh_cancel',
      notification_id: 'msg_5',
      session_id: 'ses_1',
      title: null,
      status: 'cancelled',
      recovery: JSON.stringify({ kind: 'shell', command: 'sleep 300' }),
      time_created: nowMs - 5 * h,
      time_updated: nowMs - 30 * 60 * 1000,
    },
    {
      id: 'sh_stale',
      notification_id: 'msg_6',
      session_id: 'ses_1',
      title: 'Old job',
      status: 'completed',
      recovery: JSON.stringify({ kind: 'shell', command: 'echo old' }),
      time_created: nowMs - 30 * h,
      time_updated: nowMs - 25 * h,
    },
  ]
  const map = await loadBackgroundShells(
    async (sql, ...params) => { queries.push({ sql, params }); return rows },
    ['ses_1', 'ses_1'],
    async () => true,
    nowMs,
  )
  assert.equal(queries.length, 1)
  assert.deepEqual(queries[0].params, ['ses_1', nowMs - 24 * h])

  const entry = map.get('ses_1')
  assert.deepEqual(entry.running, [
    {
      id: 'sh_run_titled',
      kind: 'shell',
      description: 'Run test suite',
      command: 'npm test',
      started_at: new Date(nowMs - 2 * h).toISOString(),
    },
    {
      id: 'sh_run_same_title',
      kind: 'shell',
      command: 'make watch',
      started_at: new Date(nowMs - 30 * h).toISOString(),
    },
  ])
  assert.deepEqual(entry.ended, [
    {
      id: 'sh_done',
      kind: 'shell',
      description: 'Build',
      command: 'npm run build',
      started_at: new Date(nowMs - 3 * h).toISOString(),
      status: 'completed',
      ended_at: new Date(nowMs - 2 * h).toISOString(),
    },
    {
      id: 'sh_err',
      kind: 'shell',
      description: 'Lint',
      started_at: new Date(nowMs - 4 * h).toISOString(),
      status: 'failed',
      ended_at: new Date(nowMs - 1 * h).toISOString(),
    },
    {
      id: 'sh_cancel',
      kind: 'shell',
      command: 'sleep 300',
      started_at: new Date(nowMs - 5 * h).toISOString(),
      status: 'killed',
      ended_at: new Date(nowMs - 30 * 60 * 1000).toISOString(),
    },
  ])

  // Caps running at 50 and ended at the newest 20 (oldest first).
  const manyRows = []
  for (let i = 0; i < 60; i++) {
    manyRows.push({
      id: `sh_r_${i}`,
      notification_id: `n_r_${i}`,
      session_id: 'ses_cap',
      title: `run ${i}`,
      status: 'running',
      recovery: JSON.stringify({ kind: 'shell', command: `cmd ${i}` }),
      time_created: nowMs - (60 - i) * 1000,
      time_updated: nowMs - (60 - i) * 1000,
    })
  }
  for (let i = 0; i < 25; i++) {
    manyRows.push({
      id: `sh_e_${i}`,
      notification_id: `n_e_${i}`,
      session_id: 'ses_cap',
      title: `end ${i}`,
      status: 'done',
      recovery: JSON.stringify({ kind: 'shell', command: `done ${i}` }),
      time_created: nowMs - (100 - i) * 1000,
      time_updated: nowMs - (25 - i) * 1000,
    })
  }
  const capped = await loadBackgroundShells(async () => manyRows, ['ses_cap'], async () => true, nowMs)
  assert.equal(capped.get('ses_cap').running.length, 50)
  assert.equal(capped.get('ses_cap').running[0].id, 'sh_r_0')
  assert.equal(capped.get('ses_cap').running[49].id, 'sh_r_49')
  assert.equal(capped.get('ses_cap').ended.length, 20)
  assert.equal(capped.get('ses_cap').ended[0].id, 'sh_e_5')
  assert.equal(capped.get('ses_cap').ended[19].id, 'sh_e_24')
})

test('isCompactCommand and v1/v2 compaction mapping follow the cross-client divider contract', () => {
  for (const cmd of ['/compact', '  /compact  ', '/COMPACT focus on tests', '/compact\nkeep open tasks']) {
    assert.equal(isCompactCommand(cmd), true, `expected compact command: ${JSON.stringify(cmd)}`)
  }
  for (const plain of ['', ' ', '/compactfoo', '/compaction', '/compact-other', 'please run /compact']) {
    assert.equal(isCompactCommand(plain), false, `must not match as compact command: ${JSON.stringify(plain)}`)
  }
  assert.deepEqual(compactionNotice({ auto: true }), { role: 'system', kind: 'notice', text: COMPACTED_NOTICE, compact: { trigger: 'auto' } })
  assert.deepEqual(compactionNotice({ auto: false }), { role: 'system', kind: 'notice', text: COMPACTED_NOTICE, compact: { trigger: 'manual' } })
  assert.deepEqual(compactionNotice({ reason: 'unknown' }), { role: 'system', kind: 'notice', text: COMPACTED_NOTICE, compact: {} })

  // v2 user rows containing raw /compact without files become COMPACT_NOTICE; context-wrapped /compact and /compactfoo stay user text bubbles.
  const v2Cmd = messageItems({ type: 'user', time: { created: T }, text: '/compact preserve tasks' }, 10)
  assert.deepEqual(v2Cmd.map((i) => [i.role, i.kind, i.text]), [['system', 'notice', COMPACT_NOTICE]])
  const v2Wrapped = messageItems({ type: 'user', time: { created: T }, text: promptWithContext('/compact preserve tasks', 'ctx') }, 11)
  assert.deepEqual(v2Wrapped.map((i) => [i.role, i.kind, i.text]), [['user', 'text', '/compact preserve tasks']])
  const v2Foo = messageItems({ type: 'user', time: { created: T }, text: '/compactfoo' }, 12)
  assert.deepEqual(v2Foo.map((i) => [i.role, i.kind, i.text]), [['user', 'text', '/compactfoo']])

  // v1 compaction parts on both assistant and user rows map to the standard compaction divider without incrementing userCount,
  // while context-wrapped /compact user rows remain ordinary user messages and keep userOrdinal aligned.
  const messages = [
    { id: 'u1', time_created: T, data: JSON.stringify({ role: 'user', time: { created: T } }) },
    { id: 'c1', time_created: T + 1, data: JSON.stringify({ role: 'user', time: { created: T + 1 } }) },
    { id: 'a1', time_created: T + 2, data: JSON.stringify({ role: 'assistant', time: { created: T + 2 } }) },
    { id: 'u2', time_created: T + 3, data: JSON.stringify({ role: 'user', time: { created: T + 3 } }) },
    { id: 'u3', time_created: T + 4, data: JSON.stringify({ role: 'user', time: { created: T + 4 } }) },
  ]
  const parts = new Map([
    ['u1', [{ data: JSON.stringify({ type: 'text', text: 'first' }) }]],
    ['c1', [{ data: JSON.stringify({ type: 'compaction', auto: false }) }]],
    ['a1', [
      { data: JSON.stringify({ type: 'compaction', auto: true }) },
      { data: JSON.stringify({ type: 'compaction' }) },
      { data: JSON.stringify({ type: 'text', text: 'summary done' }) },
    ]],
    ['u2', [{ data: JSON.stringify({ type: 'text', text: promptWithContext('/compact\nmultiline', 'ctx') }) }]],
    ['u3', [{ data: JSON.stringify({ type: 'text', text: 'third' }) }]],
  ])
  const v1 = v1SessionItems(messages, parts, {
    clientMsgIdFor: (ordinal, txt) => (
      ordinal === 2 && txt === '/compact\nmultiline' ? 'cm_v1_2'
        : ordinal === 3 && txt === 'third' ? 'cm_v1_3'
          : undefined
    ),
  })
  assert.equal(v1.userCount, 3)
  assert.deepEqual(
    v1.items.map((i) => [i.role, i.kind, i.text, i.compact, i.client_msg_id]),
    [
      ['user', 'text', 'first', undefined, undefined],
      ['system', 'notice', COMPACTED_NOTICE, { trigger: 'manual' }, undefined],
      ['system', 'notice', COMPACTED_NOTICE, { trigger: 'auto' }, undefined],
      ['system', 'notice', COMPACTED_NOTICE, {}, undefined],
      ['assistant', 'text', 'summary done', undefined, undefined],
      ['user', 'text', '/compact\nmultiline', undefined, 'cm_v1_2'],
      ['user', 'text', 'third', undefined, 'cm_v1_3'],
    ],
  )
})

test('isProcessAlive handles live PIDs, EPERM, ESRCH, invalid inputs, and unexpected errors safely', () => {
  assert.equal(isProcessAlive(process.pid), true)
  for (const bad of [0, -1, -42, 1.5, NaN, Infinity, '', '123', true, false, null, undefined]) {
    assert.equal(isProcessAlive(bad), null, `invalid pid ${String(bad)} must return null without signaling`)
  }
  const origKill = process.kill
  try {
    process.kill = () => { const e = new Error('eperm'); e.code = 'EPERM'; throw e }
    assert.equal(isProcessAlive(12345), true, 'EPERM means the process exists')

    process.kill = () => { const e = new Error('esrch'); e.code = 'ESRCH'; throw e }
    assert.equal(isProcessAlive(12345), false, 'ESRCH means the process is gone')

    process.kill = () => { const e = new Error('einval'); e.code = 'EINVAL'; throw e }
    assert.equal(isProcessAlive(12345), null, 'unexpected errors degrade to null')
  } finally {
    process.kill = origKill
  }
})

test('probeOpencodePtyPipes speaks the framed opencode-pty protocol, skips dead daemons, and degrades safely', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'oc-pty-test-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))

  // Missing directory degrades cleanly.
  const absent = await probeOpencodePtyPipes(join(dir, 'does-not-exist'))
  assert.equal(absent.available, false)
  assert.equal(absent.pipes.size, 0)

  const sockPath = join(dir, 'pty.sock')
  const token = 'test-secret-token'
  const received = []
  const srv = createServer((conn) => {
    let buf = Buffer.alloc(0)
    conn.on('data', (chunk) => {
      buf = Buffer.concat([buf, chunk])
      if (buf.length < 4) return
      const len = buf.readUInt32BE(0)
      if (buf.length < 4 + len) return
      const req = JSON.parse(buf.subarray(4, 4 + len).toString('utf8'))
      received.push(req)
      const payload = req.token === token && req.request?.op === 'list' && req.request?.mode === 'pipe'
        ? {
            type: 'processes',
            processes: [
              {
                id: 1,
                mode: 'pipe',
                pid: process.pid,
                lifecycle: { status: 'running' },
                pipe: { metadata: { id: 'sh_live_pty' } },
              },
              {
                id: 2,
                mode: 'pipe',
                pid: 999999,
                lifecycle: { status: 'exited', exit_code: 0 },
                pipe: { metadata: { id: 'sh_exited_pty' } },
              },
            ],
          }
        : { type: 'error', message: 'authentication failed' }
      const body = Buffer.from(JSON.stringify(payload))
      const frame = Buffer.allocUnsafe(4 + body.length)
      frame.writeUInt32BE(body.length, 0)
      body.copy(frame, 4)
      conn.end(frame)
    })
  })
  await new Promise((resolve) => srv.listen(sockPath, resolve))
  t.after(() => new Promise((resolve) => srv.close(resolve)))

  // Live daemon registration.
  const liveDir = join(dir, 'daemon-live')
  mkdirSync(liveDir)
  writeFileSync(join(liveDir, 'service.json'), JSON.stringify({
    instance_id: 'inst_1',
    pid: process.pid,
    protocol: 9,
    socket: sockPath,
    token,
  }))
  // Dead daemon registration (skipped before connect).
  const deadDir = join(dir, 'daemon-dead')
  mkdirSync(deadDir)
  writeFileSync(join(deadDir, 'service.json'), JSON.stringify({
    instance_id: 'inst_dead',
    pid: 888888,
    protocol: 9,
    socket: join(dir, 'dead.sock'),
    token: 'unused',
  }))
  // Corrupt registration (ignored safely).
  const corruptDir = join(dir, 'daemon-corrupt')
  mkdirSync(corruptDir)
  writeFileSync(join(corruptDir, 'service.json'), '{bad json')

  const probed = await probeOpencodePtyPipes(dir, {
    isPidAlive: (pid) => pid === process.pid,
  })
  assert.equal(received.length, 1)
  assert.equal(probed.available, true)
  assert.equal(probed.complete, true)
  assert.equal(probed.liveDaemons, 1)
  assert.deepEqual(probed.pipes.get('sh_live_pty'), {
    running: true,
    status: 'running',
    pid: process.pid,
    daemonPid: process.pid,
  })
  assert.deepEqual(probed.pipes.get('sh_exited_pty'), {
    running: false,
    status: 'exited',
    pid: 999999,
    daemonPid: process.pid,
  })
})

test('loadBackgroundShells reconciles zombie running rows via DB, opencode-pty, PID, and process start without dropping live long runners or breaking minimal schemas', async () => {
  const nowMs = Date.parse('2026-12-16T12:00:00.000Z')
  const h = 60 * 60 * 1000
  const db = new DatabaseSync(':memory:')
  db.exec(`
    create table session_message (
      id text primary key, session_id text not null, type text not null, seq integer not null,
      time_created integer not null, time_updated integer not null, data text not null
    );
    create table session_part (
      message_id text not null, session_id text not null, ordinal integer not null, type text not null,
      data text not null, primary key (message_id, ordinal)
    );
    create table job (
      notification_id text primary key, id text not null, session_id text not null,
      kind text not null, title text, status text not null, recovery text not null,
      time_created integer not null, time_updated integer not null
    );
  `)
  const q = async (sql, ...p) => db.prepare(sql).all(...p)
  const addJob = (j) => db.prepare(
    'insert into job (notification_id, id, session_id, kind, title, status, recovery, time_created, time_updated) values (?,?,?,?,?,?,?,?,?)',
  ).run(j.notif, j.id, j.sid, 'shell', j.title ?? null, j.status, JSON.stringify(j.recovery), j.created, j.updated ?? j.created)
  const addPart = (sid, msgId, ord, meta) => db.prepare(
    'insert into session_part (message_id, session_id, ordinal, type, data) values (?,?,?,?,?)',
  ).run(msgId, sid, ord, 'tool', JSON.stringify({ type: 'tool', name: 'shell', state: { status: 'completed', metadata: meta } }))

  // 1. Legitimate 8-hour Gradle build with alive PID (same process lifetime) -> MUST survive.
  addJob({ notif: 'n_long_ok', id: 'sh_long_ok', sid: 'ses_1', title: 'Gradle build', status: 'running', recovery: { kind: 'shell', sessionID: 'ses_1', shellID: 'sh_long_ok', command: './gradlew build' }, created: nowMs - 8 * h })
  addPart('ses_1', 'm1', 0, { shellID: 'sh_long_ok', status: 'running', pid: 1001 })

  // 2. Zombie whose OS PID died (ESRCH) -> MUST be filtered out.
  addJob({ notif: 'n_dead_pid', id: 'sh_dead_pid', sid: 'ses_1', title: 'Dead shell', status: 'running', recovery: { kind: 'shell', sessionID: 'ses_1', shellID: 'sh_dead_pid', command: 'sleep 999' }, created: nowMs - 2 * h })
  addPart('ses_1', 'm1', 1, { shellID: 'sh_dead_pid', status: 'running', pid: 1002 })

  // 3. Running job whose completion synthetic message was already delivered -> MUST be filtered out.
  addJob({ notif: 'n_delivered', id: 'sh_delivered', sid: 'ses_1', title: 'Already delivered', status: 'running', recovery: { kind: 'shell', sessionID: 'ses_1', shellID: 'sh_delivered', command: 'npm test' }, created: nowMs - 1 * h })
  db.prepare('insert into session_message (id, session_id, type, seq, time_created, time_updated, data) values (?,?,?,?,?,?,?)')
    .run('n_delivered', 'ses_1', 'synthetic', 2, nowMs - 1000, nowMs - 1000, '{}')

  // 4. Running job whose type='shell' message already settled -> MUST be filtered out.
  addJob({ notif: 'n_settled_sh', id: 'sh_settled_sh', sid: 'ses_1', title: 'Settled shell', status: 'running', recovery: { kind: 'shell', sessionID: 'ses_1', shellID: 'sh_settled_sh', command: 'make check' }, created: nowMs - 1 * h })
  db.prepare('insert into session_message (id, session_id, type, seq, time_created, time_updated, data) values (?,?,?,?,?,?,?)')
    .run('m_sh_done', 'ses_1', 'shell', 3, nowMs - 1 * h, nowMs - 500, JSON.stringify({ shellID: 'sh_settled_sh', status: 'completed', exit: 0 }))

  // 5. Running job where opencode-pty reports 'exited' (even though PID was reused) -> MUST be filtered out.
  addJob({ notif: 'n_pty_exited', id: 'sh_pty_exited', sid: 'ses_1', title: 'Pty exited', status: 'running', recovery: { kind: 'shell', sessionID: 'ses_1', shellID: 'sh_pty_exited', command: 'cargo test' }, created: nowMs - 1 * h })
  addPart('ses_1', 'm1', 2, { shellID: 'sh_pty_exited', status: 'running', pid: 1003 })

  // 6. 16-hour job predating server restart (startedAt = nowMs - 10h) that survived handoff in opencode-pty -> MUST survive!
  addJob({ notif: 'n_handoff', id: 'sh_handoff', sid: 'ses_1', title: 'Handoff server', status: 'running', recovery: { kind: 'shell', sessionID: 'ses_1', shellID: 'sh_handoff', command: 'npm run dev' }, created: nowMs - 16 * h })

  // 7. 16-hour pre-restart zombie (predates startedAt = nowMs - 10h, absent from pty, reused PID 1004) -> MUST be filtered out!
  addJob({ notif: 'n_pre_restart', id: 'sh_pre_restart', sid: 'ses_1', title: 'Pre-restart zombie', status: 'running', recovery: { kind: 'shell', sessionID: 'ses_1', shellID: 'sh_pre_restart', command: 'pytest' }, created: nowMs - 16 * h })
  addPart('ses_1', 'm1', 3, { shellID: 'sh_pre_restart', status: 'running', pid: 1004 })

  // 8. EPERM / throwing pid probe -> fail-safe preserved when within current process lifetime.
  addJob({ notif: 'n_eperm', id: 'sh_eperm', sid: 'ses_1', title: 'Sandboxed job', status: 'running', recovery: { kind: 'shell', sessionID: 'ses_1', shellID: 'sh_eperm', command: 'worker', pid: 1005 }, created: nowMs - 30 * 60 * 1000 })

  // 9. Recent ended job stays intact in background_ended.
  addJob({ notif: 'n_done', id: 'sh_done', sid: 'ses_1', title: 'Lint', status: 'completed', recovery: { kind: 'shell', sessionID: 'ses_1', shellID: 'sh_done', command: 'npm run lint' }, created: nowMs - 2 * h, updated: nowMs - 1 * h })

  const out = await loadBackgroundShells(q, ['ses_1'], async () => true, nowMs, {
    hasPartTable: async () => true,
    checkMessages: true,
    isPidAlive: (pid) => {
      if (pid === 1002) return false
      if (pid === 1005) throw new Error('unexpected probe failure')
      return true
    },
    probePtyPipes: async () => ({
      available: true,
      complete: true,
      liveDaemons: 1,
      pipes: new Map([
        ['sh_pty_exited', { running: false, status: 'exited', pid: 1003, daemonPid: 500 }],
        ['sh_handoff', { running: true, status: 'running', pid: 1006, daemonPid: 500 }],
      ]),
    }),
    sessionProcess: () => ({ alive: true, startedAt: nowMs - 10 * h }),
  })

  const entry = out.get('ses_1')
  assert.deepEqual(entry.running.map((t) => t.id), ['sh_handoff', 'sh_long_ok', 'sh_eperm'])
  assert.deepEqual(entry.ended.map((t) => t.id), ['sh_done'])

  // Pre-2.4 inline session_message (no session_part table) still resolves PIDs and filters dead ones.
  const pre24 = new DatabaseSync(':memory:')
  pre24.exec(`
    create table session_message (
      id text primary key, session_id text not null, type text not null, seq integer not null,
      time_created integer not null, time_updated integer not null, data text not null
    );
    create table job (
      notification_id text primary key, id text not null, session_id text not null,
      kind text not null, title text, status text not null, recovery text not null,
      time_created integer not null, time_updated integer not null
    );
  `)
  pre24.prepare('insert into session_message (id, session_id, type, seq, time_created, time_updated, data) values (?,?,?,?,?,?,?)')
    .run('m_inline', 'ses_pre24', 'assistant', 1, nowMs - 3600_000, nowMs - 3600_000, JSON.stringify({
      content: [
        { type: 'tool', name: 'shell', state: { status: 'completed', metadata: { shellID: 'sh_inline_dead', status: 'running', pid: 2001 } } },
        { type: 'tool', name: 'shell', state: { status: 'completed', metadata: { shellID: 'sh_inline_live', status: 'running', pid: 2002 } } },
      ],
    }))
  const addPre = (id, created) => pre24.prepare(
    'insert into job (notification_id, id, session_id, kind, title, status, recovery, time_created, time_updated) values (?,?,?,?,?,?,?,?,?)',
  ).run(`n_${id}`, id, 'ses_pre24', 'shell', id, 'running', JSON.stringify({ kind: 'shell', sessionID: 'ses_pre24', shellID: id, command: 'cmd' }), created, created)
  addPre('sh_inline_dead', nowMs - 3600_000)
  addPre('sh_inline_live', nowMs - 3600_000)
  const preRes = await loadBackgroundShells(
    async (sql, ...p) => pre24.prepare(sql).all(...p),
    ['ses_pre24'],
    async () => true,
    nowMs,
    {
      hasPartTable: async () => false,
      checkMessages: true,
      isPidAlive: (pid) => pid === 2002,
      sessionProcess: () => ({ alive: true, startedAt: nowMs - 2 * h }),
    },
  )
  assert.deepEqual(preRes.get('ses_pre24').running.map((t) => t.id), ['sh_inline_live'])

  // Minimal legacy `job` schema missing optional columns (recovery, notification_id, title, time_updated) does not throw.
  const minDb = new DatabaseSync(':memory:')
  minDb.exec('create table job (id text primary key, session_id text not null, kind text not null, status text not null, time_created integer not null);')
  minDb.prepare('insert into job (id, session_id, kind, status, time_created) values (?,?,?,?,?)')
    .run('sh_min_1', 'ses_min', 'shell', 'running', nowMs - 10_000)
  const minRes = await loadBackgroundShells(
    async (sql, ...p) => minDb.prepare(sql).all(...p),
    ['ses_min'],
    async () => true,
    nowMs,
    { sessionProcess: () => ({ alive: true, startedAt: nowMs - 60_000 }) },
  )
  assert.deepEqual(minRes.get('ses_min').running.map((t) => t.id), ['sh_min_1'])
})
