/**
 * Pure TypeScript models and parsers for Main Chat Pinned Progress Card & Task Carryover
 * (`45e9dc604a`, `ddfb55aa9e`, `f0d27a8683` — matching `PinnedCard.swift`, `view.schema.json`, `Handoff.tsx`).
 */

export interface PinnedViewCount {
  readonly label: string;
  readonly count: number;
  readonly color: string;
}

export const PROGRESS_SORT_ACTION_ID: string = 'sort';
export const PROGRESS_UNDO_ACTION_PREFIX: string = 'undo:';
export const SUMMARY_BORDER_MEDIUM: number = 1.5;

export interface ProgressCardActionSpec {
  readonly id: string;
  readonly title: string;
  readonly reply: string;
  readonly confirm: string;
  readonly pushPage: string;
  readonly source: 'item' | 'button' | 'menu';
}

export interface PinnedProgressView {
  readonly id: string;
  readonly conversation: string;
  readonly version: number;
  readonly title: string;
  readonly status: string;
  readonly pin: string;
  readonly needsLook: boolean;
  readonly entryCount: number;
  readonly counts: readonly PinnedViewCount[];
  readonly sections: readonly Record<string, Object>[];
  readonly view: Record<string, Object>;
}

export interface CarryoverTaskSummary {
  readonly itemId: string;
  readonly todoId: string;
  readonly title: string;
  readonly status: 'needs_you' | 'working' | 'done' | 'starting' | 'failed';
  readonly wake: string;
  readonly reason: string;
  readonly machineId: string;
  readonly sessionId: string;
  readonly agentTitle: string;
}

function asRec(raw: Object | undefined | null): Record<string, Object> {
  return raw && typeof raw === 'object' && !Array.isArray(raw) ? (raw as Record<string, Object>) : {};
}

function asStr(raw: Record<string, Object>, key: string, fallback: string = ''): string {
  const v = raw[key];
  return typeof v === 'string' ? v.trim() : fallback;
}

function asInt(raw: Record<string, Object>, key: string, fallback: number = 0): number {
  const v = raw[key];
  return typeof v === 'number' && Number.isSafeInteger(v) ? v : fallback;
}

/** Parses an ISO-8601 timestamp string or numeric epoch (`s`/`ms`) into epoch milliseconds (`0` when absent). */
export function parseCreatedAtStamp(raw: Object | undefined | null): number {
  if (typeof raw === 'number' && Number.isFinite(raw)) {
    return raw > 0 && raw < 1e12 ? raw * 1000 : raw;
  }
  if (typeof raw === 'string') {
    const s = raw.trim();
    if (!s) return 0;
    if (/^\d+(?:\.\d+)?$/.test(s)) {
      const n = Number(s);
      if (Number.isFinite(n)) return n > 0 && n < 1e12 ? n * 1000 : n;
    }
    const parsed = Date.parse(s);
    return Number.isFinite(parsed) ? parsed : 0;
  }
  return 0;
}

/** Parses up to 4 non-zero `View.counts` summaries matching `PinnedCard.swift` and `progress/card.go`. */
export function parsePinnedViewCounts(rawCounts: Object | undefined): PinnedViewCount[] {
  if (!Array.isArray(rawCounts)) return [];
  const out: PinnedViewCount[] = [];
  for (let i = 0; i < rawCounts.length && out.length < 4; i++) {
    const rec = asRec(rawCounts[i] as Object);
    const label = asStr(rec, 'label');
    const count = rec['count'];
    const color = asStr(rec, 'color', 'muted').toLowerCase();
    if (!label || typeof count !== 'number' || !Number.isFinite(count) || Math.trunc(count) <= 0) continue;
    out.push({
      label,
      count: Math.trunc(count),
      color
    });
  }
  return out;
}

const TASK_SECTION_ORDER: Record<string, number> = {
  needs_you: 0,
  your_call: 0,
  decisions: 0,
  no_reply: 1,
  waiting: 1,
  unsure: 1,
  in_progress: 2,
  working: 2,
  running: 2,
  to_sort: 3,
  confirm: 3,
  done: 5,
  completed: 5
};

interface RankedSectionEntry {
  rec: Record<string, Object>;
  rank: number;
  idx: number;
}

function inferSectionBucket(section: Record<string, Object>, index: number = -1): number {
  const explicitKey = asStr(section, 'key').toLowerCase();
  if (index === 0 && explicitKey === 'status') return -1;
  const candidates = [
    asStr(section, 'id').toLowerCase(),
    explicitKey,
    asStr(section, 'state').toLowerCase(),
    asStr(section, 'status').toLowerCase(),
    asStr(section, 'kind').toLowerCase()
  ];
  for (let i = 0; i < candidates.length; i++) {
    const key = candidates[i];
    if (key && Object.prototype.hasOwnProperty.call(TASK_SECTION_ORDER, key)) {
      return TASK_SECTION_ORDER[key];
    }
  }
  const icon = asStr(section, 'icon').toLowerCase();
  const color = asStr(section, 'color').toLowerCase();
  if (color === 'accent' || icon === 'bell' || icon === 'questionmark') return 0;
  if (color === 'caution') return 1;
  if (color === 'progress' || icon === 'bolt' || icon === 'play') return 2;
  if (color === 'positive' || icon === 'check' || icon === 'checkmark') return 5;
  return 4;
}

/**
 * Extracts header status text from a leading section keyed `'status'` (`PinnedCard.swift:16-22`).
 * Reads only declared text items inside `sections[0]` when `key === 'status'`.
 */
export function extractLeadingStatusText(sections: readonly Object[] | undefined): string {
  if (!Array.isArray(sections) || sections.length === 0) return '';
  const first = asRec(sections[0]);
  if (asStr(first, 'key') !== 'status') return '';
  const items = first['items'];
  if (!Array.isArray(items)) return '';
  for (let i = 0; i < items.length; i++) {
    const item = asRec(items[i] as Object);
    const itemType = asStr(item, 'type');
    if (itemType && itemType !== 'text') continue;
    const text = asStr(item, 'text');
    if (text) return text;
  }
  return '';
}

/** Removes only a leading section keyed `'status'` (`withoutLeadingStatus` parity with iOS/Web). */
export function withoutLeadingStatusSections(sections: readonly Object[] | undefined): Object[] {
  if (!Array.isArray(sections) || sections.length === 0) return [];
  const first = asRec(sections[0]);
  return asStr(first, 'key') === 'status' ? (sections.slice(1) as Object[]) : (sections.slice() as Object[]);
}

/** Returns a shallow clone of `view` without a leading `'status'` section when rendered in an open pinned body. */
export function withoutLeadingStatusView(view: Record<string, Object>): Record<string, Object> {
  const rawSections = view['sections'];
  if (!Array.isArray(rawSections) || rawSections.length === 0) return view;
  const first = asRec(rawSections[0] as Object);
  if (asStr(first, 'key') !== 'status') return view;
  const copy: Record<string, Object> = {};
  for (const key of Object.keys(view)) copy[key] = view[key];
  copy['sections'] = rawSections.slice(1) as Object;
  return copy;
}

/** Returns true only when the active pinned card's `id` changed (version ticks keep open disclosure state). */
export function shouldResetPinnedExpanded(previousCardId: string, nextCardId: string): boolean {
  return previousCardId !== nextCardId;
}

/**
 * Reorders task-progress view sections into canonical order (`status` header -> `needs_you` ->
 * `waiting` -> `in_progress` -> other active -> `done`) while preserving relative order within each bucket.
 */
export function orderTaskViewSections(sections: readonly Object[] | undefined): Record<string, Object>[] {
  if (!Array.isArray(sections)) return [];
  const wrapped: RankedSectionEntry[] = sections
    .map((raw: Object, idx: number): RankedSectionEntry => ({
      rec: asRec(raw),
      rank: inferSectionBucket(asRec(raw), idx),
      idx
    }));
  wrapped.sort((a, b) => (a.rank !== b.rank ? a.rank - b.rank : a.idx - b.idx));
  return wrapped.map((w) => w.rec);
}

/** Returns a shallow clone of `viewRecord` with sorted task sections if any exist. */
export function normalizeTaskViewRecord(viewRecord: Record<string, Object>): Record<string, Object> {
  const rawSections = viewRecord['sections'];
  if (!Array.isArray(rawSections) || rawSections.length <= 1) return viewRecord;
  const sorted = orderTaskViewSections(rawSections as Object[]);
  const copy: Record<string, Object> = {};
  for (const key of Object.keys(viewRecord)) {
    copy[key] = viewRecord[key];
  }
  copy['sections'] = sorted as Object;
  return copy;
}

/** Parses the hub's authoritative `entry_count` (`null` / absent / <=0 yields `0` so older hubs show no count). */
export function parseSummaryEntryCount(raw: Object | undefined | null): number {
  if (typeof raw !== 'number' || !Number.isFinite(raw)) return 0;
  const n = Math.floor(raw);
  return n > 0 ? n : 0;
}

/** Extracts `entry_count` (> 0) for display; returns `null` when absent or 0 (never counts rows client-side). */
export function summaryEntryCount(view: PinnedProgressView | null | undefined): number | null {
  if (!view) return null;
  return view.entryCount > 0 ? view.entryCount : null;
}

/** True while `needs_look` flags unseen progress on the current summary view. */
export function summaryIsNew(view: PinnedProgressView | null | undefined): boolean {
  return !!(view && view.needsLook);
}

/** True only when opening the summary tray/line should dispatch the `opened` card action. */
export function shouldSendSummaryOpened(view: PinnedProgressView | null | undefined): boolean {
  return !!(view && view.id && view.needsLook);
}

/** Resolves tray title from card title with fallback when blank. */
export function summaryTrayTitle(view: PinnedProgressView | null | undefined, fallbackTitle: string): string {
  const title = (view?.title || '').trim();
  return title || fallbackTitle;
}

/** Formats Summary tray header (`Title · 4` when `entryCount > 0`, otherwise `Title`). */
export function summaryTrayHeaderText(title: string, entryCount: number | null): string {
  if (entryCount !== null && entryCount > 0) {
    return title + ' · ' + String(entryCount);
  }
  return title;
}

/** Wraps a `PinnedProgressView`'s body into an `envelopeItem` for `AssistantViewCard` (with leading status stripped). */
export function summaryEnvelopeItem(view: PinnedProgressView): Record<string, Object> {
  const stripped = withoutLeadingStatusView(view.view);
  return {
    id: view.id as Object,
    kind: 'view' as Object,
    ref: view.id as Object,
    version: view.version as Object,
    pin: view.pin as Object,
    needs_look: view.needsLook as Object,
    entry_count: view.entryCount as Object,
    body: { view: stripped as Object } as Object
  };
}

/** Generates a fresh lowercase RFC 4122 v4 UUID string without `@kit.*` imports so host tests stay pure. */
export function generateClientUuidV4(): string {
  const hex = '0123456789abcdef';
  let out = '';
  for (let i = 0; i < 36; i++) {
    if (i === 8 || i === 13 || i === 18 || i === 23) {
      out += '-';
    } else if (i === 14) {
      out += '4';
    } else if (i === 19) {
      out += hex[(Math.floor(Math.random() * 16) & 0x3) | 0x8];
    } else {
      out += hex[Math.floor(Math.random() * 16)];
    }
  }
  return out;
}

/** Merges incoming views snapshot into existing map while honoring pin uniqueness (`pin === 'top'`). */
export function mergePinnedAwareViews(
  existing: Record<string, Object>,
  incomingViews: Record<string, Object>,
  conversationId: string
): Record<string, Object> {
  const next: Record<string, Object> = {};
  for (const key of Object.keys(existing)) {
    next[key] = existing[key];
  }
  for (const key of Object.keys(incomingViews)) {
    const incoming = asRec(incomingViews[key]);
    const incomingId = asStr(incoming, 'id');
    const conv = asStr(incoming, 'conversation');
    const version = incoming['version'];
    if (incomingId !== key || (conv && conversationId && conv !== conversationId) ||
      typeof version !== 'number' || !Number.isSafeInteger(version) || version <= 0) {
      continue;
    }
    const previous = asRec(next[key]);
    const prevVersion = asInt(previous, 'version', 0);
    const prevPin = asStr(previous, 'pin');
    const nextPin = asStr(incoming, 'pin');
    const prevBody = asRec(previous['view']);
    const nextBody = asRec(incoming['view']);
    const prevNeedsLook = previous['needs_look'] === true || prevBody['needs_look'] === true;
    const nextNeedsLook = incoming['needs_look'] === true || nextBody['needs_look'] === true;
    const prevEntryCount = parseSummaryEntryCount(prevBody['entry_count'] ?? previous['entry_count']);
    const nextEntryCount = parseSummaryEntryCount(nextBody['entry_count'] ?? incoming['entry_count']);
    const prevSorting = extractProgressSortingLabel(prevBody) || extractProgressSortingLabel(previous);
    const nextSorting = extractProgressSortingLabel(nextBody) || extractProgressSortingLabel(incoming);
    const pinOrLookChangedAtSameVersion = Object.keys(previous).length > 0 &&
      prevVersion === version &&
      (prevPin !== nextPin || prevNeedsLook !== nextNeedsLook || prevEntryCount !== nextEntryCount || prevSorting !== nextSorting);
    if (!Object.keys(previous).length || prevVersion < version || pinOrLookChangedAtSameVersion) {
      const normalized = normalizeTaskViewRecord(incoming);
      if (nextPin === 'top') {
        for (const otherKey of Object.keys(next)) {
          if (otherKey === key) continue;
          const other = asRec(next[otherKey]);
          if (asStr(other, 'pin') === 'top') {
            const retired: Record<string, Object> = {};
            for (const f of Object.keys(other)) {
              if (f !== 'pin') retired[f] = other[f];
            }
            next[otherKey] = retired;
          }
        }
      }
      next[key] = normalized;
    }
  }
  return next;
}

/** Extracts the active `pin === 'top'` progress view for `conversationId`, or null when absent/blocked. */
export function selectPinnedTopView(
  views: Record<string, Object>,
  conversationId: string,
  blockedKeys: readonly string[] = []
): PinnedProgressView | null {
  let best: PinnedProgressView | null = null;
  let bestCreatedAt = -1;
  for (const key of Object.keys(views)) {
    if (blockedKeys.includes(key)) continue;
    const rec = asRec(views[key]);
    if (asStr(rec, 'pin') !== 'top') continue;
    const conv = asStr(rec, 'conversation');
    if (conv && conversationId && conv !== conversationId) continue;
    const bodyView = Object.keys(asRec(rec['view'])).length > 0 ? asRec(rec['view']) : rec;
    const version = asInt(rec, 'version', 0);
    const createdAt = parseCreatedAtStamp(rec['created_at'] ?? bodyView['created_at']);
    const nextId = asStr(rec, 'id', key);
    if (best) {
      if (best.version > version) continue;
      if (best.version === version && (bestCreatedAt > createdAt || (bestCreatedAt === createdAt && best.id >= nextId))) {
        continue;
      }
    }
    const title = asStr(bodyView, 'title') || asStr(rec, 'title');
    const rawSections = Array.isArray(bodyView['sections']) ? (bodyView['sections'] as Object[]) : undefined;
    const status = extractLeadingStatusText(rawSections) ||
      asStr(rec, 'status') ||
      asStr(bodyView, 'status') ||
      asStr(bodyView, 'subtitle');
    const counts = parsePinnedViewCounts(rec['counts'] ?? bodyView['counts']);
    const sections = orderTaskViewSections(rawSections);
    const entryCount = parseSummaryEntryCount(bodyView['entry_count'] ?? rec['entry_count']);
    bestCreatedAt = createdAt;
    best = {
      id: nextId,
      conversation: conv,
      version,
      title,
      status,
      pin: 'top',
      needsLook: rec['needs_look'] === true || bodyView['needs_look'] === true,
      entryCount,
      counts,
      sections,
      view: bodyView
    };
  }
  return best;
}

/** Extracts the logical view identifier referenced by a transcript `'view'` feed item. */
export function extractTranscriptFeedViewId(item: Record<string, Object>): string {
  const body = asRec(item['body']);
  const nestedView = asRec(body['view']);
  const directView = asRec(item['view']);
  return asStr(item, 'ref') ||
    asStr(body, 'view_id') ||
    asStr(nestedView, 'id') ||
    asStr(body, 'id') ||
    asStr(directView, 'id') ||
    asStr(item, 'id');
}

/**
 * Resolves a transcript `'view'` item to the active summary view ONLY when it corresponds to the
 * currently pinned (`pin === 'top'`) card; older replaced cards resolve to `null` so they render normally.
 */
export function resolveTranscriptSummaryView(
  item: Record<string, Object>,
  views: Record<string, Object>,
  conversationId: string,
  blockedKeys: readonly string[] = []
): PinnedProgressView | null {
  if (asStr(item, 'kind') !== 'view') return null;
  const current = selectPinnedTopView(views, conversationId, blockedKeys);
  if (!current) return null;
  const itemViewId = extractTranscriptFeedViewId(item);
  return itemViewId === current.id ? current : null;
}

/**
 * Produces a deterministic comparison key for a transcript `ConversationLine`'s Summary projection
 * so `ConversationLine.same` invalidates cached `Repeat` rows whenever `feed.views` updates
 * `version`, `pin`, `needs_look`, `entry_count`, `title`, or `counts` without replacing `line.card`.
 */
export function lineSummaryViewKey(
  item: Record<string, Object> | undefined,
  views: Record<string, Object>,
  conversationId: string,
  blockedKeys: readonly string[] = []
): string {
  if (!item || asStr(item, 'kind') !== 'view') return '';
  const summary = resolveTranscriptSummaryView(item, views, conversationId, blockedKeys);
  if (!summary) return '';
  const countsKey = summary.counts
    .map((c: PinnedViewCount) => c.label + '#' + String(c.count) + '#' + c.color)
    .join('|');
  return [
    summary.id,
    String(summary.version),
    summary.pin,
    summary.needsLook ? '1' : '0',
    String(summary.entryCount),
    summary.title,
    countsKey,
    extractProgressSortingLabel(summary.view)
  ].join('::');
}

function appendCollectedAction(
  out: ProgressCardActionSpec[],
  seenIds: Set<string>,
  rawAction: Object | undefined | null,
  fallbackTitle: string,
  source: 'item' | 'button' | 'menu'
): void {
  const act = asRec(rawAction);
  const id = asStr(act, 'id');
  if (!id || seenIds.has(id)) return;
  seenIds.add(id);
  const push = asRec(act['push']);
  out.push({
    id,
    title: fallbackTitle,
    reply: asStr(act, 'reply'),
    confirm: asStr(act, 'confirm'),
    pushPage: asStr(push, 'page'),
    source
  });
}

/**
 * Collects every declared action across the progress card's root page and nested `pages`
 * (item `action`, `button.action`, and row `"…"` menu `actions[].action` including `sort` and `undo:<id>`).
 */
export function collectProgressViewActions(rawView: Record<string, Object> | undefined): ProgressCardActionSpec[] {
  const root = asRec(rawView);
  if (Object.keys(root).length === 0) return [];
  const body = Object.keys(asRec(root['view'])).length > 0 ? asRec(root['view']) : root;
  const pages: Record<string, Object>[] = [body];
  const rawPages = asRec(body['pages']);
  for (const pageKey of Object.keys(rawPages)) {
    const page = asRec(rawPages[pageKey]);
    if (Object.keys(page).length > 0) pages.push(page);
  }
  const out: ProgressCardActionSpec[] = [];
  const seenIds = new Set<string>();
  for (const page of pages) {
    const sections = Array.isArray(page['sections']) ? (page['sections'] as Object[]) : [];
    for (const rawSection of sections) {
      const sec = asRec(rawSection);
      const items = Array.isArray(sec['items']) ? (sec['items'] as Object[]) : [];
      for (const rawItem of items) {
        const it = asRec(rawItem);
        const itemTitle = asStr(it, 'title') || asStr(it, 'text');
        appendCollectedAction(out, seenIds, it['action'], itemTitle, 'item');
        const btn = asRec(it['button']);
        appendCollectedAction(out, seenIds, btn['action'], asStr(btn, 'title') || itemTitle, 'button');
        const menu = Array.isArray(it['actions']) ? (it['actions'] as Object[]) : [];
        for (const rawMenuItem of menu) {
          const entry = asRec(rawMenuItem);
          appendCollectedAction(out, seenIds, entry['action'], asStr(entry, 'title') || itemTitle, 'menu');
        }
      }
    }
  }
  return out;
}

/** True while the progress card offers a `'sort'` batch action button (`#25904`). */
export function hasProgressSortButton(rawView: Record<string, Object> | undefined): boolean {
  return collectProgressViewActions(rawView).some((a: ProgressCardActionSpec) => a.id === PROGRESS_SORT_ACTION_ID);
}

/** Extracts the active sorting loading label (e.g. from `type: 'loading'` in the `confirm`/`to_sort` section). */
export function extractProgressSortingLabel(rawView: Record<string, Object> | undefined): string {
  const root = asRec(rawView);
  if (Object.keys(root).length === 0) return '';
  const body = Object.keys(asRec(root['view'])).length > 0 ? asRec(root['view']) : root;
  const rawSections = Array.isArray(body['sections']) ? (body['sections'] as Object[]) : [];
  for (const rawSec of rawSections) {
    const sec = asRec(rawSec);
    const secKey = (asStr(sec, 'key') || asStr(sec, 'id')).toLowerCase();
    if (secKey !== 'confirm' && secKey !== 'to_sort') continue;
    const items = Array.isArray(sec['items']) ? (sec['items'] as Object[]) : [];
    for (const rawItem of items) {
      const it = asRec(rawItem);
      if (asStr(it, 'type').toLowerCase() === 'loading') {
        const title = asStr(it, 'title') || asStr(it, 'text');
        if (title) return title;
      }
    }
  }
  return '';
}

/** True while Persona is actively sorting to-sort items on the card (`#25904`). */
export function isProgressConfirmSorting(rawView: Record<string, Object> | undefined): boolean {
  return !!extractProgressSortingLabel(rawView);
}

/** Collects `'undo:<entry>'` row-menu actions on the card or its record page (`#25904`). */
export function collectProgressUndoActions(rawView: Record<string, Object> | undefined): ProgressCardActionSpec[] {
  return collectProgressViewActions(rawView).filter(
    (a: ProgressCardActionSpec) => a.source === 'menu' && a.id.startsWith(PROGRESS_UNDO_ACTION_PREFIX)
  );
}

/** Identifies `'task'` carryover feed cards marked `reason: "handover"` (`f0d27a8683`). */
export function isHandoverTaskFeedItem(item: Record<string, Object>): boolean {
  if (asStr(item, 'kind') !== 'task') return false;
  if (asStr(item, 'reason') === 'handover') return true;
  const body = asRec(item['body']);
  return asStr(body, 'reason') === 'handover';
}

/** Projects a handover `'task'` feed item alongside the live `todos` list for compact timeline display. */
export function projectCarryoverTask(
  item: Record<string, Object>,
  todos: readonly Record<string, Object>[]
): CarryoverTaskSummary {
  const body = asRec(item['body']);
  const itemId = asStr(item, 'id');
  const todoId = asStr(item, 'ref') || asStr(body, 'todo_id') || asStr(body, 'id');
  const liveTodo = todoId ? todos.find((t) => asStr(t, 'id') === todoId) : undefined;
  const title = (liveTodo ? asStr(liveTodo, 'title') : '') || asStr(body, 'title') || asStr(item, 'title');
  const wake = asStr(body, 'wake', asStr(item, 'wake', 'created'));
  const reason = asStr(item, 'reason') || asStr(body, 'reason') || 'handover';

  let machineId = '';
  let sessionId = '';
  let agentTitle = '';
  const agentsRaw = liveTodo && Array.isArray(liveTodo['agents']) ? (liveTodo['agents'] as Object[]) : [];
  if (agentsRaw.length > 0) {
    const first = asRec(agentsRaw[agentsRaw.length - 1]);
    machineId = asStr(first, 'machine_id');
    sessionId = asStr(first, 'session_id');
    agentTitle = asStr(first, 'title');
  }

  let status: CarryoverTaskSummary['status'] = 'starting';
  if (liveTodo) {
    const doneAt = asStr(liveTodo, 'done_at');
    const state = asStr(liveTodo, 'state').toLowerCase();
    const startErr = asStr(liveTodo, 'start_error');
    if (doneAt || state === 'done') status = 'done';
    else if (startErr || state === 'error' || state === 'failed') status = 'failed';
    else if (liveTodo['needs_you'] === true || state === 'needs_you' || state === 'waiting') status = 'needs_you';
    else if (agentsRaw.length > 0 || state === 'working' || state === 'running') status = 'working';
  } else if (asStr(body, 'start_error')) {
    status = 'failed';
  }

  return {
    itemId,
    todoId,
    title,
    status,
    wake,
    reason,
    machineId,
    sessionId,
    agentTitle
  };
}
