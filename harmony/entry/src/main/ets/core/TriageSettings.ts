/**
 * Pure TypeScript Session Triage Settings helpers aligned with
 * `apple/Persona/Views/Settings/TriageSettingsModel.swift`,
 * `apple/PersonaTests/TriageSettingsTests.swift`, and
 * `server/internal/assistant/agents_routes.go`.
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export const DEFAULT_REPLY_REMINDER_MINUTES = 30;

export type TriageSwitchKey =
  | 'enabled'
  | 'decide'
  | 'auto_continue'
  | 'wake'
  | 'reply_reminder'
  | 'closeout'
  | 'closeout_ask';

export interface TriageSwitches {
  readonly enabled: boolean;
  readonly decide: boolean;
  readonly auto_continue: boolean;
  readonly wake: boolean;
  readonly reply_reminder: boolean;
  readonly reply_reminder_minutes?: number;
  readonly closeout?: boolean;
  readonly closeout_ask?: boolean;
  readonly tool_loop?: boolean;
  readonly transient_retry?: boolean;
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function hasOwn(rec: Record<string, Object>, key: string): boolean {
  return Object.keys(rec).includes(key);
}

/**
 * Parses `GET` or `PUT /api/v1/agents/triage` response, preserving presence/absence of
 * optional switches (`closeout`, `closeout_ask`, `tool_loop`, `transient_retry`, `reply_reminder_minutes`)
 * and defaulting `reply_reminder` to `true` unless the hub explicitly says `false`.
 */
export function parseTriageSwitches(raw: Object | undefined | null): TriageSwitches {
  const rec = asRecord(raw);
  const replyReminder = hasOwn(rec, 'reply_reminder') && typeof rec['reply_reminder'] === 'boolean'
    ? rec['reply_reminder'] === true
    : true;
  const replyMinutes = hasOwn(rec, 'reply_reminder_minutes') && typeof rec['reply_reminder_minutes'] === 'number' && Number.isFinite(rec['reply_reminder_minutes'])
    ? Math.trunc(rec['reply_reminder_minutes'] as number)
    : undefined;
  const closeout = hasOwn(rec, 'closeout') && typeof rec['closeout'] === 'boolean'
    ? rec['closeout'] === true
    : undefined;
  const closeoutAsk = hasOwn(rec, 'closeout_ask') && typeof rec['closeout_ask'] === 'boolean'
    ? rec['closeout_ask'] === true
    : undefined;
  const toolLoop = hasOwn(rec, 'tool_loop') && typeof rec['tool_loop'] === 'boolean'
    ? rec['tool_loop'] === true
    : undefined;
  const transientRetry = hasOwn(rec, 'transient_retry') && typeof rec['transient_retry'] === 'boolean'
    ? rec['transient_retry'] === true
    : undefined;

  return {
    enabled: rec['enabled'] === true,
    decide: rec['decide'] === true,
    auto_continue: rec['auto_continue'] === true,
    wake: rec['wake'] === true,
    reply_reminder: replyReminder,
    reply_reminder_minutes: replyMinutes,
    closeout,
    closeout_ask: closeoutAsk,
    tool_loop: toolLoop,
    transient_retry: transientRetry
  };
}

/**
 * Serializes `TriageSwitches` for `PUT /api/v1/agents/triage`, omitting optional fields
 * that were `undefined` so older hubs preserve their own saved state.
 */
export function serializeTriageSwitches(sw: TriageSwitches): Record<string, Object> {
  const out: Record<string, Object> = {};
  out['enabled'] = sw.enabled === true;
  out['decide'] = sw.decide === true;
  out['auto_continue'] = sw.auto_continue === true;
  out['wake'] = sw.wake === true;
  out['reply_reminder'] = sw.reply_reminder === true;
  if (sw.reply_reminder_minutes !== undefined) out['reply_reminder_minutes'] = sw.reply_reminder_minutes;
  if (sw.closeout !== undefined) out['closeout'] = sw.closeout;
  if (sw.closeout_ask !== undefined) out['closeout_ask'] = sw.closeout_ask;
  if (sw.tool_loop !== undefined) out['tool_loop'] = sw.tool_loop;
  if (sw.transient_retry !== undefined) out['transient_retry'] = sw.transient_retry;
  return out;
}

/**
 * Returns the configured reply reminder wait in minutes, or `DEFAULT_REPLY_REMINDER_MINUTES` (30)
 * when omitted or `<= 0`.
 */
export function replyReminderMinutesOf(sw: TriageSwitches): number {
  return sw.reply_reminder_minutes !== undefined && sw.reply_reminder_minutes > 0
    ? sw.reply_reminder_minutes
    : DEFAULT_REPLY_REMINDER_MINUTES;
}

/**
 * Determines whether a triage switch may be flipped:
 * - `enabled` and `reply_reminder` stay toggleable even when `sw.enabled === false`.
 * - `decide`, `auto_continue`, `wake`, `closeout`, and `closeout_ask` require `sw.enabled === true`.
 * - Optional switches (`closeout`, `closeout_ask`) also require being advertised (`!== undefined`).
 */
export function canToggleTriageSwitch(
  sw: TriageSwitches | undefined,
  key: TriageSwitchKey,
  saving: boolean
): boolean {
  if (!sw || saving) return false;
  if (key === 'enabled' || key === 'reply_reminder') return true;
  if (!sw.enabled) return false;
  if (key === 'closeout') return sw.closeout !== undefined;
  if (key === 'closeout_ask') return sw.closeout_ask !== undefined;
  return true;
}

/**
 * Returns an updated `TriageSwitches` with `key` set to `value`, preserving all other fields.
 */
export function applyTriageSwitch(sw: TriageSwitches, key: TriageSwitchKey, value: boolean): TriageSwitches {
  return {
    enabled: key === 'enabled' ? value : sw.enabled,
    decide: key === 'decide' ? value : sw.decide,
    auto_continue: key === 'auto_continue' ? value : sw.auto_continue,
    wake: key === 'wake' ? value : sw.wake,
    reply_reminder: key === 'reply_reminder' ? value : sw.reply_reminder,
    reply_reminder_minutes: sw.reply_reminder_minutes,
    closeout: key === 'closeout' ? value : sw.closeout,
    closeout_ask: key === 'closeout_ask' ? value : sw.closeout_ask,
    tool_loop: sw.tool_loop,
    transient_retry: sw.transient_retry
  };
}
