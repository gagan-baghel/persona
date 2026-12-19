/**
 * Pure TypeScript routing, path containment, and `GET /api/v1/machines/{mid}/git/review`
 * decoding for multi-file TurnChanges review (`TurnReviewSheet`), matching Apple `TurnChanges.swift`
 * and server `proto/review.go`.
 */

import type { TurnChangeSet } from './WorkPresentation';

export type TurnReviewAction =
  | { readonly kind: 'review'; readonly targetFile?: string }
  | { readonly kind: 'file'; readonly path: string }
  | { readonly kind: 'none' };

export interface GitReviewHunk {
  readonly header: string;
  readonly old_start: number;
  readonly new_start: number;
  readonly lines: readonly string[];
}

export interface GitReviewFile {
  readonly path: string;
  readonly old_path?: string;
  readonly status: string;
  readonly untracked: boolean;
  readonly added: number;
  readonly deleted: number;
  readonly binary: boolean;
  readonly generated: boolean;
  readonly refused: boolean;
  readonly big: boolean;
  readonly revision?: string;
  readonly hunks: readonly GitReviewHunk[];
}

export interface GitReviewResponse {
  readonly root: string;
  readonly scope: string;
  readonly truncated: boolean;
  readonly files: readonly GitReviewFile[];
}

function asRecord(value: Object | undefined): Record<string, Object> | undefined {
  if (value === null || value === undefined || typeof value !== 'object' || Array.isArray(value)) {
    return undefined;
  }
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object> | undefined, key: string): string {
  const val = rec?.[key];
  return typeof val === 'string' ? val.trim() : '';
}

function num(rec: Record<string, Object> | undefined, key: string): number {
  const val = rec?.[key];
  return typeof val === 'number' && Number.isFinite(val) ? Math.trunc(val) : 0;
}

export function trimTrailingSlashes(path: string): string {
  let end = path.length;
  while (end > 1 && path.charAt(end - 1) === '/') end--;
  if (end === 1 && path.charAt(0) === '/') return '/';
  return path.slice(0, end).replace(/\/+$/, '');
}

export function normalizeWorkspacePath(path: string): string {
  const raw = (path || '').trim();
  if (!raw) return '';
  const abs = raw.startsWith('/');
  const parts: string[] = [];
  for (const seg of raw.split('/')) {
    if (!seg || seg === '.') continue;
    if (seg === '..') {
      if (parts.length > 0 && parts[parts.length - 1] !== '..' && parts[parts.length - 1] !== '~') {
        parts.pop();
      } else if (!abs) {
        parts.push(seg);
      }
    } else {
      parts.push(seg);
    }
  }
  return (abs ? '/' : '') + parts.join('/');
}

export function isInsideWorkspace(root: string, path: string): boolean {
  const cleanRoot = trimTrailingSlashes(normalizeWorkspacePath(root));
  const cleanPath = trimTrailingSlashes(normalizeWorkspacePath(path));
  if (!cleanRoot || !cleanPath) return false;
  if (cleanPath === cleanRoot) return true;
  if (cleanRoot === '/') return cleanPath.startsWith('/');
  return cleanPath.startsWith(cleanRoot + '/');
}

export function relativeWorkspacePath(root: string, path: string): string {
  const cleanPath = normalizeWorkspacePath(path);
  const cleanRoot = trimTrailingSlashes(normalizeWorkspacePath(root));
  if (!cleanRoot || !cleanPath) return cleanPath;
  if (cleanPath === cleanRoot) return '';
  const prefix = cleanRoot === '/' ? '/' : cleanRoot + '/';
  return cleanPath.startsWith(prefix) ? cleanPath.slice(prefix.length) : cleanPath;
}

export function canReviewTurnChanges(features: readonly string[], cwd: string): boolean {
  return features.includes('git_review') && cwd.trim().length > 0;
}

export function routeTurnReview(
  targetFile: string | null | undefined,
  canReview: boolean,
  cwd: string
): TurnReviewAction {
  if (!targetFile) {
    return canReview && cwd.trim().length > 0 ? { kind: 'review' } : { kind: 'none' };
  }
  if (canReview && cwd.trim().length > 0 && isInsideWorkspace(cwd, targetFile)) {
    return { kind: 'review', targetFile };
  }
  return { kind: 'file', path: targetFile };
}

export function turnReviewInsideFiles(changes: TurnChangeSet, cwd: string): string[] {
  const rels: string[] = [];
  const seen = new Set<string>();
  for (const file of changes.files) {
    if (!isInsideWorkspace(cwd, file.path)) continue;
    const rel = relativeWorkspacePath(cwd, file.path);
    if (rel && !seen.has(rel)) {
      seen.add(rel);
      rels.push(rel);
    }
  }
  return rels;
}

export function buildGitReviewPath(
  machineId: string,
  cwd: string,
  paths: readonly string[] = []
): string {
  const params: string[] = ['cwd=' + encodeURIComponent(cwd)];
  for (const p of paths) {
    const clean = (p || '').trim();
    if (clean) params.push('path=' + encodeURIComponent(clean));
  }
  return '/api/v1/machines/' + encodeURIComponent(machineId) + '/git/review?' + params.join('&');
}

export function parseGitReviewResponse(raw: Object | undefined): GitReviewResponse {
  const rec = asRecord(raw);
  if (!rec) return { root: '', scope: '', truncated: false, files: [] };
  const files: GitReviewFile[] = [];
  if (Array.isArray(rec['files'])) {
    for (const entry of rec['files'] as Object[]) {
      const f = asRecord(entry);
      if (!f) continue;
      const path = str(f, 'path');
      if (!path) continue;
      const hunks: GitReviewHunk[] = [];
      if (Array.isArray(f['hunks'])) {
        for (const h of f['hunks'] as Object[]) {
          const hr = asRecord(h);
          if (!hr) continue;
          const lines: string[] = Array.isArray(hr['lines'])
            ? (hr['lines'] as Object[]).filter((v: Object) => typeof v === 'string').map((v: Object) => v as string)
            : [];
          hunks.push({
            header: str(hr, 'header'),
            old_start: num(hr, 'old_start'),
            new_start: num(hr, 'new_start'),
            lines
          });
        }
      }
      files.push({
        path,
        old_path: str(f, 'old_path') || undefined,
        status: str(f, 'status') || 'modified',
        untracked: f['untracked'] === true,
        added: Math.max(0, num(f, 'added')),
        deleted: Math.max(0, num(f, 'deleted')),
        binary: f['binary'] === true,
        generated: f['generated'] === true,
        refused: f['refused'] === true,
        big: f['big'] === true,
        revision: str(f, 'revision') || undefined,
        hunks
      });
    }
  }
  return {
    root: str(rec, 'root'),
    scope: str(rec, 'scope'),
    truncated: rec['truncated'] === true,
    files
  };
}

export function gitReviewFilePatch(file: GitReviewFile): string {
  if (!file.hunks.length) return '';
  const oldPath = file.old_path || file.path;
  const lines: string[] = [
    'diff --git a/' + oldPath + ' b/' + file.path,
    '--- ' + (file.status === 'added' ? '/dev/null' : 'a/' + oldPath),
    '+++ ' + (file.status === 'deleted' ? '/dev/null' : 'b/' + file.path)
  ];
  for (const hunk of file.hunks) {
    let oldCount = 0;
    let newCount = 0;
    for (const l of hunk.lines) {
      if (l.startsWith('+')) newCount++;
      else if (l.startsWith('-')) oldCount++;
      else if (l.startsWith(' ')) {
        oldCount++;
        newCount++;
      }
    }
    const hdr = hunk.header ? ' ' + hunk.header : '';
    lines.push(
      '@@ -' + String(hunk.old_start) + ',' + String(oldCount) + ' +' + String(hunk.new_start) + ',' + String(newCount) + ' @@' + hdr
    );
    for (const l of hunk.lines) lines.push(l);
  }
  return lines.join('\n');
}


export const TURN_CHANGES_SETTINGS_PATH: string = '/api/v1/agents/turn-changes/settings';

export interface TurnChangesSettings {
  readonly shown: boolean;
  readonly configured: boolean;
  readonly canWrite: boolean;
}

export function parseTurnChangesSettings(raw: Object | undefined): TurnChangesSettings | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const rec = raw as Record<string, Object>;
  if (typeof rec['shown'] !== 'boolean') return undefined;
  const configured = typeof rec['configured'] === 'boolean' ? rec['configured'] === true : false;
  const canWrite = typeof rec['can_write'] === 'boolean' ? rec['can_write'] === true : true;
  return {
    shown: rec['shown'] === true,
    configured,
    canWrite
  };
}

export function isTurnChangesUnsupportedStatus(status: number): boolean {
  return status === 404 || status === 405 || status === 501;
}

export function buildTurnChangesSettingsPayload(shown: boolean, onlyIfUnset: boolean = false): Record<string, Object> {
  const payload: Record<string, Object> = { 'shown': shown };
  if (onlyIfUnset) payload['only_if_unset'] = true;
  return payload;
}

export function canShowTurnChangesCard(
  turnChangesShown: boolean | null | undefined,
  demo: boolean,
  selectedKind: string,
  isAssistant: boolean,
  sourceKind: string,
  sessionId: string
): boolean {
  if (demo || turnChangesShown !== true) return false;
  if (selectedKind !== 'session' || isAssistant) return false;
  if (sourceKind === 'subagent_transcript' || sessionId.includes('@')) return false;
  return true;
}
