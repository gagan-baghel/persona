export type RichFileKind = 'table' | 'notebook' | 'audio' | 'html' | 'image' | 'text' | 'binary';

export const AUDIO_PLAYBACK_SPEEDS: number[] = [0.75, 1, 1.25, 1.5, 2];

const DELIMITED_TABLE_EXTENSIONS: Set<string> = new Set(['csv', 'tsv', 'tab']);
const NOTEBOOK_EXTENSIONS: Set<string> = new Set(['ipynb']);
const AUDIO_EXTENSIONS: Set<string> = new Set([
  'mp3', 'm4a', 'aac', 'wav', 'flac', 'aif', 'aiff', 'caf', 'm4b', 'oga', 'ogg', 'opus'
]);
const HTML_EXTENSIONS: Set<string> = new Set(['html', 'htm', 'xhtml']);
const IMAGE_EXTENSIONS: Set<string> = new Set(['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp']);

function fileExtension(name: string): string {
  const clean = name.trim();
  const dot = clean.lastIndexOf('.');
  if (dot < 0 || dot === clean.length - 1) return '';
  return clean.slice(dot + 1).toLowerCase();
}

function normalizedMime(mime?: string): string {
  return (mime || '').split(';')[0].trim().toLowerCase();
}

export function isDelimitedTableFile(name: string, mime?: string): boolean {
  const ext = fileExtension(name);
  if (DELIMITED_TABLE_EXTENSIONS.has(ext)) return true;
  const m = normalizedMime(mime);
  return m === 'text/csv' || m === 'text/tab-separated-values';
}

export function isNotebookFile(name: string, mime?: string): boolean {
  const ext = fileExtension(name);
  if (NOTEBOOK_EXTENSIONS.has(ext)) return true;
  return normalizedMime(mime) === 'application/x-ipynb+json';
}

export function isAudioFile(name: string, mime?: string): boolean {
  const ext = fileExtension(name);
  if (AUDIO_EXTENSIONS.has(ext)) return true;
  return normalizedMime(mime).startsWith('audio/');
}

export function isHTMLFile(name: string, mime?: string): boolean {
  const ext = fileExtension(name);
  if (HTML_EXTENSIONS.has(ext)) return true;
  const m = normalizedMime(mime);
  return m === 'text/html' || m === 'application/xhtml+xml';
}

export function isImageFile(name: string, mime?: string): boolean {
  const ext = fileExtension(name);
  if (IMAGE_EXTENSIONS.has(ext)) return true;
  const m = normalizedMime(mime);
  return m.startsWith('image/') && m !== 'image/svg+xml';
}

export function detectRichFileKind(name: string, mime?: string, isText: boolean = false): RichFileKind {
  if (isNotebookFile(name, mime)) return 'notebook';
  if (isDelimitedTableFile(name, mime)) return 'table';
  if (isHTMLFile(name, mime)) return 'html';
  if (isAudioFile(name, mime)) return 'audio';
  if (isImageFile(name, mime)) return 'image';
  if (isText) return 'text';
  const m = normalizedMime(mime);
  if (m.startsWith('text/') || m === 'application/json' || m === 'application/xml') return 'text';
  return 'binary';
}

export function formatAudioClock(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '0:00';
  const total = Math.floor(seconds);
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  const secStr = secs < 10 ? '0' + String(secs) : String(secs);
  if (hours > 0) {
    const minStr = minutes < 10 ? '0' + String(minutes) : String(minutes);
    return String(hours) + ':' + minStr + ':' + secStr;
  }
  return String(minutes) + ':' + secStr;
}

export function formatPlaybackSpeed(speed: number): string {
  if (!Number.isFinite(speed) || speed <= 0) return '1×';
  if (Math.abs(speed - Math.round(speed)) < 0.001) {
    return String(Math.round(speed)) + '×';
  }
  return String(Number(speed.toFixed(2))) + '×';
}
