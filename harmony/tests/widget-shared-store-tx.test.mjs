import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import test from 'node:test';
import { resolveArkTSImport } from './support/arkts-import.mjs';

let getRdbStoreImpl = null;
const prefsStore = new Map();

const state = {
  openCalls: 0,
  prefWrites: [],
  rollbacks: 0,
  commits: 0
};

function makeFakeRdb({ failOnSecondWrite = false } = {}) {
  const rows = new Map();
  let txSnapshot = null;
  let insertCount = 0;
  return {
    rows,
    beginTransaction() {
      txSnapshot = new Map(rows);
    },
    commit() {
      state.commits++;
      txSnapshot = null;
    },
    rollBack() {
      state.rollbacks++;
      if (txSnapshot) {
        rows.clear();
        for (const [k, v] of txSnapshot.entries()) rows.set(k, v);
        txSnapshot = null;
      }
    },
    async executeSql(sql, args = []) {
      if (sql.startsWith('CREATE TABLE')) return;
      if (sql.startsWith('INSERT OR REPLACE INTO widget_kv')) {
        insertCount++;
        if (failOnSecondWrite && insertCount === 2) {
          throw new Error('SQLITE_FULL');
        }
        rows.set(args[0], args[1]);
      }
    },
    async querySql(_sql, args = []) {
      const has = rows.has(args[0]);
      const val = has ? rows.get(args[0]) : '';
      return {
        goToFirstRow: () => has,
        getString: () => val,
        close() {}
      };
    }
  };
}

globalThis.__wssTestHooks = {
  reset() {
    state.openCalls = 0;
    state.prefWrites.length = 0;
    state.rollbacks = 0;
    state.commits = 0;
    prefsStore.clear();
    const db = makeFakeRdb();
    getRdbStoreImpl = async () => {
      state.openCalls++;
      return db;
    };
  },
  makeFakeRdb,
  setGetRdbStore(fn) { getRdbStoreImpl = fn; },
  state,
  prefsStore,
  getRdbStore: (...args) => getRdbStoreImpl(...args),
  getPreferences: async (_ctx, name) => ({
    put: async (k, v) => {
      state.prefWrites.push({ name, k, v });
      prefsStore.set(`${name}:${k}`, v);
    },
    getSync: (k, def) => (prefsStore.has(`${name}:${k}`) ? prefsStore.get(`${name}:${k}`) : def),
    flush: async () => {}
  })
};

const stubs = new Map([
  ['@kit.AbilityKit', 'export const common = {};'],
  ['@kit.ArkData', `export const relationalStore = {
    SecurityLevel: { S2: 2 },
    getRdbStore: (...args) => globalThis.__wssTestHooks.getRdbStore(...args)
  };
  export const preferences = {
    removePreferencesFromCache: async () => {},
    removePreferencesFromCacheSync: () => {},
    getPreferences: (...args) => globalThis.__wssTestHooks.getPreferences(...args),
    getPreferencesSync: () => ({ getSync: (_k, d) => d })
  };`]
]);

registerHooks({
  resolve(specifier, context, next) {
    if (stubs.has(specifier)) {
      return { url: 'wss-fence-stub:' + specifier, shortCircuit: true };
    }
    if (context.parentURL?.includes('/entry/src/main/ets/') && specifier.startsWith('.')) {
      return resolveArkTSImport(specifier, context.parentURL);
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url.startsWith('wss-fence-stub:')) {
      return { format: 'module', source: stubs.get(url.slice('wss-fence-stub:'.length)), shortCircuit: true };
    }
    if (url.endsWith('.ets') || url.endsWith('.ts')) {
      const cleaned = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*|@Trace\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(cleaned, { mode: 'transform' }), shortCircuit: true };
    }
    return next(url, context);
  }
});

const { widgetSharedStore } = await import('../entry/src/main/ets/platform/WidgetSharedStore.ets');

test('concurrent cold reads and writes coalesce into a single relationalStore.getRdbStore() call', async () => {
  globalThis.__wssTestHooks.reset();
  widgetSharedStore.resetForTests();

  let openEntered;
  let releaseOpen;
  const entered = new Promise((r) => { openEntered = r; });
  const gate = new Promise((r) => { releaseOpen = r; });
  const fakeDb = globalThis.__wssTestHooks.makeFakeRdb();

  globalThis.__wssTestHooks.setGetRdbStore(async () => {
    globalThis.__wssTestHooks.state.openCalls++;
    if (globalThis.__wssTestHooks.state.openCalls === 1) {
      openEntered();
    }
    await gate;
    return fakeDb;
  });

  const p1 = widgetSharedStore.get({}, 'k1');
  await entered;
  const p2 = widgetSharedStore.getMany({}, ['k1', 'k2']);
  const p3 = widgetSharedStore.putMany({}, { k1: 'v1' });

  releaseOpen();
  await Promise.all([p1, p2, p3]);

  assert.equal(
    globalThis.__wssTestHooks.state.openCalls,
    1,
    'concurrent cold operations on the same dbName must coalesce getRdbStore() into a single open'
  );
  widgetSharedStore.resetForTests();
});

test('putMany propagates SQLite transaction rollback failure and does not write rolled-back data to preferences mirror', async () => {
  globalThis.__wssTestHooks.reset();
  widgetSharedStore.resetForTests();

  const failingDb = globalThis.__wssTestHooks.makeFakeRdb({ failOnSecondWrite: true });
  globalThis.__wssTestHooks.setGetRdbStore(async () => {
    globalThis.__wssTestHooks.state.openCalls++;
    return failingDb;
  });

  await assert.rejects(
    () => widgetSharedStore.putMany({}, { a: '1', b: '2' }, 'widget_prefs'),
    /SQLITE_FULL/,
    'putMany must reject when the SQLite WAL transaction fails and rolls back'
  );

  assert.equal(globalThis.__wssTestHooks.state.rollbacks, 1);
  assert.equal(failingDb.rows.size, 0, 'SQLite WAL must remain rolled back');
  assert.equal(
    globalThis.__wssTestHooks.state.prefWrites.length,
    0,
    'rolled-back putMany must NOT mirror unpersisted entries into preferences'
  );
  widgetSharedStore.resetForTests();
});

test('resetForTests during in-flight openDb does not cache stale RDB handle', async () => {
  globalThis.__wssTestHooks.reset();
  widgetSharedStore.resetForTests();

  let openEntered;
  let releaseOpen;
  const entered = new Promise((r) => { openEntered = r; });
  const gate = new Promise((r) => { releaseOpen = r; });
  const staleDb = globalThis.__wssTestHooks.makeFakeRdb();
  const freshDb = globalThis.__wssTestHooks.makeFakeRdb();
  freshDb.rows.set('k', 'fresh');

  let calls = 0;
  globalThis.__wssTestHooks.setGetRdbStore(async () => {
    calls++;
    globalThis.__wssTestHooks.state.openCalls++;
    if (calls === 1) {
      openEntered();
      await gate;
      return staleDb;
    }
    return freshDb;
  });

  const p1 = widgetSharedStore.get({}, 'k');
  await entered;
  widgetSharedStore.resetForTests();
  releaseOpen();
  await p1;

  const val = await widgetSharedStore.get({}, 'k');
  assert.equal(val, 'fresh', 'stale openDb resolving after resetForTests must not populate stores cache');
  widgetSharedStore.resetForTests();
});
