import type { ExtensionPresentation } from './ExtensionPresentation';
import type { ExtensionViewRecord } from './ExtensionViewTree';

export interface QuestionContextEvidence {
  fallback: string;
  view?: ExtensionViewRecord;
}

export type QuestionContextMode = 'none' | 'text' | 'collapsed' | 'compact' | 'inline';

const DISPLAY_TYPES: string[] = [
  'text', 'metric', 'progress', 'row', 'chart', 'stat_grid', 'markdown', 'table', 'empty', 'loading',
  'header', 'breadcrumb', 'code', 'image', 'grid', 'carousel', 'graph', 'cell_strip', 'matrix_grid',
  'diagram', 'formula'
];

const INTERACTIVE_KEYS: string[] = [
  'action', 'actions', 'push', 'pages', '$expr', 'model', 'search', 'filter', 'tabs', 'review',
  'control', 'load', 'navigate', 'button', 'more', '__proto__', 'constructor', 'prototype'
];

function objectRecord(value: Object | null | undefined): ExtensionViewRecord | undefined {
  if (value === undefined || value === null || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as ExtensionViewRecord;
}

export function questionContextFallback(value: Object | null | undefined): string {
  const fallback = objectRecord(value)?.['fallback'];
  if (typeof fallback !== 'string' || fallback.length > 4000 || Array.from(fallback).length > 2000) return '';
  return fallback.trim();
}

// Bound the client traversal independently of the manager's admission limit. Stored JSON may be reformatted.
function staticJSON(value: Object | null, depth: number, budget: number[]): boolean {
  budget[0] -= typeof value === 'string' ? value.length + 1 : 1;
  if (depth > 32 || budget[0] < 0) return false;
  if (value === null || typeof value === 'boolean' || typeof value === 'string') return true;
  if (typeof value === 'number') return Number.isFinite(value);
  if (Array.isArray(value)) return (value as Object[]).every((item: Object) => staticJSON(item, depth + 1, budget));
  const record = objectRecord(value);
  if (!record) return false;
  for (const key of Object.keys(record)) {
    budget[0] -= key.length;
    if (INTERACTIVE_KEYS.includes(key.toLowerCase()) || !staticJSON(record[key], depth + 1, budget)) return false;
  }
  return true;
}

function nonblank(value: Object | undefined): boolean {
  return typeof value === 'string' && value.trim().length > 0;
}

function hasDisplayContent(item: ExtensionViewRecord): boolean {
  const type = item['type'];
  if (type === 'text' || type === 'markdown' || type === 'code') return nonblank(item['text']);
  if (type === 'row') return nonblank(item['title']);
  if (type === 'metric') return nonblank(item['label']) || nonblank(item['value']);
  if (type === 'progress') return nonblank(item['label']) && typeof item['ratio'] === 'number';
  if (type === 'graph') {
    const nodes = item['nodes'];
    return Array.isArray(nodes) && (nodes as Object[]).some((value: Object) => {
      const node = objectRecord(value);
      return node !== undefined && nonblank(node['id']) && nonblank(node['title']);
    });
  }
  if (type === 'table') {
    const columns = item['columns'], rows = item['rows'];
    if (!Array.isArray(columns) || !columns.length || !Array.isArray(rows)) return false;
    return nonblank(item['caption']) ||
      (columns as Object[]).some((value: Object) => nonblank(objectRecord(value)?.['title'])) ||
      (rows as Object[]).some((row: Object) => Array.isArray(row) && (row as Object[]).some(nonblank));
  }
  return true;
}

function passiveComponent(item: ExtensionViewRecord): ExtensionViewRecord | undefined {
  if (item['type'] === 'image') {
    const alt = typeof item['alt'] === 'string' ? item['alt'] as string : '';
    const caption = typeof item['caption'] === 'string' ? item['caption'] as string : '';
    const text = [alt, caption].filter((line: string) => line.trim().length > 0).join('\n');
    if (!text) return undefined;
    const label: ExtensionViewRecord = { type: 'text', text: text };
    if (typeof item['key'] === 'string') label['key'] = item['key'];
    if (typeof item['visible'] === 'boolean') label['visible'] = item['visible'];
    return label;
  }
  // The shared renderer can load these sources directly, even with an ownerless presentation.
  const avatar = objectRecord(item['avatar']);
  if (avatar) {
    delete avatar['url'];
    delete avatar['path'];
    delete avatar['ref'];
  }
  delete item['thumbnail'];
  delete item['line_url'];
  if (Array.isArray(item['tiles'])) {
    for (const value of item['tiles'] as Object[]) {
      const tile = objectRecord(value);
      if (tile) delete tile['image'];
    }
  }
  return hasDisplayContent(item) ? item : undefined;
}

/** Take only the bounded, static display subset. Any unusable visual evidence leaves its plain-text fallback. */
export function decodeQuestionContext(value: Object | null | undefined, density: string): QuestionContextEvidence {
  const fallback = questionContextFallback(value);
  if (!fallback || density === 'text_only') return { fallback: fallback };
  const source = objectRecord(value);
  if (!source || source['type'] !== undefined || !Array.isArray(source['sections']) || !staticJSON(source, 0, [65536])) {
    return { fallback: fallback };
  }
  const sections = JSON.parse(JSON.stringify(source['sections'])) as Object[];
  let hasContent = false;
  for (const value of sections) {
    const section = objectRecord(value);
    if (!section || !Array.isArray(section['items'])) return { fallback: fallback };
    const items: ExtensionViewRecord[] = [];
    for (const entry of section['items'] as Object[]) {
      const item = objectRecord(entry);
      if (!item || typeof item['type'] !== 'string' || !DISPLAY_TYPES.includes(item['type'] as string)) {
        return { fallback: fallback };
      }
      const passive = passiveComponent(item);
      if (!passive) continue;
      items.push(passive);
      if (section['visible'] !== false && passive['visible'] !== false) hasContent = true;
    }
    section['items'] = items;
  }
  if (!hasContent) return { fallback: fallback };
  const view: ExtensionViewRecord = { sections: sections };
  if (typeof source['title'] === 'string') view['title'] = source['title'];
  return { fallback: fallback, view: view };
}

export function questionContextMode(evidence: QuestionContextEvidence, density: string, expanded: boolean): QuestionContextMode {
  if (!evidence.fallback) return 'none';
  if (density === 'text_only' || !evidence.view) return 'text';
  if (density === 'compact') return expanded ? 'compact' : 'collapsed';
  return 'inline';
}

/** A snapshot with no interaction owner or transport. Local reading controls keep their state in the renderer. */
export class QuestionContextPresentation implements ExtensionPresentation {
  readonly isContextEvidence: boolean = true;
  readonly isSurfaceReadOnly: boolean = true;
  view: ExtensionViewRecord;
  readonly busy: boolean = false;
  readonly error: string = '';
  readonly revision: number = 0;
  readonly viewVersion: number = 0;
  readonly lineResultRevision: number = 0;

  constructor(view: ExtensionViewRecord) { this.view = view; }

  canInteract(): boolean { return false; }
  fieldValue(_key: string, fallback: string = ''): string { return fallback; }
  setFieldValue(_key: string, _value: string, _secret?: boolean): void {}
  toggleValue(_key: string, _choice: string): string { return ''; }
  getSnapshot(): undefined { return undefined; }
  lineResultFor(_key: string): ExtensionViewRecord { return {}; }
  async performAction(_key: string, _actionId: string, _event?: string, _values?: ExtensionViewRecord,
    _title?: string): Promise<void> {}
  async imageBytes(_path: string): Promise<ArrayBuffer> { return new ArrayBuffer(0); }
}
