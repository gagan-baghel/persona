/**
 * Central zero-overhead registry for already-exported `libpersona_core_ohos.so` NAPI projections.
 *
 * Production binds native symbols once in `EntryAbility.onCreate()` via `platform/NativeCore.ets`.
 * Node host tests can bind either the real `host_replay` binary or leave hooks unbound to verify
 * 100% parity with pure-TS fallbacks.
 */

export interface CoreProjectionHooks {
  coreProjectSort?: (input: string) => string;
  coreProjectAgentViews?: (input: string) => string;
  coreProjectAnswer?: (input: string) => string;
  coreDisplayAnswer?: (label: string) => string;
  coreProjectStreamChunks?: (input: string) => string;
  coreProjectStreamRepair?: (input: string) => string;
  coreProjectPlainOpenFence?: (input: string) => string;
  coreProjectViewedImages?: (input: string) => string;
  coreProjectRecents?: (input: string) => string;
  coreProjectTaskIndex?: (input: string) => string;
  coreProjectTurns?: (input: string) => string;
  coreProjectMarkdown?: (input: string) => string;
}

export type CoreProjectionHookName = keyof CoreProjectionHooks;
export type CoreProjectionConsumer = (hooks: Readonly<CoreProjectionHooks>) => void;

const consumers: Set<CoreProjectionConsumer> = new Set<CoreProjectionConsumer>();
const cacheClearers: Set<() => void> = new Set<() => void>();

let activeHooks: CoreProjectionHooks = {};

function cloneHooks(source: CoreProjectionHooks): CoreProjectionHooks {
  const next: CoreProjectionHooks = {};
  if (source.coreProjectSort) next.coreProjectSort = source.coreProjectSort;
  if (source.coreProjectAgentViews) next.coreProjectAgentViews = source.coreProjectAgentViews;
  if (source.coreProjectAnswer) next.coreProjectAnswer = source.coreProjectAnswer;
  if (source.coreDisplayAnswer) next.coreDisplayAnswer = source.coreDisplayAnswer;
  if (source.coreProjectStreamChunks) next.coreProjectStreamChunks = source.coreProjectStreamChunks;
  if (source.coreProjectStreamRepair) next.coreProjectStreamRepair = source.coreProjectStreamRepair;
  if (source.coreProjectPlainOpenFence) next.coreProjectPlainOpenFence = source.coreProjectPlainOpenFence;
  if (source.coreProjectViewedImages) next.coreProjectViewedImages = source.coreProjectViewedImages;
  if (source.coreProjectRecents) next.coreProjectRecents = source.coreProjectRecents;
  if (source.coreProjectTaskIndex) next.coreProjectTaskIndex = source.coreProjectTaskIndex;
  if (source.coreProjectTurns) next.coreProjectTurns = source.coreProjectTurns;
  if (source.coreProjectMarkdown) next.coreProjectMarkdown = source.coreProjectMarkdown;
  return next;
}

function notifyConsumers(): void {
  const snapshot = getCoreProjections();
  consumers.forEach((consumer: CoreProjectionConsumer): void => {
    try {
      consumer(snapshot);
    } catch (_) {}
  });
}

/**
 * Registers native projection hooks into the central bridge and propagates them
 * to all attached module consumers.
 */
export function registerCoreProjections(hooks: CoreProjectionHooks): void {
  const merged = cloneHooks(activeHooks);
  if (hooks.coreProjectSort) merged.coreProjectSort = hooks.coreProjectSort;
  if (hooks.coreProjectAgentViews) merged.coreProjectAgentViews = hooks.coreProjectAgentViews;
  if (hooks.coreProjectAnswer) merged.coreProjectAnswer = hooks.coreProjectAnswer;
  if (hooks.coreDisplayAnswer) merged.coreDisplayAnswer = hooks.coreDisplayAnswer;
  if (hooks.coreProjectStreamChunks) merged.coreProjectStreamChunks = hooks.coreProjectStreamChunks;
  if (hooks.coreProjectStreamRepair) merged.coreProjectStreamRepair = hooks.coreProjectStreamRepair;
  if (hooks.coreProjectPlainOpenFence) merged.coreProjectPlainOpenFence = hooks.coreProjectPlainOpenFence;
  if (hooks.coreProjectViewedImages) merged.coreProjectViewedImages = hooks.coreProjectViewedImages;
  if (hooks.coreProjectRecents) merged.coreProjectRecents = hooks.coreProjectRecents;
  if (hooks.coreProjectTaskIndex) merged.coreProjectTaskIndex = hooks.coreProjectTaskIndex;
  if (hooks.coreProjectTurns) merged.coreProjectTurns = hooks.coreProjectTurns;
  if (hooks.coreProjectMarkdown) merged.coreProjectMarkdown = hooks.coreProjectMarkdown;
  activeHooks = merged;
  clearCoreProjectionCaches();
  notifyConsumers();
}

/** Resets all registered native hooks so callers revert cleanly to pure-TS fallbacks. */
export function resetCoreProjections(): void {
  activeHooks = {};
  clearCoreProjectionCaches();
  notifyConsumers();
}

export function getCoreProjections(): Readonly<CoreProjectionHooks> {
  return activeHooks;
}

export function hasCoreProjection(name: CoreProjectionHookName): boolean {
  return activeHooks[name] !== undefined;
}

/** Subscribes a module binder to hook registration/reset changes; returns an unsubscribe callback. */
export function attachCoreProjectionTarget(consumer: CoreProjectionConsumer): () => void {
  consumers.add(consumer);
  try {
    consumer(activeHooks);
  } catch (_) {}
  return (): void => {
    consumers.delete(consumer);
  };
}

/** Registers a disposable cache clearer invoked on memory pressure (`clearCoreProjectionCaches`). */
export function registerCoreProjectionCacheClearer(clearer: () => void): () => void {
  cacheClearers.add(clearer);
  return (): void => {
    cacheClearers.delete(clearer);
  };
}

/** Clears disposable projection memoization caches across all registered modules. */
export function clearCoreProjectionCaches(): void {
  cacheClearers.forEach((clearer: () => void): void => {
    try {
      clearer();
    } catch (_) {}
  });
}

/**
 * Unwraps the `core_project_recents` payload from either:
 * - `libpersona_core_ohos.so` NAPI (`Result<Projection, String>` serialized as `{"Ok": ...}` / `{"Err": ...}`), or
 * - `host_replay` / unwrapped JSON (`{"after": ...}`, `{"shown": ...}`, `{"cards": ...}`, `{"model": ...}`).
 */
export function unwrapCoreRecentsPayload(raw: string): Record<string, Object> | undefined {
  if (!raw) return undefined;
  let parsed: Object;
  try {
    parsed = JSON.parse(raw) as Object;
  } catch (_) {
    return undefined;
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return undefined;
  const record = parsed as Record<string, Object>;
  const keys = Object.keys(record);
  if (keys.includes('Err')) return undefined;
  if (keys.includes('Ok')) {
    const inner = record['Ok'];
    if (!inner || typeof inner !== 'object' || Array.isArray(inner)) return undefined;
    return inner as Record<string, Object>;
  }
  return record;
}
