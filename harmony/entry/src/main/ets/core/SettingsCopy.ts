/**
 * Multi-assistant portable Settings Copy (`#23400`) protocol & state helpers.
 * Pure TypeScript with zero ArkUI imports so host tests and ArkTS sheets share one implementation.
 *
 * Server contract (`server/internal/assistantwire/settings_copy.go`, `server/internal/assistant/settings/copy.go`):
 * - `POST /api/v1/assistant/settings/copy/preview` (requires `X-Persona-Manager`)
 * - `POST /api/v1/assistant/settings/copy` (requires `X-Persona-Manager`, `source_revision`, target revisions)
 * - Maximum 16 target assistants per call (`SETTINGS_COPY_MAX_TARGETS`).
 * - Secrets, standing grants, tokens, and local paths never travel between assistants.
 */

export const SETTINGS_COPY_PREVIEW_PATH: string = '/api/v1/assistant/settings/copy/preview';
export const SETTINGS_COPY_APPLY_PATH: string = '/api/v1/assistant/settings/copy';
export const SETTINGS_COPY_MANAGER_HEADER: string = 'X-Persona-Manager';
export const SETTINGS_COPY_MAX_TARGETS: number = 16;

export const PORTABLE_COPY_KEYS: readonly PortableCopyKey[] = [
  'main_tasks_quiet',
  'supervised_tasks_quiet_unread',
  'main_background_folded',
  'recent_task_chats',
  'idle_auto_compact'
];

export type PortableCopyKey =
  | 'main_tasks_quiet'
  | 'supervised_tasks_quiet_unread'
  | 'main_background_folded'
  | 'recent_task_chats'
  | 'idle_auto_compact';

export type SettingsCopyStatus = 'ok' | 'offline' | 'conflict' | 'denied' | 'unknown';

export interface SettingsCopyManagerInfo {
  readonly id: string;
  readonly name: string;
  readonly online: boolean;
  readonly isDefault?: boolean;
}

export interface SettingsCopyValue {
  readonly key: PortableCopyKey;
  readonly value: boolean;
}

export interface SettingsCopyApplySelection {
  readonly manager: string;
  readonly revision?: string;
}

export interface SettingsCopyTargetResult {
  readonly manager: string;
  readonly status: SettingsCopyStatus;
  readonly revision: string;
  readonly changed_keys: PortableCopyKey[];
}

export interface SettingsCopyResult {
  readonly source: string;
  readonly source_revision: string;
  readonly source_values: SettingsCopyValue[];
  readonly targets: SettingsCopyTargetResult[];
}

export interface SettingsCopyTargetsPartition {
  readonly targets: SettingsCopyManagerInfo[];
  readonly truncatedCount: number;
}

export function isPortableCopyKey(raw: Object | undefined): boolean {
  return typeof raw === 'string' && (PORTABLE_COPY_KEYS as readonly string[]).includes(raw);
}

export function normalizeSettingsCopyStatus(status: string): SettingsCopyStatus {
  if (status === 'ok' || status === 'offline' || status === 'conflict' || status === 'denied') {
    return status;
  }
  return 'unknown';
}

export function portableCopyKeyLabelKey(key: PortableCopyKey): string {
  return 'settings_copy_key_' + key;
}

export function shouldShowSettingsCopyEntry(managerCount: number): boolean {
  return managerCount > 1;
}

export function buildSettingsCopyTargets(
  managers: readonly SettingsCopyManagerInfo[],
  sourceManagerId: string
): SettingsCopyTargetsPartition {
  const sourceId = (sourceManagerId || '').trim();
  const seen = new Set<string>();
  const allOthers: SettingsCopyManagerInfo[] = [];
  for (let i = 0; i < managers.length; i++) {
    const item = managers[i];
    const id = (item.id || '').trim();
    if (!id || id === sourceId || seen.has(id)) continue;
    seen.add(id);
    allOthers.push({
      id,
      name: (item.name || '').trim() || id,
      online: item.online === true,
      isDefault: item.isDefault === true
    });
  }
  const targets = allOthers.slice(0, SETTINGS_COPY_MAX_TARGETS);
  const truncatedCount = Math.max(0, allOthers.length - SETTINGS_COPY_MAX_TARGETS);
  return { targets, truncatedCount };
}

export function sanitizePortableCopyKeys(keys: readonly string[]): PortableCopyKey[] {
  const out: PortableCopyKey[] = [];
  for (let i = 0; i < keys.length; i++) {
    const k = (keys[i] || '').trim();
    if (isPortableCopyKey(k) && !out.includes(k as PortableCopyKey)) {
      out.push(k as PortableCopyKey);
    }
  }
  return out;
}

export function buildSettingsCopyPreviewPayload(
  keys: readonly PortableCopyKey[],
  targetManagerIds: readonly string[]
): Record<string, Object> {
  const validKeys = sanitizePortableCopyKeys(keys);
  const targets: Record<string, Object>[] = [];
  const seen = new Set<string>();
  for (let i = 0; i < targetManagerIds.length; i++) {
    const id = (targetManagerIds[i] || '').trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    const entry: Record<string, Object> = {};
    entry['manager'] = id;
    targets.push(entry);
    if (targets.length >= SETTINGS_COPY_MAX_TARGETS) break;
  }
  const payload: Record<string, Object> = {};
  payload['keys'] = validKeys;
  payload['targets'] = targets;
  return payload;
}

export function buildSettingsCopyApplyPayload(
  keys: readonly PortableCopyKey[],
  sourceRevision: string,
  targets: readonly SettingsCopyApplySelection[]
): Record<string, Object> {
  const validKeys = sanitizePortableCopyKeys(keys);
  const outTargets: Record<string, Object>[] = [];
  const seen = new Set<string>();
  for (let i = 0; i < targets.length; i++) {
    const item = targets[i];
    const id = (item.manager || '').trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    const entry: Record<string, Object> = {};
    entry['manager'] = id;
    const rev = (item.revision || '').trim();
    if (rev) entry['revision'] = rev;
    outTargets.push(entry);
    if (outTargets.length >= SETTINGS_COPY_MAX_TARGETS) break;
  }
  const payload: Record<string, Object> = {};
  payload['keys'] = validKeys;
  payload['source_revision'] = (sourceRevision || '').trim();
  payload['targets'] = outTargets;
  return payload;
}

export function parseSettingsCopyResult(raw: Record<string, Object> | undefined): SettingsCopyResult {
  const src = raw || {};
  const source = typeof src['source'] === 'string' ? (src['source'] as string).trim() : '';
  const sourceRevision = typeof src['source_revision'] === 'string' ? (src['source_revision'] as string).trim() : '';

  const sourceValues: SettingsCopyValue[] = [];
  const rawValues = src['source_values'];
  if (Array.isArray(rawValues)) {
    for (let i = 0; i < (rawValues as Object[]).length; i++) {
      const entry = (rawValues as Object[])[i];
      if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
      const rec = entry as Record<string, Object>;
      const key = typeof rec['key'] === 'string' ? rec['key'].trim() : '';
      if (!isPortableCopyKey(key)) continue;
      sourceValues.push({
        key: key as PortableCopyKey,
        value: rec['value'] === true
      });
    }
  }

  const targets: SettingsCopyTargetResult[] = [];
  const rawTargets = src['targets'];
  if (Array.isArray(rawTargets)) {
    for (let i = 0; i < (rawTargets as Object[]).length; i++) {
      const entry = (rawTargets as Object[])[i];
      if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
      const rec = entry as Record<string, Object>;
      const manager = typeof rec['manager'] === 'string' ? rec['manager'].trim() : '';
      if (!manager) continue;
      const statusText = typeof rec['status'] === 'string' ? rec['status'].trim() : '';
      const revision = typeof rec['revision'] === 'string' ? rec['revision'].trim() : '';
      const changedKeys: PortableCopyKey[] = [];
      const rawChanged = rec['changed_keys'];
      if (Array.isArray(rawChanged)) {
        for (let j = 0; j < (rawChanged as Object[]).length; j++) {
          const rawKey = (rawChanged as Object[])[j];
          if (isPortableCopyKey(rawKey) && !changedKeys.includes(rawKey as PortableCopyKey)) {
            changedKeys.push(rawKey as PortableCopyKey);
          }
        }
      }
      targets.push({
        manager,
        status: normalizeSettingsCopyStatus(statusText),
        revision,
        changed_keys: changedKeys
      });
    }
  }

  return {
    source,
    source_revision: sourceRevision,
    source_values: sourceValues,
    targets
  };
}

export function selectDefaultCopyTargets(result: SettingsCopyResult): string[] {
  const out: string[] = [];
  for (let i = 0; i < result.targets.length; i++) {
    const target = result.targets[i];
    if (target.status === 'ok' && target.changed_keys.length > 0 && !out.includes(target.manager)) {
      out.push(target.manager);
    }
  }
  return out;
}

export function countCopyDiffsByKey(result: SettingsCopyResult | null): Record<string, number> {
  const counts: Record<string, number> = {};
  if (!result) return counts;
  for (let i = 0; i < result.targets.length; i++) {
    const target = result.targets[i];
    if (target.status !== 'ok') continue;
    for (let j = 0; j < target.changed_keys.length; j++) {
      const key = target.changed_keys[j];
      counts[key] = (counts[key] || 0) + 1;
    }
  }
  return counts;
}

export function settingsCopyErrorKey(status: number, code: string = ''): string {
  const cleanCode = (code || '').trim();
  if (status === 409 || cleanCode === 'configuration_conflict') {
    return 'settings_copy_source_conflict';
  }
  if (cleanCode === 'settings_v2_disabled' || status === 404) {
    return 'settings_copy_unavailable';
  }
  return 'failed';
}
