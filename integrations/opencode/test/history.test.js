// #24036: driver.listHistory for the opencode companion and the in-process plugin host, and the cached session list it
// falls back to when opencode.db cannot be read.
// Every database is an in-memory synthetic SQLite catalog; no real opencode data or home directory is read.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { EventEmitter } from 'node:events'
import { DatabaseSync } from 'node:sqlite'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createOpencodeCompanion } from '../lib/companion.js'
import { createOpencodeHost } from '../lib/opencode.js'

const NOW = Date.now()
const DAY = 24 * 60 * 60 * 1000

/** Minimal opencode 1.x catalog: session/message/part with the columns the companion reads. */
function fakeV1Catalog() {
  const db = new DatabaseSync(':memory:')
  db.exec(`
    create table session (
      id text primary key, parent_id text, directory text not null, title text, model text, revert text,
      time_created integer not null, time_updated integer not null, time_archived integer
    );
    create table message (
      id text primary key, session_id text not null, time_created integer not null, time_updated integer not null, data text not null
    );
    create table part (
      id text primary key, message_id text not null, session_id text not null,
      time_created integer not null, time_updated integer not null, data text not null
    );
  `)
  const insert = db.prepare(
    'insert into session (id, parent_id, directory, title, model, revert, time_created, time_updated, time_archived) values (?,?,?,?,?,?,?,?,?)',
  )
  return {
    db,
    session(id, o = {}) {
      insert.run(
        id, o.parent ?? null, o.directory ?? '/work/app', o.title ?? `Session ${id}`, o.model ?? null, o.revert ?? null,
        o.created ?? NOW - DAY, o.updated ?? NOW, o.archived ?? null,
      )
    },
    openDb: async () => ({ all: (sql, ...p) => db.prepare(sql).all(...p), close() {} }),
  }
}

/** Minimal opencode 2.x catalog: session_v2/session_message with the columns both hosts read. */
function fakeV2Catalog() {
  const db = new DatabaseSync(':memory:')
  db.exec(`
    create table session_v2 (
      id text primary key, parent_id text, directory text not null, title text, model text, revert text,
      time_created integer not null, time_updated integer not null, time_idle integer, time_busy integer, time_archived integer
    );
    create table session_message (
      id text primary key, session_id text not null, type text not null, seq integer not null,
      time_created integer not null, time_updated integer not null, data text not null
    );
  `)
  const insert = db.prepare(
    'insert into session_v2 (id, parent_id, directory, title, model, revert, time_created, time_updated, time_idle, time_busy, time_archived) values (?,?,?,?,?,?,?,?,?,?,?)',
  )
  return {
    db,
    session(id, o = {}) {
      insert.run(
        id, o.parent ?? null, o.directory ?? '/work/app', o.title ?? `Session ${id}`, o.model ?? null, o.revert ?? null,
        o.created ?? NOW - DAY, o.updated ?? NOW, o.timeIdle ?? null, o.timeBusy ?? null, o.archived ?? null,
      )
    },
    openDb: async () => ({ all: (sql, ...p) => db.prepare(sql).all(...p), close() {} }),
  }
}

// A stand-in ACP event emitter: history tests never spawn the opencode binary.
function fakeAcp() {
  const acp = new EventEmitter()
  let nextId = 1
  acp.ensureStarted = async () => ({ agentCapabilities: { loadSession: true } })
  acp.newSession = async () => ({ sessionId: `ses_live_${nextId++}`, configOptions: [] })
  acp.stopChild = async () => {}
  acp.stop = async () => {}
  return acp
}

async function startCompanion(t, options) {
  const n = await startFakeNode(t)
  const companion = createOpencodeCompanion({
    socketPath: n.path,
    retryMs: 20,
    pushDelayMs: 5,
    home: '/synthetic/home',
    log: () => {},
    acp: fakeAcp(),
    discoverModels: async () => [],
    ...options,
  })
  t.after(() => companion.stop())
  await companion.start()
  await n.ready
  return { n, companion }
}

test('opencode companion history lists the full uncapped v1 catalog with real timestamps and archived rows', async (t) => {
  const cat = fakeV1Catalog()
  // More than the live list's 80-session window: every root must still reach history.
  for (let i = 0; i < 85; i++) {
    cat.session(`cap_${String(i).padStart(3, '0')}`, {
      title: `Capped window session ${i}`,
      updated: NOW - i * 60_000,
      created: NOW - i * 60_000 - 1000,
    })
  }
  const oldUpdated = NOW - 40 * DAY
  cat.session('old_session', { title: 'Thirty-plus days old', updated: oldUpdated, created: oldUpdated - 1000 })
  const archivedUpdated = NOW - 2 * DAY
  cat.session('archived_session', {
    title: 'Archived conversation', updated: archivedUpdated, created: archivedUpdated - 1000, archived: NOW - DAY,
  })
  cat.session('child_session', { parent: 'cap_000', title: 'Subagent thread', updated: NOW - 1000 })

  const { n } = await startCompanion(t, { openDb: cat.openDb })
  assert.equal(n.hello.caps.history, true, 'listHistory must declare caps.history')

  const res = await n.peer.call('sessions.history', { since: new Date(NOW - 45 * DAY).toISOString(), limit: 500 })
  assert.equal(res.complete, true)
  const ids = res.rows.map((r) => r.session_id)
  assert.equal(ids.length, 87, '85 recent roots plus the old and archived roots; the child is excluded')
  assert.ok(!ids.includes('child_session'), 'parent_id rows are subagent threads, not root sessions')
  assert.ok(ids.includes('old_session') && ids.includes('archived_session'))

  const old = res.rows.find((r) => r.session_id === 'old_session')
  assert.equal(old.updated_at, new Date(oldUpdated).toISOString(), 'persisted time_updated is preserved, not read time')
  assert.equal(old.started_at, new Date(oldUpdated - 1000).toISOString())
  assert.equal(old.cwd, '/work/app')
  assert.equal(old.space_kind, 'opencode')

  const archived = res.rows.find((r) => r.session_id === 'archived_session')
  assert.equal(archived.archived, true, 'time_archived maps to archived:true')
  assert.equal(archived.updated_at, new Date(archivedUpdated).toISOString())

  // Newest-first ordering by the real persisted time.
  const times = res.rows.map((r) => Date.parse(r.updated_at))
  for (let i = 1; i < times.length; i++) assert.ok(times[i - 1] >= times[i], 'rows are newest first')
})

test('opencode companion history honors since/until and pages with cursor without duplicates', async (t) => {
  const cat = fakeV1Catalog()
  const base = NOW - 60_000
  for (let i = 0; i < 25; i++) {
    const at = base - i * 1000
    cat.session(`page_${String(i).padStart(2, '0')}`, { title: `Page ${i}`, updated: at, created: at })
  }
  const { n } = await startCompanion(t, { openDb: cat.openDb })

  // Window filter: only the four newest rows (i=0..3) are at or after base-3500ms.
  const windowed = await n.peer.call('sessions.history', {
    since: new Date(base - 3500).toISOString(),
    until: new Date(NOW + DAY).toISOString(),
    limit: 50,
  })
  assert.deepEqual(windowed.rows.map((r) => r.session_id), ['page_00', 'page_01', 'page_02', 'page_03'])

  // Cursor paging with limit 10 across the whole catalog.
  const collected = []
  let cursor
  let pages = 0
  for (;;) {
    const page = await n.peer.call('sessions.history', {
      since: new Date(NOW - 40 * DAY).toISOString(),
      limit: 10,
      ...(cursor ? { cursor } : {}),
    })
    pages++
    collected.push(...page.rows.map((r) => r.session_id))
    if (!page.next_cursor) break
    cursor = page.next_cursor
    assert.ok(pages <= 10, 'paging must terminate')
  }
  assert.equal(pages, 3, '25 rows at limit 10 take three pages')
  assert.equal(collected.length, 25)
  assert.equal(new Set(collected).size, 25, 'cursor pages never repeat a session')
  assert.deepEqual(collected.slice(0, 5), ['page_00', 'page_01', 'page_02', 'page_03', 'page_04'], 'order stays newest first')
})

test('opencode companion history reports complete:false when the database cannot be opened', async (t) => {
  const n = await startFakeNode(t)
  const companion = createOpencodeCompanion({
    socketPath: n.path,
    retryMs: 20,
    home: '/synthetic/home',
    log: () => {},
    acp: fakeAcp(),
    discoverModels: async () => [],
    openDb: async () => { throw new Error('synthetic: database missing') },
  })
  t.after(() => companion.stop())
  await companion.start()
  await n.ready
  assert.equal(n.hello.caps.history, true)
  const res = await n.peer.call('sessions.history', { since: new Date(NOW - DAY).toISOString() })
  assert.deepEqual(res.rows, [])
  assert.equal(res.complete, false, 'an unreadable catalog must not be claimed complete')
})

test('opencode plugin host history lists the full v2 catalog including archived roots', async (t) => {
  const cat = fakeV2Catalog()
  for (let i = 0; i < 12; i++) {
    cat.session(`v2_${String(i).padStart(2, '0')}`, { title: `V2 session ${i}`, updated: NOW - i * 60_000 })
  }
  const oldUpdated = NOW - 20 * DAY
  cat.session('v2_old', { title: 'Old v2 chat', updated: oldUpdated, created: oldUpdated })
  cat.session('v2_archived', { title: 'Archived v2 chat', updated: NOW - 3 * DAY, archived: NOW - 2 * DAY })
  cat.session('v2_child', { parent: 'v2_00' })

  const n = await startFakeNode(t)
  const host = createOpencodeHost({ openDb: cat.openDb, pid: 4242, log: () => {} }, {
    socketPath: n.path, retryMs: 20, pushDelayMs: 5,
  })
  t.after(() => host.stop())
  const ctx = {
    location: { directory: '/work/app' },
    session: {},
    permission: {},
    model: { list: async () => [] },
    event: {
      async *subscribe({ signal }) {
        while (!signal.aborted) {
          await new Promise((resolve) => signal.addEventListener('abort', resolve, { once: true }))
        }
      },
    },
  }
  host.register(ctx)
  await n.ready
  assert.equal(n.hello.caps.history, true)

  const res = await n.peer.call('sessions.history', { since: new Date(NOW - 30 * DAY).toISOString(), limit: 200 })
  assert.equal(res.complete, true)
  const ids = res.rows.map((r) => r.session_id)
  assert.equal(ids.length, 14, '12 recent + old + archived; child excluded')
  assert.ok(!ids.includes('v2_child'))
  const archived = res.rows.find((r) => r.session_id === 'v2_archived')
  assert.equal(archived.archived, true)
  assert.equal(archived.updated_at, new Date(NOW - 3 * DAY).toISOString())
  const old = res.rows.find((r) => r.session_id === 'v2_old')
  assert.equal(old.updated_at, new Date(oldUpdated).toISOString())
})

test('opencode plugin host history reports complete:false and falls back to cached and created rows on DB query error and recovery', async (t) => {
  const cat = fakeV2Catalog()
  cat.session('v2_cached_1', { title: 'Cached v2 session', updated: NOW - 10_000, created: NOW - 20_000 })
  let failMode = ''
  let openCalls = 0
  const openDb = async () => {
    openCalls++
    const inner = await cat.openDb()
    return {
      all(sql, ...p) {
        if (failMode === 'busy') throw new Error('SQLITE_BUSY: database is locked')
        if (failMode === 'closed') throw new Error('database is closed')
        return inner.all(sql, ...p)
      },
      close() { inner.close() },
    }
  }

  const n = await startFakeNode(t)
  const host = createOpencodeHost({ openDb, pid: 4243, log: () => {} }, {
    socketPath: n.path, retryMs: 20, pushDelayMs: 5,
  })
  t.after(() => host.stop())
  const ctx = {
    location: { directory: '/work/app' },
    session: { create: async () => ({ id: 'v2_created_1', title: 'Live created' }) },
    permission: {},
    model: { list: async () => [] },
    event: {
      async *subscribe({ signal }) {
        while (!signal.aborted) {
          await new Promise((resolve) => signal.addEventListener('abort', resolve, { once: true }))
        }
      },
    },
  }
  host.register(ctx)
  await n.ready

  await until('cached v2 session listed', () => n.last('runtime.sessions')?.sessions?.some((s) => s.session_id === 'v2_cached_1'))
  const started = await n.peer.call('session.start', { cwd: '/work/app' })
  assert.equal(started.session.session_id, 'v2_created_1')
  await until('created v2 session listed', () => n.last('runtime.sessions')?.sessions?.some((s) => s.session_id === 'v2_created_1'))

  // Transient SQLITE_BUSY must not claim complete:true and must preserve cached DB + created rows.
  failMode = 'busy'
  const busyRes = await n.peer.call('sessions.history', {
    since: new Date(NOW - DAY).toISOString(),
    until: new Date(NOW + DAY).toISOString(),
    limit: 50,
  })
  assert.equal(busyRes.complete, false, 'DB query error must report complete:false')
  const busyIds = new Set(busyRes.rows.map((r) => r.session_id))
  assert.ok(busyIds.has('v2_cached_1'), 'DB query error must fall back to cached DB roots')
  assert.ok(busyIds.has('v2_created_1'), 'DB query error must preserve in-memory created sessions')

  // A closed-handle error must also degrade with cached + created rows and reset the DB handle for reopen.
  const opensBeforeClosed = openCalls
  failMode = 'closed'
  const closedRes = await n.peer.call('sessions.history', {
    since: new Date(NOW - DAY).toISOString(),
    until: new Date(NOW + DAY).toISOString(),
    limit: 50,
  })
  assert.equal(closedRes.complete, false, 'closed DB error must report complete:false')
  const closedIds = new Set(closedRes.rows.map((r) => r.session_id))
  assert.ok(closedIds.has('v2_cached_1'), 'closed DB error must fall back to cached DB roots')
  assert.ok(closedIds.has('v2_created_1'), 'closed DB error must preserve in-memory created sessions')

  failMode = ''
  const recovered = await n.peer.call('sessions.history', {
    since: new Date(NOW - DAY).toISOString(),
    until: new Date(NOW + DAY).toISOString(),
    limit: 50,
  })
  assert.equal(recovered.complete, true)
  assert.ok(openCalls > opensBeforeClosed, 'closed DB handle must be reset and reopened on next query')
  assert.ok(recovered.rows.some((r) => r.session_id === 'v2_cached_1'))
})

test('opencode companion history keeps live ACP sessions when opencode.db cannot be opened', async (t) => {
  const { n } = await startCompanion(t, {
    openDb: async () => { throw new Error('synthetic: database missing') },
  })
  const started = await n.peer.call('session.start', { cwd: '/work/live-only' })
  assert.equal(started.session.session_id, 'ses_live_1')

  // The SDK's default until is now, exclusive, which leaves out a session updated in this very millisecond: pass an
  // until just past now (the node always passes one).
  const res = await n.peer.call('sessions.history', { since: new Date(NOW - DAY).toISOString(), until: new Date(Date.now() + 1).toISOString(), limit: 50 })
  assert.equal(res.complete, false, 'missing database must report complete:false')
  assert.deepEqual(res.rows.map((r) => r.session_id), ['ses_live_1'], 'live ACP sessions must stay visible when opencode.db is unavailable')
})

test('opencode companion history reports complete:false and falls back to cached and live rows on DB query error', async (t) => {
  const cat = fakeV1Catalog()
  cat.session('cached_disk_1', { title: 'Cached disk session', updated: NOW - 10_000, created: NOW - 20_000 })
  let failQueries = false
  const openDb = async () => {
    const inner = await cat.openDb()
    return {
      all(sql, ...p) {
        if (failQueries) throw new Error('SQLITE_BUSY: database is locked')
        return inner.all(sql, ...p)
      },
      close() { inner.close() },
    }
  }

  const { n } = await startCompanion(t, { openDb })
  // Wait for startup listSessions() to populate listCache, then start an in-memory ACP session.
  await until('cached disk session listed', () => n.last('runtime.sessions')?.sessions?.some((s) => s.session_id === 'cached_disk_1'))
  const started = await n.peer.call('session.start', { cwd: '/work/live-fallback' })
  assert.equal(started.session.session_id, 'ses_live_1')

  // Simulate a subsequent SQLite query error during history enumeration.
  failQueries = true
  // The SDK's default until is now, exclusive, which leaves out a session updated in this very millisecond: pass an
  // until just past now (the node always passes one).
  const res = await n.peer.call('sessions.history', { since: new Date(NOW - DAY).toISOString(), until: new Date(Date.now() + 1).toISOString(), limit: 50 })
  assert.equal(res.complete, false, 'DB query failure must report complete:false')
  const ids = new Set(res.rows.map((r) => r.session_id))
  assert.ok(ids.has('cached_disk_1'), 'DB query failure must degrade to cached disk rows')
  assert.ok(ids.has('ses_live_1'), 'DB query failure must still include live ACP sessions')
})

test('opencode companion history reports complete:false when schema detection query throws', async (t) => {
  const { n } = await startCompanion(t, {
    openDb: async () => ({
      all() { throw new Error('SQLITE_CORRUPT: database disk image is malformed') },
      close() {},
    }),
  })
  const res = await n.peer.call('sessions.history', { since: new Date(NOW - DAY).toISOString(), limit: 50 })
  assert.equal(res.complete, false, 'schema detection query error must not report complete:true')
})

// ---- the session list across failed database reads ----

const BUSY = 'SQLITE_BUSY: database is locked'
const LIST_CACHE = 3000
const wideWindow = () => ({ since: new Date(NOW - DAY).toISOString(), until: new Date(NOW + DAY).toISOString(), limit: 50 })
const idsOf = (rows) => rows.map((r) => r.session_id).sort()

/** A catalog whose handle and open fail on demand, on a clock the test moves. reads counts the list queries tried. */
function flakyDb(cat) {
  const db = { clock: NOW, queryError: '', openError: '', reads: 0, now: () => db.clock }
  db.openDb = async () => {
    if (db.openError) throw new Error(db.openError)
    const inner = await cat.openDb()
    return {
      all(sql, ...p) {
        if (/time_archived is null order by/.test(sql)) db.reads++
        if (db.queryError) throw new Error(db.queryError)
        return inner.all(sql, ...p)
      },
      close() { inner.close() },
    }
  }
  return db
}

/** The rows of a list pushed now, once the fake node has them. */
async function listNow(n, runtime) {
  const before = n.all('runtime.sessions').length
  await runtime.listNow()
  await until('the session list', () => n.all('runtime.sessions').length > before)
  return n.last('runtime.sessions').sessions
}

async function startHost(t, deps) {
  const n = await startFakeNode(t)
  const host = createOpencodeHost({ pid: 4243, log: () => {}, ...deps }, {
    socketPath: n.path, retryMs: 20, pushDelayMs: 5, home: '/synthetic/home',
  })
  t.after(() => host.stop())
  const ctx = {
    location: { directory: '/work/app' },
    session: {},
    permission: {},
    model: { list: async () => [] },
    event: {
      async *subscribe({ signal }) {
        await new Promise((resolve) => signal.addEventListener('abort', resolve, { once: true }))
      },
    },
  }
  host.register(ctx)
  await n.ready
  return { n, host, ctx }
}

for (const [schema, catalog] of [['1.x', fakeV1Catalog], ['2.x', fakeV2Catalog]]) {
  test(`opencode companion keeps the last ${schema} session list when a read of opencode.db fails`, async (t) => {
    const cat = catalog()
    cat.session('disk_1')
    cat.session('disk_2')
    const db = flakyDb(cat)
    const { n, companion } = await startCompanion(t, { openDb: db.openDb, now: db.now })
    const list = async () => idsOf(await listNow(n, companion.runtime))
    assert.deepEqual(await list(), ['disk_1', 'disk_2'])

    db.queryError = BUSY
    db.clock += LIST_CACHE
    assert.deepEqual(await list(), ['disk_1', 'disk_2'], 'a busy database must not empty the list')
    const tried = db.reads
    assert.deepEqual(await list(), ['disk_1', 'disk_2'])
    assert.equal(db.reads, tried, 'a failed read is not tried again within the cache window')

    const history = await n.peer.call('sessions.history', wideWindow())
    assert.equal(history.complete, false)
    assert.deepEqual(idsOf(history.rows), ['disk_1', 'disk_2'], 'history falls back to the kept list')

    // Closing a session invalidates the cache: the failed read after it keeps the others without bringing it back.
    await n.peer.call('session.close', { session_id: 'disk_2' })
    assert.deepEqual(await list(), ['disk_1'])
    assert.ok(db.reads > tried, 'an invalidated cache is read again at once')

    db.queryError = ''
    cat.session('disk_3')
    db.clock += LIST_CACHE
    assert.deepEqual(await list(), ['disk_1', 'disk_3'], 'a recovered database is read after the cache window')

    // A session archived in opencode stays gone once a read has seen it.
    cat.db.exec(`update ${schema === '1.x' ? 'session' : 'session_v2'} set time_archived = 1 where id = 'disk_3'`)
    db.clock += LIST_CACHE
    assert.deepEqual(await list(), ['disk_1'])
    db.queryError = BUSY
    db.clock += LIST_CACHE
    assert.deepEqual(await list(), ['disk_1'])
  })
}

test('opencode companion keeps the last session list while a closed opencode.db cannot be reopened or its schema read', async (t) => {
  const cat = fakeV1Catalog()
  cat.session('disk_1')
  const db = flakyDb(cat)
  const { n, companion } = await startCompanion(t, { openDb: db.openDb, now: db.now })
  const list = async () => idsOf(await listNow(n, companion.runtime))
  assert.deepEqual(await list(), ['disk_1'])

  db.queryError = 'database is closed'
  db.clock += LIST_CACHE
  assert.deepEqual(await list(), ['disk_1'])
  db.openError = 'unable to open database file'
  db.clock += LIST_CACHE
  assert.deepEqual(await list(), ['disk_1'], 'a failed reopen keeps the list')
  const history = await n.peer.call('sessions.history', wideWindow())
  assert.equal(history.complete, false)
  assert.deepEqual(idsOf(history.rows), ['disk_1'], 'history falls back to the kept list while the database cannot be opened')

  db.openError = ''
  db.queryError = BUSY // the new handle fails on sqlite_master, before the schema is known
  db.clock += LIST_CACHE
  assert.deepEqual(await list(), ['disk_1'], 'a failed schema read keeps the list')

  db.queryError = ''
  cat.session('disk_2')
  db.clock += LIST_CACHE
  assert.deepEqual(await list(), ['disk_1', 'disk_2'])
})

test('opencode companion history falls back without the native sessions a conversation moved on from', async (t) => {
  const cat = fakeV1Catalog()
  cat.session('disk_1')
  cat.session('rotated_native')
  const db = flakyDb(cat)
  const absorbed = new Map()
  const { n, companion } = await startCompanion(t, {
    openDb: db.openDb, now: db.now, assistant: false, policyStore: { absorbed: () => absorbed, stop: async () => {} },
  })
  assert.deepEqual(idsOf(await listNow(n, companion.runtime)), ['disk_1', 'rotated_native'])

  absorbed.set('rotated_native', 'disk_1')
  db.queryError = BUSY
  const history = await n.peer.call('sessions.history', wideWindow())
  assert.equal(history.complete, false)
  assert.deepEqual(idsOf(history.rows), ['disk_1'])
})

test('opencode plugin host keeps the last session list when a read of opencode.db fails', async (t) => {
  const cat = fakeV2Catalog()
  cat.session('v2_1')
  cat.session('v2_2')
  cat.db.prepare('insert into session_message values (?,?,?,?,?,?,?)').run('m1', 'v2_1', 'assistant', 7, NOW, NOW,
    JSON.stringify({ content: [{ type: 'text', text: 'All done.' }], time: { created: NOW, completed: NOW } }))
  const db = flakyDb(cat)
  const { n, host, ctx } = await startHost(t, { openDb: db.openDb, now: db.now })
  const rows = () => listNow(n, host.runtime)
  const list = async () => idsOf(await rows())
  const before = await rows()
  assert.deepEqual(idsOf(before), ['v2_1', 'v2_2'])
  assert.equal(before.find((r) => r.session_id === 'v2_1').rev, 7)

  db.queryError = BUSY
  db.clock += LIST_CACHE
  assert.deepEqual(await rows(), before, 'a busy database must not empty the list or reset its rows')
  const tried = db.reads
  assert.deepEqual(await list(), ['v2_1', 'v2_2'])
  assert.equal(db.reads, tried, 'a failed read is not tried again within the cache window')

  const history = await n.peer.call('sessions.history', wideWindow())
  assert.equal(history.complete, false)
  assert.deepEqual(idsOf(history.rows), ['v2_1', 'v2_2'])

  // Deleting a session invalidates the cache: the failed read after it keeps the others without bringing it back.
  await host.onEvent(ctx, { id: 'e1', type: 'session.deleted', data: { sessionID: 'v2_2' } })
  assert.deepEqual(await list(), ['v2_1'])
  assert.ok(db.reads > tried, 'an invalidated cache is read again at once')
  assert.deepEqual(idsOf((await n.peer.call('sessions.history', wideWindow())).rows), ['v2_1'])

  db.queryError = ''
  cat.db.exec("delete from session_v2 where id = 'v2_2'")
  cat.session('v2_3')
  db.clock += LIST_CACHE
  assert.deepEqual(await list(), ['v2_1', 'v2_3'], 'a recovered database is read after the cache window')
})

for (const [label, start] of [
  ['companion', async (t, deps) => {
    const { n, companion } = await startCompanion(t, deps)
    return { n, runtime: companion.runtime }
  }],
  ['plugin host', async (t, deps) => {
    const { n, host } = await startHost(t, deps)
    return { n, runtime: host.runtime }
  }],
]) {
  test(`opencode ${label} lists nothing when opencode.db is not there`, async (t) => {
    const MISSING = 'opencode database not found: /synthetic/opencode.db'
    const cat = fakeV2Catalog()
    cat.session('v2_1')
    const db = flakyDb(cat)
    db.openError = MISSING
    const { n, runtime } = await start(t, { openDb: db.openDb, now: db.now })
    assert.deepEqual(await listNow(n, runtime), [], 'no database, no sessions')

    db.openError = ''
    db.clock += 60_000 // a missing database is looked for again after a minute
    assert.deepEqual(idsOf(await listNow(n, runtime)), ['v2_1'])

    // Removed later: the rows read before are not kept for a database that is gone.
    db.queryError = 'database is closed'
    db.openError = MISSING
    db.clock += LIST_CACHE
    await listNow(n, runtime)
    db.clock += LIST_CACHE
    assert.deepEqual(await listNow(n, runtime), [])
    const history = await n.peer.call('sessions.history', wideWindow())
    assert.equal(history.complete, false)
    assert.deepEqual(history.rows, [])
  })
}
