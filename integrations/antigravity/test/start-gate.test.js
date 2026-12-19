import assert from 'node:assert/strict'
import { test } from 'node:test'
import { performance } from 'node:perf_hooks'
import {
  boundedOption,
  createColdStartGate,
  estimateSharedAcpCpuMax,
  estimateSharedAcpMax,
  readCpuCores,
  readAvailableMemoryBytes,
  resolveSharedAcpMax,
  waitForColdStart,
} from '../lib/start-gate.js'

const GiB = 1024 * 1024 * 1024

test('configuration preserves defaults and bounds memory and wait overrides', () => {
  assert.equal(boundedOption(undefined, 25 * 60000, 86400000), 1500000)
  assert.equal(boundedOption(undefined, 4, 64), 4)
  assert.equal(boundedOption(undefined, 12000, 15000), 12000)
  for (const v of [-1, 'bad', Infinity, NaN]) assert.equal(boundedOption(v, 4, 64), 4)
  assert.equal(boundedOption('0', 4, 64), 0)
  assert.equal(boundedOption('999', 4, 64), 64)
  assert.equal(boundedOption('999999', 12000, 15000), 15000)
})

test('estimateSharedAcpMax scales with available memory, clamps to 1..64, and falls back to 4', () => {
  assert.equal(estimateSharedAcpMax(NaN), 4)
  assert.equal(estimateSharedAcpMax(0), 4)
  assert.equal(estimateSharedAcpMax(-100), 4)
  assert.equal(estimateSharedAcpMax(512 * 1024 * 1024), 1)
  assert.equal(estimateSharedAcpMax(2 * GiB), 1)
  assert.equal(estimateSharedAcpMax(8 * GiB), 4)
  assert.equal(estimateSharedAcpMax(16 * GiB), 8)
  assert.equal(estimateSharedAcpMax(64 * GiB), 32)
  assert.equal(estimateSharedAcpMax(256 * GiB), 64)
})

test('readAvailableMemoryBytes honors Linux MemAvailable, cgroup v2/v1 caps, Windows freemem, and macOS totalmem', () => {
  const meminfo = (availKiB) => `MemTotal:       67108864 kB\nMemFree:        1048576 kB\nMemAvailable:   ${availKiB} kB\n`
  const fakeRead = (files) => (path) => {
    if (Object.hasOwn(files, path)) return files[path]
    throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' })
  }
  assert.equal(
    readAvailableMemoryBytes({
      platform: 'linux',
      readFileSync: fakeRead({ '/proc/meminfo': meminfo(32 * 1024 * 1024) }),
      totalmem: () => 64 * GiB,
    }),
    32 * GiB,
  )
  assert.equal(
    readAvailableMemoryBytes({
      platform: 'linux',
      readFileSync: fakeRead({
        '/proc/meminfo': meminfo(32 * 1024 * 1024),
        '/sys/fs/cgroup/memory.max': String(12 * GiB),
        '/sys/fs/cgroup/memory.current': String(2 * GiB),
      }),
      totalmem: () => 64 * GiB,
    }),
    10 * GiB,
  )
  assert.equal(
    readAvailableMemoryBytes({
      platform: 'linux',
      readFileSync: fakeRead({
        '/proc/meminfo': meminfo(32 * 1024 * 1024),
        '/sys/fs/cgroup/memory/memory.limit_in_bytes': String(16 * GiB),
        '/sys/fs/cgroup/memory/memory.usage_in_bytes': String(4 * GiB),
      }),
      totalmem: () => 64 * GiB,
    }),
    12 * GiB,
  )
  assert.equal(
    readAvailableMemoryBytes({ platform: 'win32', freemem: () => 24 * GiB, totalmem: () => 64 * GiB }),
    24 * GiB,
  )
  assert.equal(
    readAvailableMemoryBytes({ platform: 'darwin', freemem: () => 512 * 1024 * 1024, totalmem: () => 32 * GiB }),
    32 * GiB,
  )
})

test('resolveSharedAcpMax prioritizes explicit option and env override over memory estimation while clamping 1..64', () => {
  assert.deepEqual(resolveSharedAcpMax({ availableBytes: 64 * GiB, cores: 32 }), { limit: 32, source: 'memory', availableBytes: 64 * GiB, cores: 32 })
  assert.deepEqual(resolveSharedAcpMax({ env: '12', availableBytes: 64 * GiB, cores: 2 }), { limit: 12, source: 'env', availableBytes: NaN, cores: NaN })
  assert.deepEqual(resolveSharedAcpMax({ option: 6, env: '12', availableBytes: 64 * GiB, cores: 1 }), { limit: 6, source: 'option', availableBytes: NaN, cores: NaN })
  assert.deepEqual(resolveSharedAcpMax({ env: '0', availableBytes: 64 * GiB }), { limit: 1, source: 'env', availableBytes: NaN, cores: NaN })
  assert.deepEqual(resolveSharedAcpMax({ env: '999', availableBytes: 64 * GiB, cores: 1 }), { limit: 64, source: 'env', availableBytes: NaN, cores: NaN })
  assert.deepEqual(resolveSharedAcpMax({ env: 'invalid', availableBytes: 16 * GiB, cores: 8 }), { limit: 8, source: 'memory', availableBytes: 16 * GiB, cores: 8 })
  assert.deepEqual(resolveSharedAcpMax({ availableBytes: NaN, cores: NaN }), { limit: 4, source: 'fallback', availableBytes: NaN, cores: NaN })
})

test('deadline clamps the last poll instead of adding another full polling interval', async () => {
  const logs = []
  const since = performance.now()
  await waitForColdStart({ busy: () => true, signal: new AbortController().signal, maxMs: 60, pollMs: 500, log: m => logs.push(m) })
  const elapsed = performance.now() - since
  assert.ok(elapsed >= 55 && elapsed < 400, `elapsed=${elapsed}`)
  assert.match(logs.at(-1), /timeout/)
})

test('an idle directory starts immediately and has no wait log', async () => {
  const logs = []
  await waitForColdStart({ busy: () => false, signal: new AbortController().signal, log: m => logs.push(m) })
  assert.deepEqual(logs, [])
})

test('cold-start gate skips repeated full-window waits during sustained activity and resets once idle', async () => {
  const gate = createColdStartGate({ cooldownMs: 5_000 })
  const logs = []
  let busy = true

  const firstStart = performance.now()
  const firstOutcome = await gate.wait({ busy: () => busy, signal: new AbortController().signal, maxMs: 60, pollMs: 15, log: (m) => logs.push(m) })
  assert.equal(firstOutcome, 'timeout')
  assert.ok(performance.now() - firstStart >= 55)

  const secondStart = performance.now()
  const secondOutcome = await gate.wait({ busy: () => busy, signal: new AbortController().signal, maxMs: 200, pollMs: 15, log: (m) => logs.push(m) })
  assert.equal(secondOutcome, 'skipped_sustained')
  assert.ok(performance.now() - secondStart < 40, 'second start burned courtesy window during sustained busy')
  assert.match(logs.at(-1), /skipped_sustained/)

  // Once work settles idle, the gate resets and honors the courtesy window again.
  busy = false
  assert.equal(await gate.wait({ busy: () => busy, signal: new AbortController().signal, maxMs: 60, pollMs: 15 }), 'idle')
  busy = true
  const afterIdleStart = performance.now()
  assert.equal(await gate.wait({ busy: () => busy, signal: new AbortController().signal, maxMs: 60, pollMs: 15 }), 'timeout')
  assert.ok(performance.now() - afterIdleStart >= 55)
})

test('the default shared cap is the smaller of the memory and CPU estimates; PERSONA_AGY_SHARED_MAX still overrides both (#23413)', () => {
  assert.equal(estimateSharedAcpCpuMax(NaN), NaN)
  assert.equal(estimateSharedAcpCpuMax(0), NaN)
  assert.equal(estimateSharedAcpCpuMax(1), 2)
  assert.equal(estimateSharedAcpCpuMax(2), 4)
  assert.equal(estimateSharedAcpCpuMax(8.9), 16)
  assert.equal(estimateSharedAcpCpuMax(64), 64)
  // 64 GiB on 2 cores: memory alone says 32, the CPU says 4.
  assert.deepEqual(resolveSharedAcpMax({ availableBytes: 64 * GiB, cores: 2 }), { limit: 4, source: 'cpu', availableBytes: 64 * GiB, cores: 2 })
  // 8 GiB on 16 cores: memory (4) is the tighter bound.
  assert.deepEqual(resolveSharedAcpMax({ availableBytes: 8 * GiB, cores: 16 }), { limit: 4, source: 'memory', availableBytes: 8 * GiB, cores: 16 })
  // Unknown memory on one core: the CPU narrows the fallback of 4.
  assert.deepEqual(resolveSharedAcpMax({ availableBytes: NaN, cores: 1 }), { limit: 2, source: 'cpu', availableBytes: NaN, cores: 1 })
  // Unknown cores never narrow anything.
  assert.deepEqual(resolveSharedAcpMax({ availableBytes: 64 * GiB, readCores: () => NaN }), { limit: 32, source: 'memory', availableBytes: 64 * GiB, cores: NaN })
  // An explicit cap is kept even above the CPU estimate.
  assert.deepEqual(resolveSharedAcpMax({ env: '20', availableBytes: 64 * GiB, cores: 2 }), { limit: 20, source: 'env', availableBytes: NaN, cores: NaN })
})

test('readCpuCores takes the scheduler parallelism and a cgroup v2 CPU quota', () => {
  const quota = text => (path) => { if (path === '/sys/fs/cgroup/cpu.max') return text; throw new Error('ENOENT') }
  assert.equal(readCpuCores({ platform: 'linux', availableParallelism: () => 16, readFileSync: quota('max 100000') }), 16)
  assert.equal(readCpuCores({ platform: 'linux', availableParallelism: () => 16, readFileSync: quota('250000 100000') }), 3)
  assert.equal(readCpuCores({ platform: 'linux', availableParallelism: () => 2, readFileSync: quota('800000 100000') }), 2)
  assert.equal(readCpuCores({ platform: 'linux', availableParallelism: () => 8, readFileSync: quota('garbage') }), 8)
  assert.equal(readCpuCores({ platform: 'darwin', availableParallelism: () => 10, readFileSync: quota('100000 100000') }), 10)
  assert.equal(readCpuCores({ platform: 'win32', availableParallelism: () => { throw new Error('x') }, cpus: () => [1, 2, 3] }), 3)
  assert.ok(Number.isNaN(readCpuCores({ platform: 'win32', availableParallelism: () => 0, cpus: () => [] })))
})

test('createColdStartGate coalesces concurrent callers into one wait/log window and reports busy source (#26408)', async () => {
  const gate = createColdStartGate({ cooldownMs: 5_000 })
  const logs = []
  const startedAt = performance.now()
  const [a, b, c] = await Promise.all([
    gate.wait({ busy: () => 'tracked', signal: new AbortController().signal, maxMs: 70, pollMs: 15, log: (m) => logs.push(m) }),
    gate.wait({ busy: () => 'tracked', signal: new AbortController().signal, maxMs: 70, pollMs: 15, log: (m) => logs.push(m) }),
    gate.wait({ busy: () => 'tracked', signal: new AbortController().signal, maxMs: 70, pollMs: 15, log: (m) => logs.push(m) }),
  ])
  const elapsed = performance.now() - startedAt
  assert.deepEqual([a, b, c], ['timeout', 'timeout', 'timeout'])
  assert.ok(elapsed >= 60 && elapsed < 250, `concurrent waits should share one window, elapsed=${elapsed}`)
  const events = logs.map((l) => JSON.parse(l))
  assert.deepEqual(events, [
    { event: 'agy_cold_start_gate', outcome: 'waiting', maxMs: 70, source: 'tracked' },
    { event: 'agy_cold_start_gate', outcome: 'timeout', source: 'tracked' },
  ])
})

test('createColdStartGate spares remaining concurrent waiters when one caller aborts and cancels cleanly when all abort (#26408)', async () => {
  const gate = createColdStartGate({ cooldownMs: 5_000 })
  const logs = []
  let busy = 'external_native_working'
  const ac1 = new AbortController()
  const ac2 = new AbortController()
  const p1 = gate.wait({ busy: () => busy, signal: ac1.signal, maxMs: 300, pollMs: 15, log: (m) => logs.push(m) })
  const p2 = gate.wait({ busy: () => busy, signal: ac2.signal, maxMs: 300, pollMs: 15, log: (m) => logs.push(m) })
  setTimeout(() => ac1.abort(new Error('caller-1-cancelled')), 20)
  setTimeout(() => { busy = false }, 55)
  await assert.rejects(p1, /caller-1-cancelled/)
  assert.equal(await p2, 'idle')
  const events = logs.map((l) => JSON.parse(l))
  assert.deepEqual(events, [
    { event: 'agy_cold_start_gate', outcome: 'waiting', maxMs: 300, source: 'external_native_working' },
    { event: 'agy_cold_start_gate', outcome: 'idle' },
  ])

  // If all callers abort, no timeout is logged and sustained cooldown is not armed.
  logs.length = 0
  busy = 'tracked'
  const ac3 = new AbortController()
  const p3 = gate.wait({ busy: () => busy, signal: ac3.signal, maxMs: 300, pollMs: 15, log: (m) => logs.push(m) })
  setTimeout(() => ac3.abort(new Error('only-caller-aborted')), 20)
  await assert.rejects(p3, /only-caller-aborted/)
  assert.deepEqual(logs.map((l) => JSON.parse(l)), [
    { event: 'agy_cold_start_gate', outcome: 'waiting', maxMs: 300, source: 'tracked' },
  ])
  const after = await gate.wait({ busy: () => busy, signal: new AbortController().signal, maxMs: 40, pollMs: 15, log: (m) => logs.push(m) })
  assert.equal(after, 'timeout')
})

test('createColdStartGate applies adaptive cooldown backoff on consecutive timeouts and resets on idle (#26408)', async () => {
  let clock = 1000
  const gate = createColdStartGate({ cooldownMs: 100, maxCooldownMs: 400, now: () => clock })
  const logs = []
  let busy = 'external_native_working'

  // 1st timeout arms 100ms cooldown (clock advances past deadline inside busy check).
  let polls = 0
  assert.equal(await gate.wait({
    busy: () => { if (++polls > 1) clock += 50; return busy },
    signal: new AbortController().signal,
    maxMs: 40,
    pollMs: 5,
    log: (m) => logs.push(m),
  }), 'timeout')
  // Within 100ms cooldown -> skipped_sustained with source.
  clock += 80
  assert.equal(await gate.wait({ busy: () => busy, signal: new AbortController().signal, maxMs: 40, pollMs: 5, log: (m) => logs.push(m) }), 'skipped_sustained')
  assert.equal(JSON.parse(logs.at(-1)).source, 'external_native_working')

  // Past 1st 100ms cooldown -> 2nd consecutive timeout arms 200ms cooldown.
  clock += 30
  polls = 0
  assert.equal(await gate.wait({
    busy: () => { if (++polls > 1) clock += 50; return busy },
    signal: new AbortController().signal,
    maxMs: 40,
    pollMs: 5,
    log: (m) => logs.push(m),
  }), 'timeout')
  // At +150ms (past base 100ms, within 200ms backed-off cooldown) -> still skipped_sustained.
  clock += 150
  assert.equal(await gate.wait({ busy: () => busy, signal: new AbortController().signal, maxMs: 40, pollMs: 5, log: (m) => logs.push(m) }), 'skipped_sustained')

  // Idle check clears both cooldown and consecutive backoff counter.
  busy = false
  assert.equal(await gate.wait({ busy: () => busy, signal: new AbortController().signal, maxMs: 40, pollMs: 5 }), 'idle')
  busy = 'tracked'
  polls = 0
  assert.equal(await gate.wait({
    busy: () => { if (++polls > 1) clock += 50; return busy },
    signal: new AbortController().signal,
    maxMs: 40,
    pollMs: 5,
  }), 'timeout')
  clock += 110
  polls = 0
  assert.equal(await gate.wait({
    busy: () => { if (++polls > 1) clock += 50; return busy },
    signal: new AbortController().signal,
    maxMs: 40,
    pollMs: 5,
  }), 'timeout', 'after idle reset, cooldown returns to base 100ms instead of staying backed off at 200ms')
})

test('createColdStartGate.reset aborts active polling flight and releases waiters promptly', async () => {
  const gate = createColdStartGate({ cooldownMs: 5_000 })
  let polls = 0
  const startedAt = performance.now()
  const waiting = gate.wait({
    busy: () => { polls++; return 'tracked' },
    signal: new AbortController().signal,
    maxMs: 5_000,
    pollMs: 15,
  })
  await new Promise((r) => setTimeout(r, 30))
  gate.reset()
  const outcome = await waiting
  const elapsed = performance.now() - startedAt
  assert.equal(outcome, 'idle')
  assert.ok(elapsed < 500, `reset should wake active waiter immediately, elapsed=${elapsed}ms`)
  const pollsAfterReset = polls
  await new Promise((r) => setTimeout(r, 50))
  assert.equal(polls, pollsAfterReset, 'orphaned polling loop continued after reset()')
})

test('waitForColdStart and createColdStartGate.wait handle omitted signal', async () => {
  assert.equal(await waitForColdStart({ busy: () => false, maxMs: 40, pollMs: 10 }), 'idle')
  const gate = createColdStartGate({ cooldownMs: 100 })
  assert.equal(await gate.wait({ busy: () => 'tracked', maxMs: 25, pollMs: 10 }), 'timeout')
})
