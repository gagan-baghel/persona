/**
 * Pure TypeScript domain helpers for Wave 31D:
 * - Card `answered_by` / `answered_via` provenance (#22743)
 * - Cross-device meeting stop (`GET /api/v1/recordings?now=1`, `POST /api/v1/recordings/{id}/stop`)
 *   and quiet/long meeting reminders & guard settings (#22617, #22687)
 * - Live NVIDIA GPU readings (`gpus` in machine latest metrics, #22682)
 * - Custom pinned agent ordering (`PUT /api/v1/pins`, #22709)
 * - In-chat live computer screen panel mode resolution (#22695)
 *
 * Zero ArkUI dependencies so `node --test` suites can import directly.
 */

export interface InteractionAnsweredVia {
  readonly kind: string;
  readonly deviceId?: string;
  readonly device?: string;
  readonly platform?: string;
  readonly role?: string;
  readonly extension?: string;
  readonly channel?: string;
  readonly owner?: boolean;
}

export interface CardProvenance {
  readonly answeredBy: string;
  readonly answeredVia?: InteractionAnsweredVia;
}

export interface ProvenanceTextSpec {
  readonly key: string;
  readonly param?: string;
  readonly channelKey?: string;
}

function asRecord(value: Object | undefined | null): Record<string, Object> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as Record<string, Object>;
}

function textField(obj: Record<string, Object> | undefined, key: string): string {
  if (!obj) return '';
  const val = obj[key];
  return typeof val === 'string' ? val.trim() : '';
}

function finiteNumberField(obj: Record<string, Object> | undefined, key: string): number | undefined {
  if (!obj) return undefined;
  const val = obj[key];
  return typeof val === 'number' && Number.isFinite(val) ? val : undefined;
}

export function parseAnsweredVia(raw: Object | undefined | null): InteractionAnsweredVia | undefined {
  const obj = asRecord(raw);
  if (!obj) return undefined;
  const kind = textField(obj, 'kind');
  if (!kind) return undefined;
  const deviceId = textField(obj, 'device_id') || undefined;
  const device = textField(obj, 'device') || undefined;
  const platform = textField(obj, 'platform') || undefined;
  const role = textField(obj, 'role') || undefined;
  const extension = textField(obj, 'extension') || undefined;
  const channel = textField(obj, 'channel') || undefined;
  const owner = typeof obj['owner'] === 'boolean' ? (obj['owner'] as boolean) : undefined;
  return { kind, deviceId, device, platform, role, extension, channel, owner };
}

export function answeredViaToWire(via: InteractionAnsweredVia | undefined): Record<string, Object> | undefined {
  if (!via || !via.kind) return undefined;
  const out: Record<string, Object> = { kind: via.kind };
  if (via.deviceId) out['device_id'] = via.deviceId;
  if (via.device) out['device'] = via.device;
  if (via.platform) out['platform'] = via.platform;
  if (via.role) out['role'] = via.role;
  if (via.extension) out['extension'] = via.extension;
  if (via.channel) out['channel'] = via.channel;
  if (typeof via.owner === 'boolean') out['owner'] = via.owner;
  return out;
}

export function extractCardProvenance(
  rawOrRecord: Record<string, Object>,
  fallbackResolution?: Record<string, Object>
): CardProvenance {
  const res = asRecord(rawOrRecord['resolution']);
  const ix = asRecord(rawOrRecord['interaction']);
  const ixRes = asRecord(ix?.['resolution']);
  const fallback = asRecord(fallbackResolution);
  const answeredBy =
    textField(res, 'answered_by') ||
    textField(ixRes, 'answered_by') ||
    textField(fallback, 'answered_by') ||
    textField(rawOrRecord, 'answered_by') ||
    textField(ix, 'answered_by');
  const answeredVia =
    parseAnsweredVia(rawOrRecord['answered_via']) ||
    parseAnsweredVia(ix?.['answered_via']) ||
    parseAnsweredVia(res?.['answered_via']) ||
    parseAnsweredVia(ixRes?.['answered_via']) ||
    parseAnsweredVia(fallback?.['answered_via']);
  return { answeredBy, answeredVia };
}

export function describeAnsweredBy(answeredBy: string): ProvenanceTextSpec | undefined {
  const clean = answeredBy.trim();
  if (!clean) return undefined;
  if (clean === 'assistant') return { key: 'delegate_answered_title' };
  if (clean === 'terminal') return { key: 'delegate_answered_by_terminal' };
  if (clean === 'default') return { key: 'delegate_answered_by_default' };
  if (clean === 'timeout') return { key: 'supervision_answered_by_timeout' };
  return { key: 'supervision_answered_by_other', param: clean };
}

export function describeAnsweredVia(via: InteractionAnsweredVia | undefined): ProvenanceTextSpec | undefined {
  if (!via) return undefined;
  if (via.kind === 'device') {
    if (via.device && via.device.trim()) {
      return { key: 'supervision_answered_on_device', param: via.device.trim() };
    }
    return { key: 'supervision_answered_on_unnamed_device' };
  }
  if (via.kind === 'extension') {
    return { key: 'supervision_answered_by_extension', param: (via.extension || '').trim() || '?' };
  }
  if (via.kind === 'channel') {
    const ch = (via.channel || '').trim().toLowerCase();
    if (ch === 'lark' || ch === 'feishu') {
      return { key: 'supervision_answered_in_channel', channelKey: 'supervision_channel_lark' };
    }
    return { key: 'supervision_answered_in_channel', param: (via.channel || '').trim() || '?' };
  }
  if (via.kind === 'token') {
    return { key: 'supervision_answered_without_device' };
  }
  return undefined;
}

export interface ActiveHubRecording {
  readonly id: string;
  readonly name: string;
  readonly device: string;
  readonly startedAt: string;
  readonly startedAtMs: number;
}

export function parseActiveRecordingsNow(raw: Record<string, Object>): ActiveHubRecording[] {
  const rows = raw['now'];
  if (!Array.isArray(rows)) return [];
  const seen = new Set<string>();
  const out: ActiveHubRecording[] = [];
  for (const item of rows as Object[]) {
    const obj = asRecord(item);
    if (!obj) continue;
    const id = textField(obj, 'id').toLowerCase();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    const name = textField(obj, 'name');
    const device = textField(obj, 'device').toLowerCase() || 'phone';
    const startedAt = textField(obj, 'started_at');
    const parsedMs = startedAt ? Date.parse(startedAt) : Number.NaN;
    out.push({
      id,
      name,
      device,
      startedAt,
      startedAtMs: Number.isFinite(parsedMs) ? parsedMs : 0
    });
  }
  return out;
}

export function recordingDeviceLabelKey(device: string): string {
  const clean = device.trim().toLowerCase();
  if (clean === 'watch') return 'supervision_device_watch';
  if (clean === 'computer') return 'supervision_device_computer';
  if (clean === 'lark') return 'supervision_device_lark';
  return 'supervision_device_phone';
}

export function formatElapsedRecordingClock(startedAtMs: number, nowMs: number = Date.now()): string {
  if (!Number.isFinite(startedAtMs) || startedAtMs <= 0) return '';
  const totalSec = Math.max(0, Math.floor((nowMs - startedAtMs) / 1000));
  const hours = Math.floor(totalSec / 3600);
  const mins = Math.floor((totalSec % 3600) / 60);
  const secs = totalSec % 60;
  if (hours > 0) {
    return String(hours) + ':' + String(mins).padStart(2, '0') + ':' + String(secs).padStart(2, '0');
  }
  return String(mins).padStart(2, '0') + ':' + String(secs).padStart(2, '0');
}

export function parseRecordingStopState(raw: Record<string, Object>): 'stopping' | 'ended' {
  return textField(raw, 'state') === 'stopping' ? 'stopping' : 'ended';
}

export function isRecordingStopUnsupported(status: number, code: string): boolean {
  return status === 405 || status === 501 || (status === 404 && code !== 'recording_not_found');
}

export interface MeetingReminderState {
  readonly reason: 'quiet' | 'long';
  readonly minutes: number;
}

export function parseMeetingReminderFrame(frame: Record<string, Object>): MeetingReminderState | undefined {
  if (textField(frame, 'type') !== 'reminder') return undefined;
  const reason = textField(frame, 'reason');
  if (reason !== 'quiet' && reason !== 'long') return undefined;
  const rawMinutes = finiteNumberField(frame, 'minutes');
  const minutes = rawMinutes !== undefined && rawMinutes >= 0 ? Math.round(rawMinutes) : 0;
  return { reason, minutes };
}

export function formatMeetingReminderDurationParts(minutes: number): { readonly hours: number; readonly minutes: number } {
  const safe = Number.isFinite(minutes) && minutes > 0 ? Math.round(minutes) : 0;
  return { hours: Math.floor(safe / 60), minutes: safe % 60 };
}

export const MEETING_QUIET_CHOICES: readonly number[] = [0, 10, 20, 30, 60];
export const MEETING_LIMIT_CHOICES: readonly number[] = [0, 60, 120, 180, 240, 360];
export const DEFAULT_MEETING_QUIET_MINUTES = 20;
export const DEFAULT_MEETING_LIMIT_MINUTES = 180;
export const MIN_MEETING_QUIET_MINUTES = 5;
export const MAX_MEETING_QUIET_MINUTES = 240;
export const MIN_MEETING_LIMIT_MINUTES = 30;
export const MAX_MEETING_LIMIT_MINUTES = 720;

export function isValidMeetingQuietMinutes(minutes: number): boolean {
  return Number.isInteger(minutes) && (minutes === 0 || (minutes >= MIN_MEETING_QUIET_MINUTES && minutes <= MAX_MEETING_QUIET_MINUTES));
}

export function isValidMeetingLimitMinutes(minutes: number): boolean {
  return Number.isInteger(minutes) && (minutes === 0 || (minutes >= MIN_MEETING_LIMIT_MINUTES && minutes <= MAX_MEETING_LIMIT_MINUTES));
}

export function meetingGuardOptionsWithValue(choices: readonly number[], current: number): number[] {
  const list = choices.slice();
  if (Number.isInteger(current) && current >= 0 && !list.includes(current)) {
    list.push(current);
    list.sort((a: number, b: number) => a - b);
  }
  return list;
}

export function extractRecordingIdFromRelatedKey(relatedKey: string | undefined): string {
  const clean = (relatedKey || '').trim();
  if (!clean.startsWith('meeting-reminder:')) return '';
  const rest = clean.slice('meeting-reminder:'.length);
  const colon = rest.indexOf(':');
  return (colon >= 0 ? rest.slice(0, colon) : rest).trim().toLowerCase();
}

export interface MachineGpuReading {
  readonly index: number;
  readonly name: string;
  readonly utilizationPercent: number;
  readonly memoryUsedBytes: number;
  readonly memoryTotalBytes: number;
  readonly memoryPercent: number;
  readonly tempC: number;
}

export function parseMachineGpus(latest: Record<string, Object>): MachineGpuReading[] {
  const raw = latest['gpus'];
  if (!Array.isArray(raw)) return [];
  const parsed: MachineGpuReading[] = [];
  for (let i = 0; i < (raw as Object[]).length; i++) {
    const obj = asRecord((raw as Object[])[i]);
    if (!obj) continue;
    const rawIdx = finiteNumberField(obj, 'index');
    const index = rawIdx !== undefined && Number.isInteger(rawIdx) && rawIdx >= 0 ? rawIdx : i;
    const name = textField(obj, 'name') || 'GPU ' + String(index);
    const utilRaw = finiteNumberField(obj, 'utilization_percent');
    const utilizationPercent = utilRaw !== undefined && utilRaw >= 0 && utilRaw <= 100 ? utilRaw : -1;
    const memUsedRaw = finiteNumberField(obj, 'memory_used_bytes');
    const memTotalRaw = finiteNumberField(obj, 'memory_total_bytes');
    const memoryUsedBytes = memUsedRaw !== undefined && memUsedRaw >= 0 ? memUsedRaw : -1;
    const memoryTotalBytes = memTotalRaw !== undefined && memTotalRaw > 0 ? memTotalRaw : -1;
    const memoryPercent =
      memoryUsedBytes >= 0 && memoryTotalBytes > 0
        ? Math.max(0, Math.min(100, (100 * memoryUsedBytes) / memoryTotalBytes))
        : -1;
    const tempRaw = finiteNumberField(obj, 'temp_c') ?? finiteNumberField(obj, 'temperature_c');
    const tempC = tempRaw !== undefined && tempRaw > 0 && tempRaw <= 150 ? tempRaw : -1;
    parsed.push({
      index,
      name,
      utilizationPercent,
      memoryUsedBytes,
      memoryTotalBytes,
      memoryPercent,
      tempC
    });
  }
  parsed.sort((a: MachineGpuReading, b: MachineGpuReading) => a.index - b.index);
  return parsed;
}

export function formatGpuMemoryMbGb(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '—';
  const mib = bytes / (1024 * 1024);
  if (mib < 1024) {
    return String(Math.round(mib)) + ' MiB';
  }
  const gib = mib / 1024;
  return (gib >= 100 ? gib.toFixed(0) : gib >= 10 ? gib.toFixed(1) : gib.toFixed(2).replace(/\.?0+$/, '')) + ' GiB';
}

export function formatGpuVramUsage(usedBytes: number, totalBytes: number): string {
  if (usedBytes >= 0 && totalBytes > 0) {
    return formatGpuMemoryMbGb(usedBytes) + ' / ' + formatGpuMemoryMbGb(totalBytes);
  }
  if (totalBytes > 0) return formatGpuMemoryMbGb(totalBytes);
  if (usedBytes >= 0) return formatGpuMemoryMbGb(usedBytes);
  return '—';
}

export function formatGpuPercent(value: number): string {
  if (!Number.isFinite(value) || value < 0) return '—';
  return value.toFixed(value > 0 && value < 10 ? 1 : 0) + '%';
}

export function formatGpuSummaryText(gpu: MachineGpuReading): string {
  const parts: string[] = [];
  if (gpu.utilizationPercent >= 0) parts.push(formatGpuPercent(gpu.utilizationPercent));
  if (gpu.memoryUsedBytes >= 0 || gpu.memoryTotalBytes > 0) {
    parts.push(formatGpuVramUsage(gpu.memoryUsedBytes, gpu.memoryTotalBytes));
  }
  if (gpu.tempC > 0) parts.push(String(Math.round(gpu.tempC)) + '°C');
  return parts.join(' · ');
}

export function canMovePinnedIndex(index: number, total: number, direction: 'up' | 'down'): boolean {
  if (index < 0 || total <= 1 || index >= total) return false;
  return direction === 'up' ? index > 0 : index < total - 1;
}

/**
 * Reorders `pinsSessions` by swapping the matching pin entry for a visible pinned row with its
 * visible neighbor in `direction`. Preserves any hidden/offline/other-machine pins in `pinsSessions`.
 */
export function reorderPinnedKeys(
  pinsSessions: readonly string[],
  targetKeys: readonly string[],
  visiblePinnedKeySets: readonly (readonly string[])[],
  direction: 'up' | 'down'
): string[] | null {
  if (!pinsSessions.length || !targetKeys.length || visiblePinnedKeySets.length < 2) return null;
  const visibleRowIdx = visiblePinnedKeySets.findIndex((keys: readonly string[]) =>
    keys.some((k: string) => targetKeys.includes(k))
  );
  if (!canMovePinnedIndex(visibleRowIdx, visiblePinnedKeySets.length, direction)) return null;
  const neighborKeys = visiblePinnedKeySets[direction === 'up' ? visibleRowIdx - 1 : visibleRowIdx + 1];
  const srcIndex = pinsSessions.findIndex((p: string) => targetKeys.includes(p));
  const dstIndex = pinsSessions.findIndex((p: string) => neighborKeys.includes(p));
  if (srcIndex < 0 || dstIndex < 0 || srcIndex === dstIndex) return null;
  const next = pinsSessions.slice();
  const moved = next[srcIndex];
  next[srcIndex] = next[dstIndex];
  next[dstIndex] = moved;
  return next;
}

export type InChatScreenMode = 'split' | 'sheet';

export function resolveInChatScreenMode(isWide: boolean): InChatScreenMode {
  return isWide ? 'split' : 'sheet';
}
