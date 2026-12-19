type CompactionRecord = Record<string, Object>;

/** Matches Web/iOS compaction notice freshness windows (`DONE_RECENT_MS`, `FAILED_RECENT_MS`, `CompactionTracker.doneShown`). */
export const COMPACTION_DONE_RECENT_MS: number = 60_000;
export const COMPACTION_FAILED_RECENT_MS: number = 10 * 60_000;
export const COMPACTION_DONE_SHOWN_MS: number = 4_000;

export type CompactionRunState = 'running' | 'done' | 'failed';

export interface CompactionRun {
  readonly state: CompactionRunState;
  readonly startedAt: string;
  readonly finishedAt: string;
  readonly error: string;
}

export type ComposerCompactionKind = 'running' | 'done' | 'failed';

export interface ComposerCompactionNotice {
  readonly kind: ComposerCompactionKind;
  readonly key: string;
  readonly error: string;
}

export interface ResolveComposerCompactionInput {
  readonly run: CompactionRun | null;
  readonly previousState: CompactionRunState | undefined;
  readonly nowMs: number;
  readonly dismissedFailedKey?: string;
  readonly inFlight?: boolean;
  readonly unknownErrorLabel: string;
}

function readObject(source: CompactionRecord | undefined | null, key: string): CompactionRecord | undefined {
  if (!source || typeof source !== 'object' || Array.isArray(source)) return undefined;
  const value = source[key];
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as CompactionRecord : undefined;
}

function readText(source: CompactionRecord, key: string): string {
  const value = source[key];
  return typeof value === 'string' ? value.trim() : '';
}

function isCompactionRunState(value: string): value is CompactionRunState {
  return value === 'running' || value === 'done' || value === 'failed';
}

/** Extracts normalized compaction status from session/conversation JSON (`compaction` or `compaction_run`). */
export function parseCompactionRun(sessionData: CompactionRecord | undefined | null): CompactionRun | null {
  const raw = readObject(sessionData, 'compaction') ?? readObject(sessionData, 'compaction_run');
  if (!raw) return null;
  const state = readText(raw, 'state').toLowerCase();
  if (!isCompactionRunState(state)) return null;
  return {
    state,
    startedAt: readText(raw, 'started_at') || readText(raw, 'startedAt'),
    finishedAt: readText(raw, 'finished_at') || readText(raw, 'finishedAt'),
    error: readText(raw, 'error')
  };
}

/** Stable identity key for a compaction run (matching `${started_at}|${state}`). */
export function compactionRunKey(run: CompactionRun): string {
  return run.startedAt + '|' + run.state;
}

/** Change-detection signature so the tracker only re-evaluates when server run or local in-flight state changes. */
export function compactionSignature(run: CompactionRun | null, inFlight: boolean = false): string {
  if (!run) return inFlight ? 'in_flight' : '';
  return [inFlight ? '1' : '0', compactionRunKey(run), run.finishedAt, run.error].join('|');
}

/**
 * Resolves which status pill to render above the composer:
 * - `running` while compacting in-flight or hub reports `running`
 * - `done` briefly (auto-faded by host after 4s) only if seen transitioning from `running` or finished within 60s
 * - `failed` until dismissed (or 10m window expires) only if seen transitioning from `running` or failed within 10m
 */
export function resolveComposerCompactionNotice(input: ResolveComposerCompactionInput): ComposerCompactionNotice | null {
  const run = input.run;
  if (input.inFlight === true || run?.state === 'running') {
    return {
      kind: 'running',
      key: run && run.state === 'running' ? compactionRunKey(run) : 'in_flight',
      error: ''
    };
  }
  if (!run) return null;
  const key = compactionRunKey(run);
  const finishedMs = run.finishedAt ? Date.parse(run.finishedAt) : Number.NaN;
  const ageMs = Number.isFinite(finishedMs) ? input.nowMs - finishedMs : Number.POSITIVE_INFINITY;
  const seenFinishing = input.previousState === 'running';
  if (run.state === 'done') {
    return seenFinishing || ageMs <= COMPACTION_DONE_RECENT_MS
      ? { kind: 'done', key, error: '' }
      : null;
  }
  if (input.dismissedFailedKey && input.dismissedFailedKey === key) return null;
  if (seenFinishing || ageMs <= COMPACTION_FAILED_RECENT_MS) {
    return {
      kind: 'failed',
      key,
      error: run.error.trim() || input.unknownErrorLabel
    };
  }
  return null;
}
