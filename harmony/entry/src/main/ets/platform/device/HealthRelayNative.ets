import { common } from '@kit.AbilityKit';
import { healthStore } from '@kit.HealthServiceKit';
import type { HealthSnapshotBacking, HealthWatchedSampleRecord } from '../NativeHealthSync';
import { nativeHealthSync } from '../NativeHealthSync';
import { HEALTH_TYPE_CATALOG } from '../../core/PhoneToolsCatalog';
import type { HealthCatalogEntry } from '../../core/PhoneToolsCatalog';
import {
  DeviceRelayError,
  isRecord,
  relayError
} from '../../core/DeviceRelayProtocol';
import type { DeviceRelayOriginBinding, HealthRelayQuery } from '../../core/DeviceRelayProtocol';
import type {
  HealthRelayCache,
  HealthRelayCapabilities,
  HealthRelayDataSource,
  HealthRelayNativePage,
  HealthRelayRow
} from '../../core/HealthRelayService';

export interface HealthRelayEnvironment {
  context: () => common.UIAbilityContext | undefined;
  backing: () => HealthSnapshotBacking | undefined;
  scope: () => string;
  deviceLocked: () => Promise<boolean>;
  online?: () => boolean;
  capable?: () => boolean;
  initialize?: (context: common.Context) => Promise<boolean>;
  now?: () => number;
}

interface HealthTypeBinding {
  protocol: string;
  entryName: string;
  unit: string;
}

const NON_WORKOUT_BINDINGS: HealthTypeBinding[] = [
  { protocol: 'steps', entryName: 'step_count', unit: 'steps' },
  { protocol: 'heart_rate', entryName: 'heart_rate', unit: 'bpm' },
  { protocol: 'active_energy', entryName: 'active_energy_burned', unit: 'kcal' },
  { protocol: 'distance', entryName: 'distance_walking_running', unit: 'm' },
  { protocol: 'sleep', entryName: 'sleep_analysis', unit: 'min' }
];

const WORKOUT_BINDING: HealthTypeBinding = {
  protocol: 'workout', entryName: 'workout', unit: ''
};

const ALL_BINDINGS: HealthTypeBinding[] = NON_WORKOUT_BINDINGS.concat([WORKOUT_BINDING]);

interface NormalizedSample {
  id: string;
  endMs: number;
  source: string;
  value: number;
  startIso: string;
  endIso: string;
}

export interface HealthTools {
  queryHealthAccessMap(context: common.Context, entries: HealthCatalogEntry[]): Promise<Map<string, string>>;
  readLiveHealthSamplesForEntry(
    context: common.Context,
    entry: HealthCatalogEntry,
    startMs: number,
    endMs: number
  ): Promise<HealthWatchedSampleRecord[]>;
  readChunkedWorkouts(
    startMs: number,
    endMs: number,
    exerciseType: healthStore.SubDataType | healthStore.SubDataType[] | null,
    withDetails?: boolean
  ): Promise<healthStore.ExerciseSequence[]>;
  workoutRow(seq: healthStore.ExerciseSequence, index: number): Record<string, Object>;
}

function findEntry(name: string): HealthCatalogEntry | undefined {
  const key = name.trim().toLowerCase();
  return HEALTH_TYPE_CATALOG.find((item: HealthCatalogEntry): boolean =>
    item.name === key || item.identifier.toLowerCase() === key);
}

class NativeHealthToolsAdapter implements HealthTools {
  private readonly queryAccessFn: (context: common.Context, entries: HealthCatalogEntry[]) => Promise<Map<string, string>>;
  private readonly readSamplesFn: (
    context: common.Context,
    entry: HealthCatalogEntry,
    startMs: number,
    endMs: number
  ) => Promise<HealthWatchedSampleRecord[]>;
  private readonly readWorkoutsFn: (
    startMs: number,
    endMs: number,
    exerciseType: healthStore.SubDataType | healthStore.SubDataType[] | null,
    withDetails?: boolean
  ) => Promise<healthStore.ExerciseSequence[]>;
  private readonly workoutRowFn: (seq: healthStore.ExerciseSequence, index: number) => Record<string, Object>;

  constructor(
    queryAccessFn: (context: common.Context, entries: HealthCatalogEntry[]) => Promise<Map<string, string>>,
    readSamplesFn: (
      context: common.Context,
      entry: HealthCatalogEntry,
      startMs: number,
      endMs: number
    ) => Promise<HealthWatchedSampleRecord[]>,
    readWorkoutsFn: (
      startMs: number,
      endMs: number,
      exerciseType: healthStore.SubDataType | healthStore.SubDataType[] | null,
      withDetails?: boolean
    ) => Promise<healthStore.ExerciseSequence[]>,
    workoutRowFn: (seq: healthStore.ExerciseSequence, index: number) => Record<string, Object>
  ) {
    this.queryAccessFn = queryAccessFn;
    this.readSamplesFn = readSamplesFn;
    this.readWorkoutsFn = readWorkoutsFn;
    this.workoutRowFn = workoutRowFn;
  }

  queryHealthAccessMap(context: common.Context, entries: HealthCatalogEntry[]): Promise<Map<string, string>> {
    return this.queryAccessFn(context, entries);
  }

  readLiveHealthSamplesForEntry(
    context: common.Context,
    entry: HealthCatalogEntry,
    startMs: number,
    endMs: number
  ): Promise<HealthWatchedSampleRecord[]> {
    return this.readSamplesFn(context, entry, startMs, endMs);
  }

  readChunkedWorkouts(
    startMs: number,
    endMs: number,
    exerciseType: healthStore.SubDataType | healthStore.SubDataType[] | null,
    withDetails?: boolean
  ): Promise<healthStore.ExerciseSequence[]> {
    return this.readWorkoutsFn(startMs, endMs, exerciseType, withDetails);
  }

  workoutRow(seq: healthStore.ExerciseSequence, index: number): Record<string, Object> {
    return this.workoutRowFn(seq, index);
  }
}

async function loadHealthTools(): Promise<HealthTools> {
  const mod = await import('../NativePhoneToolsExtended');
  return new NativeHealthToolsAdapter(
    mod.queryHealthAccessMap,
    mod.readLiveHealthSamplesForEntry,
    mod.readChunkedWorkouts,
    mod.workoutRow
  );
}

function hash32(text: string, seed: number): string {
  let hash = seed >>> 0;
  for (let i = 0; i < text.length; i++) {
    hash ^= text.charCodeAt(i);
    hash = Math.imul(hash, 16777619) >>> 0;
  }
  return ('00000000' + hash.toString(16)).slice(-8);
}

function stableId(protocol: string, startMs: number, endMs: number, source: string, detail: string): string {
  const text = [protocol, String(startMs), String(endMs), source, detail].join('|');
  return protocol + ':' + String(startMs) + ':' + String(endMs) + ':' + hash32(text, 2166136261) + hash32(text, 2246822519);
}

function sourceText(raw: Record<string, Object>): string {
  const source = raw['source'];
  if (typeof source === 'string') return source.trim().slice(0, 256);
  if (isRecord(source)) {
    const bundle = source['bundle_id'];
    if (typeof bundle === 'string' && bundle.trim()) return bundle.trim().slice(0, 256);
    const name = source['name'];
    if (typeof name === 'string' && name.trim()) return name.trim().slice(0, 256);
  }
  return '';
}

function numericField(fields: Record<string, Object> | undefined, key: string): number | undefined {
  if (!fields) return undefined;
  const value = fields[key];
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined;
}

function sampleValue(protocol: string, raw: Record<string, Object>, endMs: number, startMs: number): number | undefined {
  const direct = raw['value'];
  if (typeof direct === 'number' && Number.isFinite(direct)) return direct;
  const fields = isRecord(raw['fields']) ? raw['fields'] as Record<string, Object> : undefined;
  let value: number | undefined;
  if (protocol === 'steps') value = numericField(fields, 'step');
  else if (protocol === 'heart_rate') {
    value = numericField(fields, 'bpm');
    if (value === undefined) value = numericField(fields, 'heartRate');
  } else if (protocol === 'active_energy') {
    const calories = numericField(fields, 'calorie');
    if (calories !== undefined) value = calories / 1000;
  } else if (protocol === 'distance') value = numericField(fields, 'distance');
  else if (protocol === 'sleep') {
    const summaries = isRecord(raw['summaries']) ? raw['summaries'] as Record<string, Object> : undefined;
    const durationSec = numericField(summaries, 'duration');
    if (durationSec !== undefined && durationSec > 0) value = durationSec / 60;
    else value = Math.max(0, endMs - startMs) / 60000;
  }
  if (value === undefined || !Number.isFinite(value) || value < 0) return undefined;
  return value;
}

function normalizeSample(
  binding: HealthTypeBinding,
  raw: HealthWatchedSampleRecord,
  snapshotAtMs: number
): NormalizedSample | undefined {
  const json = raw.json;
  const startMs = Date.parse(String(json['start'] || ''));
  const endMs = raw.endMs || Date.parse(String(json['end'] || ''));
  if (!Number.isFinite(startMs) || !Number.isFinite(endMs) || endMs <= 0 || endMs < startMs) return undefined;
  const value = sampleValue(binding.protocol, json, endMs, startMs);
  if (value === undefined) return undefined;
  const source = sourceText(json);
  let detail = '';
  try { detail = JSON.stringify(json['fields'] || json['summaries'] || {}); } catch (_) { }
  return {
    id: stableId(binding.protocol, startMs, endMs, source, detail + ':' + String(value)),
    endMs: endMs,
    source: source,
    value: value,
    startIso: new Date(startMs).toISOString(),
    endIso: new Date(endMs).toISOString()
  };
}

function recordValue(
  binding: HealthTypeBinding,
  sample: NormalizedSample,
  snapshotAtMs: number
): Record<string, Object> {
  const value: Record<string, Object> = {};
  value['id'] = sample.id;
  value['type'] = binding.protocol;
  value['unit'] = binding.unit;
  value['value'] = Math.round(sample.value * 100) / 100;
  value['start'] = sample.startIso;
  value['end'] = sample.endIso;
  value['snapshot_at'] = new Date(snapshotAtMs).toISOString();
  if (sample.source) value['source'] = sample.source;
  return value;
}

function summaryValue(
  binding: HealthTypeBinding,
  samples: NormalizedSample[],
  query: HealthRelayQuery,
  snapshotAtMs: number
): HealthRelayRow {
  let total = 0;
  for (const sample of samples) total += sample.value;
  const aggregate = binding.protocol === 'heart_rate' && samples.length > 0 ? total / samples.length : total;
  const rounded = Math.round(aggregate * 10) / 10;
  const startIso = new Date(query.startMs).toISOString();
  const endIso = new Date(query.endMs).toISOString();
  const value: Record<string, Object> = {};
  value['type'] = binding.protocol;
  value['unit'] = binding.unit;
  value['value'] = rounded;
  value['start'] = startIso;
  value['end'] = endIso;
  value['snapshot_at'] = new Date(snapshotAtMs).toISOString();
  const id = stableId('summary-' + binding.protocol, query.startMs, query.endMs, '', 'window');
  return { id: id, endMs: query.endMs, source: '', value: value };
}

function unavailable(message: string): DeviceRelayError {
  return relayError('unavailable', message);
}

export class HealthRelayNativeSource implements HealthRelayDataSource {
  private readonly environment: HealthRelayEnvironment;
  private readonly toolsLoader: () => Promise<HealthTools>;
  private everGranted: boolean = false;

  constructor(environment: HealthRelayEnvironment, toolsLoader?: () => Promise<HealthTools>) {
    this.environment = environment;
    this.toolsLoader = toolsLoader || loadHealthTools;
  }

  resetAccount(): void {
    this.everGranted = false;
  }

  async capabilities(): Promise<HealthRelayCapabilities> {
    const context = this.environment.context();
    if (!context || !this.capable()) {
      return { permission: 'unknown', availability: 'unavailable', types: this.typeRows(new Map<string, string>()) };
    }
    const entries = this.entries(ALL_BINDINGS);
    let access: Map<string, string>;
    try {
      const tools = await this.toolsLoader();
      access = await tools.queryHealthAccessMap(context, entries);
    } catch (_) {
      return { permission: 'unknown', availability: 'unavailable', types: this.typeRows(new Map<string, string>()) };
    }
    let granted = 0;
    let unknown = 0;
    let notGranted = 0;
    for (const binding of ALL_BINDINGS) {
      const state = access.get(binding.entryName) || 'unknown';
      if (state === 'granted') granted++;
      else if (state === 'not_granted') notGranted++;
      else if (state === 'unknown') unknown++;
    }
    if (granted > 0) this.everGranted = true;
    const types = this.typeRows(access);
    if (granted > 0) {
      return { permission: 'granted', availability: 'ready', types: types };
    }
    if (unknown > 0 || notGranted === 0) {
      return { permission: 'unknown', availability: 'unavailable', types: types };
    }
    return {
      permission: this.everGranted ? 'denied' : 'unknown',
      availability: this.everGranted ? 'permission_denied' : 'permission_required',
      types: types
    };
  }

  async read(query: HealthRelayQuery, isCancelled?: () => boolean): Promise<HealthRelayNativePage> {
    if (isCancelled && isCancelled()) throw relayError('cancelled', 'relay call cancelled');
    const context = this.environment.context();
    if (!context || !this.capable()) {
      throw unavailable('Health Service Kit is unavailable on this phone');
    }
    if (this.environment.online && !this.environment.online()) {
      throw unavailable('the phone is offline; the Health read was not attempted');
    }
    if (await this.environment.deviceLocked()) {
      throw unavailable('the phone is locked; unlock it and open Persona before reading Health data');
    }

    const requested = this.bindingsForQuery(query);
    const entries = this.entries(requested);
    let tools: HealthTools;
    try {
      tools = await this.toolsLoader();
    } catch (_) {
      throw unavailable('Health native reader is unavailable');
    }
    const access = await tools.queryHealthAccessMap(context, entries);
    const explicitlyRequested = query.types.length > 0;
    const granted: HealthTypeBinding[] = [];
    let unknown = 0;
    for (const binding of requested) {
      const state = access.get(binding.entryName) || 'unknown';
      if (state === 'granted') {
        granted.push(binding);
        this.everGranted = true;
      } else if (explicitlyRequested) {
        if (state === 'unknown') throw unavailable('Health authorization state is unavailable');
        if (state === 'unsupported') throw relayError('unsupported', 'requested Health type is not supported');
        throw this.permissionError(this.everGranted);
      } else if (state === 'unknown') {
        unknown++;
      }
    }
    if (granted.length === 0) {
      if (unknown > 0) throw unavailable('Health authorization state is unavailable');
      throw this.permissionError(this.everGranted);
    }

    const snapshotAtMs = this.now();
    const rows: HealthRelayRow[] = [];
    for (const binding of granted) {
      if (isCancelled && isCancelled()) throw relayError('cancelled', 'relay call cancelled');
      if (query.op === 'workouts' && binding.protocol !== 'workout') continue;
      try {
        if (binding.protocol === 'workout') {
          const workoutRows = await this.readWorkouts(tools, context, query);
          this.appendWorkoutRows(tools, rows, query, binding, workoutRows, snapshotAtMs);
          continue;
        }
        const entry = findEntry(binding.entryName);
        if (!entry) throw unavailable('requested Health type is unsupported');
        const rawSamples = await tools.readLiveHealthSamplesForEntry(context, entry, query.startMs, query.endMs);
        const samples: NormalizedSample[] = [];
        for (const raw of rawSamples) {
          const sample = normalizeSample(binding, raw, snapshotAtMs);
          if (sample) samples.push(sample);
        }
        if (query.op === 'summaries') {
          rows.push(summaryValue(binding, samples, query, snapshotAtMs));
        } else {
          for (const sample of samples) {
            const record = recordValue(binding, sample, snapshotAtMs);
            if (query.op === 'changes') {
              const changeValue: Record<string, Object> = {};
              changeValue['op'] = 'upsert';
              changeValue['record'] = record;
              changeValue['changed_at'] = new Date(snapshotAtMs).toISOString();
              rows.push({
                id: sample.id,
                // Stable record position: using snapshotAtMs here advances every page reread and
                // can repeat the same bounded page forever. changed_at remains the read time.
                endMs: sample.endMs,
                source: sample.source,
                value: changeValue
              });
            } else {
              rows.push({ id: sample.id, endMs: sample.endMs, source: sample.source, value: record });
            }
          }
        }
      } catch (error) {
        if (error instanceof DeviceRelayError) throw error;
        const currentAccess = await tools.queryHealthAccessMap(context, [entryFor(binding)]);
        const state = currentAccess.get(binding.entryName) || 'unknown';
        if (state === 'not_granted') {
          this.everGranted = true;
          throw this.permissionError(true);
        }
        throw unavailable('Health read failed; no empty result was substituted');
      }
    }
    return { rows: rows, snapshotAtMs: snapshotAtMs };
  }

  private permissionError(denied: boolean): DeviceRelayError {
    return denied || this.everGranted
      ? relayError('permission_denied', 'Health permission was revoked for this installation')
      : relayError('permission_required', 'Health read permission has not been granted');
  }

  private bindingsForQuery(query: HealthRelayQuery): HealthTypeBinding[] {
    if (query.op === 'workouts') return [WORKOUT_BINDING];
    if (query.types.length === 0) return ALL_BINDINGS.slice();
    const selected: HealthTypeBinding[] = [];
    for (const type of query.types) {
      const binding = ALL_BINDINGS.find((item: HealthTypeBinding): boolean => item.protocol === type);
      if (binding) selected.push(binding);
    }
    return selected;
  }

  private entries(bindings: HealthTypeBinding[]): HealthCatalogEntry[] {
    const result: HealthCatalogEntry[] = [];
    for (const binding of bindings) {
      const entry = findEntry(binding.entryName);
      if (entry) result.push(entry);
    }
    return result;
  }

  private typeRows(access: Map<string, string>): Record<string, Object>[] {
    const rows: Record<string, Object>[] = [];
    for (const binding of ALL_BINDINGS) {
      const row: Record<string, Object> = {};
      row['type'] = binding.protocol;
      row['unit'] = binding.unit;
      row['read'] = access.get(binding.entryName) === 'granted';
      row['write'] = false;
      rows.push(row);
    }
    return rows;
  }

  private async readWorkouts(
    tools: HealthTools,
    context: common.Context,
    query: HealthRelayQuery
  ): Promise<healthStore.ExerciseSequence[]> {
    // The existing helper chunks long windows and performs the same initialization as the
    // foreground workout tools. Keep the requested [start, end) window authoritative.
    await this.initialize(context);
    return await tools.readChunkedWorkouts(query.startMs, query.endMs, null, false);
  }

  private capable(): boolean {
    return this.environment.capable ? this.environment.capable() : nativeHealthSync.isCapable();
  }

  private now(): number {
    return this.environment.now ? this.environment.now() : Date.now();
  }

  private async initialize(context: common.Context): Promise<boolean> {
    return this.environment.initialize
      ? await this.environment.initialize(context)
      : await nativeHealthSync.ensureInitialized(context);
  }

  private appendWorkoutRows(
    tools: HealthTools,
    rows: HealthRelayRow[],
    query: HealthRelayQuery,
    binding: HealthTypeBinding,
    sequences: healthStore.ExerciseSequence[],
    snapshotAtMs: number
  ): void {
    if (query.op === 'summaries') {
      let seconds = 0;
      for (const seq of sequences) {
        // ExerciseSequence.duration is milliseconds; workoutRow converts it to seconds for the
        // report, so the aggregate must do the same before converting to protocol minutes.
        seconds += typeof seq.duration === 'number' && seq.duration > 0
          ? seq.duration / 1000 : Math.max(0, seq.endTime - seq.startTime) / 1000;
      }
      const sample: NormalizedSample = {
        id: 'workout-total', endMs: query.endMs, source: '', value: seconds / 60,
        startIso: new Date(query.startMs).toISOString(), endIso: new Date(query.endMs).toISOString()
      };
      rows.push(summaryValue(binding, [sample], query, snapshotAtMs));
      return;
    }

    for (let i = 0; i < sequences.length; i++) {
      const seq = sequences[i];
      if (seq.endTime < query.startMs || seq.startTime >= query.endMs) continue;
      const raw = tools.workoutRow(seq, i);
      const startIso = typeof raw['start'] === 'string' ? raw['start'] as string : new Date(seq.startTime).toISOString();
      const endIso = typeof raw['end'] === 'string' ? raw['end'] as string : new Date(seq.endTime).toISOString();
      const source = sourceText(raw);
      const duration = typeof raw['duration'] === 'number' ? raw['duration'] as number : 0;
      const id = stableId('workout', seq.startTime, seq.endTime, source,
        String(raw['activity'] || '') + ':' + String(duration));
      const report: Record<string, Object> = {};
      report['id'] = id;
      report['start'] = startIso;
      report['end'] = endIso;
      const activity = raw['activity'];
      if (typeof activity === 'string' && activity) {
        report['title'] = activity;
        report['activity'] = activity;
      }
      if (source) report['source'] = source;
      report['duration'] = duration;
      const optionalNumbers = ['distance', 'energy', 'elevation_gain', 'heart_rate_avg', 'heart_rate_max'];
      for (const key of optionalNumbers) {
        const value = raw[key];
        if (typeof value === 'number' && Number.isFinite(value)) report[key] = value;
      }

      if (query.op === 'workouts') {
        rows.push({ id: id, endMs: seq.endTime || seq.startTime, source: source, value: report });
      } else {
        const record: Record<string, Object> = {};
        record['id'] = id;
        record['type'] = 'workout';
        record['unit'] = 'min';
        record['value'] = Math.round((duration / 60) * 100) / 100;
        record['start'] = startIso;
        record['end'] = endIso;
        record['snapshot_at'] = new Date(snapshotAtMs).toISOString();
        if (source) record['source'] = source;
        if (query.op === 'changes') {
          const changeValue: Record<string, Object> = {};
          changeValue['op'] = 'upsert';
          changeValue['record'] = record;
          changeValue['changed_at'] = new Date(snapshotAtMs).toISOString();
          rows.push({
            id: id,
            endMs: seq.endTime || seq.startTime,
            source: source,
            value: changeValue
          });
        } else {
          rows.push({ id: id, endMs: seq.endTime || seq.startTime, source: source, value: record });
        }
      }
    }
  }
}

function entryFor(binding: HealthTypeBinding): HealthCatalogEntry {
  const entry = findEntry(binding.entryName);
  if (!entry) throw unavailable('requested Health type is unsupported');
  return entry;
}

/**
 * Reuses NativeHealthSync's scoped LocalStore merge: duplicate IDs are removed, same-end-ms
 * IDs sort deterministically and a late upload never moves the persisted cursor backwards.
 * Cache keys include both installation pseudonym and install generation.
 */
export class HealthRelaySnapshotCache implements HealthRelayCache {
  private readonly environment: HealthRelayEnvironment;
  private readonly knownKeys: Set<string> = new Set<string>();

  constructor(environment: HealthRelayEnvironment) {
    this.environment = environment;
  }

  async remember(
    origin: DeviceRelayOriginBinding,
    _query: HealthRelayQuery,
    rows: HealthRelayRow[],
    snapshotAtMs: number
  ): Promise<void> {
    const backing = this.environment.backing();
    if (!backing || rows.length === 0) return;
    const typeName = this.cacheKey(origin);
    const samples: HealthWatchedSampleRecord[] = rows.map((row: HealthRelayRow): HealthWatchedSampleRecord => {
      return { id: row.id, endMs: row.endMs, json: row.value };
    });
    this.knownKeys.add(typeName);
    await nativeHealthSync.saveWatchedSampleSnapshot(backing, typeName, {
      asOfMs: snapshotAtMs,
      type: typeName,
      samples: samples
    }, this.environment.scope());
  }

  async clearInstallation(origin: DeviceRelayOriginBinding): Promise<void> {
    const backing = this.environment.backing();
    if (!backing) return;
    const typeName = this.cacheKey(origin);
    await nativeHealthSync.removeWatchedSampleSnapshot(backing, typeName, this.environment.scope());
    this.knownKeys.delete(typeName);
  }

  async clearAccount(accountKey?: string, retiredBacking?: Object): Promise<void> {
    const backing = retiredBacking
      ? retiredBacking as HealthSnapshotBacking
      : this.environment.backing();
    if (!backing) {
      this.knownKeys.clear();
      return;
    }
    const scope = accountKey || this.environment.scope();
    for (const typeName of Array.from(this.knownKeys)) {
      // The captured backing belongs to the retiring account. Its cleanup method bypasses the
      // already-false live-scope check while retaining exact key and epoch validation.
      await nativeHealthSync.removeWatchedSampleSnapshot(backing, typeName, scope, true);
    }
    this.knownKeys.clear();
  }

  private cacheKey(origin: DeviceRelayOriginBinding): string {
    return 'relay_' + origin.installation_id + '_' + String(origin.installation_generation);
  }
}
