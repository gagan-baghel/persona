import { common } from '@kit.AbilityKit';
import { preferences, relationalStore } from '@kit.ArkData';
import { WIDGET_STORE_NAME } from '../core/WidgetCards';

export const WIDGET_SHARED_DB_NAME: string = 'persona_widget_shared.db';

/**
 * Multi-process-safe key-value store backed by SQLite WAL (`@kit.ArkData` `relationalStore`)
 * for sharing widget snapshots, form registries, interactive todo toggle queues,
 * WorkScheduler reconcile flags, and home launcher recent-chat metadata across
 * `EntryAbility`, `PersonaFormAbility`, and `PersonaWorkSchedulerAbility`.
 *
 * Avoids multi-process `@ohos.data.preferences` cache staleness & file clobbering.
 * Also maintains a cache-invalidated preferences read mirror ONLY for synchronous
 * `FormExtensionAbility.onAddForm()` initial render when an async DB read cannot block.
 */
class WidgetSharedStoreController {
  private stores: Map<string, relationalStore.RdbStore> = new Map();
  private opening: Map<string, Promise<relationalStore.RdbStore | undefined>> = new Map();
  private queues: Map<string, Promise<void>> = new Map();
  private resetEpoch: number = 0;

  private queue<T>(dbName: string, work: () => Promise<T>): Promise<T> {
    const prev = this.queues.get(dbName) || Promise.resolve();
    const next = prev.then(work, work);
    const tail = next.then(() => {}, () => {});
    this.queues.set(dbName, tail);
    tail.then((): void => {
      if (this.queues.get(dbName) === tail) {
        this.queues.delete(dbName);
      }
    });
    return next;
  }

  private hasRelationalStore(): boolean {
    try {
      return typeof relationalStore.getRdbStore === 'function';
    } catch (_) {
      return false;
    }
  }

  private async openDb(context: common.Context, dbName: string): Promise<relationalStore.RdbStore | undefined> {
    if (!this.hasRelationalStore()) return undefined;
    const existing = this.stores.get(dbName);
    if (existing) return existing;
    const inFlight = this.opening.get(dbName);
    if (inFlight) return inFlight;
    const epoch = this.resetEpoch;
    const openPromise = (async (): Promise<relationalStore.RdbStore | undefined> => {
      try {
        const store = await relationalStore.getRdbStore(context, {
          name: dbName,
          securityLevel: relationalStore.SecurityLevel.S2
        });
        await store.executeSql('CREATE TABLE IF NOT EXISTS widget_kv (k TEXT PRIMARY KEY, v TEXT NOT NULL)');
        if (epoch !== this.resetEpoch) return undefined;
        this.stores.set(dbName, store);
        return store;
      } catch (_) {
        return undefined;
      } finally {
        if (this.opening.get(dbName) === openPromise) {
          this.opening.delete(dbName);
        }
      }
    })();
    this.opening.set(dbName, openPromise);
    return openPromise;
  }

  private invalidatePrefsCacheSync(context: common.Context, prefsName: string): void {
    try {
      if (typeof preferences.removePreferencesFromCacheSync === 'function') {
        preferences.removePreferencesFromCacheSync(context, { name: prefsName });
      }
    } catch (_) {}
  }

  private async invalidatePrefsCache(context: common.Context, prefsName: string): Promise<void> {
    try {
      if (typeof preferences.removePreferencesFromCache === 'function') {
        await preferences.removePreferencesFromCache(context, { name: prefsName });
      }
    } catch (_) {}
  }

  private async mirrorToPreferences(
    context: common.Context,
    prefsName: string,
    entries: Record<string, string>
  ): Promise<void> {
    const keys = Object.keys(entries);
    if (keys.length === 0) return;
    try {
      await this.invalidatePrefsCache(context, prefsName);
      const pref = await preferences.getPreferences(context, prefsName);
      for (let i = 0; i < keys.length; i++) {
        await pref.put(keys[i], entries[keys[i]]);
      }
      await pref.flush();
    } catch (_) {}
  }

  /**
   * Fresh cross-process read of a single key from SQLite WAL.
   * Falls back to cache-invalidated preferences only in minimal host test stubs without `relationalStore`.
   */
  async get(
    context: common.Context,
    key: string,
    prefsMirrorName: string = WIDGET_STORE_NAME,
    dbName: string = WIDGET_SHARED_DB_NAME
  ): Promise<string> {
    const db = await this.openDb(context, dbName);
    if (db) {
      try {
        const rs = await db.querySql('SELECT v FROM widget_kv WHERE k = ?', [key]);
        try {
          if (rs.goToFirstRow()) {
            return rs.getString(0);
          }
          return '';
        } finally {
          rs.close();
        }
      } catch (_) {}
    }
    try {
      await this.invalidatePrefsCache(context, prefsMirrorName);
      const pref = await preferences.getPreferences(context, prefsMirrorName);
      return pref.getSync(key, '') as string;
    } catch (_) {
      return '';
    }
  }

  /**
   * Fresh cross-process batch read from SQLite WAL.
   */
  async getMany(
    context: common.Context,
    keys: readonly string[],
    prefsMirrorName: string = WIDGET_STORE_NAME,
    dbName: string = WIDGET_SHARED_DB_NAME
  ): Promise<Record<string, string>> {
    const out: Record<string, string> = {};
    for (let i = 0; i < keys.length; i++) {
      out[keys[i]] = '';
    }
    if (keys.length === 0) return out;
    const db = await this.openDb(context, dbName);
    if (db) {
      try {
        for (let i = 0; i < keys.length; i++) {
          const k = keys[i];
          const rs = await db.querySql('SELECT v FROM widget_kv WHERE k = ?', [k]);
          try {
            if (rs.goToFirstRow()) {
              out[k] = rs.getString(0);
            }
          } finally {
            rs.close();
          }
        }
        return out;
      } catch (_) {}
    }
    try {
      await this.invalidatePrefsCache(context, prefsMirrorName);
      const pref = await preferences.getPreferences(context, prefsMirrorName);
      for (let i = 0; i < keys.length; i++) {
        out[keys[i]] = pref.getSync(keys[i], '') as string;
      }
    } catch (_) {}
    return out;
  }

  /**
   * Atomic cross-process batch write inside a SQLite WAL transaction.
   */
  async putMany(
    context: common.Context,
    entries: Record<string, string>,
    prefsMirrorName: string = WIDGET_STORE_NAME,
    dbName: string = WIDGET_SHARED_DB_NAME
  ): Promise<void> {
    const keys = Object.keys(entries);
    if (keys.length === 0) return;
    await this.queue(dbName, async (): Promise<void> => {
      const db = await this.openDb(context, dbName);
      if (db) {
        db.beginTransaction();
        try {
          for (let i = 0; i < keys.length; i++) {
            const k = keys[i];
            await db.executeSql('INSERT OR REPLACE INTO widget_kv(k, v) VALUES (?, ?)', [k, entries[k]]);
          }
          db.commit();
        } catch (err) {
          try { db.rollBack(); } catch (_) {}
          throw err as Error;
        }
        await this.mirrorToPreferences(context, prefsMirrorName, entries);
        return;
      }
      await this.mirrorToPreferences(context, prefsMirrorName, entries);
    });
  }

  /**
   * Atomic cross-process read-modify-write inside a single SQLite WAL transaction so concurrent
   * updates from `EntryAbility`, `PersonaFormAbility`, and `PersonaWorkSchedulerAbility` never
   * clobber each other's keys.
   */
  async update<T>(
    context: common.Context,
    readKeys: readonly string[],
    mutator: (current: Record<string, string>) => WidgetStoreMutation<T>,
    prefsMirrorName: string = WIDGET_STORE_NAME,
    dbName: string = WIDGET_SHARED_DB_NAME
  ): Promise<T> {
    return this.queue(dbName, async (): Promise<T> => {
      const db = await this.openDb(context, dbName);
      if (db) {
        let mutation: WidgetStoreMutation<T>;
        let writeKeys: string[] = [];
        db.beginTransaction();
        try {
          const current: Record<string, string> = {};
          for (let i = 0; i < readKeys.length; i++) {
            const k = readKeys[i];
            current[k] = '';
            const rs = await db.querySql('SELECT v FROM widget_kv WHERE k = ?', [k]);
            try {
              if (rs.goToFirstRow()) {
                current[k] = rs.getString(0);
              }
            } finally {
              rs.close();
            }
          }
          mutation = mutator(current);
          writeKeys = Object.keys(mutation.writes);
          for (let i = 0; i < writeKeys.length; i++) {
            const wk = writeKeys[i];
            await db.executeSql('INSERT OR REPLACE INTO widget_kv(k, v) VALUES (?, ?)', [wk, mutation.writes[wk]]);
          }
          db.commit();
        } catch (err) {
          try { db.rollBack(); } catch (_) {}
          throw err as Error;
        }
        if (writeKeys.length > 0) {
          await this.mirrorToPreferences(context, prefsMirrorName, mutation.writes);
        }
        return mutation.result;
      }

      // Fallback for host unit tests without relationalStore stub
      const current: Record<string, string> = {};
      for (let i = 0; i < readKeys.length; i++) {
        current[readKeys[i]] = '';
      }
      try {
        await this.invalidatePrefsCache(context, prefsMirrorName);
        const pref = await preferences.getPreferences(context, prefsMirrorName);
        for (let i = 0; i < readKeys.length; i++) {
          current[readKeys[i]] = pref.getSync(readKeys[i], '') as string;
        }
      } catch (_) {}
      const mutation = mutator(current);
      await this.mirrorToPreferences(context, prefsMirrorName, mutation.writes);
      return mutation.result;
    });
  }

  /**
   * Synchronous cold-render read helper ONLY for `FormExtensionAbility.onAddForm()`, always
   * invalidating preferences cache first and followed immediately by an async WAL refresh.
   */
  readSyncMirror(
    context: common.Context,
    key: string,
    prefsMirrorName: string = WIDGET_STORE_NAME
  ): string {
    try {
      this.invalidatePrefsCacheSync(context, prefsMirrorName);
      const pref = preferences.getPreferencesSync(context, { name: prefsMirrorName });
      return pref.getSync(key, '') as string;
    } catch (_) {
      return '';
    }
  }

  resetForTests(): void {
    this.resetEpoch++;
    this.opening.clear();
    this.stores.clear();
    this.queues.clear();
  }
}

export interface WidgetStoreMutation<T> {
  writes: Record<string, string>;
  result: T;
}

export const widgetSharedStore: WidgetSharedStoreController = new WidgetSharedStoreController();
