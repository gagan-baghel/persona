import assert from 'node:assert/strict'
import fs, { mkdirSync, mkdtempSync, rmSync, utimesSync, writeFileSync } from 'node:fs'
import fsPromises from 'node:fs/promises'
import { syncBuiltinESMExports } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { performance } from 'node:perf_hooks'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { page } from '../../runtime-sdk/index.js'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { coldTailPage, createColdHistoryCache } from '../lib/cold-history.js'
import {
  clearPagingBrain,
  protectBrainDir,
  readTranscript,
  readTranscriptAsync,
  rememberObservedWake,
  stepsToItems,
  stepsToItemsAsync,
} from '../lib/map.js'
import { createAgyRuntime } from '../lib/runtime.js'

function installFakeNow(t, initialMs) {
  const origNow = Date.now
  let current = initialMs
  Date.now = () => current
  t.after(() => { Date.now = origNow })
  return {
    advance(deltaMs) { current += deltaMs },
  }
}

function makeMultiTurnSteps(stepCount, { padBytes = 128, includeInterrupts = false, includeAutoPrompts = false } = {}) {
  const pad = 'p'.repeat(padBytes)
  const steps = []
  let idx = 0
  while (idx < stepCount) {
    const turn = Math.floor(idx / 4)
    const tsBase = `2026-12-01T${String(Math.floor(idx / 3600) % 24).padStart(2, '0')}:${String(Math.floor(idx / 60) % 60).padStart(2, '0')}:${String(idx % 60).padStart(2, '0')}Z`
    const isAuto = includeAutoPrompts && turn % 3 === 1
    steps.push({
      step_index: idx++,
      type: 'USER_INPUT',
      source: 'USER_EXPLICIT',
      status: 'DONE',
      created_at: tsBase,
      content: isAuto
        ? `<USER_REQUEST>\n<persona-wake>Automated check ${turn}</persona-wake>\n</USER_REQUEST>`
        : `<USER_REQUEST>\nUser prompt ${turn} ${pad.slice(0, 32)}\n</USER_REQUEST>`,
    })
    if (idx >= stepCount) break
    if (includeInterrupts && turn % 25 === 5) {
      steps.push({
        step_index: idx++,
        type: 'ERROR_MESSAGE',
        status: 'ERROR',
        created_at: tsBase,
        error: 'request interrupted by user',
      })
      continue
    }
    if (idx + 2 < stepCount) {
      steps.push({
        step_index: idx++,
        type: 'PLANNER_RESPONSE',
        status: 'DONE',
        created_at: tsBase,
        model: 'test-model',
        content: `Working on turn ${turn}`,
        tool_calls: [{ name: 'run_command', args: { CommandLine: `echo turn-${turn}` } }],
        usage: { input_tokens: 100 + turn, output_tokens: 20 },
      })
      steps.push({
        step_index: idx++,
        type: 'GENERIC',
        status: 'DONE',
        created_at: tsBase,
        content: `Created At: ${tsBase}\nCompleted At: ${tsBase}\nOutput:\nturn-${turn}-out ${pad}`,
      })
    }
    if (idx >= stepCount) break
    steps.push({
      step_index: idx++,
      type: 'PLANNER_RESPONSE',
      status: 'DONE',
      created_at: tsBase,
      model: 'test-model',
      content: `Final reply for turn ${turn} ${pad}`,
      usage: { input_tokens: 120 + turn, output_tokens: 30 },
    })
  }
  return steps
}

function writeBrainTranscript(agyDir, rawId, steps, { settled = true, trailingPartial = false } = {}) {
  const brainDir = join(agyDir, 'brain', rawId)
  const logs = join(brainDir, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const file = join(logs, 'transcript_full.jsonl')
  const payload = steps.map((s) => JSON.stringify(s)).join('\n') + (trailingPartial ? '' : '\n')
  writeFileSync(file, payload)
  if (settled) {
    const past = new Date(Date.now() - 10_000)
    utimesSync(file, past, past)
  }
  return { brainDir, file }
}

function writeSummaryDB(agyDir, entries) {
  const db = new DatabaseSync(join(agyDir, 'conversation_summaries.db'))
  db.exec('CREATE TABLE IF NOT EXISTS conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
  const stmt = db.prepare("INSERT OR REPLACE INTO conversation_summaries VALUES (?, 'CASCADE_RUN_STATUS_IDLE', 0, 0, ?, ?, '[]', '2026-12-01T00:00:00Z')")
  for (const e of entries) stmt.run(e.rawId, e.stepCount, e.title || 'Test Session')
  db.close()
}

function installReadCounter(t, rootDir) {
  const origOpenAsync = fsPromises.open
  const origReadFileAsync = fsPromises.readFile
  const origReadFileSync = fs.readFileSync
  const stats = { bytesRead: 0, readFiles: 0, opens: 0 }
  const match = (p) => typeof p === 'string' && p.startsWith(rootDir) && /transcript(?:_full)?\.jsonl$/.test(p)
  fsPromises.open = async function (path, ...rest) {
    const fh = await origOpenAsync.call(this, path, ...rest)
    if (match(path)) {
      stats.opens++
      const origRead = fh.read.bind(fh)
      fh.read = async function (...args) {
        const res = await origRead(...args)
        if (res?.bytesRead > 0) stats.bytesRead += res.bytesRead
        return res
      }
    }
    return fh
  }
  fsPromises.readFile = async function (path, ...rest) {
    const data = await origReadFileAsync.call(this, path, ...rest)
    if (match(path)) {
      stats.readFiles++
      stats.bytesRead += Buffer.isBuffer(data) ? data.length : Buffer.byteLength(String(data))
    }
    return data
  }
  fs.readFileSync = function (path, ...rest) {
    const data = origReadFileSync.call(this, path, ...rest)
    if (match(path)) {
      stats.readFiles++
      stats.bytesRead += Buffer.isBuffer(data) ? data.length : Buffer.byteLength(String(data))
    }
    return data
  }
  syncBuiltinESMExports()
  t.after(() => {
    fsPromises.open = origOpenAsync
    fsPromises.readFile = origReadFileAsync
    fs.readFileSync = origReadFileSync
    syncBuiltinESMExports()
  })
  return {
    stats,
    reset() {
      stats.bytesRead = 0
      stats.readFiles = 0
      stats.opens = 0
    },
  }
}

test('streaming 6000-step transcript parse and async projection match sync output identically while yielding the event loop', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-stream-yield-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')
  const rawId = '11111111-1111-4111-8111-000000000001'
  const steps = makeMultiTurnSteps(6000, { padBytes: 512, includeInterrupts: true, includeAutoPrompts: true })
  const { brainDir } = writeBrainTranscript(agyDir, rawId, steps, { settled: true, trailingPartial: true })

  // Capture sync ground truth from a distinct copy so caches never alias.
  const rawIdSync = '11111111-1111-4111-8111-000000000002'
  const syncCopy = writeBrainTranscript(agyDir, rawIdSync, steps, { settled: true, trailingPartial: true })
  rememberObservedWake(syncCopy.brainDir, steps, 4)
  rememberObservedWake(brainDir, steps, 4)

  const syncTr = readTranscript(syncCopy.brainDir, true)
  const syncMapped = stepsToItems(syncTr.steps, { brainDir: syncCopy.brainDir, full: false, includeMedia: true, skipCache: true })

  let ticks = 0
  let maxGapMs = 0
  let lastTickAt = performance.now()
  let running = true
  const pump = () => {
    if (!running) return
    const now = performance.now()
    maxGapMs = Math.max(maxGapMs, now - lastTickAt)
    lastTickAt = now
    ticks++
    setImmediate(pump)
  }
  setImmediate(pump)

  // Force the chunked streaming path via streamThreshold.
  const asyncTr = await readTranscriptAsync(brainDir, true, { streamThreshold: 64 * 1024, priority: 'low' })
  const asyncMapped = await stepsToItemsAsync(asyncTr.steps, {
    brainDir,
    full: false,
    includeMedia: true,
    skipCache: true,
    priority: 'low',
  })
  running = false

  assert.equal(asyncTr.steps.length, syncTr.steps.length)
  assert.equal(asyncTr.branch, syncTr.branch)
  assert.equal(asyncTr.revision, syncTr.revision)
  assert.equal(asyncMapped.toSeq, syncMapped.toSeq)
  assert.equal(asyncMapped.items.length, syncMapped.items.length)
  assert.deepEqual(asyncMapped.items, syncMapped.items)
  assert.ok(ticks >= 4, `expected repeated event loop yields across 6000-step stream+map (got ${ticks} ticks)`)
  assert.ok(maxGapMs < 250, `expected bounded per-slice event-loop pause (max gap ${maxGapMs.toFixed(1)}ms)`)
})

test('low-priority background backfill is bounded to 1 concurrent read and yields immediately to foreground watch and tail items', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-prio-yield-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')

  const bg1 = '22222222-2222-4222-8222-000000000001'
  const bg2 = '22222222-2222-4222-8222-000000000002'
  const fg = '22222222-2222-4222-8222-000000000003'
  const bgSteps = makeMultiTurnSteps(3000, { padBytes: 1024 })
  const fgSteps = makeMultiTurnSteps(40, { padBytes: 128 })
  const bg1Info = writeBrainTranscript(agyDir, bg1, bgSteps)
  const bg2Info = writeBrainTranscript(agyDir, bg2, bgSteps)
  writeBrainTranscript(agyDir, fg, fgSteps)
  writeSummaryDB(agyDir, [
    { rawId: bg1, stepCount: bgSteps.length },
    { rawId: bg2, stepCount: bgSteps.length },
    { rawId: fg, stepCount: fgSteps.length },
  ])

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    agyBin: join(home, 'missing-agy'),
    agyDir,
    home,
    socketPath: node.path,
    refreshMs: 0,
    log: () => {},
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  // Hold bg1's file read open to observe low-priority concurrency limit and foreground preemption.
  const bg1Entered = Promise.withResolvers()
  const bg1Release = Promise.withResolvers()
  const origReadFile = fsPromises.readFile
  let bgActive = 0
  let bgPeak = 0
  let bg2StartedWhileBg1Held = false
  fsPromises.readFile = async function (path, ...rest) {
    if (path === bg1Info.file || path === bg2Info.file) {
      bgActive++
      bgPeak = Math.max(bgPeak, bgActive)
      if (path === bg2Info.file && bgActive > 1) bg2StartedWhileBg1Held = true
      try {
        if (path === bg1Info.file) {
          bg1Entered.resolve()
          await bg1Release.promise
        }
        return await origReadFile.call(this, path, ...rest)
      } finally {
        bgActive--
      }
    }
    return origReadFile.call(this, path, ...rest)
  }
  syncBuiltinESMExports()
  t.after(() => {
    bg1Release.resolve()
    fsPromises.readFile = origReadFile
    syncBuiltinESMExports()
  })

  const bg1Req = node.peer.call('session.items', { session_id: `agy-${bg1}`, after_seq: 0, limit: 500, lazy_images: true })
  const bg2Req = node.peer.call('session.items', { session_id: `agy-${bg2}`, after_seq: 0, limit: 500, lazy_images: true })
  await bg1Entered.promise
  await new Promise((r) => setImmediate(r))

  assert.equal(bgPeak, 1, 'low-priority backfill reads must be capped at 1 concurrent slot')
  assert.equal(bg2StartedWhileBg1Held, false, 'second low-priority backfill must wait behind the first')

  // While bg1 holds the sole low-priority slot, foreground watch + turns=5 on fg must complete immediately.
  const fgStartedAt = performance.now()
  const [watchRes, fgPage] = await Promise.all([
    node.peer.call('session.watch', { session_id: `agy-${fg}` }),
    node.peer.call('session.items', { session_id: `agy-${fg}`, turns: 5, lazy_images: true }),
  ])
  const fgElapsedMs = performance.now() - fgStartedAt
  assert.equal(watchRes.ok, true)
  assert.ok(fgPage.items.length > 0)
  assert.ok(fgElapsedMs < 2000, `foreground watch+items should not wait behind blocked backfill (took ${fgElapsedMs.toFixed(1)}ms)`)

  // Release bg1 and ensure both backfills finish cleanly with consistent results.
  bg1Release.resolve()
  const [bg1Page, bg2Page] = await Promise.all([bg1Req, bg2Req])
  assert.equal(bg1Page.from_seq, 0)
  assert.equal(bg1Page.more_after, true)
  assert.equal(bg2Page.from_seq, 0)
  assert.equal(bg2Page.more_after, true)
  assert.equal(bgPeak, 1, 'low-priority backfill peak concurrency must stay <= 1 across the full run')
})

test('priority inheritance promotes a shared low-priority flight when foreground joins the same session, and abort only cancels when all waiters leave', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-prio-inherit-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')

  const sidA = '33333333-3333-4333-8333-000000000001'
  const sidB = '33333333-3333-4333-8333-000000000002'
  const stepsA = makeMultiTurnSteps(400, { padBytes: 256 })
  const stepsB = makeMultiTurnSteps(400, { padBytes: 256 })
  const brainA = writeBrainTranscript(agyDir, sidA, stepsA)
  const brainB = writeBrainTranscript(agyDir, sidB, stepsB)

  // 1. Single waiter cancellation aborts cleanly without poisoning subsequent reads.
  const ac1 = new AbortController()
  const entered = Promise.withResolvers()
  const origReadFile = fsPromises.readFile
  let readCountA = 0
  let holdOnce = true
  fsPromises.readFile = async function (path, ...rest) {
    if (path === brainA.file) {
      readCountA++
      const buf = await origReadFile.call(this, path, ...rest)
      if (holdOnce) {
        holdOnce = false
        entered.resolve()
        await new Promise((r) => setImmediate(r))
      }
      return buf
    }
    return origReadFile.call(this, path, ...rest)
  }
  syncBuiltinESMExports()
  t.after(() => {
    fsPromises.readFile = origReadFile
    syncBuiltinESMExports()
  })

  const cancelledRead = readTranscriptAsync(brainA.brainDir, true, { priority: 'low', signal: ac1.signal })
  await entered.promise
  ac1.abort(Object.assign(new Error('cancelled by test'), { code: 'cancelled' }))
  await assert.rejects(cancelledRead, (err) => err?.code === 'cancelled')

  // Subsequent read on the same transcript succeeds cleanly.
  const freshA = await readTranscriptAsync(brainA.brainDir, true, { priority: 'high' })
  assert.equal(freshA.steps.length, stepsA.length)

  // 2. Shared flight: low waiter + high waiter join -> single disk read; aborting low waiter must NOT cancel high waiter.
  let readCountB = 0
  let statCountB = 0
  const bEntered = Promise.withResolvers()
  const bHighJoined = Promise.withResolvers()
  const bRelease = Promise.withResolvers()
  const origLstat = fsPromises.lstat
  fsPromises.lstat = async function (path, ...rest) {
    try { return await origLstat.call(this, path, ...rest) } finally {
      if (path === join(brainB.brainDir, '.persona-observed-wakes') && ++statCountB === 2) {
        bHighJoined.resolve()
      }
    }
  }
  fsPromises.readFile = async function (path, ...rest) {
    if (path === brainB.file) {
      readCountB++
      bEntered.resolve()
      await bRelease.promise
      return origReadFile.call(this, path, ...rest)
    }
    return origReadFile.call(this, path, ...rest)
  }
  syncBuiltinESMExports()
  t.after(() => {
    fsPromises.lstat = origLstat
    syncBuiltinESMExports()
  })

  const acLow = new AbortController()
  const lowWait = readTranscriptAsync(brainB.brainDir, true, { priority: 'low', signal: acLow.signal })
  await bEntered.promise
  const highWait = readTranscriptAsync(brainB.brainDir, true, { priority: 'high' })
  await bHighJoined.promise
  await new Promise((r) => setImmediate(r))
  acLow.abort(Object.assign(new Error('low cancelled'), { code: 'cancelled' }))
  await assert.rejects(lowWait, (err) => err?.code === 'cancelled')

  bRelease.resolve()
  const highResult = await highWait
  assert.equal(highResult.steps.length, stepsB.length)
  assert.equal(readCountB, 1, 'shared flight must coalesce to a single disk read and survive one waiter cancelling')
})

test('coldTailPage serves turns, cursor reads, and fold ranges and stays fail-closed on insufficient tail', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-cold-tail-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')

  const rawId = '44444444-4444-4444-8444-000000000001'
  const sid = `agy-${rawId}`
  // >10 MiB transcript with ~2600 steps so coldHistory stores a partial tail (~500 items).
  const steps = makeMultiTurnSteps(2600, { padBytes: 8000, includeAutoPrompts: true })
  const { brainDir } = writeBrainTranscript(agyDir, rawId, steps)
  writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Large Cold Session' }])
  installFakeNow(t, Date.now() + 5_000)

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    agyBin: join(home, 'missing-agy'),
    agyDir,
    home,
    socketPath: node.path,
    refreshMs: 0,
    log: () => {},
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  const meter = installReadCounter(t, agyDir)

  // Read a fold range from disk before the cold tail exists.
  const foldParams = { from_seq: steps.length - 5, through_seq: steps.length + 20 }
  const foldRequest = { session_id: sid, ...foldParams, lazy_images: true }
  const fullFold = await node.peer.call('session.items', foldRequest)
  assert.ok(meter.stats.bytesRead > 8 * 1024 * 1024)
  const initial = await node.peer.call('session.items', { session_id: sid, limit: 20, lazy_images: true })
  assert.equal(initial.has_more, true)
  const fullMapped = stepsToItems(readTranscript(brainDir, true).steps, { brainDir, full: false, includeMedia: true, skipCache: true, turnEnded: true })
  const meta = { history: initial.history, toSeq: fullMapped.toSeq }
  assert.ok(initial.history)
  assert.equal(fullFold.history, initial.history)
  assert.equal(fullFold.from_seq, foldParams.from_seq - 1)
  assert.equal(fullFold.to_seq, fullMapped.toSeq)
  assert.equal(fullFold.more, false)
  assert.deepEqual(fullFold.items.map(({ id }) => id), fullMapped.items.filter(({ seq }) => seq >= foldParams.from_seq).map(({ id }) => id))

  // The same fold range is available from the cached tail after watching.
  meter.reset()
  const watchRes = await node.peer.call('session.watch', { session_id: sid })
  assert.equal(watchRes.ok, true)
  const turnsPage = await node.peer.call('session.items', { session_id: sid, turns: 3, lazy_images: true })
  const probePage = await node.peer.call('session.items', { session_id: sid, before_seq: 1, limit: 1, lazy_images: true })
  const tipAfter = await node.peer.call('session.items', { session_id: sid, after_seq: fullMapped.toSeq, limit: 500, lazy_images: true })
  const tailAfter = await node.peer.call('session.items', { session_id: sid, after_seq: fullMapped.toSeq - 6, limit: 500, lazy_images: true })
  const tailFold = await node.peer.call('session.items', foldRequest)

  assert.equal(meter.stats.bytesRead, 0, 'cached cursor and fold reads must read 0 bytes from disk')
  assert.deepEqual(tailFold, fullFold)
  assert.deepEqual(turnsPage, page(fullMapped.items, { turns: 3 }, meta))
  assert.deepEqual(probePage, page(fullMapped.items, { before_seq: 1, limit: 1 }, meta))
  assert.deepEqual(tipAfter, page(fullMapped.items, { after_seq: fullMapped.toSeq, limit: 500 }, meta))
  assert.deepEqual(tailAfter, page(fullMapped.items, { after_seq: fullMapped.toSeq - 6, limit: 500 }, meta))

  // Unit check: fail-closed when partial tail has only automated prompts (no real isPagePrompt) so turns=1 does not lie.
  const cache = createColdHistoryCache()
  const syntheticItems = []
  const replyPad = 'r'.repeat(16_000)
  for (let i = 1; i <= 600; i++) {
    syntheticItems.push({
      id: `${i}#0`,
      seq: i,
      role: i === 1 ? 'user' : i % 2 === 0 ? 'assistant' : 'user',
      kind: 'text',
      text: i === 1 ? 'Real user prompt' : i % 2 === 0 ? `Reply ${i} ${replyPad}` : '<persona-wake>auto</persona-wake>',
    })
  }
  cache.saveTail('k', { key: 'k' }, { items: syntheticItems, history: 'h1', toSeq: 600 })
  const partialEntry = cache.get('k')
  assert.equal(partialEntry.complete, false)
  assert.equal(coldTailPage(partialEntry, { turns: 1 }), undefined, 'partial tail with only automated user turns must fall back to full read')
  assert.deepEqual(coldTailPage(partialEntry, { before_seq: 1, limit: 1 }), { items: [], has_more: false, history: 'h1', to_seq: 0 })
  assert.equal(coldTailPage(partialEntry, { before_seq: 2, limit: 10 }), undefined, 'partial tail must fail closed for before_seq >= 2')

  // Even when a partial tail has minSeq > 2, only before_seq === 1 answers O(1); before_seq >= 2 fails closed.
  const shiftedItems = syntheticItems.map((it) => ({ ...it, id: `${it.seq + 4}#0`, seq: it.seq + 4 }))
  cache.saveTail('k-shifted', { key: 'k-shifted' }, { items: shiftedItems, history: 'h2', toSeq: 604 })
  const shiftedPartial = cache.get('k-shifted')
  assert.equal(shiftedPartial.complete, false)
  assert.ok(shiftedPartial.minSeq > 2)
  assert.deepEqual(coldTailPage(shiftedPartial, { before_seq: 1, limit: 1 }), { items: [], has_more: false, history: 'h2', to_seq: 0 })
  assert.equal(coldTailPage(shiftedPartial, { before_seq: 2, limit: 10 }), undefined, 'partial tail with minSeq > 2 must still fail closed for before_seq === 2')

  // Partial entries lacking prefixMaxSeq/minSeq metadata must fail closed rather than defaulting bounds to 0.
  const sparsePartial = {
    complete: false,
    tail: shiftedItems,
    history: 'h3',
    toSeq: 604,
  }
  assert.equal(coldTailPage(sparsePartial, { through_seq: 10, from_seq: 1 }), undefined, 'missing prefixMaxSeq must fail closed for through_seq')
  assert.equal(coldTailPage(sparsePartial, { after_seq: 5, limit: 10 }), undefined, 'missing prefixMaxSeq must fail closed for after_seq')
  assert.equal(coldTailPage(sparsePartial, { before_seq: 1, limit: 1 }), undefined, 'missing minSeq must fail closed for before_seq')
})

test('ephemeral single-slot paging lease avoids repeated full disk reads across >64MiB multi-page backfill and releases on rotation', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-paging-lease-'))
  t.after(() => {
    clearPagingBrain()
    rmSync(home, { recursive: true, force: true })
  })
  const agyDir = join(home, 'agy')

  const rawA = '55555555-5555-4555-8555-000000000001'
  const rawB = '55555555-5555-4555-8555-000000000002'
  const sidA = `agy-${rawA}`
  const sidB = `agy-${rawB}`
  // >66 MiB real transcript exceeds the 64 MiB ordinary transcriptCache limit AND triggers the >32 MiB streaming reader.
  const stepsA = makeMultiTurnSteps(1200, { padBytes: 112 * 1024 })
  const stepsB = makeMultiTurnSteps(1200, { padBytes: 1024 })
  const infoA = writeBrainTranscript(agyDir, rawA, stepsA)
  writeBrainTranscript(agyDir, rawB, stepsB)
  assert.ok(fs.statSync(infoA.file).size > 64 * 1024 * 1024, 'fixture A must exceed 64 MiB ordinary budget')
  writeSummaryDB(agyDir, [
    { rawId: rawA, stepCount: stepsA.length },
    { rawId: rawB, stepCount: stepsB.length },
  ])
  installFakeNow(t, Date.now() + 5_000)

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    agyBin: join(home, 'missing-agy'),
    agyDir,
    home,
    socketPath: node.path,
    refreshMs: 0,
    pagingLeaseMs: 10_000,
    log: () => {},
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready
  await until('sessions listed', () => node.last('runtime.sessions')?.sessions?.some((s) => s.session_id === sidA))

  const meter = installReadCounter(t, infoA.brainDir)

  // Multi-page sequential backfill on >64 MiB session A + item fetch + generation probe.
  const p1 = await node.peer.call('session.items', { session_id: sidA, after_seq: 0, limit: 500, lazy_images: true })
  assert.equal(p1.more_after, true)
  assert.equal(meter.stats.opens, 1, '>64 MiB first page should stream via open() once')
  assert.equal(meter.stats.readFiles, 0, '>64 MiB first page should not allocate a whole-file readFile buffer')

  meter.reset()
  let cur = p1
  let extraPages = 0
  while (cur.more_after) {
    cur = await node.peer.call('session.items', { session_id: sidA, after_seq: cur.to_seq, limit: 500, lazy_images: true })
    assert.ok(cur.items.length > 0)
    extraPages++
  }
  const probe = await node.peer.call('session.items', { session_id: sidA, before_seq: 1, limit: 1, lazy_images: true })
  const firstText = p1.items.find((it) => it.role === 'user' && it.kind === 'text')
  const fetched = await node.peer.call('session.item', { session_id: sidA, item_id: firstText.id })

  assert.equal(meter.stats.bytesRead, 0, 'subsequent >64 MiB backfill pages, generation probe, and item lookup must read 0 bytes from disk')
  assert.ok(extraPages >= 2 && cur.to_seq === stepsA.length)
  assert.equal(probe.history, p1.history)
  assert.equal(fetched.id, firstText.id)

  // Rotating backfill to session B works cleanly; releasing paging lease evicts >64 MiB session A under ordinary budget.
  const pb1 = await node.peer.call('session.items', { session_id: sidB, after_seq: 0, limit: 500, lazy_images: true })
  assert.equal(pb1.more_after, true)
  clearPagingBrain()
  meter.reset()
  await readTranscriptAsync(infoA.brainDir, true)
  assert.ok(meter.stats.bytesRead > 64 * 1024 * 1024, 'after lease release, >64 MiB session A must no longer reside in ordinary cache')
})

test('session.watch cursor reuses settled listedTranscriptCache with zero disk reads', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-cursor-listed-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')

  const rawId = '66666666-6666-4666-8666-000000000001'
  const sid = `agy-${rawId}`
  const steps = makeMultiTurnSteps(400, { padBytes: 512 })
  writeBrainTranscript(agyDir, rawId, steps)
  writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Listed Session' }])
  installFakeNow(t, Date.now() + 5_000)

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    agyBin: join(home, 'missing-agy'),
    agyDir,
    home,
    socketPath: node.path,
    log: () => {},
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready
  await until('session listed', () => node.last('runtime.sessions')?.sessions?.some((s) => s.session_id === sid))

  const meter = installReadCounter(t, agyDir)
  const watchRes = await node.peer.call('session.watch', { session_id: sid })
  assert.equal(watchRes.ok, true)
  assert.equal(meter.stats.bytesRead, 0, 'session.watch cursor on a settled listed session must read 0 bytes from disk')
})

test('watch rpc.cancel signal cancels in-flight session.items cleanly via runtime-sdk', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-rpc-cancel-items-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')

  const rawId = '77777777-7777-4777-8777-000000000001'
  const sid = `agy-${rawId}`
  const steps = makeMultiTurnSteps(500, { padBytes: 256 })
  const { file } = writeBrainTranscript(agyDir, rawId, steps)
  writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length }])

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    agyBin: join(home, 'missing-agy'),
    agyDir,
    home,
    socketPath: node.path,
    refreshMs: 0,
    log: () => {},
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  const entered = Promise.withResolvers()
  const release = Promise.withResolvers()
  const origReadFile = fsPromises.readFile
  let holdOnce = true
  fsPromises.readFile = async function (path, ...rest) {
    if (path === file && holdOnce) {
      holdOnce = false
      entered.resolve()
      await release.promise
    }
    return origReadFile.call(this, path, ...rest)
  }
  syncBuiltinESMExports()
  t.after(() => {
    release.resolve()
    fsPromises.readFile = origReadFile
    syncBuiltinESMExports()
  })

  const ac = new AbortController()
  const req = node.peer.call('session.items', { session_id: sid, after_seq: 0, limit: 500 }, { signal: ac.signal, cancel: true })
  await entered.promise
  ac.abort(new Error('client timed out'))
  await assert.rejects(req, /client timed out/)
  release.resolve()
  await new Promise((r) => setImmediate(r))

  // A subsequent normal request still succeeds cleanly.
  const next = await node.peer.call('session.items', { session_id: sid, limit: 10 })
  assert.ok(next.items.length >= 10)
})

test('priority inheritance across async stat window promotes shared low-priority transcript flight without self-deadlock', { timeout: 10_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-stat-promote-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')

  const rawId = '88888888-8888-4888-8888-000000000001'
  const sid = `agy-${rawId}`
  // Enough steps (>32 lines) so applyTranscriptBufferAsync definitely hits yieldCooperative().
  const steps = makeMultiTurnSteps(120, { padBytes: 256 })
  const { brainDir, file } = writeBrainTranscript(agyDir, rawId, steps)
  writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Stat Window Promote' }])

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

  const origStat = fsPromises.stat
  const origReadFile = fsPromises.readFile
  const listEnteredRead = Promise.withResolvers()
  const listReleaseRead = Promise.withResolvers()
  const bgEnteredStat = Promise.withResolvers()
  const bgReleaseStat = Promise.withResolvers()
  let statCalls = 0
  let heldRead = false
  fsPromises.stat = async function (path, ...rest) {
    if (path === file) {
      statCalls++
      if (statCalls === 2) {
        bgEnteredStat.resolve()
        await bgReleaseStat.promise
      }
    }
    return origStat.call(this, path, ...rest)
  }
  fsPromises.readFile = async function (path, ...rest) {
    if (path === file && !heldRead) {
      heldRead = true
      listEnteredRead.resolve()
      await listReleaseRead.promise
    }
    return origReadFile.call(this, path, ...rest)
  }
  syncBuiltinESMExports()
  t.after(() => {
    bgReleaseStat.resolve()
    listReleaseRead.resolve()
    fsPromises.stat = origStat
    fsPromises.readFile = origReadFile
    syncBuiltinESMExports()
  })

  // 1. Low-priority scan (simulating listSessions) owns transcriptFlights[key] at prio=0.
  const listRead = readTranscriptAsync(brainDir, true, { priority: 'low' })
  await listEnteredRead.promise

  // 2. Low-priority session.items enters itemsFlights -> prepareFlights -> readTranscriptAsync and pauses in stat().
  const bgItems = node.peer.call('session.items', { session_id: sid, after_seq: 0, limit: 500 })
  await bgEnteredStat.promise

  // 3. Foreground high-priority session.items joins itemsFlights while bgItems is paused in stat(),
  //    bumping activeHighWork > 0 and promoting itemsCtrl -> prepareCtrl to prio=2.
  const fgItems = node.peer.call('session.items', { session_id: sid, turns: 1 })
  await new Promise((r) => setImmediate(r))
  await new Promise((r) => setImmediate(r))

  // 4. Resume bgItems past stat() so it joins listRead's transcriptFlight, then let listRead parse and yield.
  //    Without currentPrio() + child-attach-before-promote, listRead stays at prio=0 and deadlocks in waitHighIdle().
  bgReleaseStat.resolve()
  await new Promise((r) => setImmediate(r))
  await new Promise((r) => setImmediate(r))
  listReleaseRead.resolve()

  const [trRes, bgRes, fgRes] = await Promise.all([listRead, bgItems, fgItems])
  assert.equal(trRes.steps.length, steps.length)
  assert.ok(bgRes.items.length > 0)
  assert.ok(fgRes.items.length > 0)
})

test('session.watch cursor coldHit records lastPushedRevision so subsequent safe in-place updates still push', { timeout: 10_000 }, async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-cold-cursor-rev-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy')

  const rawId = '99999999-9999-4999-8999-000000000001'
  const sid = `agy-${rawId}`
  // >10 MiB settled transcript ending with a GENERIC tool-result step so an appended
  // same-step_index update takes the safeUpdates=true path (same history, same to_seq, higher updateVersion).
  const steps = makeMultiTurnSteps(2600, { padBytes: 8000 })
  steps.push({
    step_index: steps.length,
    type: 'PLANNER_RESPONSE',
    status: 'DONE',
    created_at: '2026-12-01T12:00:00Z',
    model: 'test-model',
    content: 'Running tool...',
    tool_calls: [{ name: 'run_command', args: { CommandLine: 'echo check' } }],
  })
  const lastStep = {
    step_index: steps.length,
    type: 'GENERIC',
    status: 'RUNNING',
    created_at: '2026-12-01T12:00:01Z',
    content: 'Created At: 2026-12-01T12:00:01Z\nCompleted At: 2026-12-01T12:00:01Z\nOutput:\ninitial output',
  }
  steps.push(lastStep)
  const { file } = writeBrainTranscript(agyDir, rawId, steps)
  writeSummaryDB(agyDir, [{ rawId, stepCount: steps.length, title: 'Cold In-Place Update' }])
  // Keep Date.now() advancing in real time while offset ahead of file ctime so settled checks and until() both work.
  const origNow = Date.now
  let offsetMs = 5_000
  Date.now = () => origNow() + offsetMs
  t.after(() => { Date.now = origNow })

  const node = await startFakeNode(t)
  const runtime = createAgyRuntime({
    agyBin: join(home, 'missing-agy'),
    agyDir,
    home,
    socketPath: node.path,
    refreshMs: 0,
    maxSessions: 0,
    watchPollMs: 30,
    log: () => {},
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready

  // Warm coldHistory without listSessions() initializing lastPushedSeq/History/Revision.
  const initial = await node.peer.call('session.items', { session_id: sid, limit: 20, lazy_images: true })
  assert.equal(initial.to_seq, steps.length)

  // Watch from tip: cursor() must hit coldHistory with 0 disk bytes AND record lastPushedRevision.
  const meter = installReadCounter(t, agyDir)
  const watchRes = await node.peer.call('session.watch', { session_id: sid, since_seq: 0 })
  assert.equal(watchRes.ok, true)
  assert.equal(meter.stats.bytesRead, 0, 'cursor() must hit coldHistory with 0 bytes read')

  // Append a safe in-place GENERIC update (same step_index, same history, same to_seq, higher updateVersion).
  const updatedLine = JSON.stringify({
    ...lastStep,
    status: 'DONE',
    content: 'Created At: 2026-12-01T12:00:01Z\nCompleted At: 2026-12-01T12:00:02Z\nOutput:\nIn-place GENERIC update delivered after coldHit cursor.',
  })
  fs.appendFileSync(file, `${updatedLine}\n`)
  offsetMs += 5_000

  await until('safe in-place update pushed to watcher after coldHit cursor', () =>
    node.all('session.items').some((batch) =>
      batch.history === initial.history &&
      batch.update === true &&
      (batch.items ?? []).some((it) => it.kind === 'tool_result' && it.text.includes('In-place GENERIC update delivered after coldHit cursor.'))),
  5_000)
})
