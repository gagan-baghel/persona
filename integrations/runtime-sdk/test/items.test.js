import { test } from 'node:test'
import assert from 'node:assert/strict'
import { clipInput, clipTo, light, MAX_INPUT, page, PAGE_OUTPUT, PAGE_REPLY, PAGE_TEXT, summaryOf } from '../index.js'

const jsonBytes = (v) => Buffer.byteLength(JSON.stringify(v), 'utf8')

function legacyMapStrings(value, f) {
  if (typeof value === 'string') return f(value)
  if (Array.isArray(value)) return value.map((v) => legacyMapStrings(v, f))
  if (value !== null && typeof value === 'object') {
    return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, legacyMapStrings(v, f)]))
  }
  return value
}

function legacyClipIfShorter(s, n) {
  const size = Buffer.byteLength(s, 'utf8')
  if (size <= n) return s
  const clipped = clipTo(s, n)
  return size > n + 48 || jsonBytes(clipped) < jsonBytes(s) ? clipped : s
}

function legacyClipInput(input) {
  const originalSize = jsonBytes(input)
  if (originalSize <= MAX_INPUT) return input
  const out = legacyMapStrings(input, (s) => clipTo(s, MAX_INPUT / 2))
  const size = jsonBytes(out)
  if (size <= MAX_INPUT) return out
  let long = 0
  let kept = 0
  const rest = jsonBytes(legacyMapStrings(input, (s) => {
    const bytes = Buffer.byteLength(s, 'utf8')
    if (bytes <= 256) return s
    long++
    kept += Math.min(bytes, MAX_INPUT / 2)
    return ''
  }))
  if (long === 0) return out
  let share = Math.trunc((MAX_INPUT - rest) * kept / (size - rest) / long)
  share = Math.min(Math.max(share - 48, 256), MAX_INPUT / 2)
  return legacyMapStrings(input, (s) => legacyClipIfShorter(s, share))
}

test('clipInput leaves fitting first- and second-pass results byte-identical to the legacy implementation', () => {
  const medium = 'Some notes on the plan. '.repeat(125)
  const inputs = [
    { file_path: 'a.go', edits: [{ old_string: 'a', new_string: 'x'.repeat(1_000_000) }] },
    { page_id: 'p1', children: Array.from({ length: 40 }, () => ({ type: 'paragraph', text: medium })) },
  ]
  for (const input of inputs) {
    const legacy = legacyClipInput(input)
    assert.ok(jsonBytes(legacy) <= MAX_INPUT)
    const out = clipInput(input)
    assert.equal(JSON.stringify(out), JSON.stringify(legacy))
    assert.equal(out.zz_persona_clipped, undefined)
  }
})

test('clipInput clips a million-byte multi-edit string without changing the edits or source', () => {
  const input = { file_path: 'a.go', edits: [
    { old_string: 'a', new_string: 'x'.repeat(1_000_000) },
    { old_string: 'b', new_string: 'c', replace_all: true },
  ] }
  const original = structuredClone(input)
  const out = clipInput(input)
  assert.ok(jsonBytes(out) < MAX_INPUT)
  assert.equal(out.file_path, 'a.go')
  assert.equal(out.edits.length, 2)
  assert.equal(out.edits[0].old_string, 'a')
  assert.equal(out.edits[0].new_string, clipTo(input.edits[0].new_string, MAX_INPUT / 2))
  assert.deepEqual(out.edits[1], input.edits[1])
  assert.deepEqual(input, original)
})

test('clipInput visits nested objects and arrays, preserving keys and non-string values', () => {
  const big = 'x'.repeat(50_000)
  const input = { blocks: [{ nested: [[big, null, true, 42]], empty: [], object: {} }],
    ...JSON.parse('{"__proto__":{"content":"small"}}') }
  const out = clipInput(input)
  assert.deepEqual(out, { ...input, blocks: [{ ...input.blocks[0], nested: [[clipTo(big, MAX_INPUT / 2), null, true, 42]] }] })
  assert.ok(Object.hasOwn(out, '__proto__'))
  assert.equal(Object.getPrototypeOf(out), Object.prototype)
  assert.equal(input.blocks[0].nested[0][0], big)
})

test('clipInput shares the budget across medium strings, accounting for JSON escapes', () => {
  for (const [text, count] of [['Some notes on the plan. '.repeat(125), 40], ['\\"\n\t\u0000'.repeat(600), 20]]) {
    const input = { page_id: 'p1', children: Array.from({ length: count }, () => ({ type: 'paragraph', text })) }
    const out = clipInput(input)
    assert.ok(jsonBytes(input) > 100_000)
    assert.ok(jsonBytes(out) <= MAX_INPUT, `clipped to ${jsonBytes(out)} bytes`)
    assert.equal(out.page_id, input.page_id)
    assert.equal(out.children.length, count)
    const first = out.children[0].text
    assert.notEqual(first, text)
    assert.ok(first.startsWith(text.slice(0, 100)))
    assert.ok(Buffer.byteLength(first) >= 256)
    assert.ok(first.endsWith(` ${Buffer.byteLength(text)} 字节）`))
    for (const block of out.children) assert.deepEqual(block, { type: 'paragraph', text: first })
    assert.ok(input.children.every((block) => block.text === text))
  }
})

test('clipInput keeps short inputs and top-level non-objects unchanged, and bounds many short values', () => {
  for (const input of [null, undefined, true, 42, 'x'.repeat(50_000), ['x'.repeat(50_000)], { text: 'small' }]) {
    assert.equal(clipInput(input), input)
  }
  const input = { values: Array.from({ length: 4_000 }, () => ['short', 42, true, null]) }
  const original = structuredClone(input)
  assert.ok(jsonBytes(input) > MAX_INPUT)
  const out = clipInput(input)
  assert.ok(jsonBytes(out) <= MAX_INPUT)
  assert.ok(out.values.length > 0 && out.values.length < input.values.length)
  assert.deepEqual(out.values, input.values.slice(0, out.values.length))
  assert.match(out.zz_persona_clipped.note, /^Omitted \d+ array items and 0 object fields\./)
  assert.deepEqual(input, original)
})

test('clipInput only replaces a near-share string when its JSON is strictly shorter', () => {
  // With a three-digit original size the note costs 37 JSON bytes (excluding its enclosing quotes).
  for (const [extra, cut] of [[30, false], [36, false], [37, false], [38, true], [48, true], [49, true]]) {
    const text = 'x'.repeat(256 + extra)
    const input = { items: Array.from({ length: 200 }, () => ({ text })) }
    const out = clipInput(input)
    const candidate = clipTo(text, 256)
    if (extra === 37) assert.equal(jsonBytes(candidate), jsonBytes(text))
    assert.ok(jsonBytes(out) <= jsonBytes(input))
    assert.ok(jsonBytes(out) <= MAX_INPUT)
    assert.ok(out.items.length > 0 && out.items.length < 200)
    assert.equal(typeof out.zz_persona_clipped.note, 'string')
    for (const item of out.items) assert.equal(item.text, cut ? candidate : text)
  }
  for (const tail of ['\\'.repeat(30), '"'.repeat(30), '\u0000'.repeat(30), '<>&'.repeat(10), '\u2028\u2029'.repeat(5)]) {
    const text = 'x'.repeat(256) + tail
    const candidate = clipTo(text, 256)
    const input = { items: Array.from({ length: 200 }, () => ({ text })) }
    const out = clipInput(input)
    const shouldCut = jsonBytes(candidate) < jsonBytes(text)
    assert.equal(shouldCut, ['\\', '"', '\u0000'].includes(tail[0]), 'use JSON.stringify escaping, not Go HTML escaping')
    assert.ok(jsonBytes(out) <= MAX_INPUT)
    assert.ok(out.items.length > 0 && out.items.length < 200)
    assert.equal(typeof out.zz_persona_clipped.note, 'string')
    for (const item of out.items) assert.equal(item.text, shouldCut ? candidate : text)
  }
})

test('clipTo and nested clipInput cut UTF-8 characters and surrogate pairs only at boundaries', () => {
  for (const char of ['é', '界', '🙂']) {
    const width = Buffer.byteLength(char)
    for (let offset = 0; offset < width; offset++) {
      const text = 'a'.repeat(offset) + char.repeat(20_000)
      const prefix = 'a'.repeat(offset) + char.repeat(Math.floor((MAX_INPUT / 2 - offset) / width))
      const expected = prefix + `\n…（已截断，共 ${Buffer.byteLength(text)} 字节）`
      assert.equal(clipTo(text, MAX_INPUT / 2), expected)
      const out = clipInput({ nested: { text } })
      assert.equal(out.nested.text, expected)
      assert.ok(!out.nested.text.includes('\ufffd'))
      assert.ok(out.nested.text.isWellFormed())
      const medium = 'a'.repeat(offset) + char.repeat(1_000)
      const shared = clipInput({ rows: Array.from({ length: 40 }, () => [medium]) })
      assert.ok(jsonBytes(shared) <= MAX_INPUT)
      for (const [value] of shared.rows) {
        assert.notEqual(value, medium)
        assert.ok(value.endsWith(` ${Buffer.byteLength(medium)} 字节）`))
        assert.ok(!value.includes('\ufffd'))
        assert.ok(value.isWellFormed())
      }
    }
  }
})

test('summaryOf says what a call does, not just which tool', () => {
  assert.equal(summaryOf('bash', { command: 'rm -rf build', description: 'clean' }), 'rm -rf build', 'what runs comes first')
  assert.equal(summaryOf('Agent', { description: 'Find the flaky test', prompt: 'long…' }), 'Find the flaky test')
  assert.equal(summaryOf('mcp__lark__send', { chat_id: 'oc_1', message: 'hello there' }), 'hello there')
  assert.equal(summaryOf('mcp__x__create', { repo: 'a/b', count: 3 }), 'repo: a/b', 'any other text, with its name')
  assert.equal(summaryOf('mcp__x__create', clipInput({ repo: 'a/b', values: Array.from({ length: 4000 }, () => ['short', 42, true, null]) })), 'repo: a/b',
    'a real fallback argument stays ahead of the appended structural clip marker')
  const clippedWithoutText = clipInput({ values: Array.from({ length: 4000 }, () => ['short', 42, true, null]) })
  assert.equal(summaryOf('mcp__x__create', clippedWithoutText), 'mcp__x__create',
    'an object marker cannot become the call summary when the input has no other top-level string')
  assert.deepEqual(Object.keys(clippedWithoutText.zz_persona_clipped), ['note'])
  assert.equal(summaryOf('mcp__x__ping', { count: 3 }), 'mcp__x__ping', 'no text at all: the tool name')
  assert.equal(summaryOf('mcp__x__ping', { path: '  ', count: 3 }), 'mcp__x__ping', 'blank strings say nothing')
  assert.equal(summaryOf('t', null), 't')
  assert.equal(summaryOf('t', ['a']), 't')
  assert.equal([...summaryOf('t', { text: 'x'.repeat(300) })].length, 201, 'one line, cut')
  assert.equal(summaryOf('x', { api_key: 'sk-live-123', repo: 'a' }), 'repo: a', 'a credential is skipped')
  for (const k of ['token', 'api_key', 'apiKey', 'APIKey', 'x-api-key', 'authorization', 'Authorization', 'password', 'client_secret', 'cookie', 'credentials',
    'session_id', 'sessionId', 'private_key', 'headers', 'bearer', 'Bearer', 'totp', 'pin', 'dsn', 'database_dsn', 'connection_string', 'connStr', 'webhook_url', 'slackWebhook', 'pwd', 'pass', 'jwt', 'access_key', 'accessKeyId', 'key', 'signature', 'auth',
    'x-auth', 'auth_code', 'otp', 'SSHKey', 'GPGKey', 'AWSKey', 'DBPass', 'HTTPAuth', 'MFAPin', 'PGPKeys']) {
    assert.equal(summaryOf('mcp__x__call', { [k]: 'secret-value' }), 'mcp__x__call', `${k} alone: the tool name`)
  }
  assert.equal(summaryOf('x', { password: 'hunter2', user: 'bob' }), 'user: bob')
  for (const k of ['author', 'authorName', 'oauth_scope', 'session_name', 'keyword', 'passage', 'monkey', 'OAuthScope', 'URLPath', 'HTTPMethod', 'IDList']) {
    assert.equal(summaryOf('x', { [k]: 'v' }), `${k}: v`, `${k} is no credential: shown`)
  }
})

test('light is idempotent and page preserves full_size on already-lightened items', () => {
  const cases = [
    { id: '1#0', seq: 1, role: 'user', kind: 'tool_result', text: 'a'.repeat(PAGE_OUTPUT + 5_000) },
    { id: '2#0', seq: 2, role: 'user', kind: 'tool_result', text: 'line\n'.repeat(1_200) },
    { id: '3#0', seq: 3, role: 'user', kind: 'tool_result', text: '界'.repeat(2_000) },
    { id: '4#0', seq: 4, role: 'assistant', kind: 'text', text: 'b'.repeat(PAGE_REPLY + 10_000) },
    { id: '5#0', seq: 5, role: 'assistant', kind: 'text', text: '中'.repeat(18_000) },
    { id: '6#0', seq: 6, role: 'user', kind: 'tool_result', text: 'c'.repeat(PAGE_OUTPUT + 1) },
    { id: '7#0', seq: 7, role: 'assistant', kind: 'text', text: 'd'.repeat(PAGE_REPLY + 1) },
    { id: '8#0', seq: 8, role: 'user', kind: 'tool_result', text: '🙂'.repeat(1_500) },
    { id: '9#0', seq: 9, role: 'assistant', kind: 'text', text: '🙂'.repeat(13_000) },
    { id: '14#0', seq: 14, role: 'user', kind: 'text', text: 'u'.repeat(PAGE_TEXT + 1) },
    { id: '15#0', seq: 15, role: 'assistant', kind: 'thinking', text: 't'.repeat(PAGE_TEXT + 1) },
  ]
  for (const raw of cases) {
    const expectedSize = Buffer.byteLength(raw.text, 'utf8')
    const once = light(raw)
    assert.equal(once.full_size, expectedSize)
    assert.ok(once.text.isWellFormed())
    const twice = light(once)
    assert.strictEqual(twice, once, `second light() must return clipped ${raw.kind} unchanged`)
    assert.equal(twice.full_size, expectedSize)
    assert.equal(twice.text, once.text)
    const paged = page([once], {}, { history: 'h', toSeq: raw.seq })
    assert.equal(paged.items[0].full_size, expectedSize)
    assert.equal(paged.items[0].text, once.text)
  }

  // Ordinary assistant replies above PAGE_TEXT (24 KB) but within PAGE_REPLY (48 KB) stay whole without truncation.
  const mediumReply = { id: 'fit#0', seq: 20, role: 'assistant', kind: 'text', text: 'r'.repeat(PAGE_TEXT + 10_000) }
  assert.strictEqual(light(mediumReply), mediumReply)

  // (1) Unclipped oversized text carrying a valid matching suffix (limit + 1 bytes + suffix) must still be clipped.
  const validSuffix = '\n…（已截断，点开看全文，共 99999 字节）'
  const oversizedWithSuffix = { id: '10#0', seq: 10, role: 'user', kind: 'tool_result', text: 'x'.repeat(PAGE_OUTPUT + 1) + validSuffix, full_size: 99_999 }
  const clippedOversized = light(oversizedWithSuffix)
  assert.notEqual(clippedOversized, oversizedWithSuffix)
  assert.equal(clippedOversized.full_size, Buffer.byteLength(oversizedWithSuffix.text, 'utf8'))

  // (2) Invalid full_size values with a matching suffix must still be clipped.
  for (const badFullSize of [NaN, Infinity, PAGE_OUTPUT, 5000.5, Number.MAX_SAFE_INTEGER + 1, '9000']) {
    const suffix = `\n…（已截断，点开看全文，共 ${String(badFullSize)} 字节）`
    const item = { id: '11#0', seq: 11, role: 'user', kind: 'tool_result', text: 'x'.repeat(PAGE_OUTPUT) + suffix, full_size: badFullSize }
    const out = light(item)
    assert.notEqual(out, item, `invalid full_size ${String(badFullSize)} must not bypass light()`)
    assert.equal(out.full_size, Buffer.byteLength(item.text, 'utf8'))
  }

  // (3) Cross-kind suffix mismatch (kind: 'text' carrying tool_result suffix) must still be clipped.
  const crossKindSuffix = '\n…（已截断，点开看全文，共 50000 字节）'
  const crossKind = { id: '12#0', seq: 12, role: 'assistant', kind: 'text', text: 'y'.repeat(PAGE_REPLY) + crossKindSuffix, full_size: 50_000 }
  const clippedCrossKind = light(crossKind)
  assert.notEqual(clippedCrossKind, crossKind)
  assert.equal(clippedCrossKind.full_size, Buffer.byteLength(crossKind.text, 'utf8'))

  // Unclipped oversized text that happens to carry a full_size field without a matching suffix must still be clipped.
  const spoofed = { id: '13#0', seq: 13, role: 'user', kind: 'tool_result', text: 'x'.repeat(PAGE_OUTPUT + 2_000), full_size: 99_999 }
  const clipped = light(spoofed)
  assert.notEqual(clipped, spoofed)
  assert.equal(clipped.full_size, PAGE_OUTPUT + 2_000)
  assert.ok(clipped.text.endsWith(`共 ${PAGE_OUTPUT + 2_000} 字节）`))
})

test('page(turns) skips automated patrol, supervise, and non-user scheduled-task prompts while preserving user provenance', () => {
  const mk = (seq, role, text, extra = {}) => ({ id: `${seq}#0`, seq, role, kind: 'text', text, ...extra })
  const patrolCtx = '<persona-context>\n{"kind":"patrol","conversation_id":"conv-1"}\n</persona-context>\nCheck metrics'
  const msgSourcePatrol = '<persona-context>\nsnapshot\n</persona-context>\n<persona-context kind="message-source" title="">\n{"kind":"patrol"}\n</persona-context>\n⏰ Guardrail check（定时任务）'
  const superviseCtx = '<persona-context>\n{"kind":"supervise"}\n</persona-context>\nReview worker'
  const superviseCanonical = '<persona-context kind="message-source" title="">\n{"kind":"supervision"}\n</persona-context>\n📋 督办：你派出去的任务有 1 个要你处理\n（这是 Persona 的督办消息）'
  const autoScheduled = '<scheduled-task>Run automated sweep</scheduled-task>'
  const userScheduled = '<scheduled-task user_initiated="true">Run user-initiated check</scheduled-task>'

  const all = [
    mk(1, 'user', 'Question 1'),
    mk(2, 'assistant', 'Answer 1'),
    mk(3, 'user', 'Question 2'),
    mk(4, 'assistant', 'Answer 2'),
    mk(5, 'user', patrolCtx),
    mk(6, 'assistant', 'Patrol ok'),
    mk(7, 'user', msgSourcePatrol),
    mk(8, 'assistant', 'Patrol 2 ok'),
    mk(9, 'user', superviseCtx),
    mk(10, 'assistant', 'Supervise ok'),
    mk(11, 'user', superviseCanonical),
    mk(12, 'assistant', 'Supervise 2 ok'),
    mk(13, 'user', autoScheduled),
    mk(14, 'assistant', 'Scheduled ok'),
    mk(15, 'user', 'Queued follow-up', { queued: true }),
    mk(16, 'user', 'Background wake', { wake: true }),
    mk(17, 'user', 'Injected notice', { injected: { kind: 'system', state: 'supervise' } }),
    mk(18, 'assistant', 'Done'),
  ]

  // Turns=2 must skip all trailing automated rounds and retain both real user turns (seq 1 and seq 3).
  const p2 = page(all, { turns: 2 }, { history: 'h', toSeq: 18 })
  assert.equal(p2.has_more, false)
  assert.equal(p2.items[0].seq, 1)
  assert.equal(p2.items.at(-1).seq, 18)

  // Turns=1 starts at Question 2 (seq 3) and marks has_more=true.
  const p1 = page(all, { turns: 1 }, { history: 'h', toSeq: 18 })
  assert.equal(p1.has_more, true)
  assert.equal(p1.items[0].seq, 3)

  // A user_initiated <scheduled-task> counts as a user turn.
  const withUserScheduled = [
    mk(1, 'user', 'Earlier question'),
    mk(2, 'assistant', 'Earlier answer'),
    mk(3, 'user', userScheduled),
    mk(4, 'assistant', 'Manual run answer'),
    mk(5, 'user', patrolCtx),
    mk(6, 'assistant', 'Patrol reply'),
  ]
  const pUserSched = page(withUserScheduled, { turns: 1 }, { history: 'h', toSeq: 6 })
  assert.equal(pUserSched.has_more, true)
  assert.equal(pUserSched.items[0].seq, 3)

  // Explicit client_msg_id, from, or user-author sentinel protects quoted injected prompts.
  for (const protectedUser of [
    mk(3, 'user', superviseCanonical, { client_msg_id: 'msg-1' }),
    mk(3, 'user', patrolCtx, { from: 'peer-session' }),
    mk(3, 'user', '<persona-context kind="message-source" title="">\n{"author":"user"}\n</persona-context>\n' + superviseCanonical),
  ]) {
    const items = [mk(1, 'user', 'Old'), mk(2, 'assistant', 'Old reply'), protectedUser, mk(4, 'assistant', 'Reply')]
    const paged = page(items, { turns: 1 }, { history: 'h', toSeq: 4 })
    assert.equal(paged.items[0].seq, 3)
    assert.equal(paged.has_more, true)
  }
})

test('page(turns) falls back to keeping the last 1 turn when every turn is system-injected', () => {
  const mk = (seq, role, text) => ({ id: `${seq}#0`, seq, role, kind: 'text', text })
  const patrol = (n) => `<persona-context>\n{"kind":"patrol","round":${n}}\n</persona-context>\nCheck ${n}`
  const all = [
    mk(1, 'user', patrol(1)),
    mk(2, 'assistant', 'ok 1'),
    mk(3, 'user', patrol(2)),
    mk(4, 'assistant', 'ok 2'),
    mk(5, 'user', patrol(3)),
    mk(6, 'assistant', 'ok 3'),
  ]

  const latest = page(all, { turns: 2 }, { history: 'h', toSeq: 6 })
  assert.equal(latest.has_more, true)
  assert.deepEqual(latest.items.map((i) => i.seq), [5, 6])

  const older = page(all, { turns: 2, before_seq: 5 }, { history: 'h', toSeq: 6 })
  assert.equal(older.has_more, true)
  assert.deepEqual(older.items.map((i) => i.seq), [3, 4])

  const oldest = page(all, { turns: 2, before_seq: 3 }, { history: 'h', toSeq: 6 })
  assert.equal(oldest.has_more, false)
  assert.deepEqual(oldest.items.map((i) => i.seq), [1, 2])
})

test('page(turns) skips context-resource-wrapped and nested-context automated supervision, wake, and inbox turns', () => {
  const mk = (seq, role, text, extra = {}) => ({ id: `${seq}#0`, seq, role, kind: 'text', text, ...extra })
  const superviseBody = '📋 督办：你派出去的任务有 1 个要你处理\n（这是 Persona 的督办消息，不是用户发的。）\n<persona-supervision level="triage" />'
  const wrappedSupervise = `Content of persona-context:///snapshot.txt:\n<persona-context>\nClock snapshot\n</persona-context>\n\n${superviseBody}`
  const nestedCtxSupervise = `<persona-context kind="context" title="Memory">\nNotes mentioning <persona-context>inner</persona-context> tags\n</persona-context>\n\n${superviseBody}`
  const orphanedLabelSupervise = `Content of persona-context:///snapshot.txt:\n${superviseBody}`
  const wrappedWakeCrlf = 'Content of persona-context:///snapshot.txt:\r\n<persona-context>\r\nSnapshot\r\n</persona-context>\r\n\r\n<persona-wake>{"title":"Build check"}</persona-wake>\r\nVerify build.'
  const wrappedInboxViewErr = 'Content of persona-context:///snapshot.txt:\n<persona-context>\nSnapshot\n</persona-context>\n<persona-view-errors>\nBad view\n</persona-view-errors>\n<persona-inbox>{"title":"Digest"}</persona-inbox>\nNew inbox event'
  const wrappedLimitContinueCrlf = 'Content of persona-context:///snapshot.txt:\r\n<persona-context>\r\nSnapshot\r\n</persona-context>\r\n<persona-limit-continue />\r\nResume work.'
  const wrappedSourceSupervision = 'Content of persona-context:///snapshot.txt:\n<persona-context>\nSnapshot\n</persona-context>\n<persona-context kind="message-source" title="">\n{"kind":"supervision"}\n</persona-context>\nReview pending work'

  const all = [
    mk(1, 'user', 'Question 1'),
    mk(2, 'assistant', 'Answer 1'),
    mk(3, 'user', 'Content of persona-context:///snapshot.txt:\n<persona-context>\nSnapshot\n</persona-context>\n\nQuestion 2'),
    mk(4, 'assistant', 'Answer 2'),
    mk(5, 'user', wrappedSupervise),
    mk(6, 'assistant', 'Silent supervision 1'),
    mk(7, 'user', nestedCtxSupervise),
    mk(8, 'assistant', 'Silent supervision 2'),
    mk(9, 'user', orphanedLabelSupervise),
    mk(10, 'assistant', 'Silent supervision 3'),
    mk(11, 'user', wrappedWakeCrlf),
    mk(12, 'assistant', 'Wake reply'),
    mk(13, 'user', wrappedInboxViewErr),
    mk(14, 'assistant', 'Inbox reply'),
    mk(15, 'user', wrappedLimitContinueCrlf),
    mk(16, 'assistant', 'Continue reply'),
    mk(17, 'user', wrappedSourceSupervision),
    mk(18, 'assistant', 'Source supervision reply'),
  ]

  const p2 = page(all, { turns: 2 }, { history: 'h', toSeq: 18 })
  assert.equal(p2.has_more, false)
  assert.equal(p2.items[0].seq, 1)
  assert.equal(p2.items.at(-1).seq, 18)

  const p1 = page(all, { turns: 1 }, { history: 'h', toSeq: 18 })
  assert.equal(p1.has_more, true)
  assert.equal(p1.items[0].seq, 3)

  // Real user messages, non-persona URI schemes, user prose before labels, and protected provenance still count as visible turns.
  for (const visibleUser of [
    mk(3, 'user', 'Content of persona-context:///snapshot.txt:\nPlease reply OK.'),
    mk(3, 'user', `Example: Content of persona-context:///snapshot.txt:\n<persona-context>snap</persona-context>\n${superviseBody}`),
    mk(3, 'user', `Content of file:///snapshot.txt:\n<persona-context>snap</persona-context>\n${superviseBody}`),
    mk(3, 'user', `Content of persona-context:///snapshot.txt:\n<persona-context>snap</persona-context>\n<persona-context kind="message-source" title="">\n{"author":"user"}\n</persona-context>\n${superviseBody}`),
    mk(3, 'user', wrappedSupervise, { client_msg_id: 'user-msg-1' }),
  ]) {
    const paged = page([mk(1, 'user', 'Earlier'), mk(2, 'assistant', 'Earlier reply'), visibleUser, mk(4, 'assistant', 'Reply')], { turns: 1 }, { history: 'h', toSeq: 4 })
    assert.equal(paged.items[0].seq, 3)
    assert.equal(paged.has_more, true)
  }
})

test('an empty older page reports the generation without changing incremental paging', (t) => {
  const all = Array.from({ length: 502 }, (_, i) => ({ id: String(i + 1), seq: i + 1, kind: 'text', text: 'x'.repeat(17340) }))
  const source = { history: 'current-generation', toSeq: 502 }
  const after = page(all, { after_seq: 1, limit: 1 }, source)
  assert.equal(after.items.length, 500)
  assert.equal(after.to_seq, 501)
  assert.equal(after.more_after, true)
  assert.equal(page(all, { after_seq: after.to_seq }, source).items[0].seq, 502)
  const probe = page(all, { before_seq: 1, limit: 1 }, source)
  assert.deepEqual(probe, { items: [], has_more: false, history: after.history, to_seq: 0 })
  t.diagnostic('incremental page: ' + jsonBytes(after) + ' bytes, empty older page: ' + jsonBytes(probe) + ' bytes')
  assert.ok(jsonBytes(probe) <= 4096)
})

test('page(turns > 0) caps returned items at maxItems, preserves same-seq groups, and handles automated sessions', () => {
  // 1. Default 2000-item ceiling when a single early human prompt sits far behind 3000 automated items.
  const huge = [{ id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'Initial prompt' }]
  for (let seq = 2; seq <= 3005; seq++) {
    huge.push({ id: `${seq}#0`, seq, role: 'assistant', kind: 'text', text: `step ${seq}` })
  }
  const cappedDefault = page(huge, { turns: 1 }, { history: 'h', toSeq: 3005 })
  assert.equal(cappedDefault.items.length, 2000)
  assert.equal(cappedDefault.items[0].seq, 1006)
  assert.equal(cappedDefault.items.at(-1).seq, 3005)
  assert.equal(cappedDefault.has_more, true)

  // 2. Explicit params.limit caps turns > 0 paging and clamps values above 2000.
  const capped50 = page(huge, { turns: 2, limit: 50 }, { history: 'h', toSeq: 3005 })
  assert.equal(capped50.items.length, 50)
  assert.equal(capped50.items[0].seq, 2956)
  assert.equal(capped50.has_more, true)

  const clamped = page(huge, { turns: 2, limit: 99999 }, { history: 'h', toSeq: 3005 })
  assert.equal(clamped.items.length, 2000)
  assert.equal(clamped.has_more, true)

  // 3. Same-seq group at the cap boundary is kept intact (never split mid-seq).
  const grouped = []
  for (let seq = 1; seq <= 20; seq++) {
    grouped.push({ id: `${seq}#0`, seq, role: 'assistant', kind: 'tool_use', text: `call ${seq}` })
    grouped.push({ id: `${seq}#1`, seq, role: 'user', kind: 'tool_result', text: `res ${seq}` })
    grouped.push({ id: `${seq}#2`, seq, role: 'assistant', kind: 'text', text: `out ${seq}` })
  }
  const groupPage = page(grouped, { turns: 1, limit: 5 }, { history: 'h', toSeq: 20 })
  assert.equal(groupPage.items[0].seq, 19)
  assert.equal(groupPage.items.length, 6)
  assert.equal(groupPage.has_more, true)

  // 4. Automated session with wake user turn within maxItems still starts at lastUser with accurate has_more.
  const autoItems = [
    { id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'early human' },
    ...Array.from({ length: 2100 }, (_, i) => ({ id: `${i + 2}#0`, seq: i + 2, role: 'assistant', kind: 'text', text: `work ${i}` })),
    { id: '2102#0', seq: 2102, role: 'user', kind: 'text', wake: true, text: 'wake tick' },
    { id: '2103#0', seq: 2103, role: 'assistant', kind: 'text', text: 'wake reply' },
  ]
  const autoPage = page(autoItems, { turns: 1 }, { history: 'h', toSeq: 2103 })
  assert.deepEqual(autoPage.items.map((it) => it.seq), [2102, 2103])
  assert.equal(autoPage.has_more, true)
})

test('light() avoids Buffer.from allocation on already-truncated and short items', (t) => {
  const already = [
    light({ id: '1#0', seq: 1, role: 'user', kind: 'tool_result', text: 'a'.repeat(PAGE_OUTPUT + 5000) }),
    light({ id: '2#0', seq: 2, role: 'user', kind: 'tool_result', text: '界'.repeat(2000) }),
    light({ id: '3#0', seq: 3, role: 'assistant', kind: 'text', text: 'b'.repeat(PAGE_REPLY + 5000) }),
    { id: '4#0', seq: 4, role: 'assistant', kind: 'text', text: 'short reply' },
  ]
  const bufFrom = t.mock.method(Buffer, 'from')
  for (const it of already) {
    assert.strictEqual(light(it), it)
  }
  const paged = page(already, { limit: 10 }, { history: 'h', toSeq: 4 })
  assert.equal(paged.items.length, 4)
  assert.equal(bufFrom.mock.calls.length, 0, 're-lightening already-lightened and short items must not allocate via Buffer.from')
})
