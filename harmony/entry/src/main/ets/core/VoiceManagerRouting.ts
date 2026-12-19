/**
 * Pure TypeScript routing, identity, preference-key, and settings-target helpers
 * for multi-manager voice extensions (`#22553`, `#22890`).
 *
 * Mirrors iOS `VoiceAvailability.manager(of:defaultID:)` and `VoiceAvailability.manager(named:defaultID:)`:
 * - Roster default (or `'assistant'` before the roster loads) uses `''` (no `X-Persona-Manager` / `?manager=`).
 * - Unstamped rows (legacy hubs before managers) also use `''`.
 * - Non-default managers return their explicit `<manager>` ID.
 * - Zero ArkUI imports so Node host tests and ArkTS can import directly.
 */

export const VOICE_MANAGER_HEADER: string = 'X-Persona-Manager';
export const DEFAULT_ASSISTANT_MANAGER: string = 'assistant';

export interface VoiceSettingsTarget {
  readonly page: 'extension_detail' | 'model_purpose';
  readonly id: string;
  readonly manager: string;
}

function trimmed(value: string | undefined | null): string {
  return typeof value === 'string' ? value.trim() : '';
}

/**
 * Resolves the manager ID to name on requests for a voice extension.
 * Returns `''` when the extension belongs to the default manager (or is unstamped),
 * or the non-default `<manager>` ID otherwise.
 */
export function resolveVoiceExtensionManager(
  extensionManager: string | undefined | null,
  rosterDefaultId: string | undefined | null,
): string {
  const effectiveDefault = trimmed(rosterDefaultId) || DEFAULT_ASSISTANT_MANAGER;
  const effectiveManager = trimmed(extensionManager) || DEFAULT_ASSISTANT_MANAGER;
  return effectiveManager === effectiveDefault ? '' : effectiveManager;
}

/** Extracts `manager` (or `manager_id`) from a `/api/v1/extensions` row and resolves its routing manager. */
export function resolveVoiceExtensionManagerFromRow(
  row: Record<string, Object> | undefined | null,
  rosterDefaultId: string | undefined | null,
): string {
  if (!row || typeof row !== 'object' || Array.isArray(row)) {
    return resolveVoiceExtensionManager('', rosterDefaultId);
  }
  const rawManager = typeof row['manager'] === 'string'
    ? row['manager'] as string
    : typeof row['manager_id'] === 'string'
      ? row['manager_id'] as string
      : '';
  return resolveVoiceExtensionManager(rawManager, rosterDefaultId);
}

/**
 * Builds `extraHeaders` for HTTP calls to a voice extension (`X-Persona-Manager`).
 * Returns `undefined` when targeting the default manager and the active profile is also default/legacy,
 * keeping default-manager requests identical to pre-manager behavior.
 * When `extensionManager` is `''` (default) while the active profile is on another manager,
 * returns `{ 'X-Persona-Manager': '' }` so `HubTransport` omits its own `managerId` header.
 */
export function voiceExtensionHeaders(
  extensionManager: string,
  activeProfileManager?: string | undefined | null,
  rosterDefaultId?: string | undefined | null,
): Record<string, string> | undefined {
  const cleanManager = trimmed(extensionManager);
  if (cleanManager) {
    const headers: Record<string, string> = {};
    headers[VOICE_MANAGER_HEADER] = cleanManager;
    return headers;
  }
  const cleanProfile = trimmed(activeProfileManager);
  if (cleanProfile && resolveVoiceExtensionManager(cleanProfile, rosterDefaultId) !== '') {
    const headers: Record<string, string> = {};
    headers[VOICE_MANAGER_HEADER] = '';
    return headers;
  }
  return undefined;
}

/**
 * Builds `extraHeaders` for `GET /api/v1/extensions` discovery: Hub `mergedAsk` only returns
 * the cross-manager merged list when `X-Persona-Manager` is omitted, so any truthy active
 * profile manager must be suppressed with `{ 'X-Persona-Manager': '' }`.
 */
export function voiceDiscoveryHeaders(
  activeProfileManager?: string | undefined | null,
): Record<string, string> | undefined {
  const cleanProfile = trimmed(activeProfileManager);
  if (!cleanProfile) return undefined;
  const headers: Record<string, string> = {};
  headers[VOICE_MANAGER_HEADER] = '';
  return headers;
}

export function voiceInfoPath(extensionId: string): string {
  return '/api/v1/extensions/' + encodeURIComponent(extensionId) + '/info';
}

export function voiceModelsPath(extensionId: string): string {
  return '/api/v1/extensions/' + encodeURIComponent(extensionId) + '/models';
}

export function voiceVoicesPath(extensionId: string, model: string = ''): string {
  const cleanModel = trimmed(model);
  const query = cleanModel ? '?model=' + encodeURIComponent(cleanModel) : '';
  return '/api/v1/extensions/' + encodeURIComponent(extensionId) + '/voices' + query;
}

export function voiceWebSocketPath(extensionId: string, extensionManager: string): string {
  const cleanManager = trimmed(extensionManager);
  const base = '/api/v1/extensions/' + encodeURIComponent(extensionId) + '/ws';
  return cleanManager ? base + '?manager=' + encodeURIComponent(cleanManager) : base;
}

export function voiceModelPurposeId(extensionId: string): string {
  return 'plugin.' + trimmed(extensionId);
}

export function voiceModelPurposePath(extensionId: string): string {
  return '/api/v1/model-config/purposes/' + encodeURIComponent(voiceModelPurposeId(extensionId));
}

export function voiceSpeechInfoPath(extensionId: string, contributionId: string): string {
  return '/api/v1/extensions/' + encodeURIComponent(extensionId) + '/speech/' + encodeURIComponent(contributionId) + '/info';
}

export function voiceSpeechSpeakPath(extensionId: string, contributionId: string): string {
  return '/api/v1/extensions/' + encodeURIComponent(extensionId) + '/speech/' + encodeURIComponent(contributionId) + '/speak';
}

/**
 * Resolves the `managerId` for `HubTransport.stream(path)` so WebSocket upgrades on
 * `/api/v1/extensions/<id>/ws` never inherit a mismatched active-profile `X-Persona-Manager`.
 */
export function extensionStreamManagerOverride(path: string, fallbackManager: string): string {
  const queryAt = path.indexOf('?');
  const pathname = queryAt >= 0 ? path.slice(0, queryAt) : path;
  if (!/^\/api\/v1\/extensions\/[^/]+\/ws$/.test(pathname)) return fallbackManager;
  if (queryAt >= 0) {
    const params = path.slice(queryAt + 1).split('&');
    for (const part of params) {
      if (part.startsWith('manager=')) {
        try {
          return decodeURIComponent(part.slice('manager='.length)).trim();
        } catch (_) {
          return '';
        }
      }
    }
  }
  return '';
}

/** Per-extension preference subkey: `<id>` for default manager, `<id>@<manager>` for non-default (#22890). */
export function voiceExtensionSubKey(extensionId: string, extensionManager: string): string {
  const cleanId = trimmed(extensionId);
  const cleanManager = trimmed(extensionManager);
  if (!cleanId) return '';
  return cleanManager ? cleanId + '@' + cleanManager : cleanId;
}

export function voiceTimbrePreferenceKey(group: string, extensionId: string, extensionManager: string): string {
  const cleanGroup = trimmed(group) || '-';
  return 'voice.timbre.' + cleanGroup + '.' + voiceExtensionSubKey(extensionId, extensionManager);
}

export function voiceSpeechGatePreferenceKey(group: string, extensionId: string, extensionManager: string): string {
  const cleanGroup = trimmed(group) || '-';
  return 'voice.speechGate.' + cleanGroup + '.' + voiceExtensionSubKey(extensionId, extensionManager);
}

export function voiceLeadPreferenceKey(
  group: string,
  extensionId: string,
  extensionManager: string,
  voice: string,
): string {
  const cleanGroup = trimmed(group) || '-';
  const cleanVoice = trimmed(voice) || '-';
  return 'voice.lead.' + cleanGroup + '.' + voiceExtensionSubKey(extensionId, extensionManager) + '.' + cleanVoice;
}

export function voiceIdentityKey(
  scope: string,
  targetKey: string,
  extensionId: string,
  extensionManager: string,
): string {
  return JSON.stringify([scope, targetKey, extensionId, trimmed(extensionManager)]);
}

/** Resolves the Settings route manager ID when opening the voice extension or its `plugin.<id>` model use. */
export function voiceSettingsTargetManager(
  extensionManager: string,
  rosterDefaultId?: string | undefined | null,
  profileManager?: string | undefined | null,
): string {
  const cleanExt = trimmed(extensionManager);
  if (cleanExt) return cleanExt;
  return trimmed(rosterDefaultId) || trimmed(profileManager);
}

const MODEL_SETTINGS_NOTICE_CODES: readonly string[] = [
  'model_unavailable',
  'model_not_configured',
  'unsupported_model',
  'no_model',
];

/** Resolves the Settings destination (`extension_detail` or `model_purpose` `plugin.<id>`) for voice notices/errors. */
export function voiceSettingsTargetForNotice(
  extensionId: string,
  extensionManager: string,
  noticeCode: string = '',
  rosterDefaultId?: string | undefined | null,
  profileManager?: string | undefined | null,
): VoiceSettingsTarget | undefined {
  const cleanId = trimmed(extensionId);
  if (!cleanId) return undefined;
  const targetManager = voiceSettingsTargetManager(extensionManager, rosterDefaultId, profileManager);
  const cleanCode = trimmed(noticeCode);
  if (MODEL_SETTINGS_NOTICE_CODES.includes(cleanCode)) {
    return {
      page: 'model_purpose',
      id: voiceModelPurposeId(cleanId),
      manager: targetManager,
    };
  }
  return {
    page: 'extension_detail',
    id: cleanId,
    manager: targetManager,
  };
}
