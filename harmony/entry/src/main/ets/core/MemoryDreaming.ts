/**
 * Pure TypeScript Memory Dreaming & Memory Cards helpers aligned with
 * `apple/Persona/Views/Settings/MemoryDreamingModel.swift`,
 * `apple/Persona/Views/Settings/AssistantProactiveViews.swift`,
 * `web/src/lib/memory.ts`, and `web/src/views/settings/AssistantMemory.tsx`.
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export const MEMORY_INDEX_NAME = 'MEMORY.md';
export const MEMORY_DREAMING_NOTE_NAME = 'dreaming.md';
export const MEMORY_CARD_CATEGORIES: readonly string[] = ['user', 'feedback', 'project', 'reference'];

export interface MemoryCardEntry {
  readonly name: string;
  readonly content: string;
  readonly updated_at: string;
  readonly title: string;
  readonly category: string;
  readonly description: string;
  readonly body: string;
  readonly revision: string;
  readonly edit_metadata: boolean;
  readonly editable: boolean;
  readonly isDreamingNote: boolean;
}

export interface MemoryCardDraft {
  readonly title: string;
  readonly category: string;
  readonly body: string;
}

interface ParsedFrontmatter {
  readonly name: string;
  readonly title: string;
  readonly description: string;
  readonly type: string;
  readonly body: string;
}

interface IndexMeta {
  readonly title: string;
  readonly hook: string;
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function readString(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = rec[key];
  return typeof value === 'string' ? value : fallback;
}

function hasOwn(rec: Record<string, Object>, key: string): boolean {
  return Object.keys(rec).includes(key);
}

/**
 * Extracts `memory_dreaming` from `/api/v1/assistant` response.
 * Returns `undefined` when absent or `null` (older hubs hide the toggle cleanly).
 */
export function parseMemoryDreamingValue(assistantJson: Object | undefined | null): boolean | undefined {
  const rec = asRecord(assistantJson);
  if (!hasOwn(rec, 'memory_dreaming')) return undefined;
  const value = rec['memory_dreaming'];
  if (typeof value !== 'boolean') return undefined;
  return value;
}

/**
 * Builds the strict single-key payload `{ memory_dreaming: enabled }` for `PUT /api/v1/assistant`.
 */
export function buildMemoryDreamingPayload(enabled: boolean): Record<string, Object> {
  const out: Record<string, Object> = {};
  out['memory_dreaming'] = enabled === true;
  return out;
}

/**
 * Verifies that `PUT /api/v1/assistant` echoed the expected manager (when known) and target value.
 */
export function verifyMemoryDreamingEcho(
  response: Object | undefined | null,
  expectedManager: string,
  targetEnabled: boolean
): boolean {
  if (!response || typeof response !== 'object' || Array.isArray(response)) return false;
  const rec = asRecord(response);
  if (expectedManager) {
    const manager = readString(rec, 'manager');
    if (manager !== expectedManager) return false;
  }
  const echoed = parseMemoryDreamingValue(rec);
  return echoed === (targetEnabled === true);
}

export function parseMemoryFrontmatter(content: string): ParsedFrontmatter {
  const normalized = content.replace(/^\uFEFF/, '').replace(/\r\n/g, '\n');
  const lines = normalized.split('\n');
  if (!lines.length || lines[0].trimEnd() !== '---') {
    return { name: '', title: '', description: '', type: '', body: content.trim() };
  }
  let end = -1;
  for (let i = 1; i < lines.length; i++) {
    const trimmed = lines[i].trimEnd();
    if (trimmed === '---' || trimmed === '...') {
      end = i;
      break;
    }
  }
  if (end < 0) {
    return { name: '', title: '', description: '', type: '', body: content.trim() };
  }
  let name = '';
  let title = '';
  let description = '';
  let type = '';
  for (let i = 1; i < end; i++) {
    const line = lines[i];
    const colon = line.indexOf(':');
    if (colon < 0) continue;
    const key = line.slice(0, colon).trim();
    let value = line.slice(colon + 1).trim();
    if (value.length >= 2) {
      const first = value.charAt(0);
      const last = value.charAt(value.length - 1);
      if ((first === '"' || first === "'") && last === first) {
        value = value.slice(1, value.length - 1);
      }
    }
    if (!value) continue;
    if (key === 'name' && !name) name = value;
    else if (key === 'title' && !title) title = value;
    else if (key === 'description' && !description) description = value;
    else if ((key === 'type' || key === 'category') && !type) type = value;
  }
  const body = lines.slice(end + 1).join('\n').trim();
  return { name, title, description, type, body };
}

export function parseMemoryIndexTitles(indexContent: string): Map<string, IndexMeta> {
  const out = new Map<string, IndexMeta>();
  const lines = indexContent.replace(/\r\n/g, '\n').split('\n');
  for (const line of lines) {
    const open = line.indexOf('[');
    if (open < 0) continue;
    const closeBracket = line.indexOf('](', open + 1);
    if (closeBracket < 0) continue;
    const closeParen = line.indexOf(')', closeBracket + 2);
    if (closeParen < 0) continue;
    const title = line.slice(open + 1, closeBracket).trim();
    const target = line.slice(closeBracket + 2, closeParen).trim();
    if (!title || !target || /\s/.test(target)) continue;
    const rest = line.slice(closeParen + 1).replace(/^[\s—–\-:：]+/, '').trim();
    out.set(target, { title, hook: rest });
  }
  return out;
}

function stemTitle(fileName: string): string {
  const base = fileName.endsWith('.md') ? fileName.slice(0, fileName.length - 3) : fileName;
  return base.replace(/[-_]+/g, ' ').trim() || fileName;
}

function timestampMs(raw: string): number {
  if (!raw) return 0;
  const parsed = Date.parse(raw);
  return Number.isFinite(parsed) ? parsed : 0;
}

export function parseMemoryFileToCard(
  fileObj: Object | undefined | null,
  indexTitles?: Map<string, IndexMeta>
): MemoryCardEntry | undefined {
  const rec = asRecord(fileObj);
  const name = readString(rec, 'name');
  if (!name || name === MEMORY_INDEX_NAME) return undefined;
  const content = readString(rec, 'content');
  const updatedAt = readString(rec, 'updated_at');
  const isDreamingNote = name === MEMORY_DREAMING_NOTE_NAME;

  const cardRaw = rec['card'];
  if (cardRaw && typeof cardRaw === 'object' && !Array.isArray(cardRaw)) {
    const card = asRecord(cardRaw);
    const title = readString(card, 'title').trim() || stemTitle(name);
    const category = readString(card, 'category').trim();
    const description = readString(card, 'description').trim();
    const body = hasOwn(card, 'body') ? readString(card, 'body') : content.trim();
    const revision = readString(card, 'revision').trim();
    const editMetadata = card['edit_metadata'] === true;
    return {
      name,
      content,
      updated_at: updatedAt,
      title,
      category,
      description,
      body,
      revision,
      edit_metadata: editMetadata,
      editable: revision.length > 0,
      isDreamingNote
    };
  }

  const fm = parseMemoryFrontmatter(content);
  const idx = indexTitles?.get(name);
  const title = (idx?.title || fm.title || fm.name || stemTitle(name)).trim();
  const description = (fm.description || idx?.hook || '').trim();
  return {
    name,
    content,
    updated_at: updatedAt,
    title,
    category: fm.type.trim(),
    description,
    body: fm.body,
    revision: '',
    edit_metadata: false,
    editable: false,
    isDreamingNote
  };
}

/**
 * Parses `GET /api/v1/assistant/memory?view=cards` (or plain memory list) into sorted memory cards.
 * Excludes `MEMORY.md` while using it as fallback title/hook metadata, marks `dreaming.md` with
 * `isDreamingNote`, and sorts by `updated_at` descending then `name` ascending.
 */
export function parseMemoryCardsResponse(raw: Object | undefined | null): MemoryCardEntry[] {
  const rec = asRecord(raw);
  const filesRaw = rec['files'];
  if (!Array.isArray(filesRaw)) return [];
  const files = filesRaw as Object[];
  let indexContent = '';
  for (const item of files) {
    const fileRec = asRecord(item);
    if (readString(fileRec, 'name') === MEMORY_INDEX_NAME) {
      indexContent = readString(fileRec, 'content');
      break;
    }
  }
  const indexTitles = indexContent ? parseMemoryIndexTitles(indexContent) : new Map<string, IndexMeta>();
  const entries: MemoryCardEntry[] = [];
  for (const item of files) {
    const entry = parseMemoryFileToCard(item, indexTitles);
    if (entry) entries.push(entry);
  }
  entries.sort((a: MemoryCardEntry, b: MemoryCardEntry): number => {
    const diff = timestampMs(b.updated_at) - timestampMs(a.updated_at);
    if (diff !== 0) return diff;
    return a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
  });
  return entries;
}

/**
 * Builds the `PATCH /api/v1/assistant/memory/{name}` body from `revision`, `original`, and `draft`.
 * Returns `undefined` when nothing changed, `revision` is missing, or `draft.title` is empty.
 */
export function buildMemoryCardPatch(
  revision: string,
  original: MemoryCardDraft,
  draft: MemoryCardDraft
): Record<string, Object> | undefined {
  const rev = revision.trim();
  const nextTitle = draft.title.trim();
  if (!rev || !nextTitle) return undefined;
  const origTitle = original.title.trim();
  const origCat = original.category.trim();
  const nextCat = draft.category.trim();
  const titleChanged = nextTitle !== origTitle;
  const categoryChanged = nextCat !== origCat;
  const bodyChanged = draft.body !== original.body;
  if (!titleChanged && !categoryChanged && !bodyChanged) return undefined;

  const patch: Record<string, Object> = {};
  patch['revision'] = rev;
  if (titleChanged) patch['title'] = nextTitle;
  if (categoryChanged) patch['category'] = nextCat;
  if (bodyChanged) patch['body'] = draft.body;
  return patch;
}

/**
 * Filters memory cards by category (`''` / `'all'`, `'uncategorized'`, `'other'`, or exact category)
 * and search query (case-insensitive match across title, description, body, name, category).
 */
export function filterMemoryCards(
  entries: readonly MemoryCardEntry[],
  category: string = 'all',
  query: string = ''
): MemoryCardEntry[] {
  const cat = (category || 'all').trim();
  const q = query.trim().toLowerCase();
  return entries.filter((entry: MemoryCardEntry): boolean => {
    if (cat && cat !== 'all') {
      if (cat === 'uncategorized') {
        if (entry.category !== '') return false;
      } else if (cat === 'other') {
        if (!entry.category || MEMORY_CARD_CATEGORIES.includes(entry.category)) return false;
      } else if (entry.category !== cat) {
        return false;
      }
    }
    if (!q) return true;
    const haystack = [entry.title, entry.description, entry.body, entry.name, entry.category]
      .join('\n')
      .toLowerCase();
    return haystack.includes(q);
  });
}
export interface MemoryDreamSourceTarget {
  session: string;
  machine: string;
  manager: string;
  item: string;
}

/** Decode a manager-provided Persona conversation link, preserving its exact message anchor. */
export function parseMemoryDreamSource(href: string): MemoryDreamSourceTarget | undefined {
  if (!href || href.length > 4096 || /[\\\u0000-\u001f\u007f]/.test(href)) return undefined;
  const path = /^\/persona\/([^/?#]+)(?:\?([^#]+))?$/.exec(href);
  if (!path) return undefined;
  try {
    const session = decodeURIComponent(path[1]);
    const params = new Map<string, string>();
    for (const pair of (path[2] || '').split('&')) {
      if (!pair) continue;
      const separator = pair.indexOf('=');
      const key = pair.slice(0, separator);
      if (separator < 0 || !['machine', 'manager', 'at'].includes(key) || params.has(key)) return undefined;
      params.set(key, decodeURIComponent(pair.slice(separator + 1).replace(/\+/g, ' ')));
    }
    const machine = params.get('machine') || '';
    const manager = params.get('manager') || '';
    const item = params.get('at') || '';
    if (!session || !machine || [session, machine, manager, item].some((value: string) =>
      value.length > 512 || /[\\/\u0000-\u001f\u007f]/.test(value) || value === '.' || value === '..')) return undefined;
    return { session: session, machine: machine, manager: manager, item: item };
  } catch (_) { return undefined; }
}
