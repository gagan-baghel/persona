/**
 * Pure TypeScript Inbox Folders domain model matching:
 * - `server/internal/assistant/inbox_folders.go`
 * - `server/internal/assistantwire/inbox.go`
 * - `web/src/lib/inbox-folders.ts`
 * - `web/src/lib/inbox-folder-filter.ts`
 *
 * Enforces exact path rules: max depth 6, 40 Unicode runes per segment, 200 UTF-8 bytes total.
 * Zero ArkUI imports so Node host tests and ArkTS can import directly.
 */

export const INBOX_FOLDER_MAX_DEPTH: number = 6;
export const INBOX_FOLDER_MAX_SEGMENT_RUNES: number = 40;
export const INBOX_FOLDER_MAX_BYTES: number = 200;

/** Filter value matching items with no folder (a valid folder path never starts with "/"). */
export const INBOX_FOLDER_UNFILED: string = '/';

export type InboxFolderBy = '' | 'user' | 'model';
export type InboxFolderMoveMode = 'move' | 'unfile' | 'auto';

export interface InboxFolderEntry {
  readonly path: string;
  readonly count: number;
  readonly open: number;
}

export interface InboxFoldersState {
  readonly enabled: boolean;
  readonly rules: string;
  readonly folders: InboxFolderEntry[];
}

export interface InboxFolderTreeNode {
  readonly path: string;
  readonly name: string;
  readonly depth: number;
  readonly count: number;
  readonly open: number;
  readonly totalCount: number;
  readonly totalOpen: number;
  readonly children: InboxFolderTreeNode[];
}

export interface InboxFolderCrumb {
  readonly name: string;
  readonly path: string;
}

export interface InboxFolderValidationResult {
  readonly ok: boolean;
  readonly normalized: string;
  readonly errorKey: string;
}

export interface InboxFiledItemLike {
  readonly folder: string;
  readonly done: boolean;
}

export interface InboxFolderCountSummary {
  readonly count: number;
  readonly open: number;
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = rec[key];
  return typeof value === 'string' ? value : fallback;
}

function num(rec: Record<string, Object>, key: string, fallback: number = 0): number {
  const value = rec[key];
  return typeof value === 'number' && Number.isFinite(value) ? Math.max(0, Math.floor(value)) : fallback;
}

function bool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = rec[key];
  return typeof value === 'boolean' ? value : fallback;
}

/** Exact UTF-8 byte length without requiring DOM TextEncoder or Node Buffer. */
export function utf8ByteLength(text: string): number {
  let bytes = 0;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    if (code < 0x80) {
      bytes += 1;
    } else if (code < 0x800) {
      bytes += 2;
    } else if (code >= 0xd800 && code <= 0xdbff && i + 1 < text.length) {
      const next = text.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) {
        bytes += 4;
        i++;
      } else {
        bytes += 3;
      }
    } else {
      bytes += 3;
    }
  }
  return bytes;
}

function isControlRune(code: number): boolean {
  return (code >= 0x00 && code <= 0x1f) || (code >= 0x7f && code <= 0x9f);
}

function sanitizeSegment(rawSegment: string): string {
  let replaced = '';
  for (let i = 0; i < rawSegment.length; i++) {
    const code = rawSegment.charCodeAt(i);
    replaced += isControlRune(code) ? ' ' : rawSegment.charAt(i);
  }
  const collapsed = replaced.trim().replace(/\s+/g, ' ');
  if (!collapsed || collapsed === '.' || collapsed === '..') return '';
  const runes = Array.from(collapsed);
  if (runes.length > INBOX_FOLDER_MAX_SEGMENT_RUNES) {
    return runes.slice(0, INBOX_FOLDER_MAX_SEGMENT_RUNES).join('').trim();
  }
  return collapsed;
}

/**
 * Mirrors server `normalizeFolder`:
 * - converts `\` to `/`
 * - replaces control characters with spaces and collapses whitespace
 * - drops empty, `.`, and `..` segments
 * - clips each segment to 40 Unicode code points (runes)
 * - enforces at most 6 segments and 200 UTF-8 bytes total (including `/` separators)
 */
export function normalizeInboxFolderPath(raw: string): string {
  const segments: string[] = [];
  let bytes = 0;
  const parts = (raw || '').replace(/\\/g, '/').split('/');
  for (const part of parts) {
    const clean = sanitizeSegment(part);
    if (!clean) continue;
    const segBytes = utf8ByteLength(clean);
    if (segments.length >= INBOX_FOLDER_MAX_DEPTH || bytes + segBytes + segments.length > INBOX_FOLDER_MAX_BYTES) {
      break;
    }
    segments.push(clean);
    bytes += segBytes;
  }
  return segments.join('/');
}

/**
 * Validates user-typed folder path against server limits BEFORE normalization clips it,
 * returning clear localized validation feedback when depth/segment/byte bounds are exceeded.
 */
export function validateInboxFolderPath(raw: string): InboxFolderValidationResult {
  const trimmed = (raw || '').trim();
  if (!trimmed) {
    return { ok: false, normalized: '', errorKey: 'inbox_folder_invalid_empty' };
  }
  const rawParts = trimmed.replace(/\\/g, '/').split('/');
  const cleanSegments: string[] = [];
  for (const part of rawParts) {
    let replaced = '';
    for (let i = 0; i < part.length; i++) {
      const code = part.charCodeAt(i);
      replaced += isControlRune(code) ? ' ' : part.charAt(i);
    }
    const seg = replaced.trim().replace(/\s+/g, ' ');
    if (!seg || seg === '.' || seg === '..') continue;
    if (Array.from(seg).length > INBOX_FOLDER_MAX_SEGMENT_RUNES) {
      return { ok: false, normalized: normalizeInboxFolderPath(trimmed), errorKey: 'inbox_folder_segment_too_long' };
    }
    cleanSegments.push(seg);
  }
  if (cleanSegments.length === 0) {
    return { ok: false, normalized: '', errorKey: 'inbox_folder_invalid_empty' };
  }
  if (cleanSegments.length > INBOX_FOLDER_MAX_DEPTH) {
    return { ok: false, normalized: normalizeInboxFolderPath(trimmed), errorKey: 'inbox_folder_too_deep' };
  }
  const joined = cleanSegments.join('/');
  if (utf8ByteLength(joined) > INBOX_FOLDER_MAX_BYTES) {
    return { ok: false, normalized: normalizeInboxFolderPath(trimmed), errorKey: 'inbox_folder_too_long' };
  }
  return { ok: true, normalized: joined, errorKey: '' };
}

export function inboxFolderName(path: string): string {
  const idx = path.lastIndexOf('/');
  return idx >= 0 ? path.slice(idx + 1) : path;
}

export function inboxFolderCrumbs(path: string): InboxFolderCrumb[] {
  if (!path || path === INBOX_FOLDER_UNFILED) return [];
  const segs = path.split('/').filter((s: string) => !!s);
  const out: InboxFolderCrumb[] = [];
  for (let i = 0; i < segs.length; i++) {
    out.push({ name: segs[i], path: segs.slice(0, i + 1).join('/') });
  }
  return out;
}

export function inboxFoldersPath(allSources: boolean = true, managerId: string = ''): string {
  const params: string[] = [];
  if (allSources) params.push('sources=all');
  const cleanMgr = (managerId || '').trim();
  if (cleanMgr) params.push('manager=' + encodeURIComponent(cleanMgr));
  return '/api/v1/inbox/folders' + (params.length ? '?' + params.join('&') : '');
}

export function inboxItemFolderPath(itemId: string, managerId: string = ''): string {
  const cleanId = (itemId || '').trim();
  const cleanMgr = (managerId || '').trim();
  return '/api/v1/inbox/' + encodeURIComponent(cleanId) + '/folder' +
    (cleanMgr ? '?manager=' + encodeURIComponent(cleanMgr) : '');
}

export function buildInboxFoldersConfigPayload(
  enabled?: boolean,
  rules?: string
): Record<string, Object> {
  const payload: Record<string, Object> = {};
  if (enabled !== undefined) payload['enabled'] = enabled;
  if (rules !== undefined) payload['rules'] = rules;
  return payload;
}

/**
 * Builds the exact JSON string for `PUT /api/v1/inbox/{id}/folder`:
 * - `'move'`: `{"folder": "a/b"}` (locks `folder_by: "user"`)
 * - `'unfile'`: `{"folder": ""}` (unfiles and locks `folder_by: "user"`)
 * - `'auto'`: `{"folder": null}` (clears folder and hands back to model classification)
 */
export function buildInboxItemFolderPayload(
  mode: InboxFolderMoveMode,
  folderPath: string = ''
): Record<string, Object | null> {
  const payload: Record<string, Object | null> = {};
  if (mode === 'auto') {
    payload['folder'] = null;
  } else if (mode === 'unfile') {
    payload['folder'] = '';
  } else {
    payload['folder'] = normalizeInboxFolderPath(folderPath);
  }
  return payload;
}

export function parseInboxFoldersState(raw: Record<string, Object>): InboxFoldersState {
  const enabled = bool(raw, 'enabled', false);
  const rules = str(raw, 'rules', '');
  const list = Array.isArray(raw['folders']) ? (raw['folders'] as Object[]) : [];
  const folders: InboxFolderEntry[] = [];
  const seen = new Set<string>();
  for (const item of list) {
    const rec = asRecord(item);
    const path = normalizeInboxFolderPath(str(rec, 'path'));
    if (!path || seen.has(path)) continue;
    seen.add(path);
    folders.push({
      path,
      count: num(rec, 'count', 0),
      open: num(rec, 'open', 0)
    });
  }
  folders.sort((a: InboxFolderEntry, b: InboxFolderEntry) => a.path.localeCompare(b.path));
  return { enabled, rules, folders };
}

export function itemFolderPath(data: Record<string, Object>): string {
  return normalizeInboxFolderPath(str(data, 'folder'));
}

export function itemFolderBy(data: Record<string, Object>): InboxFolderBy {
  const by = str(data, 'folder_by').trim();
  if (by === 'user' || by === 'model') return by;
  return '';
}

export function matchesInboxFolderFilter(itemFolder: string, filter: string): boolean {
  if (!filter) return true;
  const path = normalizeInboxFolderPath(itemFolder);
  if (filter === INBOX_FOLDER_UNFILED) return !path;
  return path === filter || path.startsWith(filter + '/');
}

interface MutableFolderNode {
  path: string;
  name: string;
  depth: number;
  count: number;
  open: number;
  children: Map<string, MutableFolderNode>;
}

function finalizeTreeNode(node: MutableFolderNode): InboxFolderTreeNode {
  const childList: InboxFolderTreeNode[] = [];
  let totalCount = node.count;
  let totalOpen = node.open;
  const sortedKeys = Array.from(node.children.keys()).sort((a: string, b: string) => a.localeCompare(b));
  for (const key of sortedKeys) {
    const child = node.children.get(key);
    if (!child) continue;
    const built = finalizeTreeNode(child);
    childList.push(built);
    totalCount += built.totalCount;
    totalOpen += built.totalOpen;
  }
  return {
    path: node.path,
    name: node.name,
    depth: node.depth,
    count: node.count,
    open: node.open,
    totalCount,
    totalOpen,
    children: childList
  };
}

/**
 * Builds a deterministic hierarchical folder tree from server `folders` summaries
 * (and optional local item folder paths), computing recursive `totalCount` / `totalOpen`.
 */
export function buildInboxFolderTree(
  folders: readonly InboxFolderEntry[],
  extraItemPaths: readonly string[] = []
): InboxFolderTreeNode[] {
  const roots = new Map<string, MutableFolderNode>();
  const ensureNode = (fullPath: string): MutableFolderNode | undefined => {
    const normalized = normalizeInboxFolderPath(fullPath);
    if (!normalized) return undefined;
    const segs = normalized.split('/');
    let map = roots;
    let current: MutableFolderNode | undefined = undefined;
    let builtPath = '';
    for (let i = 0; i < segs.length; i++) {
      const name = segs[i];
      builtPath = builtPath ? builtPath + '/' + name : name;
      let next = map.get(name);
      if (!next) {
        next = {
          path: builtPath,
          name,
          depth: i,
          count: 0,
          open: 0,
          children: new Map<string, MutableFolderNode>()
        };
        map.set(name, next);
      }
      current = next;
      map = next.children;
    }
    return current;
  };

  for (const entry of folders) {
    const node = ensureNode(entry.path);
    if (node) {
      node.count += Math.max(0, entry.count);
      node.open += Math.max(0, entry.open);
    }
  }
  for (const path of extraItemPaths) {
    ensureNode(path);
  }

  const out: InboxFolderTreeNode[] = [];
  const rootKeys = Array.from(roots.keys()).sort((a: string, b: string) => a.localeCompare(b));
  for (const key of rootKeys) {
    const root = roots.get(key);
    if (root) out.push(finalizeTreeNode(root));
  }
  return out;
}

export function flattenInboxFolderTree(nodes: readonly InboxFolderTreeNode[]): InboxFolderTreeNode[] {
  const out: InboxFolderTreeNode[] = [];
  const walk = (list: readonly InboxFolderTreeNode[]): void => {
    for (const node of list) {
      out.push(node);
      if (node.children.length > 0) walk(node.children);
    }
  };
  walk(nodes);
  return out;
}

export function knownInboxFolderPaths(
  folders: readonly InboxFolderEntry[],
  extraItemPaths: readonly string[] = []
): string[] {
  const tree = buildInboxFolderTree(folders, extraItemPaths);
  return flattenInboxFolderTree(tree).map((n: InboxFolderTreeNode) => n.path);
}

export function countUnfiledInboxItems(items: readonly InboxFiledItemLike[]): InboxFolderCountSummary {
  let count = 0;
  let open = 0;
  for (const item of items) {
    if (normalizeInboxFolderPath(item.folder)) continue;
    count++;
    if (!item.done) open++;
  }
  return { count, open };
}
