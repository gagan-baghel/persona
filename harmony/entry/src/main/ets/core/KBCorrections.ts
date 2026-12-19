/**
 * Pure domain logic for KB Corrections (Confirmed Facts across all entity kinds,
 * link unlinking + locking + re-allowing, alias removal) and Project Soft-Delete Trash
 * (`DELETE /api/v1/kb/projects/{id}`, `GET /api/v1/kb-trash`, `POST /api/v1/kb-trash/{id}/restore`).
 *
 * Aligns with `server/internal/assistant/kb_routes.go`, `server/internal/kb/project_trash.go`,
 * `apple/Persona/Views/Knowledge/KBCorrections.swift`, and `web/src/views/knowledge/KBList.tsx`.
 * Zero ArkUI or platform dependencies so host `node --test` suites can import directly.
 */

export const ALL_KB_CORRECTION_KINDS: readonly string[] = [
  'projects', 'people', 'chats', 'docs', 'meetings', 'events', 'recordings', 'topics'
];

const KB_ITEM_KINDS: readonly string[] = ['docs', 'meetings', 'events', 'recordings'];

export type KBRelationList = 'people' | 'chats' | 'projects' | 'items';

export interface KBCorrectionPayload {
  readonly pinned?: string;
  readonly expected_pinned?: string;
  readonly remove_people?: string[];
  readonly remove_chats?: string[];
  readonly remove_aliases?: string[];
  readonly remove_projects?: string[];
  readonly lock?: boolean;
  readonly lock_lists?: boolean;
  readonly allow_people?: string[];
  readonly allow_chats?: string[];
  readonly allow_projects?: string[];
}

export interface KBRelationEnd {
  readonly kind: string;
  readonly id: string;
  readonly canonicalID: string;
  readonly name: string;
  readonly field: KBRelationList;
  readonly member: string;
}

export interface KBRelationship {
  readonly id: string;
  readonly first: KBRelationEnd;
  readonly second: KBRelationEnd;
  readonly target: KBRelationEnd;
  readonly reverse: boolean;
}

export interface KBRemovedLinkRow {
  readonly id: string;
  readonly kind: string;
  readonly entryId: string;
  readonly name: string;
  readonly subtitle: string;
  readonly relationship: KBRelationship;
}

export interface KBTrashEntry {
  readonly id: string;
  readonly kind: string;
  readonly slug: string;
  readonly name: string;
  readonly deleted_at: string;
  readonly unlinked: string[];
  readonly merged: string[];
}

function asObj(raw: Object | undefined | null): Record<string, Object> {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {};
  return raw as Record<string, Object>;
}

function asStr(obj: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = obj[key];
  return typeof value === 'string' ? value : fallback;
}

function asStrings(obj: Record<string, Object>, key: string): string[] | undefined {
  const value = obj[key];
  if (!Array.isArray(value)) return undefined;
  const out: string[] = [];
  for (const entry of value as Object[]) {
    if (typeof entry !== 'string') return undefined;
    out.push(entry);
  }
  return out;
}

function segment(value: string): string {
  return encodeURIComponent(value);
}

export function kbEntryPath(kind: string, id: string): string {
  return '/api/v1/kb/' + segment(kind) + '/' + segment(id);
}

export function kbDeleteProjectPath(id: string): string {
  return '/api/v1/kb/projects/' + segment(id);
}

export function kbTrashListPath(): string {
  return '/api/v1/kb-trash';
}

export function kbTrashRestorePath(trashId: string): string {
  return '/api/v1/kb-trash/' + segment(trashId) + '/restore';
}

export function isKBTrashRestoreConflict(status: number, code: string = ''): boolean {
  return status === 409 || code === 'conflict';
}

export function parseKBTrashEntry(raw: Object | undefined | null): KBTrashEntry | null {
  const obj = asObj(raw);
  const id = asStr(obj, 'id');
  const slug = asStr(obj, 'slug');
  if (!id || !slug) return null;
  return {
    id,
    kind: asStr(obj, 'kind', 'projects'),
    slug,
    name: asStr(obj, 'name') || slug,
    deleted_at: asStr(obj, 'deleted_at'),
    unlinked: asStrings(obj, 'unlinked') ?? [],
    merged: asStrings(obj, 'merged') ?? []
  };
}

export function parseKBTrashList(raw: Record<string, Object> | undefined | null): KBTrashEntry[] {
  const obj = asObj(raw);
  const items = Array.isArray(obj['items']) ? (obj['items'] as Object[]) : [];
  const out: KBTrashEntry[] = [];
  for (const item of items) {
    const parsed = parseKBTrashEntry(item);
    if (parsed) out.push(parsed);
  }
  return out;
}

export function buildKBCorrectionWireBody(correction: KBCorrectionPayload): Record<string, Object> {
  const body: Record<string, Object> = {};
  if (correction.pinned !== undefined) body['pinned'] = correction.pinned;
  if (correction.expected_pinned !== undefined) body['expected_pinned'] = correction.expected_pinned;
  if (correction.remove_people && correction.remove_people.length) body['remove_people'] = correction.remove_people as Object;
  if (correction.remove_chats && correction.remove_chats.length) body['remove_chats'] = correction.remove_chats as Object;
  if (correction.remove_aliases && correction.remove_aliases.length) body['remove_aliases'] = correction.remove_aliases as Object;
  if (correction.remove_projects && correction.remove_projects.length) body['remove_projects'] = correction.remove_projects as Object;
  if (correction.lock !== undefined) body['lock'] = correction.lock;
  if (correction.lock_lists !== undefined) body['lock_lists'] = correction.lock_lists;
  if (correction.allow_people && correction.allow_people.length) body['allow_people'] = correction.allow_people as Object;
  if (correction.allow_chats && correction.allow_chats.length) body['allow_chats'] = correction.allow_chats as Object;
  if (correction.allow_projects && correction.allow_projects.length) body['allow_projects'] = correction.allow_projects as Object;
  return body;
}

/** Matches server `kb.SafeID`: safe folder name for an entity ID, capped at 120 UTF-8 bytes. */
export function kbCanonicalId(kind: string, id: string): string {
  const source = kind === 'recordings' ? id.toLowerCase() : id;
  let safe = source.replace(/[^\p{L}\p{N}._@+-]+/gu, '_');
  while (safe.startsWith('.') || safe.startsWith('_')) safe = safe.slice(1);
  while (safe.endsWith('.') || safe.endsWith('_')) safe = safe.slice(0, -1);
  let out = '';
  let bytes = 0;
  for (const ch of Array.from(safe)) {
    const code = ch.codePointAt(0) ?? 0;
    const chBytes = code < 0x80 ? 1 : code < 0x800 ? 2 : code < 0x10000 ? 3 : 4;
    if (bytes + chBytes > 120) break;
    bytes += chBytes;
    out += ch;
  }
  return out;
}

export function kbFactsText(detail: Record<string, Object>): string {
  const meta = asObj(detail['meta']);
  return asStr(meta, 'pinned');
}

export function kbDetailSupportsFacts(kind: string): boolean {
  return ALL_KB_CORRECTION_KINDS.includes(kind);
}

export function kbDetailAliases(detail: Record<string, Object>): string[] {
  const meta = asObj(detail['meta']);
  return asStrings(meta, 'aliases') ?? [];
}

export function pairKBRelationship(
  detail: Record<string, Object>,
  ownerDisplayName: string,
  linkedEntry: Record<string, Object>
): KBRelationship | null {
  const aKind = asStr(detail, 'kind');
  const aCanonical = asStr(detail, 'id');
  const aMeta = asObj(detail['meta']);
  const aid = asStr(aMeta, 'id') || aCanonical;
  const bKind = asStr(linkedEntry, 'kind');
  const bidRaw = asStr(linkedEntry, 'id');
  const bName = asStr(linkedEntry, 'name', asStr(linkedEntry, 'title', bidRaw));
  if (!aKind || !aCanonical || !bKind || !bidRaw) return null;

  let af: KBRelationList;
  let bf: KBRelationList;
  let reverse = false;
  if (aKind === 'projects' && (bKind === 'people' || bKind === 'chats')) {
    af = bKind as KBRelationList;
    bf = 'projects';
  } else if (aKind === 'projects' && KB_ITEM_KINDS.includes(bKind)) {
    af = 'items';
    bf = 'projects';
    reverse = true;
  } else if (bKind === 'projects' && (aKind === 'people' || aKind === 'chats' || KB_ITEM_KINDS.includes(aKind))) {
    af = 'projects';
    bf = aKind === 'people' || aKind === 'chats' ? (aKind as KBRelationList) : 'items';
  } else if (aKind === 'people' && bKind === 'chats') {
    af = 'chats';
    bf = 'people';
  } else if (aKind === 'chats' && bKind === 'people') {
    af = 'people';
    bf = 'chats';
  } else {
    return null;
  }

  const bidCanonical = kbCanonicalId(bKind, bidRaw);
  const am = af === 'items' ? `${bKind}/${bidCanonical}` : bidRaw;
  const bm = bf === 'items' ? `${aKind}/${aCanonical}` : aid;
  const first: KBRelationEnd = {
    kind: aKind,
    id: aid,
    canonicalID: aCanonical,
    name: ownerDisplayName || aid,
    field: af,
    member: am
  };
  const second: KBRelationEnd = {
    kind: bKind,
    id: bidRaw,
    canonicalID: bidCanonical,
    name: bName,
    field: bf,
    member: bm
  };
  return {
    id: `${bKind}/${bidRaw}`,
    first,
    second,
    target: reverse ? second : first,
    reverse
  };
}

export function kbRemovalRelationship(
  detail: Record<string, Object>,
  ownerName: string,
  linkedEntry: Record<string, Object>
): KBRelationship | null {
  const rel = pairKBRelationship(detail, ownerName, linkedEntry);
  if (!rel) return null;
  const meta = asObj(detail['meta']);
  const list = asStrings(meta, rel.first.field);
  if (!list || !list.includes(rel.first.member)) return null;
  return rel;
}

export function kbAllowanceRelationship(
  detail: Record<string, Object>,
  ownerName: string,
  removedEntry: Record<string, Object>
): KBRelationship | null {
  const rel = pairKBRelationship(detail, ownerName, removedEntry);
  if (!rel) return null;
  const meta = asObj(detail['meta']);
  const excluded = asObj(meta['excluded']);
  const list = asStrings(excluded, rel.first.field);
  if (!list || !list.includes(rel.first.member)) return null;
  return rel;
}

export function kbRemovalUpdate(rel: KBRelationship, lockLists: boolean): KBCorrectionPayload {
  if (rel.target.field === 'people') {
    return { remove_people: [rel.target.member], lock_lists: lockLists };
  }
  if (rel.target.field === 'chats') {
    return { remove_chats: [rel.target.member], lock_lists: lockLists };
  }
  return { remove_projects: [rel.target.member], lock_lists: lockLists };
}

export function kbAllowanceUpdate(rel: KBRelationship): KBCorrectionPayload {
  if (rel.target.field === 'people') {
    return { allow_people: [rel.target.member] };
  }
  if (rel.target.field === 'chats') {
    return { allow_chats: [rel.target.member] };
  }
  return { allow_projects: [rel.target.member] };
}

function endOmitsAndExcluded(detail: Record<string, Object> | undefined | null, end: KBRelationEnd, lockLists: boolean): boolean {
  if (!detail) return false;
  if (asStr(detail, 'kind') !== end.kind || asStr(detail, 'id') !== end.canonicalID) return false;
  const meta = asObj(detail['meta']);
  const rawList = meta[end.field];
  if (rawList !== undefined && rawList !== null) {
    const items = asStrings(meta, end.field);
    if (!items || items.includes(end.member)) return false;
  }
  const excluded = asObj(meta['excluded']);
  const exList = asStrings(excluded, end.field);
  if (!exList || !exList.includes(end.member)) return false;
  if (lockLists) {
    const locked = asStrings(meta, 'locked_fields');
    if (!locked || !locked.includes(end.field)) return false;
  }
  const provRaw = meta['provenance'];
  if (provRaw !== undefined && provRaw !== null) {
    const prov = asObj(provRaw);
    if (prov[end.field] !== undefined && prov[end.field] !== null) return false;
  }
  return true;
}

export function isKBRemovalConfirmed(
  rel: KBRelationship,
  firstDetail: Record<string, Object> | undefined | null,
  secondDetail: Record<string, Object> | undefined | null,
  lockLists: boolean
): boolean {
  return endOmitsAndExcluded(firstDetail, rel.first, lockLists) && endOmitsAndExcluded(secondDetail, rel.second, lockLists);
}

export function isKBAllowanceConfirmed(rel: KBRelationship, firstDetail: Record<string, Object>): boolean {
  if (asStr(firstDetail, 'kind') !== rel.first.kind || asStr(firstDetail, 'id') !== rel.first.canonicalID) return false;
  const removedRaw = firstDetail['removed'];
  if (Array.isArray(removedRaw)) {
    for (const entry of removedRaw as Object[]) {
      const rec = asObj(entry);
      if (asStr(rec, 'kind') === rel.second.kind && asStr(rec, 'id') === rel.second.id) return false;
    }
  }
  const meta = asObj(firstDetail['meta']);
  const excludedRaw = meta['excluded'];
  if (excludedRaw === undefined || excludedRaw === null) return true;
  const excluded = asObj(excludedRaw);
  const exField = excluded[rel.first.field];
  if (exField === undefined || exField === null) return true;
  const list = asStrings(excluded, rel.first.field);
  return !!list && !list.includes(rel.first.member);
}

export function listKBRemovedLinkRows(detail: Record<string, Object>, ownerName: string): KBRemovedLinkRow[] {
  const raw = Array.isArray(detail['removed']) ? (detail['removed'] as Object[]) : [];
  const seen = new Set<string>();
  const rows: KBRemovedLinkRow[] = [];
  for (const item of raw) {
    const rec = asObj(item);
    const rel = kbAllowanceRelationship(detail, ownerName, rec);
    if (!rel || seen.has(rel.id)) continue;
    seen.add(rel.id);
    rows.push({
      id: rel.id,
      kind: rel.second.kind,
      entryId: rel.second.id,
      name: rel.second.name || rel.second.id,
      subtitle: asStr(rec, 'extra') || rel.second.kind,
      relationship: rel
    });
  }
  return rows;
}
