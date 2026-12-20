/**
 * Pure TypeScript completed-Agent idle auto-close (`done_close_minutes`) and
 * ordinary idle-close validation helpers mirroring `#34671` / `#34751`.
 */

export const DEFAULT_IDLE_CLOSE_HOURS: number = 12;
export const MAX_IDLE_CLOSE_HOURS: number = 8760;
export const DEFAULT_DONE_CLOSE_MINUTES: number = 30;
export const MAX_DONE_CLOSE_MINUTES: number = 525600;
export const DEFAULT_ARCHIVE_CLOSED_DAYS: number = 3;
export const MAX_ARCHIVE_CLOSED_DAYS: number = 3650;

export interface IdleCloseValidationResult {
  readonly ok: boolean;
  readonly value: number;
  readonly errorKey: string;
}

export function isValidDoneCloseMinutes(minutes: number): boolean {
  return Number.isInteger(minutes) && minutes >= 0 && minutes <= MAX_DONE_CLOSE_MINUTES;
}

export function isValidIdleCloseHours(hours: number): boolean {
  return Number.isInteger(hours) && hours >= 0 && hours <= MAX_IDLE_CLOSE_HOURS;
}

export function parseDoneCloseMinutes(raw: Record<string, Object> | undefined): number | undefined {
  if (!raw) return undefined;
  const val = raw['done_close_minutes'];
  if (typeof val !== 'number' || !isValidDoneCloseMinutes(val)) {
    return undefined;
  }
  return val;
}

export function validateDoneCloseMinutesInput(rawText: string): IdleCloseValidationResult {
  const trimmed = (rawText || '').trim();
  if (!/^\d+$/.test(trimmed)) {
    return { ok: false, value: 0, errorKey: 'done_close_invalid' };
  }
  const value = Number(trimmed);
  if (!isValidDoneCloseMinutes(value)) {
    return { ok: false, value: 0, errorKey: 'done_close_range' };
  }
  return { ok: true, value, errorKey: '' };
}

export function validateIdleCloseHoursInput(rawText: string): IdleCloseValidationResult {
  const trimmed = (rawText || '').trim();
  if (!/^\d+$/.test(trimmed)) {
    return { ok: false, value: 0, errorKey: 'admin_invalid_number' };
  }
  const value = Number(trimmed);
  if (!isValidIdleCloseHours(value)) {
    return { ok: false, value: 0, errorKey: 'admin_invalid_number' };
  }
  return { ok: true, value, errorKey: '' };
}
