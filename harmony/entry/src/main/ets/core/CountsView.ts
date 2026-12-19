/**
 * Pure TypeScript Hub `counts_view` parser, 16 KiB size guard, monotonic epoch/rev reducer,
 * roster reconciler, and canonical badge selector aligned with `schema/wire/counts.schema.json`,
 * `docs/protocol/counts.md`, and `spec/fixtures/counts/views.json`.
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export const COUNTS_VIEW_FEATURE = 'counts_view';
export const COUNTS_VIEW_MAX_BYTES = 16384; // 16 KiB (`assistantwire.CountsViewMaxBytes`)
const COUNTS_FRAME_ENVELOPE_ALLOWANCE = 512;

export type CountsHeldWhy = 'muted' | 'held';

export interface CountsUnknownWhy {
  readonly unknown: string;
}

export interface CountsViewRowEntry {
  readonly id: string;
  readonly cards?: string[];
}

export interface CountsViewHeldEntry {
  readonly id: string;
  readonly why: CountsHeldWhy | CountsUnknownWhy;
  readonly rawWhy: string;
}

export interface CountsMetric {
  readonly n: number;
  readonly keys?: CountsViewRowEntry[];
  readonly held?: CountsViewHeldEntry[];
  readonly more?: number;
}

export interface CountsMetrics {
  readonly agents_needs_you?: CountsMetric;
  readonly todos_needs_you?: CountsMetric;
  readonly persona_cards?: CountsMetric;
}

export interface CountsTotals {
  readonly agents_needs_you?: number;
  readonly todos_needs_you?: number;
  readonly persona_cards?: number;
}

export interface HubCountsView {
  readonly epoch: string;
  readonly rev: number;
  readonly as_of: number;
  readonly build: string;
  readonly counts: CountsMetrics;
  readonly totals?: CountsTotals;
}

export type KeptHubCountsViews = Record<string, Record<string, HubCountsView>>;

export interface CountsManagerRosterEntry {
  readonly id: string;
  readonly online: boolean;
  readonly installing?: string;
  readonly counts_view?: boolean;
}

export type CountsMetricId = 'agents_needs_you' | 'todos_needs_you' | 'persona_cards';

export type CountsViewLifecycleEvent =
  | { readonly event: 'arrived'; readonly hub: string; readonly manager: string; readonly view: HubCountsView }
  | { readonly event: 'arrivedEmpty' | 'wentOffline' | 'leftRoster' | 'unavailable'; readonly hub: string; readonly manager: string }
  | { readonly event: 'restarted' | 'signedOut' | 'unsupported'; readonly hub: string };

export interface ParsedCountsFrame {
  readonly valid: boolean;
  readonly manager: string;
  readonly view: HubCountsView | null;
  readonly rejectedReason?: string;
}

function isPlainObject(value: Object | undefined | null): value is Record<string, Object> {
  return !!value && typeof value === 'object' && !Array.isArray(value);
}

export function utf8ByteLength(text: string): number {
  let bytes = 0;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    if (c <= 0x7f) {
      bytes += 1;
    } else if (c <= 0x7ff) {
      bytes += 2;
    } else if (c >= 0xd800 && c <= 0xdbff && i + 1 < text.length) {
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

export function parseCountsHeldWhy(raw: string): CountsHeldWhy | CountsUnknownWhy {
  if (raw === 'muted' || raw === 'held') return raw;
  return { unknown: raw };
}

function parseRowEntries(raw: Object | undefined): CountsViewRowEntry[] | undefined {
  if (raw === undefined) return undefined;
  if (!Array.isArray(raw)) return undefined;
  const rows: CountsViewRowEntry[] = [];
  for (const entry of raw as Object[]) {
    if (!isPlainObject(entry)) return undefined;
    const id = entry['id'];
    if (typeof id !== 'string' || !id) return undefined;
    const rawCards = entry['cards'];
    let cards: string[] | undefined = undefined;
    if (rawCards !== undefined) {
      if (!Array.isArray(rawCards)) return undefined;
      const list: string[] = [];
      for (const card of rawCards as Object[]) {
        if (typeof card !== 'string' || !card) return undefined;
        list.push(card);
      }
      cards = list;
    }
    rows.push(cards !== undefined ? { id, cards } : { id });
  }
  return rows;
}

function parseHeldEntries(raw: Object | undefined): CountsViewHeldEntry[] | undefined {
  if (raw === undefined) return undefined;
  if (!Array.isArray(raw)) return undefined;
  const rows: CountsViewHeldEntry[] = [];
  for (const entry of raw as Object[]) {
    if (!isPlainObject(entry)) return undefined;
    const id = entry['id'];
    const rawWhy = entry['why'];
    if (typeof id !== 'string' || !id || typeof rawWhy !== 'string') return undefined;
    rows.push({
      id,
      why: parseCountsHeldWhy(rawWhy),
      rawWhy
    });
  }
  return rows;
}

export function parseCountsMetric(raw: Object | undefined): CountsMetric | undefined {
  if (!isPlainObject(raw)) return undefined;
  const n = raw['n'];
  if (typeof n !== 'number' || !Number.isSafeInteger(n) || n < 0) return undefined;

  let keys: CountsViewRowEntry[] | undefined = undefined;
  if (raw['keys'] !== undefined) {
    keys = parseRowEntries(raw['keys']);
    if (keys === undefined) return undefined;
  }

  let held: CountsViewHeldEntry[] | undefined = undefined;
  if (raw['held'] !== undefined) {
    held = parseHeldEntries(raw['held']);
    if (held === undefined) return undefined;
  }

  let more: number | undefined = undefined;
  if (raw['more'] !== undefined) {
    const m = raw['more'];
    if (typeof m !== 'number' || !Number.isSafeInteger(m) || m < 0) return undefined;
    more = m;
  }

  const out: CountsMetric = { n };
  return {
    n: out.n,
    ...(keys !== undefined ? { keys } : {}),
    ...(held !== undefined ? { held } : {}),
    ...(more !== undefined ? { more } : {})
  };
}

function parseOptionalMetric(obj: Record<string, Object>, key: CountsMetricId): { ok: boolean; value?: CountsMetric } {
  if (obj[key] === undefined) return { ok: true, value: undefined };
  const parsed = parseCountsMetric(obj[key]);
  return parsed ? { ok: true, value: parsed } : { ok: false };
}

function parseOptionalTotal(obj: Record<string, Object>, key: CountsMetricId): { ok: boolean; value?: number } {
  const val = obj[key];
  if (val === undefined) return { ok: true, value: undefined };
  if (typeof val !== 'number' || !Number.isSafeInteger(val) || val < 0) return { ok: false };
  return { ok: true, value: val };
}

/**
 * Validates and decodes one `CountsView` JSON object, enforcing the 16 KiB (`16384` bytes) size guard.
 */
export function parseCountsViewObject(
  raw: Object | undefined | null,
  maxBytes: number = COUNTS_VIEW_MAX_BYTES
): HubCountsView | undefined {
  if (!isPlainObject(raw)) return undefined;
  let encoded = '';
  try {
    encoded = JSON.stringify(raw);
  } catch (_) {
    return undefined;
  }
  if (!encoded || utf8ByteLength(encoded) > maxBytes) return undefined;

  const epoch = raw['epoch'];
  const rev = raw['rev'];
  const asOf = raw['as_of'];
  const build = raw['build'];
  const countsObj = raw['counts'];

  if (typeof epoch !== 'string' || epoch.length === 0) return undefined;
  if (typeof rev !== 'number' || !Number.isSafeInteger(rev) || rev < 0) return undefined;
  if (typeof asOf !== 'number' || !Number.isFinite(asOf) || asOf < 0) return undefined;
  if (typeof build !== 'string') return undefined;
  if (!isPlainObject(countsObj)) return undefined;

  const agents = parseOptionalMetric(countsObj, 'agents_needs_you');
  const todos = parseOptionalMetric(countsObj, 'todos_needs_you');
  const persona = parseOptionalMetric(countsObj, 'persona_cards');
  if (!agents.ok || !todos.ok || !persona.ok) return undefined;

  const counts: CountsMetrics = {
    ...(agents.value !== undefined ? { agents_needs_you: agents.value } : {}),
    ...(todos.value !== undefined ? { todos_needs_you: todos.value } : {}),
    ...(persona.value !== undefined ? { persona_cards: persona.value } : {})
  };

  let totals: CountsTotals | undefined = undefined;
  if (raw['totals'] !== undefined) {
    if (!isPlainObject(raw['totals'])) return undefined;
    const totalsObj = raw['totals'] as Record<string, Object>;
    const tAgents = parseOptionalTotal(totalsObj, 'agents_needs_you');
    const tTodos = parseOptionalTotal(totalsObj, 'todos_needs_you');
    const tPersona = parseOptionalTotal(totalsObj, 'persona_cards');
    if (!tAgents.ok || !tTodos.ok || !tPersona.ok) return undefined;
    totals = {
      ...(tAgents.value !== undefined ? { agents_needs_you: tAgents.value } : {}),
      ...(tTodos.value !== undefined ? { todos_needs_you: tTodos.value } : {}),
      ...(tPersona.value !== undefined ? { persona_cards: tPersona.value } : {})
    };
  }

  return {
    epoch,
    rev,
    as_of: asOf,
    build,
    counts,
    ...(totals !== undefined ? { totals } : {})
  };
}

/**
 * Parses a WebSocket `{"type":"counts","manager":"<id>","view": CountsView | null}` frame,
 * rejecting malformed payloads and views exceeding `maxBytes` (16 KiB = 16384 bytes).
 */
export function parseCountsFrame(
  rawPayload: string | Record<string, Object>,
  maxBytes: number = COUNTS_VIEW_MAX_BYTES
): ParsedCountsFrame {
  let obj: Record<string, Object> | undefined;
  if (typeof rawPayload === 'string') {
    if (utf8ByteLength(rawPayload) > maxBytes + COUNTS_FRAME_ENVELOPE_ALLOWANCE) {
      return { valid: false, manager: '', view: null, rejectedReason: 'counts_frame_too_large' };
    }
    try {
      const parsed = JSON.parse(rawPayload) as Object;
      if (!isPlainObject(parsed)) {
        return { valid: false, manager: '', view: null, rejectedReason: 'invalid_json' };
      }
      obj = parsed;
    } catch (_) {
      return { valid: false, manager: '', view: null, rejectedReason: 'invalid_json' };
    }
  } else if (isPlainObject(rawPayload)) {
    obj = rawPayload;
  } else {
    return { valid: false, manager: '', view: null, rejectedReason: 'invalid_payload' };
  }

  if (obj['type'] !== 'counts') {
    return { valid: false, manager: '', view: null, rejectedReason: 'unexpected_type' };
  }
  const manager = typeof obj['manager'] === 'string' ? obj['manager'].trim() : '';
  if (!manager) {
    return { valid: false, manager: '', view: null, rejectedReason: 'missing_manager' };
  }
  const rawView = obj['view'];
  if (rawView === null) {
    return { valid: true, manager, view: null };
  }
  const view = parseCountsViewObject(rawView, maxBytes);
  if (!view) {
    return { valid: false, manager, view: null, rejectedReason: 'invalid_or_oversized_view' };
  }
  return { valid: true, manager, view };
}

function withoutHub(kept: KeptHubCountsViews, hub: string): KeptHubCountsViews {
  if (!kept[hub]) return kept;
  const next: KeptHubCountsViews = {};
  for (const key of Object.keys(kept)) {
    if (key !== hub) next[key] = kept[key];
  }
  return next;
}

function withoutManager(kept: KeptHubCountsViews, hub: string, manager: string): KeptHubCountsViews {
  const hubViews = kept[hub];
  if (!hubViews || !hubViews[manager]) return kept;
  const nextHub: Record<string, HubCountsView> = {};
  let count = 0;
  for (const id of Object.keys(hubViews)) {
    if (id !== manager) {
      nextHub[id] = hubViews[id];
      count++;
    }
  }
  const next: KeptHubCountsViews = {};
  for (const key of Object.keys(kept)) {
    if (key === hub) {
      if (count > 0) next[key] = nextHub;
    } else {
      next[key] = kept[key];
    }
  }
  return next;
}

/**
 * Applies one counts lifecycle event to `kept`:
 * - `arrivedEmpty` (`view: null`), `wentOffline`, and `restarted` preserve the last kept view.
 * - `signedOut` and `unsupported` clear every view for that hub.
 * - `leftRoster` and `unavailable` clear only that manager's view.
 * - `arrived` replaces on a new `epoch`, or within the same `epoch` when `view.rev > previous.rev`;
 *   when `view.epoch === previous.epoch && view.rev <= previous.rev`, it is ignored.
 */
export function reduceCountsViews(
  kept: KeptHubCountsViews,
  event: CountsViewLifecycleEvent
): KeptHubCountsViews {
  if (event.event === 'signedOut' || event.event === 'unsupported') {
    return withoutHub(kept, event.hub);
  }
  if (event.event === 'leftRoster' || event.event === 'unavailable') {
    return withoutManager(kept, event.hub, event.manager);
  }
  if (event.event !== 'arrived') {
    return kept;
  }
  if (!event.hub || !event.manager || !event.view.epoch || event.view.rev < 0) {
    return kept;
  }
  const hubViews = kept[event.hub] || {};
  const previous = hubViews[event.manager];
  if (previous && previous.epoch === event.view.epoch && previous.rev >= event.view.rev) {
    return kept;
  }
  const nextHub: Record<string, HubCountsView> = {};
  for (const id of Object.keys(hubViews)) {
    nextHub[id] = hubViews[id];
  }
  nextHub[event.manager] = event.view;
  const next: KeptHubCountsViews = {};
  for (const h of Object.keys(kept)) {
    next[h] = kept[h];
  }
  next[event.hub] = nextHub;
  return next;
}

/**
 * Reconciles kept views for `hub` against the latest manager roster:
 * - Removes views for managers no longer in the installed roster (`leftRoster`).
 * - Removes views for online managers where `counts_view !== true` when hub advertises `counts_view` (`unavailable`).
 * - Preserves views for offline managers (`counts_view` contract).
 */
export function reconcileCountsViewsWithRoster(
  kept: KeptHubCountsViews,
  hub: string,
  features: readonly string[],
  roster: readonly CountsManagerRosterEntry[] | null | undefined
): KeptHubCountsViews {
  if (!hub || !roster) return kept;
  const hubViews = kept[hub];
  if (!hubViews) return kept;
  const capable = features.includes(COUNTS_VIEW_FEATURE);
  let next = kept;
  for (const id of Object.keys(hubViews)) {
    const manager = roster.find((m: CountsManagerRosterEntry) => m.id === id && !m.installing);
    if (!manager) {
      next = reduceCountsViews(next, { event: 'leftRoster', hub, manager: id });
    } else if (capable && manager.online && manager.counts_view !== true) {
      next = reduceCountsViews(next, { event: 'unavailable', hub, manager: id });
    }
  }
  return next;
}

export function countsRosterEntryFromData(
  id: string,
  data: Record<string, Object>,
  installing: boolean = false
): CountsManagerRosterEntry {
  const rawInstalling = typeof data['installing'] === 'string'
    ? data['installing']
    : (installing ? '1' : undefined);
  return {
    id,
    online: data['online'] === true,
    ...(rawInstalling ? { installing: rawInstalling } : {}),
    ...(typeof data['counts_view'] === 'boolean' ? { counts_view: data['counts_view'] === true } : {})
  };
}

export function metricValueFromView(view: HubCountsView | undefined, metricId: CountsMetricId): number | undefined {
  if (!view) return undefined;
  const entry = view.counts[metricId];
  if (!entry || !Number.isSafeInteger(entry.n) || entry.n < 0) return undefined;
  return entry.n;
}

/**
 * Resolves the authoritative count for `metricId` across `manager` (or all installed managers when omitted).
 * Returns `undefined` when any scoped manager is missing a view, lacks `counts_view` while online, or omits `metricId`
 * (signaling callers to fall back to local derivation as one coherent unit).
 */
export function canonicalMetricCount(
  kept: KeptHubCountsViews,
  hub: string,
  features: readonly string[],
  roster: readonly CountsManagerRosterEntry[] | null | undefined,
  metricId: CountsMetricId,
  manager?: string
): number | undefined {
  if (!hub || !features.includes(COUNTS_VIEW_FEATURE) || !roster) return undefined;
  const installed = roster.filter((m: CountsManagerRosterEntry) => !m.installing);
  const scoped = manager === undefined
    ? installed
    : installed.filter((m: CountsManagerRosterEntry) => m.id === manager);
  if (scoped.length === 0 || (manager !== undefined && scoped.length !== 1)) return undefined;

  let total = 0;
  for (const m of scoped) {
    if (m.online && m.counts_view !== true) return undefined;
    const n = metricValueFromView(kept[hub]?.[m.id], metricId);
    if (n === undefined) return undefined;
    total += n;
  }
  return total;
}

export function canonicalAgentsNeedsYouCount(
  kept: KeptHubCountsViews,
  hub: string,
  features: readonly string[],
  roster: readonly CountsManagerRosterEntry[] | null | undefined,
  manager?: string
): number | undefined {
  return canonicalMetricCount(kept, hub, features, roster, 'agents_needs_you', manager);
}

export function canonicalTodosNeedsYouCount(
  kept: KeptHubCountsViews,
  hub: string,
  features: readonly string[],
  roster: readonly CountsManagerRosterEntry[] | null | undefined,
  manager?: string
): number | undefined {
  return canonicalMetricCount(kept, hub, features, roster, 'todos_needs_you', manager);
}

export function canonicalPersonaCardsCount(
  kept: KeptHubCountsViews,
  hub: string,
  features: readonly string[],
  roster: readonly CountsManagerRosterEntry[] | null | undefined,
  manager?: string
): number | undefined {
  return canonicalMetricCount(kept, hub, features, roster, 'persona_cards', manager);
}

export function decodeStoredCountsViews(raw: string, hub: string): KeptHubCountsViews {
  if (!raw || !hub) return {};
  try {
    const parsed = JSON.parse(raw) as Object;
    if (!isPlainObject(parsed)) return {};
    const nextHub: Record<string, HubCountsView> = {};
    let count = 0;
    for (const manager of Object.keys(parsed)) {
      if (!manager) continue;
      const view = parseCountsViewObject(parsed[manager]);
      if (view) {
        nextHub[manager] = view;
        count++;
      }
    }
    if (count === 0) return {};
    const out: KeptHubCountsViews = {};
    out[hub] = nextHub;
    return out;
  } catch (_) {
    return {};
  }
}

export function encodeStoredCountsViews(kept: KeptHubCountsViews, hub: string): string {
  const hubViews = kept[hub];
  if (!hubViews || Object.keys(hubViews).length === 0) return '';
  return JSON.stringify(hubViews);
}
