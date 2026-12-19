/**
 * Pure TypeScript 8-category local sandbox storage model aligned with
 * `apple/Persona/Views/Settings/StorageView.swift` (`StorageKind` & `StorageUsage`).
 * Strictly local sandbox caches/data — zero server endpoints!
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export type LocalStorageKind =
  | 'agentChats'
  | 'chatImages'
  | 'feishuMedia'
  | 'pageState'
  | 'web'
  | 'network'
  | 'other'
  | 'appData';

export interface LocalStorageBucketMeta {
  readonly kind: LocalStorageKind;
  readonly titleKey: string;
  readonly detailKey: string;
  readonly clearEffectKey: string;
  readonly clearable: boolean;
}

export interface LocalStorageBucketRow {
  readonly meta: LocalStorageBucketMeta;
  readonly bytes: number;
  readonly fraction: number;
}

export interface LocalStorageSummary {
  readonly buckets: LocalStorageBucketRow[];
  readonly totalBytes: number;
  readonly clearableBytes: number;
  readonly appDataBytes: number;
}

export interface LocalStorageBarSegment {
  readonly kind: LocalStorageKind;
  readonly bytes: number;
  readonly weight: number;
}

export const LOCAL_STORAGE_SPECS: readonly LocalStorageBucketMeta[] = [
  {
    kind: 'agentChats',
    titleKey: 'local_storage_agent_chats',
    detailKey: 'local_storage_agent_chats_detail',
    clearEffectKey: 'local_storage_agent_chats_clear',
    clearable: true
  },
  {
    kind: 'chatImages',
    titleKey: 'local_storage_chat_images',
    detailKey: 'local_storage_chat_images_detail',
    clearEffectKey: 'local_storage_chat_images_clear',
    clearable: true
  },
  {
    kind: 'feishuMedia',
    titleKey: 'local_storage_feishu_media',
    detailKey: 'local_storage_feishu_media_detail',
    clearEffectKey: 'local_storage_feishu_media_clear',
    clearable: true
  },
  {
    kind: 'pageState',
    titleKey: 'local_storage_page_state',
    detailKey: 'local_storage_page_state_detail',
    clearEffectKey: 'local_storage_page_state_clear',
    clearable: true
  },
  {
    kind: 'web',
    titleKey: 'local_storage_web',
    detailKey: 'local_storage_web_detail',
    clearEffectKey: 'local_storage_web_clear',
    clearable: true
  },
  {
    kind: 'network',
    titleKey: 'local_storage_network',
    detailKey: 'local_storage_network_detail',
    clearEffectKey: 'local_storage_network_clear',
    clearable: true
  },
  {
    kind: 'other',
    titleKey: 'local_storage_other',
    detailKey: 'local_storage_other_detail',
    clearEffectKey: 'local_storage_other_clear',
    clearable: true
  },
  {
    kind: 'appData',
    titleKey: 'local_storage_app_data',
    detailKey: 'local_storage_app_data_detail',
    clearEffectKey: '',
    clearable: false
  }
];

export const CLEARABLE_LOCAL_STORAGE_KINDS: readonly LocalStorageKind[] = LOCAL_STORAGE_SPECS
  .filter((spec: LocalStorageBucketMeta) => spec.clearable)
  .map((spec: LocalStorageBucketMeta) => spec.kind);

/** Maps an entry name inside `cacheDir` to its semantic `LocalStorageKind`. */
export function classifyLocalCacheEntry(name: string): LocalStorageKind {
  const clean = (name || '').trim();
  const lower = clean.toLowerCase();
  if (!clean) return 'other';
  if (lower.startsWith('chat-cache') || lower === 'transcripts' || lower === 'agent-chats' || lower === 'chats' || lower === 'chat_cache') {
    return 'agentChats';
  }
  if (lower === 'chat-images' || lower === 'chat_images' || lower === 'message-images' || lower === 'message_images' ||
    lower === 'images' || lower === 'thumbnails' || lower === 'image-cache') {
    return 'chatImages';
  }
  if (lower === 'lark-media' || lower === 'feishu-media' || lower === 'feishu_media' || lower.startsWith('lark-')) {
    return 'feishuMedia';
  }
  if (lower === 'state' || lower === 'page-state' || lower === 'page_state' || lower === 'directory-cache' || lower === 'inbox-cache') {
    return 'pageState';
  }
  if (lower === 'web' || lower === 'webkit' || lower === 'webview' || lower === 'arkweb' || lower.startsWith('com.apple.webkit') || lower.includes('webview')) {
    return 'web';
  }
  if (lower === 'network' || lower === 'http-cache' || lower === 'http_cache' || lower === 'net-cache' || lower === 'urlcache') {
    return 'network';
  }
  return 'other';
}

/** Maps an entry name inside `tempDir` to `feishuMedia` (`lark-*`) or `other`. */
export function classifyLocalTempEntry(name: string): LocalStorageKind {
  const lower = (name || '').trim().toLowerCase();
  return lower.startsWith('lark-') || lower.startsWith('feishu-') ? 'feishuMedia' : 'other';
}

/**
 * Reconciles scanned directory byte counts with bundle-level `storageStatistics` totals
 * so aggregate OS-reported cache & app data bytes are faithfully accounted for across all 8 buckets.
 */
export interface LocalStorageCounts {
  agentChats: number;
  chatImages: number;
  feishuMedia: number;
  pageState: number;
  web: number;
  network: number;
  other: number;
  appData: number;
}

export function emptyLocalStorageCounts(): LocalStorageCounts {
  return {
    agentChats: 0,
    chatImages: 0,
    feishuMedia: 0,
    pageState: 0,
    web: 0,
    network: 0,
    other: 0,
    appData: 0
  };
}

export function addLocalStorageCount(counts: LocalStorageCounts, kind: LocalStorageKind, bytes: number): void {
  const safe = Math.max(0, Math.floor(bytes));
  switch (kind) {
    case 'agentChats': counts.agentChats += safe; break;
    case 'chatImages': counts.chatImages += safe; break;
    case 'feishuMedia': counts.feishuMedia += safe; break;
    case 'pageState': counts.pageState += safe; break;
    case 'web': counts.web += safe; break;
    case 'network': counts.network += safe; break;
    case 'other': counts.other += safe; break;
    case 'appData': counts.appData += safe; break;
  }
}

export function buildLocalStorageSummary(
  scanned: Partial<LocalStorageCounts>,
  bundleDataBytes: number = -1,
  bundleCacheBytes: number = -1
): LocalStorageSummary {
  const values: LocalStorageCounts = {
    agentChats: Math.max(0, Math.floor(scanned.agentChats ?? 0)),
    chatImages: Math.max(0, Math.floor(scanned.chatImages ?? 0)),
    feishuMedia: Math.max(0, Math.floor(scanned.feishuMedia ?? 0)),
    pageState: Math.max(0, Math.floor(scanned.pageState ?? 0)),
    web: Math.max(0, Math.floor(scanned.web ?? 0)),
    network: Math.max(0, Math.floor(scanned.network ?? 0)),
    other: Math.max(0, Math.floor(scanned.other ?? 0)),
    appData: Math.max(0, Math.floor(scanned.appData ?? 0))
  };

  const scannedClearable = values.agentChats + values.chatImages + values.feishuMedia +
    values.pageState + values.web + values.network + values.other;
  if (bundleCacheBytes > scannedClearable) {
    values.other += Math.floor(bundleCacheBytes - scannedClearable);
  }
  if (bundleDataBytes > values.appData) {
    values.appData = Math.floor(bundleDataBytes);
  }

  const clearableBytes = values.agentChats + values.chatImages + values.feishuMedia +
    values.pageState + values.web + values.network + values.other;
  const appDataBytes = values.appData;
  const totalBytes = clearableBytes + appDataBytes;

  const valueOf = (kind: LocalStorageKind): number => {
    switch (kind) {
      case 'agentChats': return values.agentChats;
      case 'chatImages': return values.chatImages;
      case 'feishuMedia': return values.feishuMedia;
      case 'pageState': return values.pageState;
      case 'web': return values.web;
      case 'network': return values.network;
      case 'other': return values.other;
      default: return values.appData;
    }
  };

  const buckets: LocalStorageBucketRow[] = LOCAL_STORAGE_SPECS.map((meta: LocalStorageBucketMeta): LocalStorageBucketRow => {
    const bytes = valueOf(meta.kind);
    return {
      meta,
      bytes,
      fraction: totalBytes > 0 ? bytes / totalBytes : 0
    };
  });

  return {
    buckets,
    totalBytes,
    clearableBytes,
    appDataBytes
  };
}

/** Proportional non-zero segments for the stacked storage bar. */
export function buildLocalStorageSegments(summary: LocalStorageSummary): LocalStorageBarSegment[] {
  if (summary.totalBytes <= 0) return [];
  const out: LocalStorageBarSegment[] = [];
  for (const row of summary.buckets) {
    if (row.bytes <= 0) continue;
    // Preserve visibility for small non-zero buckets (minimum 2% layoutWeight floor).
    const weight = Math.max(2, Math.round((row.bytes / summary.totalBytes) * 100));
    out.push({ kind: row.meta.kind, bytes: row.bytes, weight });
  }
  return out;
}

export function formatLocalStorageBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '…';
  if (bytes < 1000) return String(Math.floor(bytes)) + ' B';
  if (bytes < 1000000) return (bytes / 1000).toFixed(1) + ' KB';
  if (bytes < 1000000000) return (bytes / 1000000).toFixed(1) + ' MB';
  return (bytes / 1000000000).toFixed(2) + ' GB';
}
