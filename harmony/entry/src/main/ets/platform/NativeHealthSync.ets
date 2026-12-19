import { common } from '@kit.AbilityKit';
import { preferences } from '@kit.ArkData';
import { healthStore } from '@kit.HealthServiceKit';
import { buildHealthKitDailySummary } from '../core/HealthKitBridge';
import type { HealthKitDailySummary, HealthKitSyncState } from '../core/HealthKitBridge';
import type { HealthSummarySnapshot } from '../core/PhoneToolsCatalog';
import { HEALTH_SNAPSHOT_REFRESH_MS, formatDayKey } from '../core/PhoneToolsCatalog';

const HEALTH_SYNC_PREFS: string = 'persona_health_kit_sync';
const OPT_IN_PREFIX: string = 'opt_in:';
const AUTO_WORKOUT_REPORTS_PREFIX: string = 'auto_workout_reports:';
const SNAPSHOT_SUMMARY_PREFIX: string = 'health:snapshot:';
const WATCHED_TYPES_PREFIX: string = 'health:watch:types:';
const WATCHED_SAMPLE_PREFIX: string = 'health:watch:snapshot:';
const HEALTH_SNAPSHOT_MAX_BYTES: number = 256 * 1024;

export interface HealthSnapshotBacking {
  get(key: string): Promise<string>;
  put(key: string, value: string): Promise<void>;
  remove(key: string): Promise<void>;
}

export interface HealthWatchedSampleRecord {
  id: string;
  endMs: number;
  json: Record<string, Object>;
}

export interface HealthWatchedTypeSnapshot {
  asOfMs: number;
  type: string;
  samples: HealthWatchedSampleRecord[];
}

export interface HealthSyncResult {
  state: HealthKitSyncState;
  summary: HealthKitDailySummary | undefined;
}

function normalizeScope(scope: string): string {
  const clean = (scope || '').trim();
  return clean || 'default';
}

function summaryKeyFor(scope: string): string {
  return SNAPSHOT_SUMMARY_PREFIX + normalizeScope(scope) + ':summary';
}

function watchedTypesKeyFor(scope: string): string {
  return WATCHED_TYPES_PREFIX + normalizeScope(scope);
}

function watchedSampleKeyFor(scope: string, typeName: string): string {
  return WATCHED_SAMPLE_PREFIX + normalizeScope(scope) + ':' + typeName;
}

function mergeSummarySnapshots(
  existing: HealthSummarySnapshot | undefined,
  incoming: HealthSummarySnapshot
): HealthSummarySnapshot {
  const mergedRows: Record<string, Record<string, Object>> = {};
  const metricSet: Set<string> = new Set<string>();
  if (existing && existing.rows) {
    for (const m of existing.metrics || []) metricSet.add(m);
    for (const day of Object.keys(existing.rows)) {
      const src = existing.rows[day];
      if (!src) continue;
      const copy: Record<string, Object> = {};
      for (const k of Object.keys(src)) copy[k] = src[k];
      mergedRows[day] = copy;
    }
  }
  for (const m of incoming.metrics || []) metricSet.add(m);
  for (const day of Object.keys(incoming.rows || {})) {
    const src = incoming.rows[day];
    if (!src) continue;
    let dst = mergedRows[day];
    if (!dst) {
      dst = {};
      mergedRows[day] = dst;
    }
    for (const k of Object.keys(src)) dst[k] = src[k];
  }
  // Enforce bounded RDB payload ceiling (<= 256 KiB) by pruning oldest days first.
  const days = Object.keys(mergedRows).sort();
  let keptStart = Math.max(0, days.length - 90);
  const buildBounded = (startIdx: number): HealthSummarySnapshot => {
    const trimmedRows: Record<string, Record<string, Object>> = {};
    for (let i = startIdx; i < days.length; i++) {
      trimmedRows[days[i]] = mergedRows[days[i]];
    }
    return {
      asOfMs: incoming.asOfMs,
      windowDays: Math.max(existing?.windowDays || 0, incoming.windowDays),
      metrics: Array.from(metricSet),
      rows: trimmedRows
    };
  };
  let candidate = buildBounded(keptStart);
  while (JSON.stringify(candidate).length > HEALTH_SNAPSHOT_MAX_BYTES && keptStart < days.length - 1) {
    keptStart++;
    candidate = buildBounded(keptStart);
  }
  return candidate;
}

class NativeHealthSyncController {
  private initializedContext: common.Context | undefined;
  private memoryStore: Map<string, string> = new Map();
  private lastSnapshotRefreshByScope: Map<string, number> = new Map();

  isCapable(): boolean {
    try {
      return canIUse('SystemCapability.Health.HealthStore') || canIUse('SystemCapability.Health.HealthService');
    } catch (_) {
      return false;
    }
  }

  private prefKey(scope: string): string {
    return OPT_IN_PREFIX + normalizeScope(scope);
  }

  private workoutReportsKey(scope: string): string {
    return AUTO_WORKOUT_REPORTS_PREFIX + normalizeScope(scope);
  }

  async isOptedIn(context: common.Context | undefined, scope: string): Promise<boolean> {
    if (!context || !scope) return false;
    try {
      const store = await preferences.getPreferences(context, HEALTH_SYNC_PREFS);
      const val = await store.get(this.prefKey(scope), false);
      return val === true;
    } catch (_) {
      return false;
    }
  }

  async setOptIn(context: common.Context | undefined, scope: string, enabled: boolean): Promise<boolean> {
    if (!context || !scope) return false;
    try {
      const store = await preferences.getPreferences(context, HEALTH_SYNC_PREFS);
      await store.put(this.prefKey(scope), enabled);
      await store.flush();
      return true;
    } catch (_) {
      return false;
    }
  }

  async isAutoWorkoutReportsEnabled(context: common.Context | undefined, scope: string): Promise<boolean> {
    if (!context || !scope) return false;
    try {
      const store = await preferences.getPreferences(context, HEALTH_SYNC_PREFS);
      const val = await store.get(this.workoutReportsKey(scope), false);
      return val === true;
    } catch (_) {
      return false;
    }
  }

  async setAutoWorkoutReportsEnabled(context: common.Context | undefined, scope: string, enabled: boolean): Promise<boolean> {
    if (!context || !scope) return false;
    try {
      const store = await preferences.getPreferences(context, HEALTH_SYNC_PREFS);
      await store.put(this.workoutReportsKey(scope), enabled);
      await store.flush();
      return true;
    } catch (_) {
      return false;
    }
  }

  // ---------- Locked-Phone Snapshot & Watch Cache (LocalStore-backed, scoped & bounded) ----------

  private async readBacking(backing: HealthSnapshotBacking | undefined, key: string): Promise<string> {
    if (backing) {
      try {
        const persisted = await backing.get(key);
        if (persisted) return persisted;
      } catch (_) { }
    }
    return this.memoryStore.get(key) || '';
  }

  private async writeBacking(backing: HealthSnapshotBacking | undefined, key: string, value: string): Promise<void> {
    if (value.length > HEALTH_SNAPSHOT_MAX_BYTES) return;
    this.memoryStore.set(key, value);
    if (backing) {
      try { await backing.put(key, value); } catch (_) { }
    }
  }

  private async removeBacking(backing: HealthSnapshotBacking | undefined, key: string): Promise<void> {
    this.memoryStore.delete(key);
    if (backing) {
      try { await backing.remove(key); } catch (_) { }
    }
  }

  resetMemoryCache(): void {
    this.memoryStore.clear();
    this.lastSnapshotRefreshByScope.clear();
  }

  async saveSummarySnapshot(
    backing: HealthSnapshotBacking | undefined,
    snapshot: HealthSummarySnapshot,
    scope: string = 'default'
  ): Promise<void> {
    const existing = await this.loadSummarySnapshot(backing, scope);
    const merged = mergeSummarySnapshots(existing, snapshot);
    const key = summaryKeyFor(scope);
    await this.writeBacking(backing, key, JSON.stringify(merged));
    this.lastSnapshotRefreshByScope.set(normalizeScope(scope), merged.asOfMs);
  }

  async loadSummarySnapshot(
    backing: HealthSnapshotBacking | undefined,
    scope: string = 'default'
  ): Promise<HealthSummarySnapshot | undefined> {
    const raw = await this.readBacking(backing, summaryKeyFor(scope));
    if (!raw) return undefined;
    try {
      const parsed = JSON.parse(raw) as HealthSummarySnapshot;
      if (!parsed || typeof parsed.asOfMs !== 'number' || !parsed.rows || typeof parsed.rows !== 'object') {
        return undefined;
      }
      return parsed;
    } catch (_) {
      return undefined;
    }
  }

  async saveWatchedTypes(
    backing: HealthSnapshotBacking | undefined,
    types: string[],
    scope: string = 'default'
  ): Promise<void> {
    await this.writeBacking(backing, watchedTypesKeyFor(scope), JSON.stringify(types));
  }

  async loadWatchedTypes(
    backing: HealthSnapshotBacking | undefined,
    scope: string = 'default'
  ): Promise<string[]> {
    const raw = await this.readBacking(backing, watchedTypesKeyFor(scope));
    if (!raw) return [];
    try {
      const parsed = JSON.parse(raw) as Object;
      if (!Array.isArray(parsed)) return [];
      return (parsed as Object[]).filter((item: Object) => typeof item === 'string') as string[];
    } catch (_) {
      return [];
    }
  }

  async saveWatchedSampleSnapshot(
    backing: HealthSnapshotBacking | undefined,
    typeName: string,
    snapshot: HealthWatchedTypeSnapshot,
    scope: string = 'default'
  ): Promise<void> {
    let samples = snapshot.samples.slice();
    let payload: HealthWatchedTypeSnapshot = { asOfMs: snapshot.asOfMs, type: snapshot.type, samples: samples };
    let encoded = JSON.stringify(payload);
    while (encoded.length > HEALTH_SNAPSHOT_MAX_BYTES && samples.length > 1) {
      samples = samples.slice(Math.ceil(samples.length / 4));
      payload = { asOfMs: snapshot.asOfMs, type: snapshot.type, samples: samples };
      encoded = JSON.stringify(payload);
    }
    await this.writeBacking(backing, watchedSampleKeyFor(scope, typeName), encoded);
  }

  async loadWatchedSampleSnapshot(
    backing: HealthSnapshotBacking | undefined,
    typeName: string,
    scope: string = 'default'
  ): Promise<HealthWatchedTypeSnapshot | undefined> {
    const raw = await this.readBacking(backing, watchedSampleKeyFor(scope, typeName));
    if (!raw) return undefined;
    try {
      const parsed = JSON.parse(raw) as HealthWatchedTypeSnapshot;
      if (!parsed || typeof parsed.asOfMs !== 'number' || !Array.isArray(parsed.samples)) return undefined;
      return parsed;
    } catch (_) {
      return undefined;
    }
  }

  async removeWatchedSampleSnapshot(
    backing: HealthSnapshotBacking | undefined,
    typeName: string,
    scope: string = 'default'
  ): Promise<void> {
    await this.removeBacking(backing, watchedSampleKeyFor(scope, typeName));
  }

  async refreshLockedSnapshotIfStale(
    context: common.Context | undefined,
    backing: HealthSnapshotBacking | undefined,
    nowMs: number = Date.now(),
    scope: string = 'default'
  ): Promise<boolean> {
    if (!context || !this.isCapable()) return false;
    const normScope = normalizeScope(scope);
    const lastMs = this.lastSnapshotRefreshByScope.get(normScope) || 0;
    if (lastMs > 0 && nowMs - lastMs < HEALTH_SNAPSHOT_REFRESH_MS) {
      return false;
    }
    try {
      const status = await this.checkStatus(context);
      if (status !== 'ready') return false;
      const dailyType = healthStore.samplePointHelper.dailyActivities.DATA_TYPE;
      if (!dailyType) return false;
      const startDate = new Date(nowMs);
      startDate.setDate(startDate.getDate() - 89);
      startDate.setHours(0, 0, 0, 0);
      const samples = await healthStore.readData({
        startTime: startDate.getTime(),
        endTime: nowMs,
        samplePointDataType: dailyType
      });
      if (!Array.isArray(samples) || samples.length === 0) {
        this.lastSnapshotRefreshByScope.set(normScope, nowMs);
        return false;
      }
      const rows: Record<string, Record<string, Object>> = {};
      for (const point of samples) {
        const day = formatDayKey(point.startTime || nowMs);
        let row = rows[day];
        if (!row) {
          row = {};
          rows[day] = row;
        }
        const fields = point.fields as Record<string, Object>;
        const stepVal = fields['step'];
        const distVal = fields['distance'];
        const calVal = fields['calorie'];
        if (typeof stepVal === 'number' && Number.isFinite(stepVal)) {
          row['steps'] = (typeof row['steps'] === 'number' ? (row['steps'] as number) : 0) + Math.round(stepVal);
        }
        if (typeof distVal === 'number' && Number.isFinite(distVal)) {
          row['distance'] = Math.round(((typeof row['distance'] === 'number' ? (row['distance'] as number) : 0) + distVal) * 10) / 10;
        }
        // DailyActivities.calorie is reported in small calories (cal); convert to kcal (/ 1000).
        if (typeof calVal === 'number' && Number.isFinite(calVal)) {
          row['active_energy'] = Math.round(((typeof row['active_energy'] === 'number' ? (row['active_energy'] as number) : 0) + calVal / 1000) * 10) / 10;
        }
      }
      await this.saveSummarySnapshot(backing, {
        asOfMs: nowMs,
        windowDays: 90,
        metrics: ['steps', 'distance', 'active_energy'],
        rows: rows
      }, normScope);
      return true;
    } catch (_) {
      return false;
    }
  }

  private authRequest(): healthStore.AuthorizationRequest | undefined {
    try {
      const dailyType = healthStore.samplePointHelper.dailyActivities.DATA_TYPE;
      const workoutType = healthStore.exerciseSequenceHelper.DATA_TYPE;
      const readTypes: healthStore.DataType[] = [];
      if (dailyType && typeof dailyType.id === 'number') readTypes.push(dailyType);
      if (workoutType && typeof workoutType.id === 'number') readTypes.push(workoutType);
      if (readTypes.length === 0) return undefined;
      return { readDataTypes: readTypes, writeDataTypes: [] };
    } catch (_) {
      return undefined;
    }
  }

  async ensureInitialized(context: common.Context): Promise<boolean> {
    if (!this.isCapable()) return false;
    try {
      if (this.initializedContext !== context && typeof healthStore.init === 'function') {
        await healthStore.init(context);
        this.initializedContext = context;
      }
      return true;
    } catch (_) {
      return false;
    }
  }

  async checkStatus(context: common.Context | undefined): Promise<HealthKitSyncState> {
    if (!context || !this.isCapable()) return 'unavailable';
    try {
      const ok = await this.ensureInitialized(context);
      if (!ok) return 'unavailable';
      const request = this.authRequest();
      if (!request) return 'unavailable';
      const response = await healthStore.getAuthorizations(request);
      const granted = response?.readDataTypes;
      if (!Array.isArray(granted) || granted.length === 0) return 'unauthorized';
      return 'ready';
    } catch (_) {
      return 'unavailable';
    }
  }

  async requestAuthorization(context: common.UIAbilityContext | undefined): Promise<HealthKitSyncState> {
    if (!context || !this.isCapable()) return 'unavailable';
    try {
      const ok = await this.ensureInitialized(context);
      if (!ok) return 'unavailable';
      const request = this.authRequest();
      if (!request) return 'unavailable';
      const response = await healthStore.requestAuthorizations(context, request);
      const granted = response?.readDataTypes;
      if (!Array.isArray(granted) || granted.length === 0) return 'unauthorized';
      return 'ready';
    } catch (_) {
      return 'unavailable';
    }
  }

  async syncDailySummary(context: common.UIAbilityContext | undefined, waterMl: number = 0, proteinGrams: number = 0): Promise<HealthSyncResult> {
    if (!context || !this.isCapable()) {
      return { state: 'unavailable', summary: undefined };
    }
    try {
      const status = await this.checkStatus(context);
      if (status !== 'ready') {
        const authStatus = status === 'unauthorized' ? await this.requestAuthorization(context) : status;
        if (authStatus !== 'ready') {
          return { state: authStatus, summary: undefined };
        }
      }
      const dailyType = healthStore.samplePointHelper.dailyActivities.DATA_TYPE;
      if (!dailyType) return { state: 'unavailable', summary: undefined };

      const now = Date.now();
      const startOfDay = new Date(now);
      startOfDay.setHours(0, 0, 0, 0);
      const startTime = startOfDay.getTime();

      let steps = 0;
      let caloriesKcal = 0;
      let workoutCount = 0;
      let activeMinutes = 0;

      const sampleReq: healthStore.SamplePointReadRequest = {
        startTime: startTime,
        endTime: now,
        samplePointDataType: dailyType
      };
      const samples = await healthStore.readData(sampleReq);
      for (const point of samples) {
        const fields = point.fields as Record<string, Object>;
        const stepVal = fields['step'];
        const calVal = fields['calorie'];
        if (typeof stepVal === 'number' && Number.isFinite(stepVal)) steps += stepVal;
        // DailyActivities.calorie is in small calories (cal); convert to kcal.
        if (typeof calVal === 'number' && Number.isFinite(calVal)) caloriesKcal += calVal / 1000;
      }

      try {
        const workoutReq: healthStore.ExerciseSequenceReadRequest = {
          startTime: startTime,
          endTime: now,
          exerciseType: null
        };
        const workouts = await healthStore.readData(workoutReq);
        workoutCount = workouts.length;
        for (const item of workouts) {
          const dur = typeof item.duration === 'number' && item.duration > 0
            ? item.duration
            : Math.max(0, item.endTime - item.startTime);
          activeMinutes += Math.round(dur / 60000);
        }
      } catch (_) {}

      return {
        state: 'ready',
        summary: buildHealthKitDailySummary({
          steps: steps,
          calories: caloriesKcal,
          activeMinutes: activeMinutes,
          workoutCount: workoutCount,
          waterMl: waterMl,
          proteinGrams: proteinGrams,
          updatedAt: now
        })
      };
    } catch (_) {
      return { state: 'unavailable', summary: undefined };
    }
  }

  async saveDailySample(context: common.Context | undefined, sample: healthStore.SamplePoint): Promise<boolean> {
    if (!context || !this.isCapable()) return false;
    try {
      const ok = await this.ensureInitialized(context);
      if (!ok) return false;
      await healthStore.saveData(sample);
      return true;
    } catch (_) {
      return false;
    }
  }
}

export const nativeHealthSync = new NativeHealthSyncController();
