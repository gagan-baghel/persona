import assert from 'node:assert/strict'
import fs, {
  appendFileSync,
  closeSync,
  mkdirSync,
  mkdtempSync,
  openSync,
  readFileSync,
  rmSync,
  statSync,
  truncateSync,
  utimesSync,
  writeFileSync,
  writeSync,
} from 'node:fs'
import fsPromises from 'node:fs/promises'
import { syncBuiltinESMExports } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { page } from '../../runtime-sdk/index.js'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { coldTailPage, createColdHistoryCache } from '../lib/cold-history.js'
import {
  SAMPLED_VERIFY_MIN_BYTES,
  captureTranscriptCursor,
  clearCheckpointIndexes,
  clearPagingBrain,
  getCheckpointIndex,
  hasCachedTranscript,
  pinPagingBrain,
  protectBrainDir,
  readTranscript,
  readTranscriptAsync,
  readTranscriptDeltaAsync,
  readTranscriptDeltaSync,
  releaseColdTranscriptCaches,
  setSampledVerifyMinBytes,
  stepsToItems,
} from '../lib/map.js'
import { createAgyRuntime } from '../lib/runtime.js'

const line = (step) => JSON.stringify(step) + '\n'

function makeStep(index, content, extra = {}) {
  return {
    step_index: index,
    type: 'PLANNER_RESPONSE',
    source: 'MODEL',
    status: 'DONE',
    created_at: `2026-12-05T${String(Math.floor(index / 3600) % 24).padStart(2, '0')}:${String(Math.floor(index / 60) % 60).padStart(2, '0')}:${String(index % 60).padStart(2, '0')}Z`,
    content,
    ...extra,
  }
}

function writeBulkLines(file, count, makeLine) {
  const fd = openSync(file, 'w')
  try {
    let buf = ''
    for (let i = 0; i < count; i++) {
      buf += makeLine(i)
      if (buf.length >= 1 << 20) {
        writeSync(fd, buf)
        buf = ''
      }
    }
    if (buf) writeSync(fd, buf)
  } finally {
    closeSync(fd)
  }
}

function writeSummaryDB(agyDir, entries) {
  const db = new DatabaseSync(join(agyDir, 'conversation_summaries.db'))
  db.exec('CREATE TABLE IF NOT EXISTS conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
  const stmt = db.prepare('INSERT OR REPLACE INTO conversation_summaries VALUES (?, ?, 0, 0, ?, ?, ?, ?)')
  for (const e of entries) {
    stmt.run(
      e.rawId,
      e.status ?? 'CASCADE_RUN_STATUS_IDLE',
      e.stepCount,
      e.title ?? 'Test Session',
      '[]',
      e.modified ?? '2026-12-05T10:00:00Z',
    )
  }
  db.close()
}

function installIoMeter(t, rootDir) {
  const stats = { opens: 0, reads: 0, readFiles: 0, bytesRead: 0 }
  const trackedFds = new Set()
  let insideReadFile = 0
  const isTarget = (p) => typeof p === 'string' && p.startsWith(rootDir) && /transcript(?:_full)?\.jsonl$/.test(p)

  const origOpenSync = fs.openSync
  const origCloseSync = fs.closeSync
  const origReadSync = fs.readSync
  const origReadFileSync = fs.readFileSync
  const origOpenAsync = fsPromises.open
  const origReadFileAsync = fsPromises.readFile

  fs.openSync = function (p, ...args) {
    const fd = origOpenSync.call(this, p, ...args)
    if (isTarget(p) && insideReadFile === 0) {
      stats.opens++
      trackedFds.add(fd)
    }
    return fd
  }
  fs.closeSync = function (fd, ...args) {
    trackedFds.delete(fd)
    return origCloseSync.call(this, fd, ...args)
  }
  fs.readSync = function (fd, ...args) {
    const n = origReadSync.call(this, fd, ...args)
    if (trackedFds.has(fd) && n > 0) {
      stats.reads++
      stats.bytesRead += n
    }
    return n
  }
  fs.readFileSync = function (p, ...args) {
    const hit = isTarget(p)
    if (hit) insideReadFile++
    try {
      const out = origReadFileSync.call(this, p, ...args)
      if (hit) {
        stats.readFiles++
        stats.bytesRead += Buffer.isBuffer(out) ? out.length : Buffer.byteLength(String(out))
      }
      return out
    } finally {
      if (hit) insideReadFile--
    }
  }
  fsPromises.open = async function (p, ...args) {
    const fh = await origOpenAsync.call(this, p, ...args)
    if (isTarget(p)) {
      stats.opens++
      const origRead = fh.read.bind(fh)
      fh.read = async function (...rargs) {
        const res = await origRead(...rargs)
        if (res?.bytesRead > 0) {
          stats.reads++
          stats.bytesRead += res.bytesRead
        }
        return res
      }
    }
    return fh
  }
  fsPromises.readFile = async function (p, ...args) {
    const out = await origReadFileAsync.call(this, p, ...args)
    if (isTarget(p)) {
      stats.readFiles++
      stats.bytesRead += Buffer.isBuffer(out) ? out.length : Buffer.byteLength(String(out))
    }
    return out
  }
  syncBuiltinESMExports()
  t.after(() => {
    fs.openSync = origOpenSync
    fs.closeSync = origCloseSync
    fs.readSync = origReadSync
    fs.readFileSync = origReadFileSync
    fsPromises.open = origOpenAsync
    fsPromises.readFile = origReadFileAsync
    syncBuiltinESMExports()
  })
  return {
    stats,
    reset() {
      stats.opens = 0
      stats.reads = 0
      stats.readFiles = 0
      stats.bytesRead = 0
    },
  }
}

function installFakeNow(t, initialMs) {
  const origNow = Date.now
  let current = initialMs
  Date.now = () => current
  t.after(() => { Date.now = origNow })
  return {
    get: () => current,
    set: (ms) => { current = ms },
    advance: (ms) => { current += ms },
  }
}

test('Part 1: O(1) sampled interior anchor verification (<36 KiB per verify, cross-cursor sharing, 1-byte milestone tamper detection, and real >10 MiB smoke)', { timeout: 30_000 }, async (t) => {
  const root = mkdtempSync(join(tmpdir(), 'agy-sampled-verify-'))
  t.after(() => {
    setSampledVerifyMinBytes(SAMPLED_VERIFY_MIN_BYTES)
    rmSync(root, { recursive: true, force: true })
  })

  // A. Real >10 MiB transcript with default 8 MiB SAMPLED_VERIFY_MIN_BYTES threshold.
  const brain = join(root, 'huge-10m')
  const logs = join(brain, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const file = join(logs, 'transcript_full.jsonl')
  const pad = 'a'.repeat(4000)
  const initialCount = 2600 // ~10.8 MiB (> 8 MiB SAMPLED_VERIFY_MIN_BYTES)
  writeBulkLines(file, initialCount, (i) => line(makeStep(i, `step-${i}-${pad}`)))
  const st0 = statSync(file, { bigint: true })
  const initSize = Number(st0.size)
  assert.ok(initSize > 10 * 1024 * 1024, `expected >10 MiB file, got ${initSize}`)

  const clock = installFakeNow(t, Math.max(Number(st0.mtimeMs), Number(st0.ctimeMs)) + 5_000)
  const meter = installIoMeter(t, root)

  const initial = await readTranscriptAsync(brain, true)
  assert.equal(initial.steps.length, initialCount)
  let deltaCursorA = captureTranscriptCursor(initial, 32, 256 * 1024)
  let deltaCursorB = captureTranscriptCursor(initial, 32, 256 * 1024)
  assert.ok(deltaCursorA && deltaCursorB)

  // 1. Perform 80 appends (crossing SAMPLED_VERIFY_EVERY_APPENDS = 64!) via readTranscriptAsync.
  let totalDeltaBytes = 0
  let totalReadBytes = 0
  let maxSingleVerifyRead = 0
  for (let k = 0; k < 80; k++) {
    const added = line(makeStep(initialCount + k, `append-${k}`))
    totalDeltaBytes += Buffer.byteLength(added)
    appendFileSync(file, added)
    const st = statSync(file, { bigint: true })
    clock.set(Math.max(Number(st.mtimeMs), Number(st.ctimeMs)) + 100)
    meter.reset()
    const next = await readTranscriptAsync(brain, true)
    assert.equal(next.steps.length, initialCount + k + 1)
    assert.equal(meter.stats.readFiles, 0, `append ${k} must never trigger full file read`)
    totalReadBytes += meter.stats.bytesRead
    if (k === 64) {
      // Periodic sampled verification fired on the 65th append: must be O(1) <= 36 KiB + delta!
      maxSingleVerifyRead = meter.stats.bytesRead - Buffer.byteLength(added)
      assert.ok(maxSingleVerifyRead <= 36 * 1024, `periodic sampled verify read ${maxSingleVerifyRead} B (expected <= 36 KiB)`)
      assert.ok(meter.stats.reads <= 9, `periodic sampled verify issued ${meter.stats.reads} reads (expected <= 9)`)
    }
  }
  // Check periodic verify overhead vs linear 10.8 MiB hashPrefix (which would have read > 21 MiB).
  const avgPerAppend = totalReadBytes / 80
  assert.ok(avgPerAppend < 8 * 1024, `average read across 80 appends must stay O(anchor+delta), got ${avgPerAppend.toFixed(0)} B`)
  assert.ok(totalReadBytes - totalDeltaBytes < 80 * 4096 + 64 * 1024, `total overhead stayed bounded: ${totalReadBytes - totalDeltaBytes} B`)

  // 2. Advance deltaCursorA to tip (at unverifiedAppends > 0), then advance +15s (DEFERRED_VERIFY_IDLE_MS):
  //    deltaCursorA runs O(1) sampled verify (<= 36 KiB), then deltaCursorB inherits via targetVerifyState with 0 I/O!
  let resA = await readTranscriptDeltaAsync(brain, true, deltaCursorA)
  assert.equal(resA.kind, 'delta')
  deltaCursorA = resA.cursor
  let resB = readTranscriptDeltaSync(brain, true, deltaCursorB)
  assert.equal(resB.kind, 'delta')
  deltaCursorB = resB.cursor
  // Force both cursors to have pending unverifiedAppends so deferred verify triggers on +15s idle.
  const oneMore = line(makeStep(initialCount + 80, 'before-idle'))
  appendFileSync(file, oneMore)
  const stIdle = statSync(file, { bigint: true })
  clock.set(Math.max(Number(stIdle.mtimeMs), Number(stIdle.ctimeMs)) + 100)
  resA = await readTranscriptDeltaAsync(brain, true, deltaCursorA)
  assert.equal(resA.kind, 'delta')
  deltaCursorA = resA.cursor
  resB = readTranscriptDeltaSync(brain, true, deltaCursorB)
  assert.equal(resB.kind, 'delta')
  deltaCursorB = resB.cursor
  assert.ok(deltaCursorA.unverifiedAppends > 0 && deltaCursorB.unverifiedAppends > 0)

  // +15s idle -> deferred sampled verify on cursor A reads <= 36 KiB / <= 9 reads!
  clock.advance(15_000)
  meter.reset()
  const idleA = await readTranscriptDeltaAsync(brain, true, deltaCursorA)
  assert.equal(idleA.kind, 'unchanged')
  assert.equal(idleA.verified, true)
  assert.ok(meter.stats.bytesRead > 0 && meter.stats.bytesRead <= 36 * 1024, `deferred sampled verify read ${meter.stats.bytesRead} B`)
  assert.ok(meter.stats.reads <= 9, `deferred sampled verify used ${meter.stats.reads} reads (expected <= 9)`)
  deltaCursorA = idleA.cursor

  // Cross-cursor sharing: cursor B AND transcriptCache inherit verification with 0 I/O!
  meter.reset()
  const idleB = readTranscriptDeltaSync(brain, true, deltaCursorB)
  assert.equal(idleB.kind, 'unchanged')
  assert.equal(idleB.verified, true)
  assert.equal(meter.stats.opens, 0, 'second cursor must inherit targetVerifyState with 0 opens')
  assert.equal(meter.stats.bytesRead, 0, 'second cursor must inherit targetVerifyState with 0 bytes read')
  deltaCursorB = idleB.cursor

  // +120s time-based sampled verify on append reads <= 36 KiB + delta!
  clock.advance(125_000)
  const after120s = line(makeStep(initialCount + 81, 'after-120s'))
  appendFileSync(file, after120s)
  const st120 = statSync(file, { bigint: true })
  clock.set(Math.max(clock.get(), Math.max(Number(st120.mtimeMs), Number(st120.ctimeMs)) + 100))
  meter.reset()
  const verify120 = await readTranscriptDeltaAsync(brain, true, deltaCursorA)
  assert.equal(verify120.kind, 'delta')
  assert.equal(verify120.verified, true)
  assert.ok(meter.stats.bytesRead - Buffer.byteLength(after120s) <= 36 * 1024, `120s periodic sampled verify read ${meter.stats.bytesRead} B`)
  assert.ok(meter.stats.reads <= 9, `120s periodic sampled verify used ${meter.stats.reads} reads`)
  deltaCursorA = verify120.cursor

  // 3. Mid-file milestone 1-byte tamper detection: flip 1 byte at 4 MiB milestone (offset 4*1024*1024)
  //    keeping file size and mtime/ctime identical (same fileMeta) after an unverified append -> deferred verify MUST detect and fail closed!
  const tamperAppend = line(makeStep(initialCount + 82, 'before-tamper'))
  appendFileSync(file, tamperAppend)
  const stBeforeTamper = statSync(file, { bigint: true })
  clock.set(Math.max(Number(stBeforeTamper.mtimeMs), Number(stBeforeTamper.ctimeMs)) + 100)
  const syncedTr = await readTranscriptAsync(brain, true)
  assert.equal(syncedTr.steps.length, initialCount + 83)
  const resPreTamper = await readTranscriptDeltaAsync(brain, true, deltaCursorA)
  assert.equal(resPreTamper.kind, 'delta')
  deltaCursorA = resPreTamper.cursor
  assert.ok(deltaCursorA.unverifiedAppends > 0)

  // Flip 1 byte inside the 4 MiB interior anchor window (4 MiB + 100) while preserving size.
  const milestoneOffset = 4 * 1024 * 1024 + 100
  const rawFd = openSync(file, 'r+')
  const origByte = Buffer.alloc(1)
  try {
    fs.readSync(rawFd, origByte, 0, 1, milestoneOffset)
    const flipped = Buffer.from([origByte[0] === 0x61 ? 0x62 : 0x61]) // 'a' <-> 'b' inside JSON content string
    writeSync(rawFd, flipped, 0, 1, milestoneOffset)
  } finally {
    closeSync(rawFd)
  }
  clock.advance(15_000)
  const tamperDelta = await readTranscriptDeltaAsync(brain, true, deltaCursorA)
  assert.equal(tamperDelta.kind, 'fallback', 'tampered 4 MiB interior milestone must fail closed and trigger fallback')
  assert.equal(hasCachedTranscript(file), false, 'tampered milestone must invalidate transcriptCache')
  const rebuiltAfterTamper = await readTranscriptAsync(brain, true)
  assert.equal(rebuiltAfterTamper.steps.length, initialCount + 83)
  assert.ok(rebuiltAfterTamper.steps.some((s) => typeof s.content === 'string' && s.content.includes('b')),
    'full rebuild after tampered milestone must reflect the modified byte')

  // B. Deterministic lowered-threshold test verifying exact same-fileMeta deferred verify catches 1-byte interior milestone tamper.
  setSampledVerifyMinBytes(128 * 1024) // baseStride = 64 KiB
  const brain2 = join(root, 'tamper-same-meta')
  const logs2 = join(brain2, '.system_generated', 'logs')
  mkdirSync(logs2, { recursive: true })
  const file2 = join(logs2, 'transcript_full.jsonl')
  writeBulkLines(file2, 400, (i) => line(makeStep(i, `step-${i}-${'z'.repeat(400)}`)))
  const st2 = statSync(file2, { bigint: true })
  assert.ok(Number(st2.size) > 160 * 1024)
  clock.set(Math.max(Number(st2.mtimeMs), Number(st2.ctimeMs)) + 5_000)
  const base2 = readTranscript(brain2, true)
  const cur2 = captureTranscriptCursor(base2, 32, 256 * 1024)
  // Flip 1 byte at 64 KiB milestone + append 1 line (fastAppend accepts because 64 KiB is outside 4 KiB head/tail).
  const fd2 = openSync(file2, 'r+')
  try {
    const b = Buffer.alloc(1)
    fs.readSync(fd2, b, 0, 1, 64 * 1024 + 50)
    writeSync(fd2, Buffer.from([b[0] === 0x7a ? 0x79 : 0x7a]), 0, 1, 64 * 1024 + 50)
  } finally {
    closeSync(fd2)
  }
  appendFileSync(file2, line(makeStep(400, 'fast-append-after-tamper')))
  const st2After = statSync(file2, { bigint: true })
  clock.set(Math.max(Number(st2After.mtimeMs), Number(st2After.ctimeMs)) + 100)
  const fast2 = await readTranscriptDeltaAsync(brain2, true, cur2)
  assert.equal(fast2.kind, 'delta')
  assert.equal(fast2.verified, false)
  // Freeze file completely (identical fileMeta) and advance +15s -> sampled deferred verify catches 64 KiB milestone tamper!
  clock.advance(15_000)
  const caught2 = await readTranscriptDeltaAsync(brain2, true, fast2.cursor)
  assert.equal(caught2.kind, 'fallback', 'same-fileMeta deferred sampled verify must detect 1-byte interior milestone tamper')
})

test('Part 2: 16 MiB Never-Drop rollingTails covers ~5.6 MiB turns=15, single-pass slideBy shares refs, PR #26190 P2 wake-tick parity holds across slides, and coldHistory preserves immutability', { timeout: 30_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-rolling-16m-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')

  // 1. ColdHistoryCache: 5.6 MiB / 1,913-item turns=15 tail fits inside 8 MiB / 2,500-item cap and is immutable.
  {
    const cache = createColdHistoryCache()
    const items = []
    let seq = 1
    // Early history + 10 tool-heavy human turns (~192 items per turn = 1,920 items, ~5.7 MiB lightweight heap weight)
    const toolPad = 't'.repeat(2800) // ~5.6 KiB UTF-16 weight each
    for (let turn = 0; turn < 12; turn++) {
      items.push({ id: `${seq}#0`, seq: seq++, role: 'user', kind: 'text', text: `Human turn ${turn}` })
      for (let w = 0; w < 95; w++) {
        items.push({ id: `${seq}#0`, seq: seq++, role: 'assistant', kind: 'tool_use', tool_name: 'Bash', tool_input: { command: `cmd-${turn}-${w}` }, tool_use_id: `c_${turn}_${w}` })
        items.push({ id: `${seq}#0`, seq: seq++, role: 'user', kind: 'tool_result', tool_use_id: `c_${turn}_${w}`, text: `out-${turn}-${w} ${toolPad}` })
      }
      items.push({ id: `${seq}#0`, seq: seq++, role: 'assistant', kind: 'text', text: `Final answer ${turn}` })
    }
    const meta = { history: 'h-big-tail', toSeq: seq - 1 }
    cache.saveTail('big1', meta, { items, ...meta })
    const entry = cache.get('big1')
    assert.ok(entry && entry.tail.length >= 1913, `expected >= 1913 tail items in coldHistory, got ${entry?.tail?.length}`)
    assert.ok(entry.bytes > 4 * 1024 * 1024 && entry.bytes <= 8 * 1024 * 1024, `expected ~5-8 MiB entry bytes, got ${entry.bytes}`)
    const turns15 = coldTailPage(entry, { turns: 15 })
    assert.ok(turns15, 'coldTailPage must serve ~5.6 MiB / 1913-item turns=15 directly')
    assert.deepEqual(turns15, page(items, { turns: 15 }, meta))

    // Verify lightweight copy preserves immutability against external mutation of source items.
    const lastSrc = items[items.length - 1]
    lastSrc.text = 'MUTATED'
    assert.equal(entry.tail[entry.tail.length - 1].text, 'Final answer 11', 'coldHistory tail must be immutable')
  }

  // 2. End-to-end runtime test:
  //    (a) ~5.6 MiB / ~1,913-item turns=15 fits in 16 MiB rollingTails (would have been dropped by old 4 MiB cap!)
  //    (b) Multiple slideBy > 0 windows with automated wake ticks verify PR #26190 P2 equivalence vs full-read page()
  //    (c) >2.5 MiB single step triggers MAX_ROLLING_WINDOW_BYTES cap and Never-Drop invariant.
  const rawId = '12121212-1212-4121-8121-000000000001'
  const sid = `agy-${rawId}`
  const brainDir = join(agyDir, 'brain', rawId)
  const logsDir = join(brainDir, '.system_generated', 'logs')
  mkdirSync(logsDir, { recursive: true })
  const file = join(logsDir, 'transcript_full.jsonl')

  const toolPad = 'p'.repeat(2800)
  const allSteps = []
  let idx = 0
  // 11 human turns x ~193 steps (~2,123 steps; last 10 turns = ~1,930 items, ~5.7 MiB itemWeight)
  for (let turn = 0; turn < 11; turn++) {
    allSteps.push(makeStep(idx++, `<USER_REQUEST>\nReal human prompt ${turn}\n</USER_REQUEST>`, { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
    for (let w = 0; w < 95; w++) {
      allSteps.push(makeStep(idx++, '', {
        type: 'PLANNER_RESPONSE',
        content: '',
        tool_calls: [{ name: 'run_command', args: { CommandLine: `echo ${turn}-${w}` } }],
      }))
      allSteps.push(makeStep(idx++, `Created At: 2026-12-05T10:00:00Z\nCompleted At: 2026-12-05T10:00:00Z\nOutput:\nres-${turn}-${w} ${toolPad}`, {
        type: 'GENERIC',
      }))
    }
    allSteps.push(makeStep(idx++, `Done turn ${turn}`))
  }
  writeFileSync(file, allSteps.map(line).join(''))
  const past = new Date(Date.now() - 10_000)
  utimesSync(file, past, past)
  writeSummaryDB(agyDir, [{ rawId, stepCount: allSteps.length, title: 'Big Tail + Wake Slides' }])

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    agyBin: join(home, 'missing-agy'),
    agyDir,
    home,
    socketPath: node.path,
    refreshMs: 0,
    maxSessions: 0,
    log: () => {},
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  await node.peer.call('session.watch', { session_id: sid })
  const first15 = await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })
  assert.ok(first15.items.length >= 1900, `expected >= 1900 items for turns=15, got ${first15.items.length}`)
  const dbgInit = runtime._debugStats()
  assert.equal(dbgInit.rollingTailCount, 1, '16 MiB rollingTails must retain ~5.7 MiB turns=15 session')
  assert.ok(dbgInit.rollingTailBytes > 4 * 1024 * 1024 && dbgInit.rollingTailBytes <= 16 * 1024 * 1024,
    `expected rollingTailBytes between 4 MiB and 16 MiB, got ${dbgInit.rollingTailBytes}`)
  assert.equal(dbgInit.rollingTailBytes, dbgInit.rollingTailActualBytes)

  const meter = installIoMeter(t, agyDir)

  // Now push 32 rounds x 70 automated wake steps (= 2,240 automated steps) forcing multiple slideBy > 0 slides!
  // This pushes the last human prompt into windowBaseItems, then into slide-evicted items, and then past 2,000-item distance!
  // Check rolling-tail vs full-read equivalence at key milestones (after slide 1, slide 5, slide 15, slide 30).
  const checkPoints = new Set([0, 1, 4, 14, 29, 31])
  for (let round = 0; round < 32; round++) {
    const batch = []
    for (let k = 0; k < 70; k++) {
      if (k % 10 === 0) {
        batch.push(makeStep(idx++, `<USER_REQUEST>\n<persona-wake>Automated tick r${round}-${k}</persona-wake>\n</USER_REQUEST>`, {
          type: 'USER_INPUT',
          source: 'USER_EXPLICIT',
        }))
      } else {
        batch.push(makeStep(idx++, `Auto reply r${round}-${k} ${'w'.repeat(400)}`))
      }
    }
    allSteps.push(...batch)
    appendFileSync(file, batch.map(line).join(''))
    writeSummaryDB(agyDir, [{ rawId, stepCount: allSteps.length, title: 'Big Tail + Wake Slides', modified: `2026-12-05T10:${String(round + 1).padStart(2, '0')}:00Z` }])

    if (checkPoints.has(round)) {
      meter.reset()
      const rtTurns1 = await node.peer.call('session.items', { session_id: sid, turns: 1, lazy_images: true })
      const rtTurns15 = await node.peer.call('session.items', { session_id: sid, turns: 15, lazy_images: true })
      const rtBefore = await node.peer.call('session.items', { session_id: sid, before_seq: rtTurns1.to_seq - 5, turns: 1, lazy_images: true })
      assert.equal(meter.stats.readFiles, 0, `round ${round}: rollingTail must serve turns without full reread`)
      const dbg = runtime._debugStats()
      assert.equal(dbg.rollingTailCount, 1, `round ${round}: rollingTail must never be dropped`)
      assert.equal(dbg.rollingTailBytes, dbg.rollingTailActualBytes, `round ${round}: byte ledger must remain exact`)
      assert.ok(dbg.rollingTailBytes <= 16 * 1024 * 1024, `round ${round}: entry must stay <= 16 MiB`)

      // Compare against ground-truth full stepsToItems + page()!
      const truthMapped = stepsToItems(allSteps, { brainDir, full: false, includeMedia: true, skipCache: true, turnEnded: true })
      const truthMeta = { history: rtTurns1.history, toSeq: truthMapped.toSeq }
      assert.deepEqual(rtTurns1, page(truthMapped.items, { turns: 1 }, truthMeta), `round ${round}: turns=1 must match full-read page() identically`)
      assert.deepEqual(rtTurns15, page(truthMapped.items, { turns: 15 }, truthMeta), `round ${round}: turns=15 must match full-read page() identically`)
      assert.deepEqual(rtBefore, page(truthMapped.items, { before_seq: rtTurns1.to_seq - 5, turns: 1 }, truthMeta), `round ${round}: before_seq turns=1 must match full-read page() identically`)
    }
  }

  // Verify Never-Drop & 2 MiB window cap when a single >2.5 MiB step arrives.
  const hugeStep = makeStep(idx++, `Massive reply ${'M'.repeat(1_400_000)}`) // ~2.8 MiB UTF-16 stepWeight
  allSteps.push(hugeStep)
  appendFileSync(file, line(hugeStep))
  writeSummaryDB(agyDir, [{ rawId, stepCount: allSteps.length, title: 'Big Tail + Wake Slides', modified: '2026-12-05T11:00:00Z' }])
  const afterHuge = await node.peer.call('session.items', { session_id: sid, limit: 10, lazy_images: true })
  assert.equal(afterHuge.to_seq, allSteps.length)
  const dbgAfterHuge = runtime._debugStats()
  assert.equal(dbgAfterHuge.rollingTailCount, 1, 'Never-Drop invariant: rollingTail must survive >2.5 MiB single step')
  assert.ok(dbgAfterHuge.rollingTailBytes <= 16 * 1024 * 1024)
  assert.equal(dbgAfterHuge.rollingTailBytes, dbgAfterHuge.rollingTailActualBytes)
})

test('Part 3: Sparse step checkpoint index serves before_seq/through_seq/after_seq/session.item reading <10% of file with 100% parity, plus 2-slot pagingLeaseBrains', { timeout: 30_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-checkpoint-slice-'))
  t.after(() => {
    clearPagingBrain()
    clearCheckpointIndexes()
    rmSync(home, { recursive: true, force: true })
  })
  const agyDir = join(home, 'agy')

  // 1. Verify 2-slot pagingLeaseBrains holds 2 simultaneous leased sessions without evicting slot 1.
  {
    const dirA = join(home, 'lease-a')
    const dirB = join(home, 'lease-b')
    const dirC = join(home, 'lease-c')
    for (const [d, ch] of [[dirA, 'a'], [dirB, 'b'], [dirC, 'c']]) {
      mkdirSync(join(d, '.system_generated', 'logs'), { recursive: true })
      // ~70 MiB? No, use 10 MiB each with pinPagingBrain (tier 2) + verify both A and B survive cold ordinary eviction!
      writeBulkLines(join(d, '.system_generated', 'logs', 'transcript_full.jsonl'), 2200, (i) => line(makeStep(i, `${ch}-${i}-${ch.repeat(4200)}`)))
    }
    pinPagingBrain(dirA, 15_000)
    pinPagingBrain(dirB, 15_000)
    const trA = await readTranscriptAsync(dirA, true)
    const trB = await readTranscriptAsync(dirB, true)
    assert.ok(trA.steps.length === 2200 && trB.steps.length === 2200)
    // Release cold caches on both: both A and B are leased (2 slots!) so both must be spared!
    releaseColdTranscriptCaches(dirA, 0)
    releaseColdTranscriptCaches(dirB, 0)
    assert.equal(hasCachedTranscript(join(dirA, '.system_generated', 'logs', 'transcript_full.jsonl')), true, '2-slot pagingLease must retain slot 1 (A)')
    assert.equal(hasCachedTranscript(join(dirB, '.system_generated', 'logs', 'transcript_full.jsonl')), true, '2-slot pagingLease must retain slot 2 (B)')
    // Pinning C evicts oldest slot (A) while keeping B and C!
    pinPagingBrain(dirC, 15_000)
    releaseColdTranscriptCaches(dirA, 0)
    releaseColdTranscriptCaches(dirB, 0)
    assert.equal(hasCachedTranscript(join(dirA, '.system_generated', 'logs', 'transcript_full.jsonl')), false, '3rd lease (C) must evict oldest slot (A)')
    assert.equal(hasCachedTranscript(join(dirB, '.system_generated', 'logs', 'transcript_full.jsonl')), true, '2nd slot (B) must stay leased')
    clearPagingBrain()
    releaseColdTranscriptCaches(dirB, 0)
    releaseColdTranscriptCaches(dirC, 0)
  }

  // 2. Sparse step checkpoint index on an 11,500-step (~23 checkpoint blocks, >16 MiB) transcript:
  //    Evict transcriptCache + itemsCache, then query historical before_seq, before_seq+turns, from..through, after_seq, and session.item.
  //    Each query must read < 10% of the file and match full-read output 100%!
  const rawId = '34343434-3434-4343-8343-000000000001'
  const sid = `agy-${rawId}`
  const brainDir = join(agyDir, 'brain', rawId)
  const logsDir = join(brainDir, '.system_generated', 'logs')
  mkdirSync(logsDir, { recursive: true })
  const file = join(logsDir, 'transcript_full.jsonl')

  const stepCount = 11500 // 23 checkpoint blocks (stride 512) -> 2 blocks = 8.7% < 10%
  const steps = []
  const pad = 'k'.repeat(2000)
  for (let i = 0; i < stepCount; i++) {
    if (i % 40 === 0) {
      steps.push(makeStep(i, `<USER_REQUEST>\nCheckpoint user question ${i}\n</USER_REQUEST>`, { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
    } else if (i % 4 === 1) {
      steps.push(makeStep(i, `Working step ${i}`, {
        type: 'PLANNER_RESPONSE',
        tool_calls: [{ name: 'run_command', args: { CommandLine: `echo step-${i}` } }],
      }))
    } else if (i % 4 === 2) {
      steps.push(makeStep(i, `Created At: 2026-12-05T10:00:00Z\nCompleted At: 2026-12-05T10:00:00Z\nOutput:\nout-${i} ${pad}`, {
        type: 'GENERIC',
      }))
    } else {
      steps.push(makeStep(i, `Assistant reply ${i} ${pad}`))
    }
  }
  writeFileSync(file, steps.map(line).join(''))
  const fileSize = statSync(file).size
  assert.ok(fileSize > 16 * 1024 * 1024, `expected >16 MiB fixture, got ${fileSize}`)
  const past = new Date(Date.now() - 10_000)
  utimesSync(file, past, past)
  const stCp = statSync(file, { bigint: true })
  const clockCp = installFakeNow(t, Math.max(Number(stCp.mtimeMs), Number(stCp.ctimeMs)) + 5_000)
  writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Checkpoint Session' }])

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    agyBin: join(home, 'missing-agy'),
    agyDir,
    home,
    socketPath: node.path,
    refreshMs: 0,
    maxSessions: 0,
    log: () => {},
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  // Initial load builds rollingTails + sparse checkpoint index.
  const initial = await node.peer.call('session.items', { session_id: sid, turns: 5, lazy_images: true })
  const cpIdx = getCheckpointIndex(file)
  assert.ok(cpIdx && cpIdx.blocks.length >= 22, `expected >= 22 sparse checkpoint blocks, got ${cpIdx?.blocks?.length}`)

  // Compute full ground truth via sync stepsToItems (separate read before eviction).
  const fullMapped = stepsToItems(steps, { brainDir, full: false, includeMedia: true, skipCache: true, turnEnded: true })
  const fullMeta = { history: initial.history, toSeq: fullMapped.toSeq }

  // Force eviction from transcriptCache & itemsCache so historical queries MUST use sparse checkpoint byte slices!
  clearPagingBrain()
  releaseColdTranscriptCaches(brainDir, 0)
  assert.equal(hasCachedTranscript(file), false)

  const meter = installIoMeter(t, agyDir)

  // A fresh reader shares the sparse file index but has no local rolling or cold tail.
  const reader = await startFakeNode(t)
  const fresh = createAgyRuntime({
    agyBin: join(home, 'missing-agy'), agyDir, home, socketPath: reader.path,
    refreshMs: 0, maxSessions: 0, log: () => {},
  })
  t.after(() => fresh.stop())
  fresh.start()
  await reader.ready
  for (const [query, blockCount] of [
    [{ turns: 2, fold_work: true, lazy_images: true }, 1],
    [{ turns: 10 }, 2],
    [{ limit: 500 }, 2],
  ]) {
    meter.reset()
    const newest = await reader.peer.call('session.items', { session_id: sid, ...query })
    assert.deepEqual(newest, page(fullMapped.items, query, fullMeta))
    assert.equal(meter.stats.bytesRead, fileSize - cpIdx.blocks.at(-blockCount).byteOffset,
      `read only the last ${blockCount} block(s) for ${JSON.stringify(query)}`)
  }

  // (a) Historical before_seq with limit=80 (mid-file around seq 4300, strictly outside rollingTail).
  meter.reset()
  const pBefore = await node.peer.call('session.items', { session_id: sid, before_seq: 4300, limit: 80, lazy_images: true })
  assert.deepEqual(pBefore, page(fullMapped.items, { before_seq: 4300, limit: 80 }, fullMeta))
  assert.equal(meter.stats.readFiles, 0, 'checkpoint before_seq must not read whole file')
  assert.ok(meter.stats.bytesRead > 0 && meter.stats.bytesRead < fileSize * 0.10,
    `checkpoint before_seq must read <10% of file (read ${meter.stats.bytesRead} / ${fileSize} B = ${(100 * meter.stats.bytesRead / fileSize).toFixed(1)}%)`)

  // (b) Historical before_seq with turns=2 (spanning a 512-step checkpoint boundary at 4096!).
  meter.reset()
  const pBeforeTurns = await node.peer.call('session.items', { session_id: sid, before_seq: 4130, turns: 2, lazy_images: true })
  assert.deepEqual(pBeforeTurns, page(fullMapped.items, { before_seq: 4130, turns: 2 }, fullMeta))
  assert.ok(meter.stats.bytesRead < fileSize * 0.10, `checkpoint before_seq+turns read ${(100 * meter.stats.bytesRead / fileSize).toFixed(1)}%`)

  // (c) Historical from_seq..through_seq.
  meter.reset()
  const pThrough = await node.peer.call('session.items', { session_id: sid, from_seq: 2200, through_seq: 2280, lazy_images: true })
  assert.deepEqual(pThrough, page(fullMapped.items, { from_seq: 2200, through_seq: 2280 }, fullMeta))
  assert.ok(meter.stats.bytesRead < fileSize * 0.10, `checkpoint from..through read ${(100 * meter.stats.bytesRead / fileSize).toFixed(1)}%`)

  // (d) Historical session.item lookup at single block (~1/23 = ~4.3% of file!).
  const midItem = fullMapped.items.find((it) => it.seq === 4100 && it.kind === 'text')
  assert.ok(midItem)
  meter.reset()
  const gotItem = await node.peer.call('session.item', { session_id: sid, item_id: midItem.id })
  const truthItem = stepsToItems(steps, { brainDir, full: true, includeMedia: true, skipCache: true, turnEnded: true, targetItemId: midItem.id }).items[0]
  assert.deepEqual(gotItem, truthItem)
  assert.ok(meter.stats.bytesRead < fileSize * 0.06, `checkpoint session.item read ${(100 * meter.stats.bytesRead / fileSize).toFixed(1)}% (expected <6%)`)

  // (e) After appending new steps at the tail, prefix before_seq STILL uses checkpoint slice with <10% disk read!
  const appended = makeStep(stepCount, 'new-tail-step')
  steps.push(appended)
  appendFileSync(file, line(appended))
  const stCpApp = statSync(file, { bigint: true })
  clockCp.set(Math.max(clockCp.get(), Math.max(Number(stCpApp.mtimeMs), Number(stCpApp.ctimeMs)) + 5_000))
  writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Checkpoint Session', modified: '2026-12-05T10:05:00Z' }])
  meter.reset()
  const pBeforeAfterAppend = await node.peer.call('session.items', { session_id: sid, before_seq: 4300, limit: 80, lazy_images: true })
  assert.deepEqual(pBeforeAfterAppend, page(fullMapped.items, { before_seq: 4300, limit: 80 }, fullMeta))
  assert.ok(meter.stats.bytesRead < fileSize * 0.10, `checkpoint before_seq after append read ${(100 * meter.stats.bytesRead / fileSize).toFixed(1)}%`)

  // (f) Truncation invalidates checkpoint index fail-closed.
  const firstTen = steps.slice(0, 10)
  writeFileSync(file, firstTen.map(line).join(''))
  writeSummaryDB(agyDir, [{ rawId, stepCount: 10, title: 'Checkpoint Session', modified: '2026-12-05T10:10:00Z' }])
  const afterTrunc = await node.peer.call('session.items', { session_id: sid, limit: 20, lazy_images: true })
  assert.equal(afterTrunc.to_seq, 10)
  assert.equal(getCheckpointIndex(file), undefined, 'truncation must invalidate sparse checkpoint index')

  // 3. 4 concurrent huge active sessions (each >9 MiB, ~5.5 MiB turns=15 tail) receive live appends without thrashing!
  const concurrentIds = [
    '34343434-3434-4343-8343-000000000011',
    '34343434-3434-4343-8343-000000000012',
    '34343434-3434-4343-8343-000000000013',
    '34343434-3434-4343-8343-000000000014',
  ]
  const concurrentFiles = []
  const concurrentPad = 'c'.repeat(2800)
  for (const cid of concurrentIds) {
    const cLogs = join(agyDir, 'brain', cid, '.system_generated', 'logs')
    mkdirSync(cLogs, { recursive: true })
    const cf = join(cLogs, 'transcript_full.jsonl')
    // 16 turns x 200 steps = 3,200 steps (~9.5 MiB on disk, ~5.5 MiB last 10 turns)
    writeBulkLines(cf, 3200, (i) =>
      i % 200 === 0
        ? line(makeStep(i, `<USER_REQUEST>\nConcurrent prompt ${i}\n</USER_REQUEST>`, { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
        : line(makeStep(i, `Concurrent reply ${i} ${concurrentPad}`)),
    )
    utimesSync(cf, past, past)
    concurrentFiles.push(cf)
  }
  writeSummaryDB(agyDir, [
    { rawId, stepCount: 10, title: 'Checkpoint Session', modified: '2026-12-05T10:10:00Z' },
    ...concurrentIds.map((cid) => ({ rawId: cid, stepCount: 3200, title: `Huge ${cid.slice(-2)}` })),
  ])
  for (const cid of concurrentIds) {
    await node.peer.call('session.watch', { session_id: `agy-${cid}` })
    await node.peer.call('session.items', { session_id: `agy-${cid}`, turns: 15, lazy_images: true })
  }
  const dbg4Init = runtime._debugStats()
  assert.ok(dbg4Init.rollingTailCount >= 4, `all 4 huge sessions must fit in 96 MiB rollingTails, got ${dbg4Init.rollingTailCount}`)
  assert.ok(dbg4Init.rollingTailBytes <= 96 * 1024 * 1024)
  // Now append 1 step to all 4 and refresh turns=15 across all 4: ZERO full-file rereads!
  meter.reset()
  for (let i = 0; i < concurrentIds.length; i++) {
    appendFileSync(concurrentFiles[i], line(makeStep(3200, `live-append-${i}`)))
  }
  writeSummaryDB(agyDir, [
    { rawId, stepCount: 10, title: 'Checkpoint Session', modified: '2026-12-05T10:10:00Z' },
    ...concurrentIds.map((cid) => ({ rawId: cid, stepCount: 3201, title: `Huge ${cid.slice(-2)}`, modified: '2026-12-05T10:15:00Z' })),
  ])
  for (let i = 0; i < concurrentIds.length; i++) {
    const res = await node.peer.call('session.items', { session_id: `agy-${concurrentIds[i]}`, turns: 15, lazy_images: true })
    assert.ok(res.items.some((it) => it.text === `live-append-${i}`))
  }
  assert.equal(meter.stats.readFiles, 0, '4 concurrent huge active sessions must refresh via O(delta) rollingTails with 0 full rereads')
  assert.ok(meter.stats.bytesRead < 256 * 1024, `4 concurrent huge refreshes read only ${meter.stats.bytesRead} B`)
})

test('Part 4: 4-tier priority queue preempts before_seq/backfill with interactive turns, and incremental navHighlightIndex serves user_inputs+compact_events O(delta)', { timeout: 30_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-prio-nav-'))
  t.after(() => {
    clearPagingBrain()
    rmSync(home, { recursive: true, force: true })
  })
  const agyDir = join(home, 'agy')

  // 1. 4-tier priority queue test:
  //    - Block activeHugeReads === 1 with a >16 MiB backfill read (prio=0).
  //    - Queue BOTH a >16 MiB before_seq (prio=2) waiter AND a >16 MiB interactive turns=15 (prio=3) waiter:
  //      interactive (3) MUST be dispatched strictly before high/before_seq (2)!
  //    - Simultaneously, a rollingTail-cached interactive turns=15 (isHuge=false) completes IMMEDIATELY while activeHugeReads === 1!
  {
    const idBg = '40404040-4040-4040-8040-000000000001'
    const idBefore = '40404040-4040-4040-8040-000000000002'
    const idInter = '40404040-4040-4040-8040-000000000003'
    const idWarm = '40404040-4040-4040-8040-000000000004'

    const makeHugeFile = (id, count = 4200) => {
      const logs = join(agyDir, 'brain', id, '.system_generated', 'logs')
      mkdirSync(logs, { recursive: true })
      const f = join(logs, 'transcript_full.jsonl')
      const pad = 'h'.repeat(4200)
      writeBulkLines(f, count, (i) =>
        i % 100 === 0
          ? line(makeStep(i, `<USER_REQUEST>\nPrompt ${i}\n</USER_REQUEST>`, { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
          : line(makeStep(i, `Reply ${i} ${pad}`)),
      )
      const past = new Date(Date.now() - 10_000)
      utimesSync(f, past, past)
      return f
    }
    const fBg = makeHugeFile(idBg, 4200) // >17 MiB
    const fBefore = makeHugeFile(idBefore, 4200) // >17 MiB
    const fInter = makeHugeFile(idInter, 4200) // >17 MiB
    const fWarm = makeHugeFile(idWarm, 4200) // >17 MiB
    assert.ok(statSync(fBg).size > 16 * 1024 * 1024)
    writeSummaryDB(agyDir, [
      { rawId: idBg, stepCount: 4200 },
      { rawId: idBefore, stepCount: 4200 },
      { rawId: idInter, stepCount: 4200 },
      { rawId: idWarm, stepCount: 4200 },
    ])

    const node = await startFakeNode(t)
    const runtime = createAgyRuntime({
      agyBin: join(home, 'missing-agy'),
      agyDir,
      home,
      socketPath: node.path,
      refreshMs: 0,
      maxSessions: 0,
      log: () => {},
    })
    t.after(() => runtime.stop())
    runtime.start()
    await node.ready

    // Warm idWarm into rollingTails and append 1 new line so it has a live delta to read while bg holds activeHugeReads === 1.
    await node.peer.call('session.watch', { session_id: `agy-${idWarm}` })
    await node.peer.call('session.items', { session_id: `agy-${idWarm}`, turns: 5, lazy_images: true })
    appendFileSync(fWarm, line(makeStep(4200, 'warm-delta-while-huge-blocked')))
    writeSummaryDB(agyDir, [
      { rawId: idBg, stepCount: 4200 },
      { rawId: idBefore, stepCount: 4200 },
      { rawId: idInter, stepCount: 4200 },
      { rawId: idWarm, stepCount: 4201, modified: '2026-12-05T10:01:00Z' },
    ])

    // Hold fBg's readFile open to keep activeHugeReads === 1 and record dispatch order for fBefore vs fInter.
    const bgEntered = Promise.withResolvers()
    const bgRelease = Promise.withResolvers()
    const dispatchOrder = []
    const origReadFile = fsPromises.readFile
    fsPromises.readFile = async function (p, ...args) {
      if (p === fBg) {
        bgEntered.resolve()
        await bgRelease.promise
      } else if (p === fBefore) {
        dispatchOrder.push('before_seq')
      } else if (p === fInter) {
        dispatchOrder.push('interactive')
      }
      return origReadFile.call(this, p, ...args)
    }
    syncBuiltinESMExports()
    t.after(() => {
      bgRelease.resolve()
      fsPromises.readFile = origReadFile
      syncBuiltinESMExports()
    })

    const bgPromise = node.peer.call('session.items', { session_id: `agy-${idBg}`, after_seq: 0, limit: 500, lazy_images: true })
    let beforePromise
    let interPromise
    try {
      await bgEntered.promise

      // While activeHugeReads === 1 on fBg:
      // 1) Rolling-tail delta on fWarm (isHuge=false, interactive=3) MUST return immediately!
      const warmRes = await node.peer.call('session.items', { session_id: `agy-${idWarm}`, turns: 5, lazy_images: true })
      const lastNonDur = [...warmRes.items].reverse().find((it) => it.kind !== 'turn_duration')
      assert.equal(lastNonDur?.text, 'warm-delta-while-huge-blocked')

      // 2) Queue before_seq (prio=2) FIRST, then interactive turns=15 (prio=3) SECOND.
      beforePromise = node.peer.call('session.items', { session_id: `agy-${idBefore}`, before_seq: 2000, limit: 80, lazy_images: true })
      await new Promise((r) => setTimeout(r, 20))
      interPromise = node.peer.call('session.items', { session_id: `agy-${idInter}`, turns: 15, lazy_images: true })
      await new Promise((r) => setTimeout(r, 20))
    } finally {
      bgRelease.resolve()
    }
    const [bgOut, beforeOut, interOut] = await Promise.all([bgPromise, beforePromise, interPromise])
    assert.ok(bgOut.items.length > 0 && beforeOut.items.length > 0 && interOut.items.length > 0)
    assert.deepEqual(dispatchOrder, ['interactive', 'before_seq'],
      `interactive (3) must preempt queued before_seq (2), got order: ${JSON.stringify(dispatchOrder)}`)
  }

  // 2. Incremental navHighlightIndex + exact wire contract test (all 4 meta_only x highlights combinations + O(delta) append).
  {
    const rawId = '50505050-5050-4050-8050-000000000001'
    const sid = `agy-${rawId}`
    const brainDir = join(agyDir, 'brain', rawId)
    const logsDir = join(brainDir, '.system_generated', 'logs')
    mkdirSync(logsDir, { recursive: true })
    const file = join(logsDir, 'transcript_full.jsonl')

    const steps = [
      // Turn 1: Human prompt + non-highlight tool + decision AskUserQuestion + owner answer + final reply
      makeStep(0, '<USER_REQUEST>\nFirst human prompt\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }),
      makeStep(1, 'Checking files', {
        type: 'PLANNER_RESPONSE',
        tool_calls: [{ name: 'run_command', args: { CommandLine: 'ls -la' } }],
      }),
      makeStep(2, `Created At: 2026-12-05T10:00:02Z\nCompleted At: 2026-12-05T10:00:02Z\nOutput:\n${'big-bash-out '.repeat(200)}`, { type: 'GENERIC' }),
      makeStep(3, '', {
        type: 'PLANNER_RESPONSE',
        tool_calls: [{ name: 'ask_question', args: { questions: [{ question: 'Pick A or B?', options: ['A', 'B'] }] } }],
      }),
      makeStep(4, 'Created At: 2026-12-05T10:00:04Z\nCompleted At: 2026-12-05T10:00:04Z\nOutput:\nThe user answered: A', { type: 'GENERIC' }),
      makeStep(5, 'Applied option A cleanly.'),
      // Turn 2: Automated supervision prompt + notify_user + task_review(needs_user) + supervision_finish(user)
      makeStep(6, '<USER_REQUEST>\n<persona-context kind="supervise">{"state":"supervise","level":"user"}</persona-context>\nSupervision check\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }),
      makeStep(7, '', {
        type: 'PLANNER_RESPONSE',
        tool_calls: [
          { name: 'mcp_persona_notify_user', args: { message: 'Heads up' } },
          { name: 'mcp_persona_task_review', args: { verdict: 'needs_user', user_check: true } },
        ],
      }),
      makeStep(8, 'Created At: 2026-12-05T10:00:08Z\nCompleted At: 2026-12-05T10:00:08Z\nOutput:\n{"ok":true}', { type: 'GENERIC' }),
      makeStep(9, 'Created At: 2026-12-05T10:00:09Z\nCompleted At: 2026-12-05T10:00:09Z\nOutput:\n{"background":false}', { type: 'GENERIC' }),
      makeStep(10, '', {
        type: 'PLANNER_RESPONSE',
        tool_calls: [{ name: 'mcp_persona_supervision_finish', args: { visibility: 'user' } }],
      }),
      makeStep(11, 'Created At: 2026-12-05T10:00:11Z\nCompleted At: 2026-12-05T10:00:11Z\nOutput:\n{"visibility":"user"}', { type: 'GENERIC' }),
      makeStep(12, 'Supervision completed.'),
      // Turn 3: Second human prompt + pending non-highlight Bash tool call
      makeStep(13, '<USER_REQUEST>\nSecond human prompt\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }),
      makeStep(14, 'Running deploy', {
        type: 'PLANNER_RESPONSE',
        tool_calls: [{ name: 'run_command', args: { CommandLine: 'deploy --dry-run' } }],
      }),
      makeStep(15, 'Created At: 2026-12-05T10:00:15Z\nCompleted At: 2026-12-05T10:00:15Z\nOutput:\nok', { type: 'GENERIC' }),
      makeStep(16, 'Deploy dry-run succeeded.'),
    ]
    writeFileSync(file, steps.map(line).join(''))
    const past = new Date(Date.now() - 10_000)
    utimesSync(file, past, past)
    // Allow ctime to age past RACY_SUBSEC_MS (25 ms) so the initial seed records metaStable=true.
    await new Promise((r) => setTimeout(r, 35))
    writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Nav Highlights Session' }])

    const node = await startFakeNode(t)
    const runtime = createAgyRuntime({
      agyBin: join(home, 'missing-agy'),
      agyDir,
      home,
      socketPath: node.path,
      refreshMs: 0,
      maxSessions: 0,
      log: () => {},
    })
    t.after(() => runtime.stop())
    runtime.start()
    await node.ready

    // Seed normal items first to inspect exact IDs and history token.
    const fullPage = await node.peer.call('session.items', { session_id: sid, limit: 200, lazy_images: true })
    const bashTool = fullPage.items.find((it) => it.kind === 'tool_use' && it.tool_name === 'Bash' && it.seq === 15)
    const starredReply = fullPage.items.find((it) => it.role === 'assistant' && it.kind === 'text' && it.seq === 6)
    assert.ok(bashTool && starredReply)
    assert.equal(runtime._debugStats().navHighlightCount, 1)
    assert.equal(runtime._debugStats().navHighlightBytes, runtime._debugStats().navHighlightActualBytes)

    const meter = installIoMeter(t, agyDir)
    meter.reset()

    // (a) meta_only: true, highlights: true + pending_tool_use_ids + starred_item_ids
    const compactMetaHi = await node.peer.call('session.items', {
      session_id: sid,
      user_inputs: true,
      compact_events: true,
      meta_only: true,
      highlights: true,
      pending_tool_use_ids: [bashTool.tool_use_id],
      starred_item_ids: [starredReply.id],
    })
    assert.equal(meter.stats.bytesRead, 0, 'warm navHighlightIndex must answer with 0 disk bytes')
    assert.equal(compactMetaHi.user_inputs_compact, true)
    assert.equal(compactMetaHi.has_more, false)
    assert.equal(compactMetaHi.history, fullPage.history)
    assert.equal(compactMetaHi.to_seq, fullPage.to_seq)
    // Verify ascending seq order
    for (let i = 1; i < compactMetaHi.items.length; i++) {
      assert.ok(compactMetaHi.items[i].seq >= compactMetaHi.items[i - 1].seq)
    }
    // Non-highlight Bash tool_result (seq 3) must NOT be in compact items, while highlight tools & placeholders MUST be present!
    assert.equal(compactMetaHi.items.some((it) => it.kind === 'tool_result' && it.seq === 3), false, 'non-highlight Bash tool_result must be omitted')
    assert.ok(compactMetaHi.items.some((it) => it.kind === 'tool_use' && it.tool_name === 'AskUserQuestion'), 'AskUserQuestion tool_use retained')
    assert.ok(compactMetaHi.items.some((it) => it.kind === 'tool_result' && it.text?.includes('The user answered: A')), 'AskUserQuestion tool_result retained')
    const taskReview = compactMetaHi.items.find((it) => it.kind === 'tool_use' && it.tool_name === 'mcp__persona__task_review')
    assert.ok(taskReview && taskReview.tool_input?.verdict === 'needs_user' && taskReview.tool_input?.user_check === true, 'task_review verdict/user_check retained')
    assert.ok(compactMetaHi.items.some((it) => it.kind === 'tool_use' && it.tool_name === 'mcp__persona__notify_user'), 'notify_user retained')
    assert.ok(compactMetaHi.items.some((it) => it.kind === 'tool_use' && it.tool_name === 'mcp__persona__supervision_finish'), 'supervision_finish retained')
    assert.ok(compactMetaHi.items.some((it) => it.kind === 'tool_use' && it.tool_use_id === bashTool.tool_use_id && it.seq === bashTool.seq), 'pending_tool_use_id placeholder emitted at exact seq')
    assert.ok(compactMetaHi.items.some((it) => it.id === starredReply.id && it.seq === starredReply.seq), 'starred_item_id placeholder emitted at exact seq')
    // Non-starred assistant answer (seq 17) must NOT be emitted when meta_only: true
    assert.equal(compactMetaHi.items.some((it) => it.role === 'assistant' && it.kind === 'text' && it.seq === 17), false, 'meta_only=true must omit unstarred assistant answers')

    // (b) meta_only: false, highlights: true -> includes compact assistant answers for Answer excerpt computation!
    const compactFullHi = await node.peer.call('session.items', {
      session_id: sid,
      user_inputs: true,
      compact_events: true,
      meta_only: false,
      highlights: true,
      pending_tool_use_ids: [bashTool.tool_use_id],
      starred_item_ids: [starredReply.id],
    })
    assert.equal(compactFullHi.user_inputs_compact, true)
    assert.ok(compactFullHi.items.some((it) => it.role === 'assistant' && it.kind === 'text' && it.text === 'Deploy dry-run succeeded.'), 'meta_only=false must include assistant answers')
    // Starred item (already included as answer!) must NOT be duplicated!
    assert.equal(compactFullHi.items.filter((it) => it.id === starredReply.id).length, 1, 'starred item already in output must not be duplicated')

    // (c) meta_only: true, highlights: false -> only user blocks (+ wakes)
    const compactMetaNoHi = await node.peer.call('session.items', {
      session_id: sid,
      user_inputs: true,
      compact_events: true,
      meta_only: true,
      highlights: false,
    })
    assert.equal(compactMetaNoHi.user_inputs_compact, true)
    assert.equal(compactMetaNoHi.items.every((it) => (it.role === 'user' && (it.kind === 'text' || it.kind === 'image')) || it.wake), true)
    assert.equal(compactMetaNoHi.items.length, 3)

    // (d) meta_only: false, highlights: false + before_seq filter
    const compactBefore = await node.peer.call('session.items', {
      session_id: sid,
      user_inputs: true,
      compact_events: true,
      meta_only: false,
      highlights: false,
      before_seq: 14,
    })
    assert.equal(compactBefore.user_inputs_compact, true)
    assert.equal(compactBefore.items.every((it) => it.seq < 14), true)
    assert.equal(compactBefore.items.some((it) => it.text?.includes('Second human prompt')), false)
    assert.ok(compactBefore.items.some((it) => it.text === 'Applied option A cleanly.'))

    // (e) Append 75 new steps (forcing slideBy > 0 in navHighlightIndex!) and verify O(delta) update!
    // First pad file > 64 KiB so fastAppend activates, wait — already test O(delta) by adding 75 steps (> ROLLING_SLIDE_STEPS = 64).
    const baseLen = steps.length
    const appendedBatch = []
    for (let k = 0; k < 75; k++) {
      const idx = baseLen + k
      if (k === 10) {
        appendedBatch.push(makeStep(idx, '<USER_REQUEST>\nThird human prompt after slide\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
      } else if (k === 70) {
        appendedBatch.push(makeStep(idx, '', {
          type: 'PLANNER_RESPONSE',
          tool_calls: [{ name: 'exit_plan_mode', args: { plan: 'Ship it' } }],
        }))
      } else if (k === 71) {
        appendedBatch.push(makeStep(idx, 'Created At: 2026-12-05T10:05:00Z\nCompleted At: 2026-12-05T10:05:00Z\nOutput:\nApproved', { type: 'GENERIC' }))
      } else {
        appendedBatch.push(makeStep(idx, `Extra step ${k} ${'e'.repeat(1200)}`))
      }
    }
    appendFileSync(file, appendedBatch.map(line).join(''))
    writeSummaryDB(agyDir, [{ rawId, stepCount: baseLen + 75, title: 'Nav Highlights Session', modified: '2026-12-05T10:06:00Z' }])
    // Evict transcriptCache so navHighlightIndex exercises its own incremental delta cursor directly!
    releaseColdTranscriptCaches(brainDir, 0)
    meter.reset()
    const afterDelta = await node.peer.call('session.items', {
      session_id: sid,
      user_inputs: true,
      compact_events: true,
      meta_only: true,
      highlights: true,
    })
    assert.equal(afterDelta.user_inputs_compact, true)
    assert.equal(afterDelta.to_seq, baseLen + 75)
    assert.equal(meter.stats.readFiles, 0, 'incremental navHighlightIndex refresh must not do a full file read')
    assert.ok(afterDelta.items.some((it) => it.text?.includes('First human prompt')), 'prefix user prompt preserved across slide')
    assert.ok(afterDelta.items.some((it) => it.text?.includes('Third human prompt after slide')), 'new user prompt indexed incrementally')
    assert.ok(afterDelta.items.some((it) => it.kind === 'tool_use' && it.tool_name === 'ExitPlanMode'), 'new ExitPlanMode tool_use indexed incrementally')
    assert.ok(afterDelta.items.some((it) => it.kind === 'tool_result' && it.text === 'Approved'), 'new ExitPlanMode tool_result indexed incrementally')
    assert.equal(runtime._debugStats().navHighlightBytes, runtime._debugStats().navHighlightActualBytes)
  }
})

test('Pass 1 regressions: P0-1 empty checkpoint block, P1-1 cross-block/unclosed turn_duration, P2-1 slim lastOwnerStep', { timeout: 30_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-pass1-cp-'))
  t.after(() => {
    clearPagingBrain()
    clearCheckpointIndexes()
    rmSync(home, { recursive: true, force: true })
  })
  const agyDir = join(home, 'agy')

  // Build 3-block (1,536-step) transcript:
  // - Block 0 (0..511): visible turns, including a 50 KiB USER_INPUT prompt (P2-1) and ending with an open PLANNER_RESPONSE reply at step 511 (seq 512)
  // - Block 1 (512..1023): 512 non-visible steps (0 visible items -> itemCount === 0, itemStartSeq === 0, itemEndSeq === 0)
  // - Block 2 (1024..1535): starts with USER_INPUT at step 1024 (seq 1025, closing Block 0's reply 512#turn_duration!),
  //   ends with an open PLANNER_RESPONSE reply at step 1535 (seq 1536)
  const rawId = '61616161-6161-4161-8161-000000000001'
  const sid = `agy-${rawId}`
  const brainDir = join(agyDir, 'brain', rawId)
  const logsDir = join(brainDir, '.system_generated', 'logs')
  mkdirSync(logsDir, { recursive: true })
  const file = join(logsDir, 'transcript_full.jsonl')

  const steps = []
  const bigPromptPad = 'Q'.repeat(50 * 1024)
  for (let i = 0; i < 1536; i++) {
    if (i === 0) {
      steps.push(makeStep(i, `<USER_REQUEST>\nHuge prompt ${bigPromptPad}\n</USER_REQUEST>`, { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
    } else if (i < 512) {
      if (i % 64 === 0) {
        steps.push(makeStep(i, `<USER_REQUEST>\nBlock0 prompt ${i}\n</USER_REQUEST>`, { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
      } else {
        steps.push(makeStep(i, `Block0 reply ${i}`))
      }
    } else if (i < 1024) {
      // Non-visible step (USER_INPUT with non-explicit source produces 0 items and preserves pendingReply!)
      steps.push(makeStep(i, '', { type: 'USER_INPUT', source: 'SYSTEM_INTERNAL' }))
    } else if (i === 1024) {
      // Closes Block 0's pendingReply at seq 512!
      steps.push(makeStep(i, `<USER_REQUEST>\nBlock2 opener closing block0 reply\n</USER_REQUEST>`, { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
    } else if (i % 64 === 0) {
      steps.push(makeStep(i, `<USER_REQUEST>\nBlock2 prompt ${i}\n</USER_REQUEST>`, { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
    } else {
      steps.push(makeStep(i, `Block2 reply ${i}`))
    }
  }
  writeFileSync(file, steps.map(line).join(''))
  const past = new Date(Date.now() - 10_000)
  utimesSync(file, past, past)
  writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Empty Block + TurnEnd' }])

  // Use fake clock slightly past ctime so metaStable === true deterministically (testing P2-2 too).
  const st0 = statSync(file, { bigint: true })
  const clock = installFakeNow(t, Math.max(Number(st0.mtimeMs), Number(st0.ctimeMs)) + 5_000)

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    agyBin: join(home, 'missing-agy'),
    agyDir,
    home,
    socketPath: node.path,
    refreshMs: 0,
    maxSessions: 0,
    log: () => {},
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  const initial = await node.peer.call('session.items', { session_id: sid, turns: 5, lazy_images: true })
  const cpIdx = getCheckpointIndex(file)
  assert.ok(cpIdx && cpIdx.blocks.length === 3, `expected 3 checkpoint blocks, got ${cpIdx?.blocks?.length}`)
  assert.equal(cpIdx.blocks[1].itemCount, 0, 'middle block must have 0 visible items')
  assert.equal(cpIdx.blocks[1].itemStartSeq, 0)
  assert.equal(cpIdx.blocks[1].itemEndSeq, 0)
  // P2-1: lastOwnerStep must NOT retain huge USER_INPUT content in checkpoint mapState!
  assert.equal(cpIdx.blocks[1].mapState.lastOwnerStep?.content, undefined, 'P2-1: lastOwnerStep in mapState must not pin prompt content')
  assert.ok(cpIdx.blocks[1].mapState.lastOwnerStep !== null, 'P2-1: slim lastOwnerStep presence preserved')
  assert.equal(cpIdx.metaStable, true, 'P2-2: checkpoint index records metaStable')

  const truthMapped = stepsToItems(steps, { brainDir, full: false, includeMedia: true, skipCache: true, turnEnded: true })
  const truthMeta = { history: initial.history, toSeq: truthMapped.toSeq }

  // Evict transcriptCache + itemsCache so all queries hit sparse checkpoint byte slices.
  clearPagingBrain()
  releaseColdTranscriptCaches(brainDir, 0)
  assert.equal(hasCachedTranscript(file), false)

  // P0-1: queries crossing the 0-item middle block MUST match full-read page() 100%!
  const queries = [
    { from_seq: 600, through_seq: 1100 },
    { from_seq: 1, through_seq: 600 },
    { from_seq: 1025, through_seq: 1060 }, // P1-1: bStart=2 > 0 where block 0's pendingReply closes at seq 1025!
    { after_seq: 0, limit: 50 },
    { after_seq: 600, limit: 50 },
    { before_seq: 800, limit: 40 },
    { before_seq: 1100, limit: 40 },
    { before_seq: 800, turns: 2 },
    { before_seq: 1060, turns: 1 }, // P1-1: bStart=2 > 0 must NOT leak orphan 512#turn_duration!
  ]
  for (const q of queries) {
    const got = await node.peer.call('session.items', { session_id: sid, ...q, lazy_images: true })
    assert.deepEqual(got, page(truthMapped.items, q, truthMeta), `checkpoint query ${JSON.stringify(q)} must match full-read page()`)
    if (q.from_seq === 1025 || q.before_seq === 1060) {
      assert.equal(got.items.some((it) => it.kind === 'turn_duration' && it.seq === 512), false,
        'P1-1: bStart > 0 must not leak cross-block orphan #turn_duration')
    }
  }

  // P1-1: Append USER_INPUT at step 1536 (seq 1537), making tailComplete === false and closing seq 1536 turn_duration!
  const closer = makeStep(1536, '<USER_REQUEST>\nClose last block reply\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' })
  steps.push(closer)
  appendFileSync(file, line(closer))
  const stApp = statSync(file, { bigint: true })
  clock.set(Math.max(clock.get(), Math.max(Number(stApp.mtimeMs), Number(stApp.ctimeMs)) + 5_000))
  writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Empty Block + TurnEnd', modified: '2026-12-05T10:20:00Z' }])

  // Refresh rollingTail so tailEntry has updated fileMeta while cpIndex stays at old byteLength (tailComplete === false), then evict transcriptCache.
  await node.peer.call('session.items', { session_id: sid, turns: 1, lazy_images: true })
  clearPagingBrain()
  releaseColdTranscriptCaches(brainDir, 0)

  const truthAfter = stepsToItems(steps, { brainDir, full: false, includeMedia: true, skipCache: true, turnEnded: true })
  const truthMetaAfter = { history: initial.history, toSeq: truthAfter.toSeq }
  const turnDur1536 = truthAfter.items.find((it) => it.kind === 'turn_duration' && it.seq === 1536)
  assert.ok(turnDur1536, 'sanity: appended USER_INPUT closes seq 1536 turn_duration')

  const throughLast = await node.peer.call('session.items', { session_id: sid, from_seq: 1500, through_seq: 1536, lazy_images: true })
  assert.deepEqual(throughLast, page(truthAfter.items, { from_seq: 1500, through_seq: 1536 }, truthMetaAfter), 'P1-1: !tailComplete through_seq touching last block must include closed seq 1536 turn_duration')
  assert.ok(throughLast.items.some((it) => it.id === turnDur1536.id))

  clearPagingBrain()
  releaseColdTranscriptCaches(brainDir, 0)
  const beforeLast = await node.peer.call('session.items', { session_id: sid, before_seq: 1537, limit: 20, lazy_images: true })
  assert.deepEqual(beforeLast, page(truthAfter.items, { before_seq: 1537, limit: 20 }, truthMetaAfter), 'P1-1: !tailComplete before_seq touching last block must include closed seq 1536 turn_duration')
  assert.ok(beforeLast.items.some((it) => it.id === turnDur1536.id))

  clearPagingBrain()
  releaseColdTranscriptCaches(brainDir, 0)
  const itemTurnDur = await node.peer.call('session.item', { session_id: sid, item_id: turnDur1536.id })
  assert.equal(itemTurnDur?.id, turnDur1536.id, 'P1-1: !tailComplete session.item on last block must find seq 1536 turn_duration')
})

test('Pass 1 regressions: P1-2 racy metaStable non-promotion + same-fileMeta hash conflict, P1/P2-4 parsedOffset < anchorStart isHuge', { timeout: 30_000 }, async (t) => {
  const root = mkdtempSync(join(tmpdir(), 'agy-pass1-verify-'))
  t.after(() => {
    setSampledVerifyMinBytes(SAMPLED_VERIFY_MIN_BYTES)
    rmSync(root, { recursive: true, force: true })
  })

  // (a) P1-2: M1 (metaStable=true) -> M2 (racy tick, shared.metaStable=false) must NOT promote metaStable to true on M2,
  //     and same-fileMeta hash conflict must fail closed immediately!
  const brain = join(root, 'racy-meta')
  const logs = join(brain, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const file = join(logs, 'transcript_full.jsonl')
  writeFileSync(file, [makeStep(0, 'alpha-0000'), makeStep(1, 'alpha-1111')].map(line).join(''))
  const st1 = statSync(file, { bigint: true })
  const clock = installFakeNow(t, Math.max(Number(st1.mtimeMs), Number(st1.ctimeMs)) + 5_000)

  const init = await readTranscriptAsync(brain, true)
  const curA = captureTranscriptCursor(init, 32, 256 * 1024)
  const curB = captureTranscriptCursor(init, 32, 256 * 1024)
  assert.equal(curA.metaStable, true)

  // Rewrite identical content so fileMeta changes from M1 -> M2, keeping fake clock inside M2's racy tick (ageMs = 2 ms < 25 ms).
  const rawBytes = readFileSync(file)
  writeFileSync(file, rawBytes)
  // Make M2 distinct even when both writes land on the same filesystem clock tick.
  const rewritten = new Date(Number(st1.mtimeMs) - 1_000)
  utimesSync(file, rewritten, rewritten)
  const st2 = statSync(file, { bigint: true })
  assert.notEqual(`${st1.mtimeNs}:${st1.ctimeNs}`, `${st2.mtimeNs}:${st2.ctimeNs}`)
  clock.set(Math.max(Number(st2.mtimeMs), Number(st2.ctimeMs)) + 2)

  // Cursor B verifies M2 inside racy tick -> targetVerifyState records { fileMeta: M2, metaStable: false }.
  const bOnM2 = readTranscriptDeltaSync(brain, true, curB)
  assert.equal(bOnM2.kind, 'unchanged')
  assert.equal(bOnM2.cursor.metaStable, false, 'M2 verified inside racy tick must stay metaStable=false')

  // Now flip 1 byte in place while keeping fake clock in M2's racy tick; cursor A (which had M1, metaStable=true)
  // MUST NOT blindly inherit metaStable=true onto M2! Even before tamper, cursor A querying M2 must re-verify (not return metaStable=true).
  const aOnM2 = await readTranscriptDeltaAsync(brain, true, curA)
  assert.equal(aOnM2.kind, 'unchanged')
  assert.equal(aOnM2.cursor.metaStable, false, 'P1-2: cursor with old M1 metaStable=true must NOT promote metaStable=true on racy M2')

  // Same-fileMeta hash conflict test:
  // Advance clock so M2 is settled, refresh curA2 on M2 (hash H1, metaStable=true).
  // Then mutate 1 byte in place WITHOUT changing fileMeta (simulate via same mtime/ctime by checking against a mutated targetVerifyState/transcriptCache at same fileMeta).
  // Specifically: rewrite 1 byte in racy tick where curB2 has metaStable=false and curA2 has metaStable=true on the same M2!
  const curFresh = captureTranscriptCursor(await readTranscriptAsync(brain, true), 32, 256 * 1024)
  // Force a same-size in-place tamper keeping mtime/atime identical to st2? On macOS writeSync bumps ctime (M3),
  // so to test exact same-fileMeta hash conflict, construct a stale cursor matching M3's fileMeta & metaStable=true with the OLD hash!
  const fd = openSync(file, 'r+')
  try {
    const pos = rawBytes.indexOf('alpha-1111')
    writeSync(fd, Buffer.from('beta_-1111'), 0, 10, pos)
  } finally {
    closeSync(fd)
  }
  const st3 = statSync(file, { bigint: true })
  clock.set(Math.max(Number(st3.mtimeMs), Number(st3.ctimeMs)) + 5_000)
  // Rebuild transcriptCache & targetVerifyState at M3 with the NEW hash H2.
  const trNew = await readTranscriptAsync(brain, true)
  assert.equal(trNew.steps[1].content, 'beta_-1111')
  const curNew = captureTranscriptCursor(trNew, 32, 256 * 1024)
  // Simulate a stale cursor that thinks M3 has metaStable=true with OLD hash H1 (same-tick race where another cursor already observed H2 on M3).
  const staleConflictCursor = { ...curFresh, fileMeta: curNew.fileMeta, metaStable: true }
  assert.notEqual(staleConflictCursor.hash, curNew.hash)
  assert.equal(readTranscriptDeltaSync(brain, true, staleConflictCursor).kind, 'fallback',
    'P1-2: sync delta must fail closed on known same-fileMeta hash conflict')
  assert.equal((await readTranscriptDeltaAsync(brain, true, staleConflictCursor)).kind, 'fallback',
    'P1-2: async delta must fail closed on known same-fileMeta hash conflict')

  // (b) P1/P2-4: >16 MiB file with trailing unterminated line >4 KiB (parsedOffset < anchorStart) MUST acquire isHuge=true!
  const brainHuge1 = join(root, 'huge-holder')
  const brainHuge2 = join(root, 'huge-unterm')
  mkdirSync(join(brainHuge1, '.system_generated', 'logs'), { recursive: true })
  mkdirSync(join(brainHuge2, '.system_generated', 'logs'), { recursive: true })
  const fHolder = join(brainHuge1, '.system_generated', 'logs', 'transcript_full.jsonl')
  const fUnterm = join(brainHuge2, '.system_generated', 'logs', 'transcript_full.jsonl')
  const pad4k = 'u'.repeat(4200)
  writeBulkLines(fHolder, 4200, (i) => line(makeStep(i, `hold-${i}-${pad4k}`)))
  writeBulkLines(fUnterm, 4199, (i) => line(makeStep(i, `unterm-${i}-${pad4k}`)))
  // Append a 6 KiB UNTERMINATED line (no trailing '\n'), so parsedOffset = byteLength - ~6200 < byteLength - 4096 (anchorStart)!
  appendFileSync(fUnterm, JSON.stringify(makeStep(4199, `partial-${'P'.repeat(6000)}`)) /* no newline! */)
  assert.ok(statSync(fUnterm).size > 16 * 1024 * 1024)

  // Warm fUnterm into transcriptCache with parsedOffset < anchorStart.
  const stU = statSync(fUnterm, { bigint: true })
  clock.set(Math.max(clock.get(), Math.max(Number(stU.mtimeMs), Number(stU.ctimeMs)) + 5_000))
  const warmedU = await readTranscriptAsync(brainHuge2, true)
  assert.equal(warmedU.steps.length, 4200)

  // Complete the unterminated line + append 1 more step so fUnterm grows while parsedOffset < anchorStart.
  appendFileSync(fUnterm, '\n' + line(makeStep(4200, 'completed-after-partial')))
  const stU2 = statSync(fUnterm, { bigint: true })
  clock.set(Math.max(clock.get(), Math.max(Number(stU2.mtimeMs), Number(stU2.ctimeMs)) + 5_000))

  // Hold MAX_HUGE_TRANSCRIPT_READS = 1 via fHolder; fUnterm MUST NOT bypass the huge-read semaphore!
  const holderEntered = Promise.withResolvers()
  const holderRelease = Promise.withResolvers()
  let untermEnteredWhileHeld = false
  let holderDone = false
  const origReadFile = fsPromises.readFile
  fsPromises.readFile = async function (p, ...args) {
    if (p === fHolder) {
      holderEntered.resolve()
      await holderRelease.promise
    } else if (p === fUnterm && !holderDone) {
      untermEnteredWhileHeld = true
    }
    return origReadFile.call(this, p, ...args)
  }
  syncBuiltinESMExports()
  t.after(() => {
    holderRelease.resolve()
    fsPromises.readFile = origReadFile
    syncBuiltinESMExports()
  })

  const pHold = readTranscriptAsync(brainHuge1, true, { priority: 'low' })
  let pUnterm
  try {
    await holderEntered.promise
    pUnterm = readTranscriptAsync(brainHuge2, true, { priority: 'interactive' })
    // Yield several ticks to verify pUnterm stays queued behind MAX_HUGE_TRANSCRIPT_READS = 1.
    for (let i = 0; i < 10; i++) await new Promise((r) => setImmediate(r))
    assert.equal(untermEnteredWhileHeld, false, 'P1/P2-4: parsedOffset < anchorStart fallback read on >16 MiB file must acquire isHuge=true slot')
  } finally {
    holderDone = true
    holderRelease.resolve()
  }
  const [resHold, resUnterm] = await Promise.all([pHold, pUnterm])
  assert.equal(resHold.steps.length, 4200)
  assert.equal(resUnterm.steps.length, 4201)
  assert.equal(resUnterm.steps[4200].content, 'completed-after-partial')
})

test('Pass 1 regressions: P1-3 nav Answer excerpt parity (placeholders/code blocks/surrogates), P2-3 immutability & undefined stripping, Cross-PR ts alignment', { timeout: 30_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-pass1-nav-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')

  // P2-3: coldHistory cloneValue strips undefined object properties (matching JSON.parse(JSON.stringify))
  {
    const cache = createColdHistoryCache()
    const items = [
      { id: '1#0', seq: 1, role: 'user', kind: 'text', text: 'hi', extra: undefined, nested: { a: 1, b: undefined } },
      { id: '2#0', seq: 2, role: 'assistant', kind: 'text', text: 'yo' },
    ]
    cache.saveTail('undef1', { history: 'h', toSeq: 2 }, { items, history: 'h', toSeq: 2 })
    const saved = cache.get('undef1')
    assert.ok(saved)
    assert.equal(Object.hasOwn(saved.tail[0], 'extra'), false, 'P2-3: cloneValue must omit undefined keys')
    assert.equal(Object.hasOwn(saved.tail[0].nested, 'b'), false, 'P2-3: nested cloneValue must omit undefined keys')
  }

  // P1-3 + P2-3 + Cross-PR alignment:
  // Turn 1: placeholder ("No response requested.") + >4 KiB pure fenced code block + <system-reminder> + real reply with emoji at 4095 boundary
  // Turn 2: placeholder ("(no content)") + narration reply (tool-call prose) -> narration MUST NOT be suppressed by placeholder!
  const rawId = '62626262-6262-4262-8262-000000000001'
  const sid = `agy-${rawId}`
  const brainDir = join(agyDir, 'brain', rawId)
  const logsDir = join(brainDir, '.system_generated', 'logs')
  mkdirSync(logsDir, { recursive: true })
  const file = join(logsDir, 'transcript_full.jsonl')

  const bigCodeBlock = '```js\n' + 'const x = 1;\n'.repeat(400) + '```'
  const emojiBoundary = 'A'.repeat(4095) + '🚀' + ' tail'
  const steps = [
    makeStep(0, '<USER_REQUEST>\nFirst question\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }),
    makeStep(1, 'No response requested.'),
    makeStep(2, bigCodeBlock),
    makeStep(3, '<system-reminder>internal note</system-reminder>'),
    makeStep(4, 'No content!'),
    makeStep(5, 'Real prose answer after placeholders and code block.'),
    makeStep(6, emojiBoundary),
    makeStep(7, '<USER_REQUEST>\nSecond question\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }),
    makeStep(8, '(no content)'),
    makeStep(9, 'Checking logs now...', {
      type: 'PLANNER_RESPONSE',
      tool_calls: [{ name: 'run_command', args: { CommandLine: 'echo ok' } }],
    }),
    makeStep(10, 'Created At: 2026-12-05T10:00:10Z\nCompleted At: 2026-12-05T10:00:10Z\nOutput:\nok', { type: 'GENERIC' }),
  ]
  writeFileSync(file, steps.map(line).join(''))
  const past = new Date(Date.now() - 10_000)
  utimesSync(file, past, past)
  const st0 = statSync(file, { bigint: true })
  installFakeNow(t, Math.max(Number(st0.mtimeMs), Number(st0.ctimeMs)) + 5_000)
  writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Nav Excerpt Parity' }])

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    agyBin: join(home, 'missing-agy'),
    agyDir,
    home,
    socketPath: node.path,
    refreshMs: 0,
    maxSessions: 0,
    log: () => {},
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  // Seed navHighlightIndex via normal items() call
  await node.peer.call('session.items', { session_id: sid, limit: 100, lazy_images: true })

  const compact = await node.peer.call('session.items', {
    session_id: sid,
    user_inputs: true,
    compact_events: true,
    meta_only: false,
    highlights: true,
  })
  // Cross-PR alignment: user items retain ts
  const firstUser = compact.items.find((it) => it.role === 'user' && it.seq === 1)
  assert.ok(firstUser && typeof firstUser.ts === 'string' && firstUser.ts.length > 0, 'Cross-PR alignment: compact user item must preserve ts')

  // P1-3: placeholders and pure code blocks skipped; real prose answer retained!
  assert.equal(compact.items.some((it) => it.text === 'No response requested.'), false, 'P1-3: placeholder must be skipped')
  assert.equal(compact.items.some((it) => it.text === bigCodeBlock), false, 'P1-3: pure fenced code block must be skipped')
  assert.ok(compact.items.some((it) => it.text === 'Real prose answer after placeholders and code block.'),
    'P1-3: real prose answer must not be evicted by earlier placeholders/code blocks')

  // P1-3: Turn 2 progress/answer reply preserved even after "(no content)" placeholder!
  assert.equal(compact.items.some((it) => it.text === '(no content)'), false, 'P1-3: (no content) placeholder must be skipped')
  assert.ok(compact.items.some((it) => it.role === 'assistant' && it.kind === 'text' && it.text === 'Checking logs now...'),
    'P1-3: reply after (no content) placeholder must not be suppressed')

  // P1-3: UTF-16 surrogate pair safety on bounded text (>4096 chars with emoji at 4095)
  const emojiItem = compact.items.find((it) => it.seq === 7)
  assert.ok(emojiItem, 'P1-3: bounded emoji answer must be retained')
  const lastCode = emojiItem.text.charCodeAt(emojiItem.text.length - 1)
  assert.equal(lastCode >= 0xD800 && lastCode <= 0xDBFF, false, 'P1-3: bounded answer text must never leave a dangling UTF-16 high surrogate')

  // P2-3: buildCompactNavResponse shallow-clones items (verify in-process via second call after mutating returned item)
  firstUser.text = 'MUTATED_IN_CALLER'
  const compactAgain = await node.peer.call('session.items', {
    session_id: sid,
    user_inputs: true,
    compact_events: true,
    meta_only: false,
    highlights: true,
  })
  const firstUserAgain = compactAgain.items.find((it) => it.role === 'user' && it.seq === 1)
  assert.ok(firstUserAgain.text.includes('First question'), 'P2-3: cached navHighlightIndex must remain unmutated')
})

test('Pass 2 regressions: P1-A navExtractIndexProse ReDoS + truncated image newline, P1-B hasAfter unclosed tail reply, P2 cross-block closedPendingReply', { timeout: 30_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-pass2-reg-'))
  t.after(() => {
    clearPagingBrain()
    clearCheckpointIndexes()
    rmSync(home, { recursive: true, force: true })
  })
  const agyDir = join(home, 'agy')

  // 1. P1-A: Truncated markdown image followed by newline + real prose on line 2, plus 48 KiB ReDoS adversarial payload.
  {
    const rawId = '71717171-7171-4171-8171-000000000001'
    const sid = `agy-${rawId}`
    const brainDir = join(agyDir, 'brain', rawId)
    const logsDir = join(brainDir, '.system_generated', 'logs')
    mkdirSync(logsDir, { recursive: true })
    const file = join(logsDir, 'transcript_full.jsonl')

    const truncImgWithLine2 = '![diagram](https://example.com/unclosed-url\nReal prose on line 2 after truncated image.'
    const adversarial = '!['.repeat(24_000) + '\n' + '<system-reminder '.repeat(2500) + '\n<ADDITIONAL_METADATA '.repeat(500)
    const dotsBacktrack = '.'.repeat(48_000) + 'x'
    const steps = [
      makeStep(0, '<USER_REQUEST>\nCheck truncated image\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }),
      makeStep(1, truncImgWithLine2),
      makeStep(2, '<USER_REQUEST>\nAdversarial ReDoS check\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }),
      makeStep(3, adversarial),
      makeStep(4, '<USER_REQUEST>\nUnclosed reminder check\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }),
      makeStep(5, '<system-reminder>unclosed reminder ' + 'r'.repeat(8000)),
      makeStep(6, 'no response requested...'),
      makeStep(7, 'Recovered fast after unclosed reminder.'),
      makeStep(8, '<USER_REQUEST>\nTrailing punctuation ReDoS check\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }),
      makeStep(9, dotsBacktrack),
    ]
    writeFileSync(file, steps.map(line).join(''))
    const past = new Date(Date.now() - 10_000)
    utimesSync(file, past, past)
    const st0 = statSync(file, { bigint: true })
    const clock = installFakeNow(t, Math.max(Number(st0.mtimeMs), Number(st0.ctimeMs)) + 5_000)
    writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Pass2 Nav ReDoS' }])

    const node = await startFakeNode(t)
    const runtime = createAgyRuntime({
      agyBin: join(home, 'missing-agy'),
      agyDir,
      home,
      socketPath: node.path,
      refreshMs: 0,
      maxSessions: 0,
      log: () => {},
    })
    t.after(() => runtime.stop())
    runtime.start()
    await node.ready

    // Measure wall time with real hrtime (fake clock is Date.now) to confirm linear time (<50ms) on 48 KiB+ adversarial inputs.
    const t0 = process.hrtime.bigint()
    const compact = await node.peer.call('session.items', {
      session_id: sid,
      user_inputs: true,
      compact_events: true,
      meta_only: false,
      highlights: true,
    })
    const elapsedMs = Number(process.hrtime.bigint() - t0) / 1e6
    assert.ok(elapsedMs < 50, `P1-A/Pass3: adversarial 48 KiB navExtractIndexProse took ${elapsedMs.toFixed(1)} ms (expected <50 ms, no ReDoS)`)
    assert.ok(compact.items.some((it) => it.seq === 2 && it.text === truncImgWithLine2),
      'P1-A: truncated markdown image on line 1 must not swallow real prose on line 2')
    assert.equal(compact.items.some((it) => it.seq === 7 && it.text === 'no response requested...'), false,
      'Pass3: trailing punctuation placeholder "no response requested..." must still be stripped')
    assert.ok(compact.items.some((it) => it.seq === 8 && it.text === 'Recovered fast after unclosed reminder.'),
      'P1-A: real reply after unclosed <system-reminder> and placeholder must be retained')
    assert.ok(compact.items.some((it) => it.seq === 10),
      'Pass3: non-placeholder 48 KiB dots+x reply must be retained in linear time')
    clock.advance(10)
  }

  // 2. P1-B: hasAfter with bSliceEnd < blocks.length - 1 where blocks[bSliceEnd].hasUnclosedTailReply === true
  //    and file grew (!tailComplete) with a closing USER_INPUT!
  {
    const rawId = '72727272-7272-4272-8272-000000000001'
    const sid = `agy-${rawId}`
    const brainDir = join(agyDir, 'brain', rawId)
    const logsDir = join(brainDir, '.system_generated', 'logs')
    mkdirSync(logsDir, { recursive: true })
    const file = join(logsDir, 'transcript_full.jsonl')

    // 3 blocks (1,536 steps):
    // - Block 0 (0..511): USER_INPUT + 511 visible replies
    // - Block 1 (512..1023): 512 visible replies ending with open pendingReply at step 1023 (seq 1024) -> itemCount = 512 > 500
    // - Block 2 (1024..1535): 512 non-visible SYSTEM_INTERNAL steps -> preserves pendingReply = seq 1024 to EOF!
    const steps = []
    for (let i = 0; i < 1536; i++) {
      if (i === 0) {
        steps.push(makeStep(i, '<USER_REQUEST>\nStart P1-B\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
      } else if (i < 1024) {
        steps.push(makeStep(i, `Reply ${i}`))
      } else {
        steps.push(makeStep(i, '', { type: 'USER_INPUT', source: 'SYSTEM_INTERNAL' }))
      }
    }
    writeFileSync(file, steps.map(line).join(''))
    const past = new Date(Date.now() - 10_000)
    utimesSync(file, past, past)
    const st0 = statSync(file, { bigint: true })
    const clock = installFakeNow(t, Math.max(Number(st0.mtimeMs), Number(st0.ctimeMs)) + 5_000)
    writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Pass2 P1-B' }])

    const node = await startFakeNode(t)
    const runtime = createAgyRuntime({
      agyBin: join(home, 'missing-agy'),
      agyDir,
      home,
      socketPath: node.path,
      refreshMs: 0,
      maxSessions: 0,
      log: () => {},
    })
    t.after(() => runtime.stop())
    runtime.start()
    await node.ready

    const initial = await node.peer.call('session.items', { session_id: sid, turns: 1, lazy_images: true })
    const cpIdx = getCheckpointIndex(file)
    assert.ok(cpIdx && cpIdx.blocks.length === 3)
    assert.equal(cpIdx.blocks[1].hasUnclosedTailReply, true, 'P1-B setup: block 1 must carry hasUnclosedTailReply=true')
    assert.ok(cpIdx.blocks[1].itemCount > 500, 'P1-B setup: block 1 must have >500 items so hasAfter stops at bSliceEnd=1')

    // Append USER_INPUT at step 1536 (seq 1537) closing block 1's pendingReply (seq 1024)!
    const closer = makeStep(1536, '<USER_REQUEST>\nClose block 1 reply\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' })
    steps.push(closer)
    appendFileSync(file, line(closer))
    const st1 = statSync(file, { bigint: true })
    clock.set(Math.max(clock.get(), Math.max(Number(st1.mtimeMs), Number(st1.ctimeMs)) + 5_000))
    writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Pass2 P1-B', modified: '2026-12-05T10:30:00Z' }])

    // Advance rollingTail so tailEntry has updated fileMeta while cpIndex stays at old byteLength (!tailComplete), then evict transcriptCache.
    await node.peer.call('session.items', { session_id: sid, turns: 1, lazy_images: true })
    clearPagingBrain()
    releaseColdTranscriptCaches(brainDir, 0)

    const truthAfter = stepsToItems(steps, { brainDir, full: false, includeMedia: true, skipCache: true, turnEnded: true })
    const truthMeta = { history: initial.history, toSeq: truthAfter.toSeq }
    const turnDur1024 = truthAfter.items.find((it) => it.kind === 'turn_duration' && it.seq === 1024)
    assert.ok(turnDur1024, 'sanity: seq 1024 turn_duration exists in full read')

    // after_seq: 525 lands bStart=1, bSliceEnd=1 (since strictAfterStart only adds blocks after bStart, let's test after_seq: 500 -> bStart=0, bSliceEnd=1, AND after_seq: 530 -> bStart=1, bSliceEnd=1/2!)
    const gotAfter = await node.peer.call('session.items', { session_id: sid, after_seq: 525, lazy_images: true })
    assert.deepEqual(gotAfter, page(truthAfter.items, { after_seq: 525 }, truthMeta),
      'P1-B: hasAfter landing on bSliceEnd=1 with hasUnclosedTailReply must fail closed and include seq 1024 turn_duration')
    assert.ok(gotAfter.items.some((it) => it.id === turnDur1024.id))

    clearPagingBrain()
    releaseColdTranscriptCaches(brainDir, 0)
    const gotAfter0 = await node.peer.call('session.items', { session_id: sid, after_seq: 500, lazy_images: true })
    assert.deepEqual(gotAfter0, page(truthAfter.items, { after_seq: 500 }, truthMeta),
      'P1-B: hasAfter starting in block 0 and ending at bSliceEnd=1 with hasUnclosedTailReply must match full-read page()')
  }

  // 3. P2: Multi-block pendingReply spanning blocks[0] -> blocks[1] -> blocks[2] closed in blocks[3];
  //    slicing starting at bStart=1 must NEVER re-insert blocks[0]'s closedPendingReply #turn_duration!
  {
    const rawId = '73737373-7373-4373-8373-000000000001'
    const sid = `agy-${rawId}`
    const brainDir = join(agyDir, 'brain', rawId)
    const logsDir = join(brainDir, '.system_generated', 'logs')
    mkdirSync(logsDir, { recursive: true })
    const file = join(logsDir, 'transcript_full.jsonl')

    // 4 blocks (2,048 steps):
    // - Block 0 (0..511): USER_INPUT + replies ending with open pendingReply at step 511 (seq 512)
    // - Block 1 (512..1023): 512 PERSONA_MODE_NOTICE items (visible, does NOT clear pendingReply!)
    // - Block 2 (1024..1535): 512 PERSONA_MODE_NOTICE items (visible, does NOT clear pendingReply!)
    // - Block 3 (1536..2047): starts with USER_INPUT at step 1536 (seq 1537) closing block 0's pendingReply (seq 512)!
    const steps = []
    for (let i = 0; i < 2048; i++) {
      if (i === 0) {
        steps.push(makeStep(i, '<USER_REQUEST>\nStart P2\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
      } else if (i < 512) {
        steps.push(makeStep(i, `Block0 reply ${i}`))
      } else if (i < 1536) {
        steps.push(makeStep(i, `Mode notice ${i}`, { type: 'PERSONA_MODE_NOTICE' }))
      } else if (i === 1536) {
        steps.push(makeStep(i, '<USER_REQUEST>\nClose multi-block reply\n</USER_REQUEST>', { type: 'USER_INPUT', source: 'USER_EXPLICIT' }))
      } else {
        steps.push(makeStep(i, `Block3 reply ${i}`))
      }
    }
    writeFileSync(file, steps.map(line).join(''))
    const past = new Date(Date.now() - 10_000)
    utimesSync(file, past, past)
    const st0 = statSync(file, { bigint: true })
    installFakeNow(t, Math.max(Number(st0.mtimeMs), Number(st0.ctimeMs)) + 5_000)
    writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Pass2 P2 MultiBlock' }])

    const node = await startFakeNode(t)
    const runtime = createAgyRuntime({
      agyBin: join(home, 'missing-agy'),
      agyDir,
      home,
      socketPath: node.path,
      refreshMs: 0,
      maxSessions: 0,
      log: () => {},
    })
    t.after(() => runtime.stop())
    runtime.start()
    await node.ready

    const initial = await node.peer.call('session.items', { session_id: sid, turns: 1, lazy_images: true })
    const cpIdx = getCheckpointIndex(file)
    assert.ok(cpIdx && cpIdx.blocks.length === 4)
    assert.equal(cpIdx.blocks[1].closedPendingReply?.seq, 512, 'P2 setup: block 1 carries closedPendingReply from block 0 (seq 512)')
    assert.equal(cpIdx.blocks[2].closedPendingReply?.seq, 512, 'P2 setup: block 2 carries closedPendingReply from block 0 (seq 512)')

    const truth = stepsToItems(steps, { brainDir, full: false, includeMedia: true, skipCache: true, turnEnded: true })
    const truthMeta = { history: initial.history, toSeq: truth.toSeq }

    clearPagingBrain()
    releaseColdTranscriptCaches(brainDir, 0)

    // Query starting at bStart=1 (seq 513) ending at bEnd=1 or bEnd=2: must NOT re-insert seq 512 turn_duration!
    const gotThrough = await node.peer.call('session.items', { session_id: sid, from_seq: 513, through_seq: 600, lazy_images: true })
    assert.deepEqual(gotThrough, page(truth.items, { from_seq: 513, through_seq: 600 }, truthMeta),
      'P2: slice starting at bStart=1 must not re-insert cross-block closedPendingReply from block 0')
    assert.equal(gotThrough.items.some((it) => it.kind === 'turn_duration' && it.seq === 512), false)

    const gotAfter = await node.peer.call('session.items', { session_id: sid, after_seq: 512, lazy_images: true })
    assert.deepEqual(gotAfter, page(truth.items, { after_seq: 512 }, truthMeta),
      'P2: hasAfter starting at bStart=1 must not emit orphan seq 512 turn_duration')
    assert.equal(gotAfter.items.some((it) => it.kind === 'turn_duration' && it.seq === 512), false)
  }
})
