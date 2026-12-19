import assert from 'node:assert/strict'
import fs, { appendFileSync, chmodSync, mkdirSync, mkdtempSync, renameSync, rmSync, statSync, utimesSync, writeFileSync } from 'node:fs'
import fsPromises from 'node:fs/promises'
import { syncBuiltinESMExports } from 'node:module'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import {
  captureTranscriptCursor,
  clearExtOutputSizeCache,
  hasCachedTranscript,
  hydrateExternalSizesSync,
  protectActiveTranscript,
  readTranscript,
  readTranscriptAsync,
  readTranscriptDeltaAsync,
  readTranscriptDeltaSync,
  rememberObservedWake,
  stepsToItems,
  stepsToItemsAsync,
  transcriptStateEvidence,
} from '../lib/map.js'
import { createAgyRuntime } from '../lib/runtime.js'

const HERE = dirname(fileURLToPath(import.meta.url))
const FAKE_ACP = join(HERE, 'fake-acp-stream.mjs')

function installIoMeter(t, root) {
  const orig = {
    statSync: fs.statSync,
    statAsync: fsPromises.stat,
    openSync: fs.openSync,
    readSync: fs.readSync,
    closeSync: fs.closeSync,
    readFileSync: fs.readFileSync,
    openAsync: fsPromises.open,
    readFileAsync: fsPromises.readFile,
  }
  const stats = {
    outputStatsSync: 0,
    outputStatsAsync: 0,
    transcriptOpens: 0,
    transcriptBytesRead: 0,
    transcriptSyncReads: 0,
  }
  const trackedFds = new Set()
  let inReadFileSync = 0
  const isOutput = (p) => typeof p === 'string' && p.startsWith(root) && p.endsWith('/output.txt')
  const isTranscript = (p) => typeof p === 'string' && p.startsWith(root) && /transcript(?:_full)?\.jsonl$/.test(p)

  fs.statSync = function (p, ...rest) {
    if (isOutput(p)) stats.outputStatsSync++
    return orig.statSync.call(this, p, ...rest)
  }
  fsPromises.stat = async function (p, ...rest) {
    if (isOutput(p)) stats.outputStatsAsync++
    return orig.statAsync.call(this, p, ...rest)
  }
  fs.openSync = function (p, ...rest) {
    const fd = orig.openSync.call(this, p, ...rest)
    if (isTranscript(p) && inReadFileSync === 0) {
      trackedFds.add(fd)
      stats.transcriptOpens++
    }
    return fd
  }
  fs.readSync = function (fd, ...rest) {
    const n = orig.readSync.call(this, fd, ...rest)
    if (trackedFds.has(fd) && n > 0) {
      stats.transcriptBytesRead += n
      stats.transcriptSyncReads++
    }
    return n
  }
  fs.closeSync = function (fd) {
    trackedFds.delete(fd)
    return orig.closeSync.call(this, fd)
  }
  fs.readFileSync = function (p, ...rest) {
    const hit = isTranscript(p)
    if (hit) inReadFileSync++
    try {
      const data = orig.readFileSync.call(this, p, ...rest)
      if (hit) {
        stats.transcriptOpens++
        stats.transcriptSyncReads++
        stats.transcriptBytesRead += Buffer.isBuffer(data) ? data.length : Buffer.byteLength(String(data))
      }
      return data
    } finally {
      if (hit) inReadFileSync--
    }
  }
  fsPromises.open = async function (p, ...rest) {
    const fh = await orig.openAsync.call(this, p, ...rest)
    if (isTranscript(p)) {
      stats.transcriptOpens++
      const origRead = fh.read.bind(fh)
      fh.read = async (...args) => {
        const res = await origRead(...args)
        if (res?.bytesRead > 0) stats.transcriptBytesRead += res.bytesRead
        return res
      }
    }
    return fh
  }
  fsPromises.readFile = async function (p, ...rest) {
    const data = await orig.readFileAsync.call(this, p, ...rest)
    if (isTranscript(p)) {
      stats.transcriptOpens++
      stats.transcriptBytesRead += Buffer.isBuffer(data) ? data.length : Buffer.byteLength(String(data))
    }
    return data
  }
  syncBuiltinESMExports()
  t.after(() => {
    Object.assign(fs, {
      statSync: orig.statSync,
      openSync: orig.openSync,
      readSync: orig.readSync,
      closeSync: orig.closeSync,
      readFileSync: orig.readFileSync,
    })
    Object.assign(fsPromises, {
      stat: orig.statAsync,
      open: orig.openAsync,
      readFile: orig.readFileAsync,
    })
    syncBuiltinESMExports()
  })
  return {
    stats,
    reset() {
      stats.outputStatsSync = 0
      stats.outputStatsAsync = 0
      stats.transcriptOpens = 0
      stats.transcriptBytesRead = 0
      stats.transcriptSyncReads = 0
    },
  }
}

function makeSteps(count, padLen, prefix = 's') {
  const pad = 'p'.repeat(padLen)
  const steps = []
  let idx = 0
  while (idx < count) {
    const turn = Math.floor(idx / 6)
    const ts = `2026-12-01T${String(Math.floor(idx / 3600) % 24).padStart(2, '0')}:${String(Math.floor(idx / 60) % 60).padStart(2, '0')}:${String(idx % 60).padStart(2, '0')}Z`
    steps.push({
      step_index: idx++,
      type: 'USER_INPUT',
      source: 'USER_EXPLICIT',
      status: 'DONE',
      created_at: ts,
      content: `<USER_REQUEST>\n${prefix} Prompt ${turn}\n</USER_REQUEST>`,
    })
    if (idx >= count) break
    for (let k = 0; k < 2 && idx + 1 < count; k++) {
      steps.push({
        step_index: idx++,
        type: 'PLANNER_RESPONSE',
        status: 'DONE',
        created_at: ts,
        model: 'test-model',
        tool_calls: [{ name: 'run_command', args: { CommandLine: `cmd ${turn}-${k}` } }],
        usage: { input_tokens: 1000, output_tokens: 50 },
      })
      steps.push({
        step_index: idx++,
        type: 'GENERIC',
        status: 'DONE',
        created_at: ts,
        content: `Created At: ${ts}\nCompleted At: ${ts}\nOutput:\nout ${turn}-${k} ${pad}`,
        truncated_fields: ['content'],
      })
    }
    if (idx < count) {
      steps.push({
        step_index: idx++,
        type: 'PLANNER_RESPONSE',
        status: 'DONE',
        created_at: ts,
        model: 'test-model',
        content: `${prefix} Reply ${turn} ${pad}`,
        usage: { input_tokens: 1200, output_tokens: 80 },
      })
    }
  }
  return steps
}

function writeSummaryRows(agyDir, rows) {
  const db = new DatabaseSync(join(agyDir, 'conversation_summaries.db'))
  db.exec('CREATE TABLE IF NOT EXISTS conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
  const ins = db.prepare('INSERT OR REPLACE INTO conversation_summaries VALUES (?, ?, 0, 0, ?, ?, ?, ?)')
  for (const r of rows) {
    ins.run(r.id, r.status, r.stepCount, r.title, '[]', r.modified || '2026-12-01T00:00:00Z')
  }
  db.close()
}

function writeOutputFile(brainDir, stepIndex, content, agoMs = 0) {
  const dir = join(brainDir, '.system_generated', 'steps', String(stepIndex))
  mkdirSync(dir, { recursive: true })
  const file = join(dir, 'output.txt')
  writeFileSync(file, content)
  if (agoMs > 0) {
    const past = new Date(Date.now() - agoMs)
    utimesSync(file, past, past)
  }
  return file
}

test('10k-step summaryOnly does zero output.txt stats and /items?turns=15 stats only the returned window while preserving extSize and full lookup semantics', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-stat-storm-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const rawId = '10000000-0000-4000-8000-000000000001'
  const sid = `agy-${rawId}`
  const brainDir = join(agyDir, 'brain', rawId)
  const logs = join(brainDir, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })

  const steps = makeSteps(10002, 200, 'tenk')
  const lastGeneric = steps.findLast((s) => s.type === 'GENERIC')
  // Make the final GENERIC step RUNNING so we verify live growing output.txt is never stale-cached.
  const prevGeneric = steps.filter((s) => s.type === 'GENERIC').at(-2)
  const runningStepIdx = steps.length
  steps.push({
    step_index: runningStepIdx,
    type: 'PLANNER_RESPONSE',
    status: 'DONE',
    created_at: '2026-12-02T00:00:00Z',
    model: 'test-model',
    tool_calls: [{ name: 'run_command', args: { CommandLine: 'tail -f build.log' } }],
  })
  const activeOutIdx = runningStepIdx + 1
  steps.push({
    step_index: activeOutIdx,
    type: 'GENERIC',
    status: 'RUNNING',
    created_at: '2026-12-02T00:00:01Z',
    content: 'Created At: 2026-12-02T00:00:01Z\nCompleted At: 2026-12-02T00:00:01Z\nOutput:\npartial',
    truncated_fields: ['content'],
  })

  const file = join(logs, 'transcript_full.jsonl')
  writeFileSync(file, steps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  const past = new Date(Date.now() - 20_000)
  utimesSync(file, past, past)

  const settledPayload = 'SETTLED_FULL_' + 'a'.repeat(12_000)
  const settledFile = writeOutputFile(brainDir, prevGeneric.step_index, settledPayload, 20_000)
  const lastPayload = 'LAST_DONE_' + 'b'.repeat(9_500)
  writeOutputFile(brainDir, lastGeneric.step_index, lastPayload, 20_000)
  const activePayload1 = 'LIVE_V1_' + 'c'.repeat(5_000)
  const activeFile = writeOutputFile(brainDir, activeOutIdx, activePayload1, 0)

  writeSummaryRows(agyDir, [{ id: rawId, status: 'CASCADE_RUN_STATUS_IDLE', stepCount: steps.length, title: '10k Steps' }])

  const meter = installIoMeter(t, agyDir)

  // 1. summaryOnly: strictly 0 statSync and 0 statAsync on output.txt across 10,000+ steps
  const tr = readTranscript(brainDir, true)
  meter.reset()
  const sumSync = stepsToItems(tr.steps, { brainDir, full: false, summaryOnly: true })
  const sumAsync = await stepsToItemsAsync(tr.steps, { brainDir, full: false, summaryOnly: true })
  assert.equal(meter.stats.outputStatsSync, 0, 'summaryOnly must do zero statSync(output.txt)')
  assert.equal(meter.stats.outputStatsAsync, 0, 'summaryOnly must do zero statAsync(output.txt)')
  assert.equal(sumSync.toSeq, steps.length)
  assert.equal(sumAsync.toSeq, steps.length)

  // 2. Runtime /items?turns=15: strictly 0 statSync(output.txt) and O(window) async stats
  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ agyBin: join(home, 'missing'), agyDir, home, socketPath: node.path, refreshMs: 0, maxSessions: 10, log: () => {} })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  meter.reset()
  const page1 = await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })
  assert.equal(meter.stats.outputStatsSync, 0, '/items?turns=15 must do zero synchronous statSync(output.txt)')
  assert.ok(meter.stats.outputStatsAsync > 0 && meter.stats.outputStatsAsync <= 30,
    `expected O(window) async output.txt stats (<=30), got ${meter.stats.outputStatsAsync} out of 3335 GENERIC steps`)

  const settledItem = page1.items.find((it) => it.kind === 'tool_result' && it.seq === prevGeneric.step_index + 1)
  const activeItem1 = page1.items.find((it) => it.kind === 'tool_result' && it.seq === activeOutIdx + 1)
  assert.equal(settledItem?.full_size, Buffer.byteLength(settledPayload), 'settled window item reports exact output.txt byte size')
  assert.equal(activeItem1?.full_size, Buffer.byteLength(activePayload1), 'active window item reports live output.txt byte size')

  // 3. Growing active output.txt updates immediately on next /items?turns=15 without caching stale size
  const activePayload2 = 'LIVE_V2_' + 'd'.repeat(18_000)
  writeFileSync(activeFile, activePayload2)
  const page2 = await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })
  const activeItem2 = page2.items.find((it) => it.kind === 'tool_result' && it.seq === activeOutIdx + 1)
  assert.equal(activeItem2?.full_size, Buffer.byteLength(activePayload2), 'growing RUNNING output.txt must never serve stale cached size')

  // 4. session.item (full: true) always reads full live output.txt even when item came from deferred cache
  const fullSettled = await node.peer.call('session.item', { session_id: sid, item_id: settledItem.id })
  assert.equal(fullSettled.text, settledPayload, 'session.item must return full output.txt contents')
  assert.equal(statSync(settledFile).size, Buffer.byteLength(settledPayload))
})

test('concurrent >64MiB active sessions avoid LRU thrashing, protect watched sessions from cold list scans, and read only bounded deltas across appends and in-place tail updates', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-multi-cache-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const brainRoot = join(agyDir, 'brain')
  mkdirSync(brainRoot, { recursive: true })
  const past = new Date(Date.now() - 20_000)

  // 5 active sessions x ~16MB each = ~80MB (> 64MiB ordinary cache cap) + 2 cold sessions x ~16MB = ~112MB total
  const activeIds = Array.from({ length: 5 }, (_, i) => `20000000-0000-4000-8000-${String(i + 1).padStart(12, '0')}`)
  const coldIds = Array.from({ length: 2 }, (_, i) => `21000000-0000-4000-8000-${String(i + 1).padStart(12, '0')}`)
  const files = new Map()
  const counts = new Map()
  const summaryRows = []

  for (const [i, id] of [...activeIds, ...coldIds].entries()) {
    const isCold = i >= activeIds.length
    const logs = join(brainRoot, id, '.system_generated', 'logs')
    mkdirSync(logs, { recursive: true })
    const steps = makeSteps(2400, 11_000, `s${i}`) // ~16 MB each, 800 truncated GENERIC steps each
    const f = join(logs, 'transcript_full.jsonl')
    writeFileSync(f, steps.map((s) => JSON.stringify(s)).join('\n') + '\n')
    utimesSync(f, past, past)
    files.set(id, f)
    counts.set(id, steps.length)
    summaryRows.push({
      id,
      status: isCold ? 'CASCADE_RUN_STATUS_IDLE' : 'CASCADE_RUN_STATUS_RUNNING',
      stepCount: steps.length,
      title: isCold ? `Cold ${i}` : `Active ${i}`,
    })
  }
  writeSummaryRows(agyDir, summaryRows)
  // Let ctime age past RACY_SUBSEC_MS (25ms) so initial cold reads are metaStable on fast hosts.
  await new Promise((r) => setTimeout(r, 40))

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ agyBin: join(home, 'missing'), agyDir, home, socketPath: node.path, refreshMs: 0, watchPollMs: 5000, log: () => {} })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  await until('initial 7 sessions listed', () => (node.last('runtime.sessions')?.sessions?.length ?? 0) >= 7, 15_000)

  // Watch first two sessions and warm /items?turns=15 on all 5 active sessions
  await node.peer.call('session.watch', { session_id: `agy-${activeIds[0]}` })
  await node.peer.call('session.watch', { session_id: `agy-${activeIds[1]}` })
  for (const id of activeIds) {
    const res = await node.peer.call('session.items', { session_id: `agy-${id}`, turns: 15, lazy_images: true })
    assert.ok(res.items.length > 0)
  }

  const meter = installIoMeter(t, agyDir)
  meter.reset()

  // Rotate 2 rounds of:
  // - monotonic append + in-place RUNNING -> DONE update on all 5 active sessions
  // - /items?turns=15 on all 5 active sessions
  // - listSessions refresh touching all 7 sessions (including cold ones)
  for (let round = 0; round < 2; round++) {
    for (let s = 0; s < activeIds.length; s++) {
      const id = activeIds[s]
      const idx = counts.get(id)
      const ts = `2026-12-02T10:0${round}:${String(s).padStart(2, '0')}Z`
      // Append a RUNNING reply then update it in-place to DONE inside the tail window
      appendFileSync(files.get(id), JSON.stringify({
        step_index: idx, type: 'PLANNER_RESPONSE', status: 'RUNNING', created_at: ts, model: 'test-model', content: `wip r${round} s${s}`,
      }) + '\n')
      const mid = await node.peer.call('session.items', { session_id: `agy-${id}`, turns: 15, lazy_images: true })
      assert.equal(mid.items.at(-1)?.text, `wip r${round} s${s}`)

      appendFileSync(files.get(id), JSON.stringify({
        step_index: idx, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: ts, model: 'test-model', content: `final r${round} s${s}`,
      }) + '\n')
      counts.set(id, idx + 1)
      const fin = await node.peer.call('session.items', { session_id: `agy-${id}`, turns: 15, lazy_images: true })
      assert.equal(fin.items.at(-1)?.text, `final r${round} s${s}`)
    }
    const beforeList = node.all('runtime.sessions').length
    await node.peer.call('session.rename', { session_id: `agy-${coldIds[0]}`, title: `Cold touch ${round}` })
    await until('list refreshed', () => node.all('runtime.sessions').length > beforeList, 15_000)
    const rows = node.last('runtime.sessions')?.sessions || []
    for (let s = 0; s < activeIds.length; s++) {
      const row = rows.find((r) => r.session_id === `agy-${activeIds[s]}`)
      assert.equal(row?.last_text, `final r${round} s${s}`, `listed last_text must reflect incremental update for active session ${s}`)
    }
  }

  assert.equal(meter.stats.outputStatsSync, 0, 'zero synchronous statSync(output.txt) across multi-session rotation')
  // Without incremental delta cursors, 20 appends + 2 list refreshes across 80MB+ would read >300MB.
  // With incremental rolling tails + listed incremental states, total bytes read stays < 2MB!
  assert.ok(meter.stats.transcriptBytesRead < 2 * 1024 * 1024,
    `expected bounded delta reads (< 2MB), got ${(meter.stats.transcriptBytesRead / (1024 * 1024)).toFixed(2)}MB`)

  const dbg = runtime._debugStats()
  assert.ok(dbg.rollingTailCount >= 2 && dbg.rollingTailBytes <= 64 * 1024 * 1024)
  assert.ok(dbg.listedIncCount >= 2 && dbg.listedIncBytes <= 16 * 1024 * 1024)
})

test('incremental rollingTail and listedIncState accurately invalidate and rebuild on rewind, truncation, inode replacement, and same-size rewrite', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-inc-invalidate-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const rawId = '30000000-0000-4000-8000-000000000001'
  const sid = `agy-${rawId}`
  const brainDir = join(agyDir, 'brain', rawId)
  const logs = join(brainDir, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })

  // >64KB file so fastAppend delta path is exercised
  const baseSteps = makeSteps(120, 800, 'inv')
  const file = join(logs, 'transcript_full.jsonl')
  writeFileSync(file, baseSteps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  const past = new Date(Date.now() - 20_000)
  utimesSync(file, past, past)
  writeSummaryRows(agyDir, [{ id: rawId, status: 'CASCADE_RUN_STATUS_RUNNING', stepCount: baseSteps.length, title: 'Invalidate' }])

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ agyBin: join(home, 'missing'), agyDir, home, socketPath: node.path, refreshMs: 0, log: () => {} })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  const refreshRow = async (label) => {
    const before = node.all('runtime.sessions').length
    await node.peer.call('session.rename', { session_id: sid, title: label })
    await until(`list refreshed (${label})`, () => node.all('runtime.sessions').length > before, 15_000)
    return node.last('runtime.sessions').sessions.find((r) => r.session_id === sid)
  }

  // Prime both rollingTails and listedIncStates
  await until('initial listed', () => node.last('runtime.sessions')?.sessions?.some((r) => r.session_id === sid), 15_000)
  const initialPage = await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })
  assert.equal(initialPage.to_seq, baseSteps.length)

  // 1. Append a step (delta path), verify items and list see it
  appendFileSync(file, JSON.stringify({
    step_index: baseSteps.length, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T01:00:00Z', content: 'appended-step-A',
  }) + '\n')
  const afterAppend = await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })
  assert.equal(afterAppend.items.at(-1)?.text, 'appended-step-A')
  assert.equal((await refreshRow('after-append')).last_text, 'appended-step-A')

  // 2. Rewind inside the transcript (branch to earlier step_index < windowBaseStepIndex)
  appendFileSync(file, JSON.stringify({
    step_index: 10, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T02:00:00Z', content: 'rewound-branch-B',
  }) + '\n')
  const afterRewind = await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })
  assert.equal(afterRewind.to_seq, 11)
  assert.equal(afterRewind.items.at(-1)?.text, 'rewound-branch-B')
  assert.notEqual(afterRewind.history, afterAppend.history, 'rewind must change history token')
  assert.equal((await refreshRow('after-rewind')).last_text, 'rewound-branch-B')

  // 3. Truncation (file shrinks)
  const shortSteps = makeSteps(12, 600, 'trunc')
  writeFileSync(file, shortSteps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  const afterTrunc = await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })
  assert.equal(afterTrunc.to_seq, shortSteps.length)
  assert.ok(afterTrunc.items.at(-1)?.text.startsWith('trunc Reply'))
  assert.ok((await refreshRow('after-trunc')).last_text.startsWith('trunc Reply'))

  // 4. Atomic inode replacement (renameSync) with same length!
  const replacedSteps = shortSteps.map((s, i) => i === shortSteps.length - 1 ? { ...s, content: 'INODE_SWAP_' + 'z'.repeat(s.content.length - 11) } : s)
  const replacedText = replacedSteps.map((s) => JSON.stringify(s)).join('\n') + '\n'
  assert.equal(Buffer.byteLength(replacedText), statSync(file).size, 'same byte length for atomic swap')
  const tmpFile = file + '.tmp'
  writeFileSync(tmpFile, replacedText)
  renameSync(tmpFile, file)
  const afterInode = await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })
  assert.ok(afterInode.items.at(-1)?.text.startsWith('INODE_SWAP_'))
  assert.notEqual(afterInode.history, afterTrunc.history, 'same-size atomic inode rewrite must advance history')
  assert.ok((await refreshRow('after-inode')).last_text.startsWith('INODE_SWAP_'))

  // 5. Same-size in-place rewrite on same inode
  const rewrittenSteps = replacedSteps.map((s, i) => i === replacedSteps.length - 1 ? { ...s, content: 'SAME_INODE_' + 'q'.repeat(s.content.length - 11) } : s)
  const rewrittenText = rewrittenSteps.map((s) => JSON.stringify(s)).join('\n') + '\n'
  assert.equal(Buffer.byteLength(rewrittenText), statSync(file).size, 'exact same byte length')
  writeFileSync(file, rewrittenText)
  const afterRewrite = await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })
  assert.ok(afterRewrite.items.at(-1)?.text.startsWith('SAME_INODE_'))
  assert.notEqual(afterRewrite.history, afterInode.history, 'same-size in-place rewrite must advance history')
  assert.ok((await refreshRow('after-rewrite')).last_text.startsWith('SAME_INODE_'))
})

test('9 concurrent sessions exceeding 256MiB MAX_TRANSCRIPT_CACHE_WEIGHT avoid full-file reread thrashing on appends, /items?turns=15, and list refreshes', { timeout: 60_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-over-256m-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const brainRoot = join(agyDir, 'brain')
  mkdirSync(brainRoot, { recursive: true })
  const past = new Date(Date.now() - 20_000)

  // 9 active sessions x ~31MB each = ~279MB (> 256MiB MAX_TRANSCRIPT_CACHE_WEIGHT!)
  const ids = Array.from({ length: 9 }, (_, i) => `40000000-0000-4000-8000-${String(i + 1).padStart(12, '0')}`)
  const files = []
  const stepCounts = []
  const rows = []
  for (let i = 0; i < ids.length; i++) {
    const logs = join(brainRoot, ids[i], '.system_generated', 'logs')
    mkdirSync(logs, { recursive: true })
    const steps = makeSteps(1800, 31_000, `big${i}`) // ~31 MB each, 9x = ~279 MB > 256 MiB
    const f = join(logs, 'transcript_full.jsonl')
    writeFileSync(f, steps.map((s) => JSON.stringify(s)).join('\n') + '\n')
    utimesSync(f, past, past)
    files.push(f)
    stepCounts.push(steps.length)
    rows.push({ id: ids[i], status: 'CASCADE_RUN_STATUS_RUNNING', stepCount: steps.length, title: `Heavy ${i}` })
  }
  writeSummaryRows(agyDir, rows)
  await new Promise((r) => setTimeout(r, 40))

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ agyBin: join(home, 'missing'), agyDir, home, socketPath: node.path, refreshMs: 0, watchPollMs: 5000, log: () => {} })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  await until('all 9 heavy sessions listed', () => (node.last('runtime.sessions')?.sessions?.length ?? 0) >= 9, 30_000)
  for (let i = 0; i < ids.length; i++) {
    await node.peer.call('session.watch', { session_id: `agy-${ids[i]}` })
    const warm = await node.peer.call('session.items', { session_id: `agy-${ids[i]}`, turns: 15, lazy_images: true })
    assert.ok(warm.items.length > 0)
  }

  const meter = installIoMeter(t, agyDir)
  meter.reset()

  // Every single one of the 9 sessions appends a new step, serves /items?turns=15, and refreshes listSessions
  for (let i = 0; i < ids.length; i++) {
    const idx = stepCounts[i]++
    appendFileSync(files[i], JSON.stringify({
      step_index: idx, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: `2026-12-02T12:00:0${i}Z`, model: 'test-model', content: `over256-reply-${i}`,
    }) + '\n')
    const pageRes = await node.peer.call('session.items', { session_id: `agy-${ids[i]}`, turns: 15, lazy_images: true })
    assert.equal(pageRes.items.at(-1)?.text, `over256-reply-${i}`)
  }
  const beforeList = node.all('runtime.sessions').length
  await node.peer.call('session.rename', { session_id: `agy-${ids[0]}`, title: 'Heavy 0 refreshed' })
  await until('9-session list refreshed', () => node.all('runtime.sessions').length > beforeList, 15_000)
  const listed = node.last('runtime.sessions').sessions
  for (let i = 0; i < ids.length; i++) {
    const row = listed.find((r) => r.session_id === `agy-${ids[i]}`)
    assert.equal(row?.last_text, `over256-reply-${i}`)
  }

  assert.equal(meter.stats.outputStatsSync, 0, 'zero sync output.txt stats across 9 heavy sessions')
  // Total dataset is ~279MB (> 256MiB weight cap). Without incremental delta cursors, rotating all 9 sessions
  // would thrash and re-read > 500MB. With rollingTails + listedIncStates, total reads stay < 2MB!
  assert.ok(meter.stats.transcriptBytesRead < 2 * 1024 * 1024,
    `expected < 2MB delta reads across 9x31MB sessions (>256MiB weight), got ${(meter.stats.transcriptBytesRead / (1024 * 1024)).toFixed(2)}MB`)
})

test('cold list scans do not evict watched sessions from rollingTails and mid-file edit + append is caught by deferred verification', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-rolling-protect-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const brainRoot = join(agyDir, 'brain')
  mkdirSync(brainRoot, { recursive: true })
  const past = new Date(Date.now() - 20_000)

  const watchedId = '50000000-0000-4000-8000-000000000001'
  const logs = join(brainRoot, watchedId, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const steps = makeSteps(150, 900, 'prot') // > 64 KiB so fastAppend is active
  const file = join(logs, 'transcript_full.jsonl')
  writeFileSync(file, steps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  utimesSync(file, past, past)

  // Create 35 cold sessions (> MAX_ROLLING_TAILS = 32) to test watched priority protection
  const coldIds = Array.from({ length: 35 }, (_, i) => `51000000-0000-4000-8000-${String(i + 1).padStart(12, '0')}`)
  const summaryRows = [{ id: watchedId, status: 'CASCADE_RUN_STATUS_RUNNING', stepCount: steps.length, title: 'Watched' }]
  for (let i = 0; i < coldIds.length; i++) {
    const cLogs = join(brainRoot, coldIds[i], '.system_generated', 'logs')
    mkdirSync(cLogs, { recursive: true })
    const cSteps = makeSteps(12, 100, `c${i}`)
    const cf = join(cLogs, 'transcript_full.jsonl')
    writeFileSync(cf, cSteps.map((s) => JSON.stringify(s)).join('\n') + '\n')
    utimesSync(cf, past, past)
    summaryRows.push({ id: coldIds[i], status: 'CASCADE_RUN_STATUS_IDLE', stepCount: cSteps.length, title: `Cold ${i}` })
  }
  writeSummaryRows(agyDir, summaryRows)
  await new Promise((r) => setTimeout(r, 40))

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ agyBin: join(home, 'missing'), agyDir, home, socketPath: node.path, refreshMs: 0, watchPollMs: 5000, log: () => {} })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  const watchedSid = `agy-${watchedId}`
  await node.peer.call('session.watch', { session_id: watchedSid })
  const warm = await node.peer.call('session.items', { session_id: watchedSid, turns: 15, lazy_images: true })
  assert.equal(warm.to_seq, steps.length)

  // Flood rollingTails with 35 unwatched sessions
  for (const cid of coldIds) {
    await node.peer.call('session.items', { session_id: `agy-${cid}`, turns: 15, lazy_images: true })
  }

  // Watched session must still be served incrementally from rollingTails (delta read only)
  const meter = installIoMeter(t, agyDir)
  meter.reset()
  appendFileSync(file, JSON.stringify({
    step_index: steps.length, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T14:00:00Z', content: 'watched-delta-ok',
  }) + '\n')
  const afterDelta = await node.peer.call('session.items', { session_id: watchedSid, turns: 15, lazy_images: true })
  assert.equal(afterDelta.items.at(-1)?.text, 'watched-delta-ok')
  assert.ok(meter.stats.transcriptBytesRead < 32 * 1024,
    `watched session must survive 35 cold rollingTail writes with delta-only read, got ${meter.stats.transcriptBytesRead} B`)

  // Same-length mid-file edit + append -> fastAppend (unverifiedAppends >= 1, metaStable = true) ->
  // DO NOT touch the file afterwards, only advance Date.now by +15s so needDeferredVerify fires on
  // an identical fileMeta and catches the mid-file corruption (and clears stale transcriptCache).
  const rawBuf = fs.readFileSync(file)
  const needle = Buffer.from('prot Reply 15 ')
  const pos = rawBuf.indexOf(needle)
  assert.ok(pos > 4096 && pos < rawBuf.length - 4096,
    `expected mid-file step strictly outside head/tail 4KiB anchors (pos=${pos}, len=${rawBuf.length})`)
  const replacement = Buffer.from('EDIT Reply 15 ')
  assert.equal(replacement.length, needle.length)
  replacement.copy(rawBuf, pos)
  const fd = fs.openSync(file, 'r+')
  try { fs.writeSync(fd, rawBuf, 0, rawBuf.length, 0) } finally { fs.closeSync(fd) }
  appendFileSync(file, JSON.stringify({
    step_index: steps.length + 1, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T14:01:00Z', content: 'watched-delta-2',
  }) + '\n')
  await new Promise((r) => setTimeout(r, 40)) // > RACY_SUBSEC_MS so fastAppend marks metaStable = true

  meter.reset()
  const fastPage = await node.peer.call('session.items', { session_id: watchedSid, turns: 15, lazy_images: true })
  assert.equal(fastPage.items.at(-1)?.text, 'watched-delta-2')
  assert.ok(meter.stats.transcriptBytesRead < 32 * 1024, 'append should take fastAppend path without full reread')

  // Verify the mid-file edit is NOT yet visible and reads 0 bytes while fileMeta is stable and < 10s old.
  meter.reset()
  const beforeDeferred = await node.peer.call('session.items', { session_id: watchedSid, from_seq: 1, through_seq: 100, lazy_images: true })
  assert.equal(meter.stats.transcriptBytesRead, 0, 'before deferred verify deadline, stable rollingTail answers with 0 bytes read')
  assert.ok(beforeDeferred.items.some((it) => typeof it.text === 'string' && it.text.startsWith('prot Reply 15 ')),
    'mid-file edit should still be hidden prior to deferred idle verification')

  // Now freeze disk file completely (identical stat/fileMeta) and advance wall clock past DEFERRED_VERIFY_IDLE_MS.
  const stBefore = statSync(file, { bigint: true })
  const origNow = Date.now
  const futureNow = origNow() + 15_000
  t.mock.method(Date, 'now', () => futureNow)
  const afterMidEdit = await node.peer.call('session.items', { session_id: watchedSid, from_seq: 1, through_seq: 100, lazy_images: true })
  const stAfter = statSync(file, { bigint: true })
  assert.equal(stAfter.mtimeNs, stBefore.mtimeNs, 'file mtime must remain untouched')
  assert.equal(stAfter.ctimeNs, stBefore.ctimeNs, 'file ctime must remain untouched')
  assert.equal(stAfter.size, stBefore.size, 'file size must remain untouched')
  assert.ok(afterMidEdit.items.some((it) => typeof it.text === 'string' && it.text.startsWith('EDIT Reply 15 ')),
    'deferred verification must detect same-length mid-file edit on unchanged fileMeta and clear stale transcriptCache')
})

test('active export keeps token calibration and task reports after the wake reader advances the cursor', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-p1-1-poll-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const agyDir = join(dir, 'agy')
  const rawId = '11111111-2222-4333-8444-555555555555'
  const brainDir = join(agyDir, 'brain', rawId)
  const logDir = join(brainDir, '.system_generated', 'logs')
  mkdirSync(logDir, { recursive: true })
  const transcriptPath = join(logDir, 'transcript_full.jsonl')
  const count = 19_140
  writeFileSync(transcriptPath, makeSteps(count, 6720).map(step => JSON.stringify(step)).join('\n') + '\n')
  assert.ok(statSync(transcriptPath).size > 64 * 1024 * 1024)
  const updatesFile = join(dir, 'updates.jsonl')
  writeFileSync(updatesFile, '')
  writeFileSync(join(dir, 'calls.jsonl'), '')
  const binary = join(dir, 'agy-fake')
  writeFileSync(binary, `#!/bin/sh\nexec '${process.execPath}' '${FAKE_ACP}' '${dir}' "$@"\n`)
  chmodSync(binary, 0o700)

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    socketPath: node.path,
    agyDir,
    home: dir,
    agyBin: binary,
    log: () => {},
    liveThrottleMs: 25,
    liveHeartbeatMs: 0,
    exportPollMs: 140,
    watchPollMs: 5000,
    bgWaitGraceMs: 10_000,
    refreshMs: 0,
    pushDelayMs: 10,
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  const pid = `agy-${rawId}`
  await node.peer.call('session.start', { cwd: dir, launcher: 'agy', prompt: 'run background check' })
  await node.peer.call('session.watch', { session_id: pid, since_seq: count })

  // Evict our active turn's transcript from transcriptCache via 128 tiny tier-4 entries so pollTurnExportDeltaSync runs.
  const releases = []
  t.after(() => { for (const rel of releases) rel() })
  for (let i = 0; i < 129; i++) {
    const dummyDir = join(dir, 'evict', `d${i}`)
    const dLogs = join(dummyDir, '.system_generated', 'logs')
    mkdirSync(dLogs, { recursive: true })
    writeFileSync(join(dLogs, 'transcript_full.jsonl'), '{"step_index":0,"type":"USER_INPUT","content":"x"}\n')
    releases.push(protectActiveTranscript(dummyDir))
    readTranscript(dummyDir, true)
  }
  assert.equal(hasCachedTranscript(transcriptPath), false, 'active transcript must be evicted so pollTurnExportDeltaSync is exercised')

  const meter = installIoMeter(t, brainDir)
  const pushUpdate = (obj) => writeFileSync(updatesFile, `${JSON.stringify(obj)}\n`, { flag: 'a' })
  pushUpdate({ sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'Initial live chunk.' } })
  await until('initial live event emitted', () => node.all('session.live').some((e) => e.session_id === pid && e.live?.tokens_down > 0), 5000)

  // Append token-bearing reply + background report, then immediately trigger agent_message_chunk so syncLiveWake
  // consumes turn.exportCursor's "delta" into "unchanged" before turn.pollTimer fires.
  appendFileSync(transcriptPath, [
    JSON.stringify({ step_index: count, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: '2026-12-02T10:01:00Z', content: 'run background check' }),
    JSON.stringify({ step_index: count + 1, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:01:01Z', model: 'test-model', output_tokens: 777, content: 'Working on task.' }),
    JSON.stringify({
      step_index: count + 2,
      type: 'SYSTEM_MESSAGE',
      status: 'DONE',
      created_at: '2026-12-02T10:01:02Z',
      content: `<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-02T10:01:02Z sender=${rawId}/task-1 priority=MESSAGE_PRIORITY_HIGH content=Task id "${rawId}/task-1" finished with result: ok\n</SYSTEM_MESSAGE>`,
    }),
  ].join('\n') + '\n')

  pushUpdate({ sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: ' More streaming text.' } })

  await until('pollTimer calibrates live tokens on unchanged delta.steps', () =>
    node.all('session.live').some((e) => e.session_id === pid && e.live?.tokens_down >= 777), 5000)
  const page = await node.peer.call('session.items', { session_id: pid, limit: 30 })
  assert.ok(page.items.some(item => item.wake), 'the background wake survives delta consumption')
  for (const title of ['First refresh', 'Second refresh']) {
    await node.peer.call('session.rename', { session_id: pid, title })
    await until('list includes the active session', () => node.last('runtime.sessions')?.sessions.some(
      row => row.session_id === pid && row.title === title))
  }
  t.diagnostic(`After eviction, read ${meter.stats.transcriptBytesRead} of ${statSync(transcriptPath).size} bytes`)
  assert.ok(meter.stats.transcriptBytesRead < 1024 * 1024,
    `live polls, page and list refreshes read ${meter.stats.transcriptBytesRead} bytes after eviction`)
})

test('P1-2: concurrent advanceRollingTailAsync and advanceListedIncAsync never resurrect closed/stopped entries or corrupt byte ledgers', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-p1-2-race-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const brainRoot = join(agyDir, 'brain')
  mkdirSync(brainRoot, { recursive: true })
  const past = new Date(Date.now() - 20_000)

  const idA = '60000000-0000-4000-8000-000000000001'
  const idB = '60000000-0000-4000-8000-000000000002'
  const logsA = join(brainRoot, idA, '.system_generated', 'logs')
  const logsB = join(brainRoot, idB, '.system_generated', 'logs')
  mkdirSync(logsA, { recursive: true })
  mkdirSync(logsB, { recursive: true })
  const fileA = join(logsA, 'transcript_full.jsonl')
  const fileB = join(logsB, 'transcript_full.jsonl')
  const stepsA = makeSteps(120, 700, 'raceA')
  const stepsB = makeSteps(120, 700, 'raceB')
  writeFileSync(fileA, stepsA.map((s) => JSON.stringify(s)).join('\n') + '\n')
  writeFileSync(fileB, stepsB.map((s) => JSON.stringify(s)).join('\n') + '\n')
  utimesSync(fileA, past, past)
  utimesSync(fileB, past, past)
  writeSummaryRows(agyDir, [
    { id: idA, status: 'CASCADE_RUN_STATUS_RUNNING', stepCount: stepsA.length, title: 'Race A' },
    { id: idB, status: 'CASCADE_RUN_STATUS_RUNNING', stepCount: stepsB.length, title: 'Race B' },
  ])
  await new Promise((r) => setTimeout(r, 40))

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ agyBin: join(home, 'missing'), agyDir, home, socketPath: node.path, refreshMs: 0, watchPollMs: 5000, log: () => {} })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  await until('both sessions listed', () => (node.last('runtime.sessions')?.sessions?.length ?? 0) >= 2, 10_000)
  await node.peer.call('session.items', { session_id: `agy-${idA}`, turns: 15, lazy_images: true })
  await node.peer.call('session.items', { session_id: `agy-${idB}`, turns: 15, lazy_images: true })

  let st = runtime._debugStats()
  assert.equal(st.rollingTailCount, 2)
  assert.equal(st.rollingTailBytes, st.rollingTailActualBytes)
  assert.equal(st.listedIncCount, 2)
  assert.equal(st.listedIncBytes, st.listedIncActualBytes)

  // Pause fsPromises.open on fileA so advanceRollingTailAsync & advanceListedIncAsync are mid-await during session.close().
  const origOpen = fsPromises.open
  let releaseCurrent
  let hitCount = 0
  let barrier = new Promise((r) => { releaseCurrent = r })
  let blockFile = fileA
  fsPromises.open = async function (p, ...rest) {
    if (p === blockFile) {
      hitCount++
      await barrier
    }
    return origOpen.call(this, p, ...rest)
  }
  syncBuiltinESMExports()
  t.after(() => {
    releaseCurrent?.()
    fsPromises.open = origOpen
    syncBuiltinESMExports()
  })

  // Append to A so delta read opens fileA; also touch A's mtime & trigger both items() and rename(->listSessions).
  appendFileSync(fileA, JSON.stringify({
    step_index: stepsA.length, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T15:00:00Z', content: 'mid-flight-a',
  }) + '\n')
  const pItemsA1 = node.peer.call('session.items', { session_id: `agy-${idA}`, turns: 15, lazy_images: true }).catch(() => null)
  const pItemsA2 = node.peer.call('session.items', { session_id: `agy-${idA}`, turns: 15, lazy_images: true }).catch(() => null)
  await until('advanceRollingTailAsync blocked at open(fileA)', () => hitCount >= 1, 5000)

  // Close session A while its advance flight is in-flight!
  await node.peer.call('session.close', { session_id: `agy-${idA}` })
  releaseCurrent()
  await Promise.all([pItemsA1, pItemsA2])

  st = runtime._debugStats()
  assert.equal(st.rollingTailCount, 1, 'closed session A must not be resurrected into rollingTails')
  assert.equal(st.rollingTailBytes, st.rollingTailActualBytes, 'rollingTailBytes must match exact sum of entries after close race')
  assert.equal(st.listedIncBytes, st.listedIncActualBytes, 'listedIncBytes must match exact sum of entries after close race')

  // Now block fileB on unchanged-size reverify (touching mtime without growing) and call runtime.stop() mid-await!
  hitCount = 0
  barrier = new Promise((r) => { releaseCurrent = r })
  blockFile = fileB
  const now = new Date()
  utimesSync(fileB, now, now)
  const pItemsB = node.peer.call('session.items', { session_id: `agy-${idB}`, turns: 15, lazy_images: true }).catch(() => null)
  await until('advanceRollingTailAsync blocked at open(fileB)', () => hitCount >= 1, 5000)

  const stopPromise = runtime.stop()
  releaseCurrent()
  await Promise.all([stopPromise, pItemsB])

  st = runtime._debugStats()
  assert.equal(st.rollingTailCount, 0, 'stopped runtime must not resurrect entries into rollingTails')
  assert.equal(st.rollingTailBytes, 0)
  assert.equal(st.rollingTailActualBytes, 0)
  assert.equal(st.listedIncCount, 0, 'stopped runtime must not resurrect entries into listedIncStates')
  assert.equal(st.listedIncBytes, 0)
  assert.equal(st.listedIncActualBytes, 0)
})

test('P1-3: trailing no-newline line performing in-place update forces fallback in captureTranscriptCursor and readTranscriptDelta*', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-p1-3-trailing-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const brainDir = join(home, 'b1')
  const logs = join(brainDir, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const file = join(logs, 'transcript_full.jsonl')

  // Case A: file already ends with a trailing no-\n line updating step 2 (last) or step 1 (earlier floor) -> captureTranscriptCursor returns null.
  const baseLines = [
    JSON.stringify({ step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: '2026-12-02T10:00:00Z', content: 'hi' }),
    JSON.stringify({ step_index: 1, type: 'PLANNER_RESPONSE', status: 'RUNNING', created_at: '2026-12-02T10:00:01Z', content: 'draft-1' }),
    JSON.stringify({ step_index: 2, type: 'PLANNER_RESPONSE', status: 'RUNNING', created_at: '2026-12-02T10:00:02Z', content: 'draft-2' }),
  ]
  writeFileSync(file, baseLines.join('\n') + '\n' +
    JSON.stringify({ step_index: 1, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:01Z', content: 'updated-earlier-no-nl' }))
  const rawWithTrailingEarlier = readTranscript(brainDir, true)
  assert.equal(rawWithTrailingEarlier.steps[1].content, 'updated-earlier-no-nl')
  assert.equal(captureTranscriptCursor(rawWithTrailingEarlier), null,
    'captureTranscriptCursor must reject trailing no-newline in-place update of earlier step')

  // Case B: clean newline-terminated base -> capture cursor -> append trailing no-\n line updating LAST step (RUNNING -> DONE).
  const brainB = join(home, 'b2')
  const logsB = join(brainB, '.system_generated', 'logs')
  mkdirSync(logsB, { recursive: true })
  const fileB = join(logsB, 'transcript_full.jsonl')
  writeFileSync(fileB, baseLines.join('\n') + '\n')
  const rawB = readTranscript(brainB, true)
  const curB = captureTranscriptCursor(rawB)
  assert.ok(curB, 'clean committed transcript produces a valid delta cursor')

  appendFileSync(fileB, JSON.stringify({
    step_index: 2, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:02Z', content: 'done-last-no-nl',
  }))
  assert.equal(readTranscriptDeltaSync(brainB, true, curB).kind, 'fallback',
    'readTranscriptDeltaSync must fall back on trailing no-newline in-place update of last step')
  assert.equal((await readTranscriptDeltaAsync(brainB, true, curB)).kind, 'fallback',
    'readTranscriptDeltaAsync must fall back on trailing no-newline in-place update of last step')
  const rebuiltB = await readTranscriptAsync(brainB, true)
  assert.equal(rebuiltB.steps[2].status, 'DONE')
  assert.equal(rebuiltB.steps[2].content, 'done-last-no-nl')

  // Case C: clean newline-terminated base -> capture cursor -> append trailing no-\n line updating EARLIER step (floor < committed.length - 1).
  const brainC = join(home, 'b3')
  const logsC = join(brainC, '.system_generated', 'logs')
  mkdirSync(logsC, { recursive: true })
  const fileC = join(logsC, 'transcript_full.jsonl')
  writeFileSync(fileC, baseLines.join('\n') + '\n')
  const rawC = readTranscript(brainC, true)
  const curC = captureTranscriptCursor(rawC)
  assert.ok(curC)

  appendFileSync(fileC, JSON.stringify({
    step_index: 1, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:01Z', content: 'done-earlier-no-nl',
  }))
  assert.equal(readTranscriptDeltaSync(brainC, true, curC).kind, 'fallback',
    'readTranscriptDeltaSync must fall back on trailing no-newline in-place update of earlier step')
  assert.equal((await readTranscriptDeltaAsync(brainC, true, curC)).kind, 'fallback',
    'readTranscriptDeltaAsync must fall back on trailing no-newline in-place update of earlier step')
  const rebuiltC = await readTranscriptAsync(brainC, true)
  assert.equal(rebuiltC.steps[1].status, 'DONE')
  assert.equal(rebuiltC.steps[1].content, 'done-earlier-no-nl')
})

test('P1-4: listedIncStates tracks exact background tool slots across parallel multi-tool PLANNER_RESPONSE calls', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-p1-4-bgslots-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const brainRoot = join(agyDir, 'brain')
  mkdirSync(brainRoot, { recursive: true })

  const rawId = '70000000-0000-4000-8000-000000000001'
  const subId = '70000000-0000-4000-8000-000000000099'
  const logs = join(brainRoot, rawId, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const file = join(logs, 'transcript_full.jsonl')

  const baseNow = Date.now() - 10_000
  const iso = (off) => new Date(baseNow + off).toISOString()
  const initialSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: iso(0), content: 'start tasks' },
    {
      step_index: 1, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: iso(100),
      tool_calls: [
        { name: 'run_command', args: { CommandLine: 'sleep 60' } },
        { name: 'invoke_subagent', args: { TypeName: 'research', Role: 'Helper', Prompt: 'work' } },
      ],
    },
    {
      step_index: 2, type: 'GENERIC', status: 'RUNNING', created_at: iso(200),
      content: `Created At: ${iso(200)}\nTool is running as a background task with task id: ${rawId}/task-1\nTask Description: sleep 60`,
    },
    {
      step_index: 3, type: 'GENERIC', status: 'RUNNING', created_at: iso(250),
      content: `Created At: ${iso(250)}\nTool is running as a background task with task id: ${rawId}/task-2\nTask Description: helper ${subId}`,
    },
    // Parallel multi-tool call: read_file (slot 5) THEN manage_task(list) (slot 6) THEN manage_subagents(kill) (slot 7)!
    {
      step_index: 4, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: iso(1000),
      tool_calls: [
        { name: 'read_file', args: { Path: '/tmp/a' } },
        { name: 'manage_task', args: { Action: 'list' } },
        { name: 'manage_subagents', args: { Action: 'kill', ConversationIds: [subId] } },
      ],
    },
  ]
  writeFileSync(file, initialSteps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  writeSummaryRows(agyDir, [{ id: rawId, status: 'CASCADE_RUN_STATUS_RUNNING', stepCount: initialSteps.length, title: 'BG Slots' }])

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ agyBin: join(home, 'missing'), agyDir, home, socketPath: node.path, refreshMs: 0, watchPollMs: 5000, log: () => {} })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  const refreshRow = async (label) => {
    const before = node.all('runtime.sessions').length
    await node.peer.call('session.rename', { session_id: `agy-${rawId}`, title: label })
    await until(`listSessions ${label}`, () => node.all('runtime.sessions').length > before, 10_000)
    return node.last('runtime.sessions').sessions.find((s) => s.session_id === `agy-${rawId}`)
  }

  await until('initial list', () => (node.last('runtime.sessions')?.sessions?.length ?? 0) >= 1, 10_000)
  const row0 = node.last('runtime.sessions').sessions.find((s) => s.session_id === `agy-${rawId}`)
  assert.equal(row0?.agy_pane_background?.length, 2, 'both shell and subagent tasks should start running')
  assert.equal(runtime._debugStats().listedIncCount, 1)

  // Step 5: read_file finishes first — must NOT decrement/clear pending slots 6 & 7!
  appendFileSync(file, JSON.stringify({
    step_index: 5, type: 'GENERIC', status: 'DONE', created_at: iso(1100),
    content: `Created At: ${iso(1050)}\nCompleted At: ${iso(1100)}\nOutput:\nordinary file text`,
  }) + '\n')
  const row1 = await refreshRow('after-read-file')
  assert.equal(row1?.agy_pane_background?.length, 2, 'tasks still running after unrelated read_file result')

  // Step 6: manage_task(list) returns "No background tasks are currently running." — clears task-1 & task-2 via inventory!
  appendFileSync(file, JSON.stringify({
    step_index: 6, type: 'GENERIC', status: 'DONE', created_at: iso(1200),
    content: `Created At: ${iso(1150)}\nCompleted At: ${iso(1200)}\nOutput:\nNo background tasks are currently running.`,
  }) + '\n')
  const row2 = await refreshRow('after-empty-list')
  assert.equal(row2?.agy_pane_background, undefined, 'manage_task(list) empty inventory after parallel read_file must clear stale bg')
  assert.ok((row2?.background_ended?.length ?? 0) >= 2, 'completed background tasks must transition to background_ended')

  // Also test manage_subagents(kill) returning arbitrary non-matching output text ("Done.") after a parallel read_file!
  const id2 = '70000000-0000-4000-8000-000000000002'
  const subId2 = '70000000-0000-4000-8000-000000000088'
  const logs2 = join(brainRoot, id2, '.system_generated', 'logs')
  mkdirSync(logs2, { recursive: true })
  const file2 = join(logs2, 'transcript_full.jsonl')
  const steps2 = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: iso(0), content: 'spawn' },
    { step_index: 1, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: iso(100), tool_calls: [{ name: 'invoke_subagent', args: { Role: 'Worker' } }] },
    {
      step_index: 2, type: 'GENERIC', status: 'RUNNING', created_at: iso(200),
      content: `Created At: ${iso(200)}\nTool is running as a background task with task id: ${id2}/task-1\nTask Description: agent ${subId2}`,
    },
    {
      step_index: 3, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: iso(1000),
      tool_calls: [
        { name: 'read_file', args: { Path: '/tmp/b' } },
        { name: 'manage_subagents', args: { Action: 'kill', ConversationIds: [subId2] } },
      ],
    },
  ]
  writeFileSync(file2, steps2.map((s) => JSON.stringify(s)).join('\n') + '\n')
  writeSummaryRows(agyDir, [
    { id: rawId, status: 'CASCADE_RUN_STATUS_RUNNING', stepCount: 7, title: 'BG Slots' },
    { id: id2, status: 'CASCADE_RUN_STATUS_RUNNING', stepCount: steps2.length, title: 'Sub Kill' },
  ])
  const before2 = node.all('runtime.sessions').length
  await node.peer.call('session.rename', { session_id: `agy-${id2}`, title: 'Sub Kill 0' })
  await until('list id2', () => node.all('runtime.sessions').length > before2, 10_000)
  const r2a = node.last('runtime.sessions').sessions.find((s) => s.session_id === `agy-${id2}`)
  assert.equal(r2a?.agy_pane_background?.length, 1)

  appendFileSync(file2, JSON.stringify({
    step_index: 4, type: 'GENERIC', status: 'DONE', created_at: iso(1100), content: `Created At: ${iso(1050)}\nCompleted At: ${iso(1100)}\nOutput:\nok`,
  }) + '\n')
  const before2b = node.all('runtime.sessions').length
  await node.peer.call('session.rename', { session_id: `agy-${id2}`, title: 'Sub Kill 1' })
  await until('list id2 after read_file', () => node.all('runtime.sessions').length > before2b, 10_000)

  // Slot 5: manage_subagents(kill) returns arbitrary text "Done." — caught purely via exact pendingBgSlots slot index!
  appendFileSync(file2, JSON.stringify({
    step_index: 5, type: 'GENERIC', status: 'DONE', created_at: iso(1200),
    content: `Created At: ${iso(1150)}\nCompleted At: ${iso(1200)}\nOutput:\nDone.`,
  }) + '\n')
  const before2c = node.all('runtime.sessions').length
  await node.peer.call('session.rename', { session_id: `agy-${id2}`, title: 'Sub Kill 2' })
  await until('list id2 after kill', () => node.all('runtime.sessions').length > before2c, 10_000)
  const r2c = node.last('runtime.sessions').sessions.find((s) => s.session_id === `agy-${id2}`)
  assert.equal(r2c?.agy_pane_background, undefined, 'manage_subagents(kill) slot after parallel read_file must clear running subagent')
})

test('P1-5: readTranscriptDeltaAsync falls back when file grows while waiting for a transcript read slot with hasWakeReceipts', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-p1-5-wakeslot-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const brainDir = join(home, 'target')
  const logs = join(brainDir, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const targetFile = join(logs, 'transcript_full.jsonl')
  const steps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: '2026-12-02T10:00:00Z', content: 'start' },
    { step_index: 1, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:01Z', content: 'reply-1' },
    { step_index: 2, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:02Z', content: 'reply-2' },
  ]
  writeFileSync(targetFile, steps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  rememberObservedWake(brainDir, steps, 2)

  const raw = await readTranscriptAsync(brainDir, true)
  const cursor = captureTranscriptCursor(raw)
  assert.ok(cursor)
  assert.equal(cursor.hasWakeReceipts, true, 'cursor must record hasWakeReceipts=true')

  // Prepare 2 blocker sessions to saturate both async transcript read slots (MAX_TRANSCRIPT_READ_SLOTS = 2).
  const blockerFiles = []
  const blockerDirs = []
  for (let i = 0; i < 2; i++) {
    const bd = join(home, `blocker-${i}`)
    const bl = join(bd, '.system_generated', 'logs')
    mkdirSync(bl, { recursive: true })
    const bf = join(bl, 'transcript_full.jsonl')
    writeFileSync(bf, JSON.stringify({ step_index: 0, type: 'USER_INPUT', content: `b${i}` }) + '\n')
    blockerDirs.push(bd)
    blockerFiles.push(bf)
  }

  const origReadFile = fsPromises.readFile
  let releaseBlockers
  const blockerBarrier = new Promise((r) => { releaseBlockers = r })
  let blockedCount = 0
  fsPromises.readFile = async function (p, ...rest) {
    if (blockerFiles.includes(p)) {
      blockedCount++
      await blockerBarrier
    }
    return origReadFile.call(this, p, ...rest)
  }
  syncBuiltinESMExports()
  t.after(() => {
    releaseBlockers?.()
    fsPromises.readFile = origReadFile
    syncBuiltinESMExports()
  })

  // Hold both read slots via 2 concurrent readTranscriptAsync calls.
  const pB0 = readTranscriptAsync(blockerDirs[0], true)
  const pB1 = readTranscriptAsync(blockerDirs[1], true)
  await until('both read slots occupied', () => blockedCount === 2, 5000)

  // Force readTranscriptDeltaAsync to enter withTranscriptReadSlot (touch mtime without growing size yet).
  const untouchedSize = statSync(targetFile).size
  const later = new Date(Date.now() + 2000)
  utimesSync(targetFile, later, later)
  const deltaPromise = readTranscriptDeltaAsync(brainDir, true, { ...cursor, metaStable: false })
  await new Promise((r) => setTimeout(r, 30)) // ensure deltaPromise is queued behind the 2 occupied slots

  // Grow the file WHILE deltaPromise is waiting for a read slot!
  appendFileSync(targetFile, JSON.stringify({
    step_index: 3, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:03Z', content: 'grown-during-wait',
  }) + '\n')
  assert.ok(statSync(targetFile).size > untouchedSize)

  releaseBlockers()
  const [res] = await Promise.all([deltaPromise, pB0, pB1])
  assert.equal(res.kind, 'fallback', 'readTranscriptDeltaAsync must fall back if file grew while waiting for read slot with hasWakeReceipts')
})

test('P2-1: isTerminalGenericStep uses explicit terminal whitelist and clearExtOutputSizeCache invalidates cached sizes on rewind/close/truncation', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-p2-1-extsize-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const brainDir = join(dir, 'brain', '80000000-0000-4000-8000-000000000001')
  const stepDir = join(brainDir, '.system_generated', 'steps', '1')
  const logsDir = join(brainDir, '.system_generated', 'logs')
  mkdirSync(stepDir, { recursive: true })
  mkdirSync(logsDir, { recursive: true })
  const outFile = join(stepDir, 'output.txt')
  writeFileSync(outFile, 'a'.repeat(100))

  // Advance Date.now by +10s so outFile's mtime/ctime satisfy EXT_SIZE_SETTLE_MS (5s) deterministically on APFS.
  const origNow = Date.now
  const settledNow = origNow() + 10_000
  t.mock.method(Date, 'now', () => settledNow)

  const makeGenericStep = (status) => ([
    { step_index: 0, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:00Z', tool_calls: [{ name: 'run_command', args: { CommandLine: 'cat' } }] },
    {
      step_index: 1, type: 'GENERIC', ...(status !== undefined ? { status } : {}), created_at: '2026-12-02T10:00:01Z',
      content: `The tool's output was truncated. You can find the full output at ${outFile}.`,
    },
  ])

  // Non-terminal statuses must NEVER be cached in extOutputSizeCache.
  for (const status of ['', undefined, 'UNSPECIFIED', 'WAITING', 'CORTEX_STEP_STATUS_WAITING', 'CORTEX_STEP_STATUS_RUNNING']) {
    clearExtOutputSizeCache(brainDir)
    writeFileSync(outFile, 'a'.repeat(100))
    const mapped1 = stepsToItems(makeGenericStep(status), { brainDir, full: false, deferExternalSize: true })
    const hyd1 = hydrateExternalSizesSync(mapped1.items)
    assert.equal(hyd1.find((it) => it.kind === 'tool_result')?.full_size, 100)

    writeFileSync(outFile, 'b'.repeat(240))
    const mapped2 = stepsToItems(makeGenericStep(status), { brainDir, full: false, deferExternalSize: true })
    const hyd2 = hydrateExternalSizesSync(mapped2.items)
    assert.equal(hyd2.find((it) => it.kind === 'tool_result')?.full_size, 240,
      `non-terminal status ${String(status)} must not cache output.txt size`)
  }

  // Terminal statuses cache settled output.txt size, and clearExtOutputSizeCache(brainDir) invalidates it cleanly.
  for (const status of ['DONE', 'CORTEX_STEP_STATUS_DONE', 'ERROR']) {
    clearExtOutputSizeCache(brainDir)
    writeFileSync(outFile, 'a'.repeat(120))
    const m1 = stepsToItems(makeGenericStep(status), { brainDir, full: false, deferExternalSize: true })
    assert.equal(hydrateExternalSizesSync(m1.items).find((it) => it.kind === 'tool_result')?.full_size, 120)

    writeFileSync(outFile, 'c'.repeat(350))
    const m2 = stepsToItems(makeGenericStep(status), { brainDir, full: false, deferExternalSize: true })
    assert.equal(hydrateExternalSizesSync(m2.items).find((it) => it.kind === 'tool_result')?.full_size, 120,
      `terminal status ${status} should hit extOutputSizeCache before clear`)

    clearExtOutputSizeCache(brainDir)
    const m3 = stepsToItems(makeGenericStep(status), { brainDir, full: false, deferExternalSize: true })
    assert.equal(hydrateExternalSizesSync(m3.items).find((it) => it.kind === 'tool_result')?.full_size, 350,
      `clearExtOutputSizeCache(brainDir) must invalidate cached size for ${status}`)
  }

  // Disk truncation of transcript_full.jsonl also invalidates extOutputSizeCache for that brainDir.
  clearExtOutputSizeCache(brainDir)
  writeFileSync(outFile, 'a'.repeat(120))
  const tFile = join(logsDir, 'transcript_full.jsonl')
  const sSteps = makeGenericStep('DONE')
  writeFileSync(tFile, sSteps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  const raw1 = readTranscript(brainDir, true)
  const mapped1 = stepsToItems(raw1.steps, { brainDir, full: false, deferExternalSize: true })
  assert.equal(hydrateExternalSizesSync(mapped1.items).find((it) => it.kind === 'tool_result')?.full_size, 120)
  // Rewind/truncate transcript & overwrite reused step_index 1 output.txt
  writeFileSync(outFile, 'd'.repeat(480))
  writeFileSync(tFile, JSON.stringify(sSteps[0]) + '\n')
  readTranscript(brainDir, true)
  const mappedAfterTrunc = stepsToItems(sSteps, { brainDir, full: false, deferExternalSize: true })
  assert.equal(hydrateExternalSizesSync(mappedAfterTrunc.items).find((it) => it.kind === 'tool_result')?.full_size, 480,
    'transcript truncation must invalidate extOutputSizeCache for brainDir')
})

test('P2-2: computeStepMeta resets curTurnFailed on OBSERVED_WAKE matching transcriptStateEvidence', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-p2-2-wake-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const rawId = '81000000-0000-4000-8000-000000000001'
  const brainDir = join(agyDir, 'brain', rawId)
  const logs = join(brainDir, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const file = join(logs, 'transcript_full.jsonl')

  const steps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: '2026-12-02T10:00:00Z', content: 'start' },
    { step_index: 1, type: 'ERROR_MESSAGE', status: 'DONE', created_at: '2026-12-02T10:00:01Z', content: 'transient failure' },
    { step_index: 2, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:02Z', content: 'first-done' },
    { step_index: 3, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:03Z', content: 'autonomous wake reply' },
  ]
  writeFileSync(file, steps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  rememberObservedWake(brainDir, steps, 3)

  // Verify full transcriptStateEvidence marks the final wake reply as NOT failed.
  const raw = readTranscript(brainDir, true)
  const fullEv = transcriptStateEvidence(raw.steps)
  assert.equal(fullEv.last?.failed, false, 'full transcriptStateEvidence resets turnFailed on OBSERVED_WAKE')

  writeSummaryRows(agyDir, [{ id: rawId, status: 'CASCADE_RUN_STATUS_IDLE', stepCount: steps.length, title: 'Wake Test' }])
  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ agyBin: join(home, 'missing'), agyDir, home, socketPath: node.path, refreshMs: 0, watchPollMs: 5000, log: () => {} })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  await until('session listed', () => (node.last('runtime.sessions')?.sessions?.length ?? 0) >= 1, 10_000)
  const row1 = node.last('runtime.sessions').sessions.find((s) => s.session_id === `agy-${rawId}`)
  assert.equal(row1?.status, 'done', 'initial list status must be done (not error)')
  assert.equal(runtime._debugStats().listedIncCount, 1)

  // Touch file without changing content so listedIncStates handles the next list refresh (meta unchanged path)
  // and verify status remains 'done' (matching full transcriptStateEvidence).
  const now = new Date()
  utimesSync(file, now, now)
  const before = node.all('runtime.sessions').length
  await node.peer.call('session.rename', { session_id: `agy-${rawId}`, title: 'Wake Test 2' })
  await until('list refreshed via listedIncStates', () => node.all('runtime.sessions').length > before, 10_000)
  const row2 = node.last('runtime.sessions').sessions.find((s) => s.session_id === `agy-${rawId}`)
  assert.equal(row2?.status, 'done', 'listedIncStates computeStepMeta must reset curTurnFailed on OBSERVED_WAKE')
})

test('P2-3: syncTranscriptAppendAsync re-checks lastPushed* after await hydrateMatchingItemsAsync and never pushes stale snapshots', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-p2-3-append-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const rawId = '82000000-0000-4000-8000-000000000001'
  const brainDir = join(agyDir, 'brain', rawId)
  const logs = join(brainDir, '.system_generated', 'logs')
  const stepDir = join(brainDir, '.system_generated', 'steps', '3')
  mkdirSync(logs, { recursive: true })
  mkdirSync(stepDir, { recursive: true })
  const file = join(logs, 'transcript_full.jsonl')
  const outFile = join(stepDir, 'output.txt')
  writeFileSync(outFile, 'x'.repeat(2500))

  const baseSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: '2026-12-02T10:00:00Z', content: 'start' },
    { step_index: 1, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:01Z', content: 'init' },
  ]
  writeFileSync(file, baseSteps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  writeSummaryRows(agyDir, [{ id: rawId, status: 'CASCADE_RUN_STATUS_RUNNING', stepCount: 2, title: 'Append Race' }])

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ agyBin: join(home, 'missing'), agyDir, home, socketPath: node.path, refreshMs: 0, watchPollMs: 30, log: () => {} })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  const sid = `agy-${rawId}`
  await until('initial list', () => (node.last('runtime.sessions')?.sessions?.length ?? 0) >= 1, 10_000)
  await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })

  // Intercept fsPromises.stat(outFile) so syncTranscriptAppendAsync pauses inside hydrateMatchingItemsAsync.
  const origStat = fsPromises.stat
  let releaseStat
  let statHit = 0
  const statBarrier = new Promise((r) => { releaseStat = r })
  fsPromises.stat = async function (p, ...rest) {
    if (p === outFile) {
      statHit++
      await statBarrier
    }
    return origStat.call(this, p, ...rest)
  }
  syncBuiltinESMExports()
  t.after(() => {
    releaseStat?.()
    fsPromises.stat = origStat
    syncBuiltinESMExports()
  })

  await node.peer.call('session.watch', { session_id: sid, since_seq: 2 })
  appendFileSync(file, [
    JSON.stringify({ step_index: 2, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:02Z', tool_calls: [{ name: 'run_command', args: { CommandLine: 'cat' } }] }),
    JSON.stringify({ step_index: 3, type: 'GENERIC', status: 'DONE', created_at: '2026-12-02T10:00:03Z', content: `The tool's output was truncated. You can find the full output at ${outFile}.` }),
  ].join('\n') + '\n')

  await until('syncTranscriptAppendAsync paused inside hydrateMatchingItemsAsync', () => statHit >= 1, 5000)

  // While async append is paused hydrating seq 4, append seq 5 and advance lastPushedSeq synchronously via pollAppend!
  appendFileSync(file, JSON.stringify({
    step_index: 4, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:04Z', content: 'newer-seq-5',
  }) + '\n')
  runtime.pollAppend(rawId)
  await until('sync push of seq 5 received', () =>
    node.all('session.items').some((e) => e.session_id === sid && e.to_seq === 5), 5000)

  // Release the paused hydration of stale seq 4 and wait a beat to ensure no stale seq 4 append is emitted.
  releaseStat()
  await new Promise((r) => setTimeout(r, 120))
  const appends = node.all('session.items').filter((e) => e.session_id === sid)
  const idx5 = appends.findIndex((e) => e.to_seq === 5)
  assert.ok(idx5 >= 0)
  const after5 = appends.slice(idx5 + 1)
  assert.equal(after5.some((e) => e.to_seq < 5), false,
    `stale snapshot (to_seq < 5) must never be emitted after seq 5 was already pushed: ${JSON.stringify(after5)}`)
})

test('Pass 2 P1: syncTranscriptAppendAsync pure same-history advance during hydration does not emit stale turn_duration or regress lastPushedSeq', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-p2-turnend-race-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const rawId = '82000000-0000-4000-8000-000000000002'
  const brainDir = join(agyDir, 'brain', rawId)
  const logs = join(brainDir, '.system_generated', 'logs')
  const stepDir = join(brainDir, '.system_generated', 'steps', '2')
  mkdirSync(logs, { recursive: true })
  mkdirSync(stepDir, { recursive: true })
  const file = join(logs, 'transcript_full.jsonl')
  const outFile = join(stepDir, 'output.txt')
  writeFileSync(outFile, 'x'.repeat(2500))

  const baseSteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: '2026-12-02T10:00:00Z', content: 'turn 0' },
    { step_index: 1, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:01Z', content: 'turn 0 reply' },
  ]
  writeFileSync(file, baseSteps.map((s) => JSON.stringify(s)).join('\n') + '\n')
  writeSummaryRows(agyDir, [{ id: rawId, status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 2, title: 'TurnEnd Race' }])

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ agyBin: join(home, 'missing'), agyDir, home, socketPath: node.path, refreshMs: 0, watchPollMs: 30, log: () => {} })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  const sid = `agy-${rawId}`
  await until('initial list', () => (node.last('runtime.sessions')?.sessions?.length ?? 0) >= 1, 10_000)
  await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })

  // Pause fsPromises.stat(outFile) so Turn 1's async rollingTail append (toSeq=4, turnEnded=true) hangs in hydration.
  const origStat = fsPromises.stat
  let releaseStat
  let statHit = 0
  const statBarrier = new Promise((r) => { releaseStat = r })
  fsPromises.stat = async function (p, ...rest) {
    if (p === outFile) {
      statHit++
      await statBarrier
    }
    return origStat.call(this, p, ...rest)
  }
  syncBuiltinESMExports()
  t.after(() => {
    releaseStat?.()
    fsPromises.stat = origStat
    syncBuiltinESMExports()
  })

  await node.peer.call('session.watch', { session_id: sid, since_seq: 2 })
  // Pure append of Turn 1 (seq 3 GENERIC + seq 4 completed reply -> turnEnded=true, #turn_duration at seq 4).
  appendFileSync(file, [
    JSON.stringify({ step_index: 2, type: 'GENERIC', status: 'DONE', created_at: '2026-12-02T10:00:02Z', content: `The tool's output was truncated. You can find the full output at ${outFile}.` }),
    JSON.stringify({ step_index: 3, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:03Z', content: 'turn 1 reply' }),
  ].join('\n') + '\n')
  writeSummaryRows(agyDir, [{ id: rawId, status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 4, title: 'TurnEnd Race' }])

  await until('Turn 1 async append paused in hydrateMatchingItemsAsync', () => statHit >= 1, 5000)

  // While Turn 1 (toSeq=4) is suspended in hydration, pure-append Turn 2 (seq 5..6, same history, same updateVersion)
  // and push it synchronously so lastPushedSeq advances to 6 and lastPushedTurnEnd becomes h|6.
  appendFileSync(file, [
    JSON.stringify({ step_index: 4, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: '2026-12-02T10:00:04Z', content: 'turn 2' }),
    JSON.stringify({ step_index: 5, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:05Z', content: 'turn 2 reply' }),
  ].join('\n') + '\n')
  writeSummaryRows(agyDir, [{ id: rawId, status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 6, title: 'TurnEnd Race' }])
  runtime.pollAppend(rawId)
  await until('Turn 2 sync push (to_seq=6) received', () =>
    node.all('session.items').some((e) => e.session_id === sid && e.to_seq === 6), 5000)

  // Release Turn 1's paused hydration and let it complete.
  releaseStat()
  await new Promise((r) => setTimeout(r, 120))

  const batchesBefore7 = node.all('session.items').filter((e) => e.session_id === sid)
  const idx6 = batchesBefore7.findIndex((e) => e.to_seq === 6)
  assert.ok(idx6 >= 0)
  const staleAfter6 = batchesBefore7.slice(idx6 + 1)
  assert.equal(staleAfter6.some((e) => e.to_seq < 6 || (e.items ?? []).some((it) => it.kind === 'turn_duration' && it.seq === 4)), false,
    `Turn 1 stale hydration must not emit old #turn_duration or to_seq < 6 after Turn 2 pushed seq 6: ${JSON.stringify(staleAfter6)}`)

  // Pure-append seq 7 and verify from_seq === 6 (proving lastPushedSeq did NOT regress from 6 back to 4).
  appendFileSync(file, JSON.stringify({
    step_index: 6, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:00:06Z', content: 'turn 3 reply',
  }) + '\n')
  writeSummaryRows(agyDir, [{ id: rawId, status: 'CASCADE_RUN_STATUS_IDLE', stepCount: 7, title: 'TurnEnd Race' }])
  runtime.pollAppend(rawId)
  await until('seq 7 push received', () =>
    node.all('session.items').some((e) => e.session_id === sid && e.to_seq === 7), 5000)
  const batch7 = node.all('session.items').find((e) => e.session_id === sid && e.to_seq === 7)
  assert.equal(batch7.from_seq, 6, `lastPushedSeq must stay 6 (not regress to 4), got from_seq=${batch7.from_seq}`)
})

test('P2-4: rollingTails items() hit refreshes coldHistory.saveTip and collectTailExtFiles covers saved.tail beyond 632 items', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-p2-4-coldtip-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const brainRoot = join(agyDir, 'brain')
  mkdirSync(brainRoot, { recursive: true })

  // Subcase A: unwatched settled session hits rollingTails -> refreshes coldHistory.saveTip -> subsequent after_seq probe reads 0 bytes.
  const idTip = '83000000-0000-4000-8000-000000000001'
  const logsTip = join(brainRoot, idTip, '.system_generated', 'logs')
  mkdirSync(logsTip, { recursive: true })
  const fileTip = join(logsTip, 'transcript_full.jsonl')
  const tipSteps = makeSteps(20, 400, 'tip') // < 64KiB so delta verifies hash immediately (verified=true)
  writeFileSync(fileTip, tipSteps.map((s) => JSON.stringify(s)).join('\n') + '\n')

  // Subcase B: settled >1MiB cold session whose saved.tail exceeds 632 items (500 ordinary items + 1 seq group of 200 items with output.txt first).
  const idExt = '83000000-0000-4000-8000-000000000002'
  const brainExt = join(brainRoot, idExt)
  const logsExt = join(brainExt, '.system_generated', 'logs')
  const bigStepIdx = 10
  const extStepDir = join(brainExt, '.system_generated', 'steps', String(bigStepIdx))
  mkdirSync(logsExt, { recursive: true })
  mkdirSync(extStepDir, { recursive: true })
  const extOutFile = join(extStepDir, 'output.txt')
  writeFileSync(extOutFile, 'z'.repeat(12345))

  const extSteps = []
  const pad = 'p'.repeat(130_000) // 10 steps -> ~1.3MB > MIN_COLD_HISTORY_BYTES (1MiB)
  for (let i = 0; i < 10; i++) {
    extSteps.push({ step_index: i, type: i % 2 === 0 ? 'USER_INPUT' : 'PLANNER_RESPONSE', source: 'USER_EXPLICIT', status: 'DONE', created_at: '2026-12-02T10:00:00Z', content: `early-${i} ${pad}` })
  }
  // Step 10: GENERIC with external output.txt + 200 lazy media images (all share seq = 11 -> 201 items in one seq group!).
  const media = Array.from({ length: 200 }, (_, k) => ({ mime_type: 'image/png', uri: `file:///tmp/fake-${k}.png` }))
  extSteps.push({
    step_index: bigStepIdx, type: 'GENERIC', status: 'DONE', created_at: '2026-12-02T10:01:00Z',
    content: `The tool's output was truncated. You can find the full output at ${extOutFile}.`,
    media,
  })
  // Follow with 500 small single-item steps -> saved.tail includes all 500 + the entire 201-item seq group = 701 items (> 632)!
  for (let i = 0; i < 500; i++) {
    const idx = bigStepIdx + 1 + i
    extSteps.push({
      step_index: idx, type: i % 2 === 0 ? 'USER_INPUT' : 'PLANNER_RESPONSE', source: 'USER_EXPLICIT', status: 'DONE',
      created_at: '2026-12-02T10:02:00Z', content: `tail-${i}`,
    })
  }
  const fileExt = join(logsExt, 'transcript_full.jsonl')
  writeFileSync(fileExt, extSteps.map((s) => JSON.stringify(s)).join('\n') + '\n')

  writeSummaryRows(agyDir, [
    { id: idTip, status: 'CASCADE_RUN_STATUS_IDLE', stepCount: tipSteps.length, title: 'Tip Session' },
    { id: idExt, status: 'CASCADE_RUN_STATUS_IDLE', stepCount: extSteps.length, title: 'Ext >632 Tail' },
  ])

  // Advance Date.now by +5s so files satisfy RACY_SEC_MS (settled=true) cleanly on APFS.
  const origNow = Date.now
  const settledNow = origNow() + 5000
  t.mock.method(Date, 'now', () => settledNow)

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({ agyBin: join(home, 'missing'), agyDir, home, socketPath: node.path, refreshMs: 0, watchPollMs: 5000, log: () => {} })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  // Subcase A: watch -> seed rollingTails (no cold tip while watched) -> unwatch -> append -> items() hits rollingTails and saves tip!
  const sidTip = `agy-${idTip}`
  await node.peer.call('session.watch', { session_id: sidTip, since_seq: 0 })
  await node.peer.call('session.items', { session_id: sidTip, turns: 10, lazy_images: true })
  assert.equal(runtime._debugStats().coldTipCount, 0, 'watched session should not save cold tip yet')

  await node.peer.call('session.unwatch', { session_id: sidTip })
  appendFileSync(fileTip, JSON.stringify({
    step_index: tipSteps.length, type: 'PLANNER_RESPONSE', status: 'DONE', created_at: '2026-12-02T10:05:00Z', content: 'after-unwatch',
  }) + '\n')
  writeSummaryRows(agyDir, [
    { id: idTip, status: 'CASCADE_RUN_STATUS_IDLE', stepCount: tipSteps.length + 1, title: 'Tip Session' },
    { id: idExt, status: 'CASCADE_RUN_STATUS_IDLE', stepCount: extSteps.length, title: 'Ext >632 Tail' },
  ])
  const settledNow2 = origNow() + 10_000
  t.mock.method(Date, 'now', () => settledNow2)

  const rolled = await node.peer.call('session.items', { session_id: sidTip, turns: 10, lazy_images: true })
  assert.equal(rolled.items.findLast((it) => it.kind === 'text')?.text, 'after-unwatch')
  assert.ok(runtime._debugStats().coldTipCount >= 1, 'rollingTails hit on unwatched settled session must refresh coldHistory.saveTip')

  const meter = installIoMeter(t, agyDir)
  meter.reset()
  const probe = await node.peer.call('session.items', { session_id: sidTip, after_seq: rolled.to_seq, lazy_images: true })
  assert.equal(probe.items.length, 0)
  assert.equal(meter.stats.transcriptOpens, 0, 'subsequent after_seq tail probe must hit refreshed coldHistory tip with 0 file opens')
  assert.equal(meter.stats.transcriptBytesRead, 0)

  // Subcase B: cold >1MiB session with 701-item saved.tail (> 632) hydrates external output.txt at saved.tail[0]!
  const sidExt = `agy-${idExt}`
  await node.peer.call('session.items', { session_id: sidExt, turns: 10, lazy_images: true })
  meter.reset()
  const targetSeq = bigStepIdx + 1
  const fromColdTail = await node.peer.call('session.items', { session_id: sidExt, from_seq: targetSeq, through_seq: targetSeq, lazy_images: true })
  assert.equal(meter.stats.transcriptOpens, 0, 'from_seq/through_seq inside 701-item saved.tail must hit coldHistory tail with 0 transcript opens')
  const toolRes = fromColdTail.items.find((it) => it.kind === 'tool_result' && it.seq === targetSeq)
  assert.ok(toolRes, 'expected tool_result at saved.tail[0]')
  assert.equal(toolRes.full_size, 12345, 'collectTailExtFiles must cover exact saved.tail items even beyond 632 items')
})
