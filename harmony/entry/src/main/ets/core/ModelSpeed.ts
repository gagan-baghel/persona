/**
 * Pure TypeScript Model Speed Control helpers aligned with
 * `apple/Persona/Views/Chat/SessionModes.swift` (`speedOptions`, `speedUnavailable`)
 * and `apple/Shared/APIClient.swift:1632` (`POST .../modes {"service_tier": tier}`).
 * Zero ArkUI dependencies so host Node test suites can import directly.
 */

export interface SpeedOption {
  readonly id: string;
  readonly titleKey: string;
  readonly detailKey: string;
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object>, key: string): string {
  const value = rec[key];
  return typeof value === 'string' ? value : '';
}

function bool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = rec[key];
  return typeof value === 'boolean' ? value : fallback;
}

/**
 * Extracts advertised service tier IDs from `session.service_tiers` (supports both
 * string arrays `["default", "priority"]` and object arrays `[{ id: "default" }, ...]`).
 */
export function parseServiceTiers(data: Record<string, Object> | undefined | null): string[] {
  if (!data) return [];
  const raw = data['service_tiers'];
  if (!Array.isArray(raw)) return [];
  const ids: string[] = [];
  for (const item of raw as Object[]) {
    if (typeof item === 'string') {
      const id = item.trim();
      if (id && !ids.includes(id)) ids.push(id);
    } else if (item && typeof item === 'object' && !Array.isArray(item)) {
      const id = str(item as Record<string, Object>, 'id').trim();
      if (id && !ids.includes(id)) ids.push(id);
    }
  }
  return ids;
}

// The node projects the active model's ordered service tiers. Preserve new catalog choices on older clients.
export function speedOptionsForSession(data: Record<string, Object> | undefined | null): SpeedOption[] {
  const names = new Map<string, string>();
  const raw = data?.['service_tiers'];
  if (Array.isArray(raw)) {
    for (const item of raw as Object[]) {
      const record = asRecord(item);
      if (str(record, 'name')) names.set(str(record, 'id').trim(), str(record, 'name'));
    }
  }
  return parseServiceTiers(data).filter((id: string) => /^[a-z0-9_][a-z0-9_-]{0,63}$/.test(id))
    .map((id: string): SpeedOption => {
      if (id === 'default') return { id, titleKey: 'session_speed_standard', detailKey: 'session_speed_standard_detail' };
      if (id === 'priority') return { id, titleKey: 'session_speed_fast', detailKey: 'session_speed_fast_detail' };
      if (id === 'ultrafast') return { id, titleKey: 'wave44b_session_speed_ultrafast', detailKey: 'wave44b_session_speed_ultrafast_detail' };
      return { id, titleKey: names.get(id) || id, detailKey: 'session_speed_applies_next_turn' };
    });
}

export function currentServiceTier(data: Record<string, Object> | undefined | null): string {
  if (!data) return '';
  return str(data, 'service_tier');
}

/**
 * Returns a reason key why Speed cannot be changed right now, or '' when writable.
 * Note: `'working'` is NOT a restriction — the acknowledged tier applies next turn.
 */
export function speedUnavailableReason(data: Record<string, Object> | undefined | null): string {
  if (!data) return 'offline';
  const status = str(data, 'status');
  const state = str(data, 'state');
  if (status === 'offline' || state === 'offline') return 'offline';
  if (bool(data, 'starting')) return 'session_starting';
  if (bool(data, 'read_only') || !!str(data, 'read_only_reason')) return 'session_view_only';
  const caps = asRecord(data['capabilities']);
  if (Object.keys(caps).length > 0 && Object.prototype.hasOwnProperty.call(caps, 'send') && !bool(caps, 'send', true)) {
    return 'session_view_only';
  }
  return '';
}

/**
 * Builds the `POST /api/v1/sessions/{m}/{s}/modes` payload for service tier.
 * Per `APIClient.swift:1632`, `service_tier` is ALWAYS sent alone.
 */
export function buildServiceTierPayload(tier: string): Record<string, Object> {
  return { service_tier: tier };
}
