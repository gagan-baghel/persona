import {
  assistantProfilePathForManager,
  managerHeader
} from '../core/LabsSettings';
import {
  assistantSnapshotFromRecord,
  hubUpdatePayloadFromRecord,
  type SettingsV2AssistantSnapshot,
  type SettingsV2HubUpdatePayload
} from '../core/SettingsV2Registry';
import type { ClientModel } from './ClientModel';

const SNAPSHOT_STORAGE_KEY: string = 'settings_v2_snapshot';
const SYNC_COOLDOWN_MS: number = 10000;

function scopeKeyFor(model?: ClientModel): string {
  if (!model || !model.profile || !model.profile.id) return '';
  const manager = model.profile.manager || model.rosterDefaultId || '';
  return model.scope() + '|' + manager;
}

/**
 * Shared reactive state coordinator for assistant config snapshots and Hub update readiness status
 * across `Index.ets`, `SettingsV2View.ets`, `LabsSettingsPage.ets`, `PhoneAgentSettingsPage.ets`,
 * and `SettingsV2Subpages.ets` without modifying `ClientModel.ets`.
 */
@ObservedV2
export class SettingsV2StateStore {
  @Trace activeScopeKey: string = '';
  @Trace assistantSnapshot: SettingsV2AssistantSnapshot = {};
  @Trace assistantRaw: Record<string, Object> = {};
  @Trace hubUpdate: SettingsV2HubUpdatePayload = {};
  @Trace hubUpdateRaw: Record<string, Object> = {};
  @Trace revision: number = 0;

  private cachedSnapshots: Map<string, SettingsV2AssistantSnapshot> = new Map<string, SettingsV2AssistantSnapshot>();
  private loadedCacheScopes: Set<string> = new Set<string>();
  private inFlightAssistantKey: string = '';
  private inFlightAssistantRevision: number = -1;
  private pendingAssistantSync: boolean = false;
  private pendingAssistantForce: boolean = false;
  private inFlightHubKey: string = '';
  private fetchedRevisionByScope: Map<string, number> = new Map<string, number>();
  private fetchedAtByScope: Map<string, number> = new Map<string, number>();
  private fetchedHubAtByScope: Map<string, number> = new Map<string, number>();

  /** Returns the current Settings v2 snapshot for `model` (empty when unpaired or demo). */
  snapshotFor(model?: ClientModel): SettingsV2AssistantSnapshot {
    if (!model || !model.profile?.id || model.demo) {
      return {};
    }
    const key = scopeKeyFor(model);
    if (key && key === this.activeScopeKey) {
      return this.assistantSnapshot;
    }
    return this.cachedSnapshots.get(key) || {};
  }

  /** Returns current cached Hub update payload if active for `model`. */
  hubUpdateFor(model?: ClientModel): SettingsV2HubUpdatePayload {
    if (!model || !model.profile?.id || model.demo) {
      return {};
    }
    const key = scopeKeyFor(model);
    if (key && key === this.activeScopeKey) {
      return this.hubUpdate;
    }
    return {};
  }

  /** Synchronously applies an assistant record loaded or saved elsewhere (e.g. Labs). */
  ingestAssistantRecord(model: ClientModel | undefined, raw?: Record<string, Object> | null): void {
    if (!model || !model.profile?.id || model.demo || !raw || Object.keys(raw).length === 0) {
      return;
    }
    const key = scopeKeyFor(model);
    if (!key) return;
    const snap = assistantSnapshotFromRecord(raw);
    this.cachedSnapshots.set(key, snap);
    this.fetchedRevisionByScope.set(key, model.assistantSettingsRevision);
    this.fetchedAtByScope.set(key, Date.now());
    this.activeScopeKey = key;
    this.assistantSnapshot = snap;
    this.assistantRaw = raw;
    this.revision++;
    this.persistSnapshot(model, snap);
  }

  /** Synchronizes assistant config and Hub update status with request coalescing. */
  sync(model?: ClientModel, force: boolean = false): void {
    if (!model || !model.profile?.id || model.demo) {
      this.pendingAssistantSync = false;
      this.pendingAssistantForce = false;
      if (this.activeScopeKey !== '') {
        this.activeScopeKey = '';
        this.assistantSnapshot = {};
        this.hubUpdate = {};
        this.hubUpdateRaw = {};
        this.revision++;
      }
      return;
    }

    const key = scopeKeyFor(model);
    if (key !== this.activeScopeKey) {
      this.pendingAssistantSync = false;
      this.pendingAssistantForce = false;
      this.activeScopeKey = key;
      this.assistantSnapshot = this.cachedSnapshots.get(key) || {};
      this.hubUpdate = {};
      this.hubUpdateRaw = {};
      this.revision++;
    }

    if (!this.loadedCacheScopes.has(key)) {
      this.loadedCacheScopes.add(key);
      this.restoreSnapshot(model, key);
    }

    if (!model.connected) {
      this.pendingAssistantSync = false;
      this.pendingAssistantForce = false;
      return;
    }

    const now = Date.now();
    const lastRev = this.fetchedRevisionByScope.get(key);
    const lastAt = this.fetchedAtByScope.get(key) || 0;
    const shouldFetchAssistant = force ||
      lastRev !== model.assistantSettingsRevision ||
      now - lastAt > SYNC_COOLDOWN_MS;
    if (shouldFetchAssistant) {
      void this.fetchAssistant(model, key, force, model.assistantSettingsRevision);
    }

    const lastHubAt = this.fetchedHubAtByScope.get(key) || 0;
    if (force || now - lastHubAt > SYNC_COOLDOWN_MS) {
      void this.fetchHubUpdate(model, key);
    }
  }

  private restoreSnapshot(model: ClientModel, expectedKey: string): void {
    if (typeof model.captureView !== 'function') return;
    const epoch = model.connectionGeneration();
    const scope = model.scope();
    const lease = model.captureView(SNAPSHOT_STORAGE_KEY);
    lease.read().then((raw: string) => {
      if (!raw || !model.owns(epoch, scope) || scopeKeyFor(model) !== expectedKey) return;
      if (this.fetchedAtByScope.has(expectedKey)) return;
      const parsed = JSON.parse(raw) as Record<string, Object>;
      if (!parsed || typeof parsed !== 'object') return;
      const snap = assistantSnapshotFromRecord(parsed);
      this.cachedSnapshots.set(expectedKey, snap);
      if (this.activeScopeKey === expectedKey) {
        this.assistantSnapshot = snap;
        this.revision++;
      }
    }).catch(() => {});
  }

  private persistSnapshot(model: ClientModel, snap: SettingsV2AssistantSnapshot): void {
    if (typeof model.captureView !== 'function') return;
    const lease = model.captureView(SNAPSHOT_STORAGE_KEY);
    lease.write(JSON.stringify(snap)).catch(() => {});
  }

  private async fetchAssistant(model: ClientModel, key: string, force: boolean, settingsRev: number): Promise<void> {
    if (this.inFlightAssistantKey === key) {
      if (force || settingsRev !== this.inFlightAssistantRevision) {
        this.pendingAssistantSync = true;
        if (force) {
          this.pendingAssistantForce = true;
        }
      }
      return;
    }
    const manager = model.profile.manager || model.rosterDefaultId || '';
    const path = assistantProfilePathForManager(manager);
    const header = managerHeader(manager);
    const epoch = model.connectionGeneration();
    const scope = model.scope();
    this.inFlightAssistantKey = key;
    this.inFlightAssistantRevision = settingsRev;
    this.pendingAssistantSync = false;
    this.pendingAssistantForce = false;
    try {
      const result = await model.repo().call(
        path,
        'GET',
        undefined,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        header
      );
      if (!model.owns(epoch, scope) || scopeKeyFor(model) !== key) return;
      const snap = assistantSnapshotFromRecord(result);
      this.cachedSnapshots.set(key, snap);
      this.fetchedRevisionByScope.set(key, settingsRev);
      this.fetchedAtByScope.set(key, Date.now());
      if (this.activeScopeKey === key) {
        this.assistantSnapshot = snap;
        this.assistantRaw = result;
        this.revision++;
      }
      this.persistSnapshot(model, snap);
    } catch (_) {
      // Preserve last cached Settings v2 state cleanly on transient offline errors.
    } finally {
      if (this.inFlightAssistantKey === key) {
        this.inFlightAssistantKey = '';
        this.inFlightAssistantRevision = -1;
        if (this.pendingAssistantSync && scopeKeyFor(model) === key && model.connected && !model.demo) {
          const rerunForce = this.pendingAssistantForce;
          this.pendingAssistantSync = false;
          this.pendingAssistantForce = false;
          this.sync(model, rerunForce);
        } else {
          this.pendingAssistantSync = false;
          this.pendingAssistantForce = false;
        }
      }
    }
  }

  private async fetchHubUpdate(model: ClientModel, key: string): Promise<void> {
    if (this.inFlightHubKey === key) return;
    const epoch = model.connectionGeneration();
    const scope = model.scope();
    this.inFlightHubKey = key;
    try {
      const result = await model.repo().call('/api/v1/hub/update');
      if (!model.owns(epoch, scope) || scopeKeyFor(model) !== key) return;
      this.fetchedHubAtByScope.set(key, Date.now());
      this.hubUpdateRaw = result;
      this.hubUpdate = hubUpdatePayloadFromRecord(result);
      this.revision++;
    } catch (_) {
      // Older hubs omit `/api/v1/hub/update`.
    } finally {
      if (this.inFlightHubKey === key) {
        this.inFlightHubKey = '';
      }
    }
  }
}

export const settingsV2StateStore: SettingsV2StateStore = new SettingsV2StateStore();
