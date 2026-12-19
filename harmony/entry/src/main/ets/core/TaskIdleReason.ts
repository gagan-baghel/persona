/**
 * Core Task idle reason labels and `idle.since` formatting (`#24266`),
 * aligned with `web/src/features/tasks/status.ts` and `TaskCoreWire.ets`.
 *
 * Pure TypeScript with zero `@kit.*` imports so Node host tests import directly.
 */

export type TaskIdleReason =
  | 'not_started'
  | 'queued'
  | 'start_failed'
  | 'finished'
  | 'stopped'
  | 'computer_offline';

export const TASK_IDLE_REASONS: readonly TaskIdleReason[] = [
  'not_started',
  'queued',
  'start_failed',
  'finished',
  'stopped',
  'computer_offline'
];

export interface TaskIdleInfo {
  readonly reason: string;
  readonly since?: string;
}

function asObj(raw: Object | null | undefined): Record<string, Object> | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw as Record<string, Object>;
}

/** Parses a known `CoreTaskIdleReason`; returns undefined for unknown values or older hubs. */
export function parseTaskIdleReason(raw: string | undefined | null): TaskIdleReason | undefined {
  const clean = typeof raw === 'string' ? raw.trim() : '';
  if (!clean) return undefined;
  return TASK_IDLE_REASONS.find((item: TaskIdleReason) => item === clean);
}

/** Parses optional `idle: { reason, since? }` from a Core Task summary or detail payload. */
export function parseTaskIdle(raw: Object | null | undefined): TaskIdleInfo | undefined {
  const obj = asObj(raw);
  if (!obj) return undefined;
  const reason = typeof obj['reason'] === 'string' ? (obj['reason'] as string).trim() : '';
  if (!reason) return undefined;
  const sinceRaw = typeof obj['since'] === 'string' ? (obj['since'] as string).trim() : '';
  return sinceRaw ? { reason, since: sinceRaw } : { reason };
}

/** Maps a known `CoreTaskIdleReason` to its localized resource key. */
export function taskIdleLabelKey(reason: string | undefined | null): string {
  const known = parseTaskIdleReason(reason);
  switch (known) {
    case 'queued':
      return 'core_tasks_idle_queued';
    case 'start_failed':
      return 'core_tasks_idle_start_failed';
    case 'finished':
      return 'core_tasks_idle_finished';
    case 'stopped':
      return 'core_tasks_idle_stopped';
    case 'computer_offline':
      return 'core_tasks_idle_computer_offline';
    case 'not_started':
    default:
      return 'core_tasks_phase_idle';
  }
}

/** Whether `idle` adds a reason beyond plain `"not_started"` on an idle task. */
export function hasDistinctIdleReason(phase: string, idle?: TaskIdleInfo): boolean {
  if (phase !== 'idle' || !idle) return false;
  const known = parseTaskIdleReason(idle.reason);
  return known !== undefined && known !== 'not_started';
}

/** Returns the secondary idle cue label key when non-default (`!== not_started`), else undefined. */
export function taskIdleCueKey(phase: string, idle?: TaskIdleInfo): string | undefined {
  if (!hasDistinctIdleReason(phase, idle)) return undefined;
  return taskIdleLabelKey(idle?.reason);
}

/**
 * Primary task status label key: why an idle task is idle when the hub says a known reason,
 * otherwise falling back cleanly to the normalized Core Task phase key.
 */
export function taskStatusLabelKey(
  phase: string,
  idle?: TaskIdleInfo,
  fallbackPhaseKey: (rawPhase: string) => string = (rawPhase: string): string => 'core_tasks_phase_' + (rawPhase || 'unknown')
): string {
  if (phase === 'idle' && idle) {
    const known = parseTaskIdleReason(idle.reason);
    if (known !== undefined) {
      return taskIdleLabelKey(known);
    }
  }
  return fallbackPhaseKey(phase);
}

export type IdleSinceFormatter = (
  atIsoOrMs: string | number,
  nowIsoOrMs?: string | number,
  locale?: string,
  timeZone?: string
) => string;

/**
 * Formats `idle.since` via an injected `TimeRule.formatWhen` formatter (or ISO fallback).
 * Returns empty string when `since` is absent or invalid.
 */
export function formatTaskIdleSince(
  idle: TaskIdleInfo | undefined,
  formatter?: IdleSinceFormatter,
  nowMs: number = Date.now(),
  locale: string = 'en',
  timeZone?: string
): string {
  const since = idle?.since ? idle.since.trim() : '';
  if (!since) return '';
  const parsed = Date.parse(since);
  if (!Number.isFinite(parsed)) return '';
  if (formatter) {
    return formatter(since, nowMs, locale, timeZone);
  }
  return new Date(parsed).toISOString();
}
