/**
 * Pure split/classification helpers for assistant reply file attachments (`#25672` / `#25541` / `#25559`).
 * Pictures (up to 8) render as `56vp` square thumbnails via `file/thumb`; remaining or failed-thumbnail
 * files stay file capsules and fold behind one `"N Files"` disclosure row when 2 or more exist.
 *
 * Kept strictly ArkTS-compatible and host-testable under `node --test`.
 */

export const MOST_REPLY_PICTURES: number = 8;
export const MOST_REPLY_OTHER_FILES: number = 12;
export const REPLY_THUMB_SIZE_PX: number = 256;

const PICTURE_EXTENSIONS: readonly string[] = [
  'png', 'jpg', 'jpeg', 'webp', 'gif', 'bmp', 'heic', 'heif', 'avif'
];

export interface ReplyFileSplitResult {
  readonly pictures: readonly string[];
  readonly files: readonly string[];
  readonly count: number;
  readonly folds: boolean;
  readonly isEmpty: boolean;
}

export function isReplyPicturePath(path: string): boolean {
  const clean = (path || '').trim().split(/[?#]/)[0];
  if (!clean) return false;
  const slash = clean.lastIndexOf('/');
  const leaf = slash >= 0 ? clean.slice(slash + 1) : clean;
  const dot = leaf.lastIndexOf('.');
  if (dot <= 0 || dot >= leaf.length - 1) return false;
  const ext = leaf.slice(dot + 1).toLowerCase();
  return PICTURE_EXTENSIONS.includes(ext);
}

export function hasFileThumbFeature(features: readonly string[] | undefined): boolean {
  return Array.isArray(features) && features.includes('file_thumb');
}

export function replyFileLeafName(path: string): string {
  const clean = (path || '').trim().split(/[?#]/)[0];
  if (!clean) return '';
  const parts = clean.split('/').filter((part: string) => part.length > 0);
  return parts.length > 0 ? parts[parts.length - 1] : clean;
}

export function replyFileThumbPath(
  machineId: string,
  path: string,
  cwd: string = '~',
  size: number = REPLY_THUMB_SIZE_PX
): string {
  const cleanMachine = (machineId || '').trim();
  const cleanPath = (path || '').trim();
  if (!cleanMachine || !cleanPath) return '';
  const cleanCwd = (cwd || '').trim() || '~';
  return '/api/v1/machines/' + encodeURIComponent(cleanMachine) +
    '/file/thumb?path=' + encodeURIComponent(cleanPath) +
    '&cwd=' + encodeURIComponent(cleanCwd) +
    '&size=' + String(size);
}

export function formatReplyFilesFoldLabel(template: string, count: number): string {
  return template.replace('{count}', String(count));
}

export function splitReplyFiles(
  paths: readonly string[],
  failed: ReadonlySet<string> = new Set<string>(),
  fileThumbSupported: boolean = true
): ReplyFileSplitResult {
  const unique: string[] = [];
  for (let i = 0; i < paths.length; i++) {
    const clean = (paths[i] || '').trim();
    if (clean && !unique.includes(clean)) unique.push(clean);
  }

  const pictures: string[] = [];
  if (fileThumbSupported) {
    for (let i = 0; i < unique.length; i++) {
      const path = unique[i];
      if (isReplyPicturePath(path) && !failed.has(path)) {
        pictures.push(path);
        if (pictures.length >= MOST_REPLY_PICTURES) break;
      }
    }
  }

  const files: string[] = [];
  for (let i = 0; i < unique.length; i++) {
    const path = unique[i];
    if (!pictures.includes(path)) {
      files.push(path);
      if (files.length >= MOST_REPLY_OTHER_FILES) break;
    }
  }

  const count = files.length;
  return {
    pictures,
    files,
    count,
    folds: count > 1,
    isEmpty: pictures.length === 0 && count === 0
  };
}

export function showsReplyFiles(split: ReplyFileSplitResult, unfolded: boolean): boolean {
  return split.count === 1 || (split.count > 1 && unfolded);
}
