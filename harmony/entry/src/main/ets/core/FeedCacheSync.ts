/**
 * Pure TypeScript cached-delta cursor validation, multi-page catch-up continuation,
 * and bounded UTF-8 byte-capped in-memory feed cache (#34654, #34159).
 * Zero ArkUI dependencies so Node host tests can import directly.
 */

import { utf8Bytes } from './TranscriptCache.ts';

export const DEFAULT_FEED_MEMORY_CACHE_BYTES: number = 2 * 1024 * 1024;
export const DEFAULT_FEED_MEMORY_CACHE_ENTRIES: number = 24;
export const MAX_CACHED_CATCHUP_PAGES: number = 12;

export interface CachedDeltaItemRef {
  readonly seq: number;
}

export interface CachedDeltaBatchInput {
  readonly history?: string | null;
  readonly fromSeq?: number | null;
  readonly toSeq?: number | null;
  readonly committedToSeq?: number | null;
  readonly moreAfter?: boolean;
  readonly fallback?: boolean;
  readonly items: readonly CachedDeltaItemRef[];
}

export type CachedDeltaAction = 'apply' | 'refetch_authoritative' | 'reset_history';

export interface CachedDeltaValidation {
  readonly action: CachedDeltaAction;
  readonly reason: string;
  readonly continuesAfter: boolean;
}

function isSafeNonNegativeInt(value: number | null | undefined): boolean {
  return value === undefined || value === null || (typeof value === 'number' && Number.isSafeInteger(value) && value >= 0);
}

/**
 * Validates an `after_seq` delta response against the cached `(covered, history)` boundary (#34654).
 * Never trusts gapped, shrinking, non-finite, or contradictory cursors.
 */
export function validateCachedDeltaBatch(
  cachedCovered: number,
  cachedHistory: string,
  batch: CachedDeltaBatchInput
): CachedDeltaValidation {
  if (batch.fallback === true) {
    return { action: 'refetch_authoritative', reason: 'fallback_page', continuesAfter: false };
  }
  if (!Number.isSafeInteger(cachedCovered) || cachedCovered < 0) {
    return { action: 'refetch_authoritative', reason: 'invalid_cached_cursor', continuesAfter: false };
  }
  const incomingHistory = typeof batch.history === 'string' ? batch.history.trim() : '';
  const currentHistory = (cachedHistory || '').trim();
  if (currentHistory && incomingHistory && currentHistory !== incomingHistory) {
    return { action: 'reset_history', reason: 'history_changed', continuesAfter: false };
  }
  if (!isSafeNonNegativeInt(batch.fromSeq) || !isSafeNonNegativeInt(batch.toSeq) || !isSafeNonNegativeInt(batch.committedToSeq)) {
    return { action: 'refetch_authoritative', reason: 'non_finite_cursor', continuesAfter: false };
  }
  if (typeof batch.fromSeq === 'number' && batch.fromSeq > cachedCovered + 1) {
    return { action: 'refetch_authoritative', reason: 'gap_after_covered', continuesAfter: false };
  }
  if (typeof batch.fromSeq === 'number' && typeof batch.toSeq === 'number' && batch.fromSeq > batch.toSeq) {
    return { action: 'refetch_authoritative', reason: 'reversed_range', continuesAfter: false };
  }
  if (typeof batch.toSeq === 'number' && batch.toSeq < cachedCovered) {
    return { action: 'refetch_authoritative', reason: 'tail_shrunk', continuesAfter: false };
  }
  let maxSeq = Number.NEGATIVE_INFINITY;
  if (batch.items.length > 0) {
    let minSeq = Number.POSITIVE_INFINITY;
    for (let i = 0; i < batch.items.length; i++) {
      const seq = batch.items[i].seq;
      if (typeof seq !== 'number' || !Number.isSafeInteger(seq) || seq < 0) {
        return { action: 'refetch_authoritative', reason: 'invalid_item_seq', continuesAfter: false };
      }
      if (seq < minSeq) minSeq = seq;
      if (seq > maxSeq) maxSeq = seq;
    }
    if (minSeq > cachedCovered + 1) {
      return { action: 'refetch_authoritative', reason: 'gap_after_covered', continuesAfter: false };
    }
    if (typeof batch.fromSeq === 'number' && minSeq < batch.fromSeq) {
      return { action: 'refetch_authoritative', reason: 'item_before_from_seq', continuesAfter: false };
    }
    if (typeof batch.toSeq === 'number' && batch.toSeq < maxSeq) {
      return { action: 'refetch_authoritative', reason: 'to_seq_below_item', continuesAfter: false };
    }
  } else if (typeof batch.toSeq === 'number' && batch.toSeq > cachedCovered) {
    if (typeof batch.fromSeq !== 'number' || batch.fromSeq > cachedCovered + 1) {
      return { action: 'refetch_authoritative', reason: 'empty_gap_advance', continuesAfter: false };
    }
  }
  const pageTop = typeof batch.toSeq === 'number'
    ? batch.toSeq
    : (batch.items.length > 0 ? maxSeq : undefined);
  if (typeof batch.committedToSeq === 'number' && pageTop !== undefined && batch.committedToSeq > pageTop) {
    return { action: 'refetch_authoritative', reason: 'committed_past_to_seq', continuesAfter: false };
  }
  if (batch.moreAfter === true && (pageTop === undefined || pageTop <= cachedCovered)) {
    return { action: 'refetch_authoritative', reason: 'no_progress', continuesAfter: false };
  }
  return {
    action: 'apply',
    reason: 'ok',
    continuesAfter: batch.moreAfter === true
  };
}

interface FeedMemoryEntry {
  readonly payload: string;
  readonly bytes: number;
}

/**
 * Bounded LRU in-memory cache of serialized transcript snapshots enforcing both an entry limit
 * and a strict UTF-8 byte ceiling (#34159). Oversized single payloads are rejected without
 * evicting existing healthy entries.
 */
export class BoundedFeedMemoryCache {
  private readonly maxBytes: number;
  private readonly maxEntries: number;
  private readonly entries: Map<string, FeedMemoryEntry> = new Map<string, FeedMemoryEntry>();
  private totalBytes: number = 0;

  constructor(
    maxBytes: number = DEFAULT_FEED_MEMORY_CACHE_BYTES,
    maxEntries: number = DEFAULT_FEED_MEMORY_CACHE_ENTRIES
  ) {
    this.maxBytes = Number.isFinite(maxBytes) ? Math.max(0, Math.floor(maxBytes)) : DEFAULT_FEED_MEMORY_CACHE_BYTES;
    this.maxEntries = Number.isFinite(maxEntries) ? Math.max(1, Math.floor(maxEntries)) : DEFAULT_FEED_MEMORY_CACHE_ENTRIES;
  }

  get bytes(): number {
    return this.totalBytes;
  }

  get size(): number {
    return this.entries.size;
  }

  get(key: string): string | undefined {
    const clean = (key || '').trim();
    if (!clean) return undefined;
    const found = this.entries.get(clean);
    if (!found) return undefined;
    this.entries.delete(clean);
    this.entries.set(clean, found);
    return found.payload;
  }

  set(key: string, payload: string): boolean {
    const clean = (key || '').trim();
    if (!clean || !payload) return false;
    const entryBytes = utf8Bytes(payload);
    if (entryBytes > this.maxBytes) {
      this.delete(clean);
      return false;
    }
    const prev = this.entries.get(clean);
    if (prev) {
      this.entries.delete(clean);
      this.totalBytes -= prev.bytes;
    }
    this.entries.set(clean, { payload, bytes: entryBytes });
    this.totalBytes += entryBytes;
    while (this.entries.size > this.maxEntries || this.totalBytes > this.maxBytes) {
      const oldestKey = this.entries.keys().next().value;
      if (oldestKey === undefined) break;
      const evicted = this.entries.get(oldestKey);
      this.entries.delete(oldestKey);
      if (evicted) this.totalBytes -= evicted.bytes;
    }
    return true;
  }

  delete(key: string): void {
    const clean = (key || '').trim();
    const prev = this.entries.get(clean);
    if (!prev) return;
    this.entries.delete(clean);
    this.totalBytes -= prev.bytes;
  }

  deleteWhere(predicate: (key: string) => boolean): void {
    const drop: string[] = [];
    this.entries.forEach((_entry: FeedMemoryEntry, k: string) => {
      if (predicate(k)) drop.push(k);
    });
    for (let i = 0; i < drop.length; i++) {
      this.delete(drop[i]);
    }
  }

  clear(): void {
    this.entries.clear();
    this.totalBytes = 0;
  }
}

export const sharedFeedMemoryCache: BoundedFeedMemoryCache = new BoundedFeedMemoryCache();

const scopedFeedMemoryCaches: WeakMap<Object, BoundedFeedMemoryCache> = new WeakMap<Object, BoundedFeedMemoryCache>();

/** Returns the bounded in-memory transcript cache scoped to one LocalStore instance. */
export function feedMemoryCacheFor(owner: Object): BoundedFeedMemoryCache {
  let cache = scopedFeedMemoryCaches.get(owner);
  if (!cache) {
    cache = new BoundedFeedMemoryCache();
    scopedFeedMemoryCaches.set(owner, cache);
  }
  return cache;
}

/** Matches encoded transcript memory keys belonging to `hub` (exact StorageOwnership prefix). */
export function isTranscriptMemoryKeyForHub(key: string, hub: string): boolean {
  if (!hub) return false;
  const scopePrefix = '[' + JSON.stringify(hub) + ',';
  const targetPrefix = '[' + JSON.stringify(scopePrefix).slice(0, -1);
  return key.startsWith(targetPrefix);
}

/** Evicts every cached transcript snapshot belonging to `hub` from `owner`'s memory cache. */
export function purgeFeedMemoryCacheForHub(owner: Object, hub: string): void {
  const cache = scopedFeedMemoryCaches.get(owner);
  if (!cache || !hub) return;
  cache.deleteWhere((k: string): boolean => isTranscriptMemoryKeyForHub(k, hub));
}
