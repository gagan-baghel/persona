// Unified server/background fold contract for the HarmonyOS client (Phase 4C, #35466 / #28869).
//
// This is the HarmonyOS counterpart of the Web reference in PR #35541:
//   - web/src/lib/main-chat-fold.ts        (background round classification + fail-visible signals)
//   - web/src/views/chat/BackgroundFoldGroup.tsx (heterogeneous tally / category breakdown)
//   - web/src/lib/background-fold-fetch.ts  (on-demand range expansion planner)
//
// It is a pure projection module. It reuses Domain's part-aware `foldContains` / `compareItems`
// primitives so `#part` boundaries and numeric ordering stay identical to the transcript store;
// Domain itself is platform-free and loads under the Node host suite. Unknown wire fields and
// older hubs that omit scope/rounds/categories degrade to the original `work` semantics.

import { compareItems, foldContains } from './Domain.ts';
import type { TranscriptFold, TranscriptItem } from './Domain';

/** One category count inside a server background fold (proto.FoldCategoryCount). */
export interface FoldCategoryCount {
  readonly kind: string;
  readonly count: number;
}

/** The category vocabulary shared with the Web client. Unknown server kinds normalize to `notice`. */
export type UnifiedBackgroundCategory =
  | 'supervision'
  | 'conversation'
  | 'patrol'
  | 'scheduled_task'
  | 'internal_review'
  | 'settled_approval'
  | 'extension'
  | 'notice'
  | 'auto_forward'
  | 'auto_routed'
  | 'auto_section';

export const UNIFIED_CATEGORY_ORDER: readonly UnifiedBackgroundCategory[] = [
  'supervision',
  'conversation',
  'patrol',
  'scheduled_task',
  'internal_review',
  'settled_approval',
  'extension',
  'notice',
  'auto_forward',
  'auto_routed',
  'auto_section',
];

const KNOWN_CATEGORIES: ReadonlySet<string> = new Set<string>(UNIFIED_CATEGORY_ORDER);

/** Normalize a server category kind; an unknown kind is tolerated and shown as a generic notice. */
export function normalizeCategoryKind(kind: unknown): UnifiedBackgroundCategory {
  if (typeof kind !== 'string') return 'notice';
  return KNOWN_CATEGORIES.has(kind) ? kind as UnifiedBackgroundCategory : 'notice';
}

function isPositiveInt(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0;
}

/** Tolerant decode of one `fold.categories[]` entry. Malformed entries are dropped. */
export function parseFoldCategoryCount(raw: unknown): FoldCategoryCount | null {
  if (raw === null || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const record = raw as Record<string, unknown>;
  const kind = record['kind'];
  const count = record['count'];
  if (typeof kind !== 'string' || kind.length === 0 || !isPositiveInt(count)) return null;
  return { kind, count };
}

/** Tolerant decode of `fold.categories`, preserving server order and dropping invalid entries. */
export function parseFoldCategories(raw: unknown): FoldCategoryCount[] {
  if (!Array.isArray(raw)) return [];
  const out: FoldCategoryCount[] = [];
  for (const entry of raw) {
    const parsed = parseFoldCategoryCount(entry);
    if (parsed) out.push(parsed);
  }
  return out;
}

/** `fold.scope` defaults to the historical `work` scope when an older hub omits it. */
export function foldScope(fold: TranscriptFold | undefined | null): string {
  const scope = fold?.['scope'];
  return typeof scope === 'string' && scope.length > 0 ? scope : 'work';
}

/** Optional server-reported round count; only positive safe integers are accepted. */
export function foldRounds(fold: TranscriptFold | undefined | null): number | undefined {
  const rounds = fold?.['rounds'];
  return isPositiveInt(rounds) ? rounds : undefined;
}

/** True for a server-side `KindFold(scope="background")` placeholder. */
export function isServerBackgroundFold(item: TranscriptItem | undefined | null): boolean {
  return !!item && item.kind === 'fold' && item.fold !== undefined && foldScope(item.fold) === 'background';
}

/** True for an ordinary work fold (the default for every fold produced by an older hub). */
export function isWorkFold(item: TranscriptItem | undefined | null): boolean {
  return !!item && item.kind === 'fold' && item.fold !== undefined && foldScope(item.fold) === 'work';
}

/**
 * Logical rounds represented by a server background fold. Prefers explicit `rounds`, then the sum
 * of positive category counts, and finally one placeholder when neither is present.
 */
export function serverFoldRoundCount(fold: TranscriptFold | undefined | null): number {
  if (!fold) return 1;
  const rounds = foldRounds(fold);
  if (rounds !== undefined) return rounds;
  const categories = parseFoldCategories(fold['categories']);
  const sum = categories.reduce((total, category) => total + category.count, 0);
  return sum > 0 ? sum : 1;
}

/** Aggregated category tally for one or more background contributions. */
export interface BackgroundTally {
  readonly count: number;
  readonly categories: readonly FoldCategoryCount[];
}

export function emptyTally(): BackgroundTally {
  return { count: 0, categories: [] };
}

/** Add one category contribution to a mutable tally map. */
export function bumpCategory(
  counts: Map<UnifiedBackgroundCategory, number>,
  category: UnifiedBackgroundCategory,
  amount: number = 1,
): void {
  counts.set(category, (counts.get(category) ?? 0) + amount);
}

/** Convert a tally map into an ordered, de-duplicated category breakdown. */
export function tallyFromCounts(counts: ReadonlyMap<UnifiedBackgroundCategory, number>): BackgroundTally {
  const categories: FoldCategoryCount[] = [];
  let count = 0;
  for (const category of UNIFIED_CATEGORY_ORDER) {
    const value = counts.get(category) ?? 0;
    if (value > 0) {
      categories.push({ kind: category, count: value });
      count += value;
    }
  }
  return { count, categories };
}

/** Add the counts carried by a server background fold to a tally map; returns its round count. */
export function addServerFoldCounts(
  fold: TranscriptFold | undefined | null,
  counts: Map<UnifiedBackgroundCategory, number>,
): number {
  const rounds = serverFoldRoundCount(fold);
  const categories = parseFoldCategories(fold?.['categories']).filter(c => c.count > 0);
  if (categories.length > 0) {
    for (const category of categories) bumpCategory(counts, normalizeCategoryKind(category.kind), category.count);
  } else {
    // Older/undecorated background placeholders are supervision activity by default.
    bumpCategory(counts, 'supervision', rounds);
  }
  return rounds;
}

// ---------------------------------------------------------------------------
// Fail-visible signals (port of web roundSignal / active pending handling)
// ---------------------------------------------------------------------------

/** Live pending identifiers that keep a card/plan expanded even after a receipt exists. */
export interface ActivePendingSignals {
  readonly activeToolUseIds?: ReadonlySet<string>;
  readonly activeInteractionIds?: ReadonlySet<string>;
  readonly activePlanIds?: ReadonlySet<string>;
}

/** Index tool results by their tool_use_id so a call can be paired with its receipt. */
export function buildResultMap(items: readonly TranscriptItem[]): Map<string, TranscriptItem> {
  const results = new Map<string, TranscriptItem>();
  for (const item of items) {
    const id = item.tool_use_id || item.toolUseId;
    if (item.kind === 'tool_result' && typeof id === 'string' && id) results.set(id, item);
  }
  return results;
}

/** Normalize Harmony's many tool-name wire spellings to the bare persona tool name. */
export function bareToolName(raw: unknown): string {
  if (typeof raw !== 'string' || !raw) return '';
  // Keep in sync with BackgroundActivity.visibilityTool (legacy product name is "jarvis").
  const suffixed = /^mcp_(?:persona|jarvis)(?:_[0-9a-f]{8,16})?_([a-z][a-z0-9_]*)$/i.exec(raw);
  if (suffixed) return suffixed[1];
  if (!raw.startsWith('mcp__')) return raw;
  const namespaced = /^mcp__(?:plugin_)?(?:persona|jarvis)__([a-z][a-z0-9_]*)$/i.exec(raw);
  return namespaced?.[1] ?? '';
}

function asObject(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

function parsedJson(text: unknown): Record<string, unknown> | undefined {
  if (typeof text !== 'string') return undefined;
  const start = text.indexOf('{');
  const end = text.lastIndexOf('}');
  if (start < 0 || end <= start) return undefined;
  try {
    const value: unknown = JSON.parse(text.slice(start, end + 1));
    return asObject(value);
  } catch {
    return undefined;
  }
}

const INTERRUPT_MARKERS = new Set(['已中断', 'Interrupted', '中断しました']); // i18n-ignore: transcript markers
const RETRY_SUFFIX = '（正在重试）'; // i18n-ignore: transcript.APIRetrying

/** A terminal (non-retrying) API error, interruption or refusal must stay visible. */
export function isTerminalFailVisibleNotice(item: TranscriptItem): boolean {
  if (item.model_refusal !== undefined && item.model_refusal !== null) return true;
  if (item.kind !== 'notice' || item.task !== undefined || item.wake === true) return false;
  const text = typeof item.text === 'string' ? item.text.trimEnd() : '';
  if (!text) return false;
  if (INTERRUPT_MARKERS.has(text)) return true;
  if (text.endsWith(RETRY_SUFFIX)) return false;
  // A structured API error receipt is terminal unless it is a transient retry notice.
  return parsedJson(text)?.['code'] !== undefined || /api[_ ]?error|request failed|bad request|unauthorized|forbidden/i.test(text);
}

/** Whether an ask_user call is still actively waiting for the owner. */
export function isActiveAskUserCall(
  call: TranscriptItem,
  result: TranscriptItem | undefined,
  active?: ActivePendingSignals,
): boolean {
  if (!result) return true;
  const id = call.tool_use_id || call.toolUseId;
  if (id && active?.activeToolUseIds?.has(id)) return true;
  const interactionId = parsedJson(result.text)?.['interaction_id'];
  return typeof interactionId === 'string' && !!active?.activeInteractionIds?.has(interactionId);
}

export type RoundSignal = 'owner' | 'settled' | false;

/**
 * Single-pass scan for owner-visible signals vs settled approval/decision calls.
 * `owner` forces the round to stay expanded (fail-visible); `settled` marks a completed
 * approval/decision round that may auto-collapse as `settled_approval`.
 */
export function roundSignal(
  items: readonly TranscriptItem[],
  results: ReadonlyMap<string, TranscriptItem> = buildResultMap(items),
  active?: ActivePendingSignals,
): RoundSignal {
  let settled = false;
  for (const item of items) {
    if (item.supervision_user === true || item.fold?.['supervision_user'] === true || isTerminalFailVisibleNotice(item)) {
      return 'owner';
    }
    if (item.kind !== 'tool_use') continue;
    const name = bareToolName(item.tool_name);
    const id = item.tool_use_id || item.toolUseId;
    const result = id ? results.get(id) : undefined;
    if (name === 'urgent_call') return 'owner';
    if (name === 'ask_user') {
      if (isActiveAskUserCall(item, result, active)) return 'owner';
      if (result && result.is_error !== true) settled = true;
      continue;
    }
    if (result?.is_error === true) continue;
    const input = asObject(item.tool_input) ?? {};
    if (name === 'task_plan') {
      if (!result) return 'owner';
      const receipt = parsedJson(result.text);
      const planId = typeof receipt?.['plan_id'] === 'string' ? receipt['plan_id']
        : typeof receipt?.['id'] === 'string' ? receipt['id'] : undefined;
      if (planId && active?.activePlanIds?.has(planId)) return 'owner';
      settled = true;
      continue;
    }
    if (name === 'notify_user') {
      const pushLevel = input['push_level'];
      const ownerQuote = input['owner_quote'];
      const backgroundNews = pushLevel === 'P1' && ownerQuote !== true;
      if (!backgroundNews) return 'owner';
      continue;
    }
    if (name === 'supervision_finish') {
      const receipt = parsedJson(result?.text ?? item.text);
      if (input['visibility'] === 'user' || receipt?.['visibility'] === 'user') return 'owner';
    } else if (name === 'task_review') {
      const verdict = input['verdict'];
      if (verdict === 'needs_user') return 'owner';
      const receipt = parsedJson(result?.text ?? item.text);
      if (verdict === 'accepted' && (input['user_check'] === true || receipt?.['background'] !== true)) return 'owner';
    } else if (name === 'ask_escalate') {
      const receipt = parsedJson(result?.text ?? item.text);
      if (receipt?.['background'] !== true) return 'owner';
    }
  }
  return settled ? 'settled' : false;
}

// ---------------------------------------------------------------------------
// Unified heterogeneous group projection
// ---------------------------------------------------------------------------

export interface UnifiedBackgroundGroup {
  /** Stable group key (first member id). */
  readonly id: string;
  readonly startSeq: number;
  readonly endSeq: number;
  /** Total logical rounds/events represented. */
  readonly count: number;
  /** Ordered category breakdown. */
  readonly categories: readonly FoldCategoryCount[];
  /** False means fail-visible: the group must stay expanded. */
  readonly collapsed: boolean;
  /** Machine-readable reason when `collapsed` is false. */
  readonly reason?: 'active' | 'terminal' | 'owner' | 'live' | 'empty';
  /** All member item ids in arrival order. */
  readonly itemIds: readonly string[];
  /** Server `scope="background"` fold ids belonging to this group. */
  readonly serverFoldIds: readonly string[];
}

export interface UnifiedGroupOptions {
  /** The run is the still-running live tail round: always keep it expanded. */
  readonly running?: boolean;
  readonly active?: ActivePendingSignals;
  /**
   * Projection mode: a loose sub-round contributes only when it carries validated automated
   * background provenance. The transcript projection spans real owner boundaries, so the
   * assistant reply immediately after an owner message is foreground work and must never be
   * counted as internal_review/settled_approval. Server `scope="background"` folds still count
   * independently of this flag because the server is authoritative for them.
   */
  readonly requireBackgroundProvenance?: boolean;
}

/** A source block explicitly carrying the owner's own words/subscription stays fail-visible. */
export function hasOwnerSource(items: readonly TranscriptItem[]): boolean {
  for (const item of items) {
    const source = asObject(item.source);
    if (source && (source['owner_subscribed'] === true || source['owner_quoted'] === true)) return true;
  }
  return false;
}

/** A genuine owner message boundary: a real user text/image (not a tool echo/wake/background input). */
export function isRealUserBoundary(item: TranscriptItem): boolean {
  if (item.role !== 'user') return false;
  if (item.tool_use_id || item.toolUseId) return false;
  if (item.wake === true) return false;
  if (item.kind === 'text' || item.kind === 'image') {
    // Automated background inputs are injected/sourced, not the owner typing.
    const source = asObject(item.source);
    if (source && (source['owner_subscribed'] === true || source['owner_quoted'] === true)) return true;
    if (item.client_msg_id) return true;
    return item.kind === 'image';
  }
  return false;
}

/** Classify one non-server run's dominant category from its source/injected metadata. */
function sourceCategory(items: readonly TranscriptItem[]): UnifiedBackgroundCategory | undefined {
  const opening = items.find(i => i.role === 'user' && i.kind === 'text');
  const source = asObject(opening?.source);
  const injected = asObject(opening?.injected);
  const sourceKind = typeof source?.['kind'] === 'string' ? source['kind'] : undefined;
  const injectedState = typeof injected?.['state'] === 'string' ? injected['state'] : undefined;
  if (sourceKind === 'supervision' || (!source && injectedState === 'supervise')) return 'supervision';
  if (sourceKind === 'conversation') return 'conversation';
  if (sourceKind === 'patrol' || sourceKind === 'followup') return 'patrol';
  if (sourceKind === 'scheduled_task') return 'scheduled_task';
  if (injected?.['kind'] === 'extension_event') return injectedState === 'info' ? 'extension' : undefined;
  if (injected?.['kind'] === 'task_notice') return injectedState === 'done' ? 'notice' : undefined;
  if (sourceKind === 'notice') return 'notice';
  if (sourceKind === 'followup') return 'patrol';
  return undefined;
}

/** A background user input opens a new sub-round inside one coalesced run. */
function isBackgroundInput(item: TranscriptItem): boolean {
  return item.role === 'user' && item.kind === 'text' && !item.tool_use_id && !item.toolUseId;
}

/** Split loose items into sub-rounds at each background input boundary. */
function segmentSubRounds(items: readonly TranscriptItem[]): TranscriptItem[][] {
  const rounds: TranscriptItem[][] = [];
  let current: TranscriptItem[] = [];
  for (const item of items) {
    if (isBackgroundInput(item) && current.length > 0) {
      rounds.push(current);
      current = [];
    }
    current.push(item);
  }
  if (current.length > 0) rounds.push(current);
  return rounds;
}

/**
 * Classify one sub-round; undefined means it carries no foldable background contribution.
 * In projection mode (`requireProvenance`), a loose round without validated automated-background
 * provenance is the owner's foreground turn and is never counted, even if it contains ordinary
 * tool calls or a completed task_plan/ask_user receipt.
 */
function classifySubRound(
  round: readonly TranscriptItem[],
  active?: ActivePendingSignals,
  requireProvenance: boolean = false,
): UnifiedBackgroundCategory | undefined {
  const results = buildResultMap(round);
  const signal = roundSignal(round, results, active);
  const sourced = sourceCategory(round);
  if (requireProvenance && sourced === undefined) return undefined;
  if (signal === 'owner') return undefined; // whole-run guard keeps the group open
  if (signal === 'settled') return 'settled_approval';
  if (sourced) return sourced;
  return round.some(i => i.kind === 'tool_use' || i.kind === 'tool_result') ? 'internal_review' : undefined;
}

/**
 * Build the unified compact group descriptor for one contiguous run of non-user activity.
 *
 * The group collapses only when every fail-visible guard is clear and there is at least one
 * background contribution. A settled approval/decision run is reported under
 * `settled_approval`; active cards, terminal errors, urgent calls, owner quotes and the live
 * tail keep `collapsed === false`.
 */
export function buildUnifiedBackgroundGroup(
  items: readonly TranscriptItem[],
  options: UnifiedGroupOptions = {},
): UnifiedBackgroundGroup | null {
  if (items.length === 0) return null;
  const counts = new Map<UnifiedBackgroundCategory, number>();
  const serverFoldIds: string[] = [];

  for (const item of items) {
    if (isServerBackgroundFold(item)) {
      serverFoldIds.push(item.id);
      addServerFoldCounts(item.fold, counts);
    }
  }

  const signal = roundSignal(items, buildResultMap(items), options.active);
  if (options.running === true) {
    const tally = tallyFromCounts(counts);
    return {
      id: items[0].id, startSeq: items[0].seq, endSeq: items[items.length - 1].seq,
      count: tally.count || 1, categories: tally.categories,
      collapsed: false, reason: 'live', itemIds: items.map(i => i.id), serverFoldIds,
    };
  }
  if (signal === 'owner' || hasOwnerSource(items)) {
    const tally = tallyFromCounts(counts);
    return {
      id: items[0].id, startSeq: items[0].seq, endSeq: items[items.length - 1].seq,
      count: tally.count || 1, categories: tally.categories,
      collapsed: false, reason: 'owner', itemIds: items.map(i => i.id), serverFoldIds,
    };
  }

  // Loose (non-fold) sub-rounds contribute one category each, alongside server fold counts, so
  // heterogeneous supervision/patrol/review/approval activity coalesces into one breakdown.
  const loose = items.filter(item => item.kind !== 'fold');
  for (const subRound of segmentSubRounds(loose)) {
    const category = classifySubRound(subRound, options.active, options.requireBackgroundProvenance === true);
    if (category) bumpCategory(counts, category);
  }

  const tally = tallyFromCounts(counts);
  if (tally.count === 0) {
    return {
      id: items[0].id, startSeq: items[0].seq, endSeq: items[items.length - 1].seq,
      count: 0, categories: [], collapsed: false, reason: 'empty',
      itemIds: items.map(i => i.id), serverFoldIds,
    };
  }
  return {
    id: items[0].id, startSeq: items[0].seq, endSeq: items[items.length - 1].seq,
    count: tally.count, categories: tally.categories, collapsed: true,
    itemIds: items.map(i => i.id), serverFoldIds,
  };
}

/**
 * Partition a chronological transcript into real-owner exchanges and the background runs between
 * (and after) them. Each run is projected through `buildUnifiedBackgroundGroup`. Runs that must
 * stay fail-visible are still returned with `collapsed: false` so the renderer keeps them open.
 */
export function projectUnifiedBackgroundGroups(
  items: readonly TranscriptItem[],
  options: UnifiedGroupOptions = {},
): UnifiedBackgroundGroup[] {
  const groups: UnifiedBackgroundGroup[] = [];
  let run: TranscriptItem[] = [];
  const flush = (): void => {
    if (run.length === 0) return;
    // Projection spans real owner boundaries, so loose rounds must carry automated-background
    // provenance. A run with no counted contribution (the owner's ordinary foreground reply)
    // is not a background group and must not surface as an empty/fail-visible summary row.
    const group = buildUnifiedBackgroundGroup(run, { ...options, requireBackgroundProvenance: true });
    run = [];
    if (group && group.count > 0) groups.push(group);
  };
  for (const item of items) {
    if (isRealUserBoundary(item)) {
      flush();
      continue;
    }
    run.push(item);
  }
  flush();
  return groups;
}

/** Ordered category breakdown for a tally, suitable for localized "· N kind" parts. */
export function categoryBreakdownText(
  categories: readonly FoldCategoryCount[],
  label: (kind: UnifiedBackgroundCategory) => string,
): string {
  return categories
    .filter(c => c.count > 0)
    .map(c => label(normalizeCategoryKind(c.kind)) + ' ' + String(c.count))
    .join(' · ');
}

// ---------------------------------------------------------------------------
// On-demand server background-fold expansion planner + session-memory cache
// ---------------------------------------------------------------------------

export interface ExpandedBackgroundFold {
  readonly items: readonly TranscriptItem[];
  readonly more: boolean;
  readonly nextFrom?: number;
}

/**
 * Build the range request for one background placeholder. The first page starts at the fold's own
 * seq (matching the Web client) and always asks the hub to expand inner work folds.
 */
export function backgroundFoldRangeQuery(fold: TranscriptItem, continueFrom?: number): string {
  const through = fold.fold?.through_seq;
  if (typeof through !== 'number') return '';
  const from = typeof continueFrom === 'number' && continueFrom > 0 ? continueFrom : fold.seq;
  return 'from_seq=' + String(from) + '&through_seq=' + String(through) + '&fold_work=1&lazy_images=1';
}

/**
 * Whether an item belongs inside the fold's span, including `#part` boundaries. A whole-seq
 * comparison would pull same-seq sibling parts earlier than `fold.id` or later than
 * `fold.through_id` into the expansion, so delegate to the store's part-aware `foldContains`.
 */
export function insideFoldRange(item: TranscriptItem, fold: TranscriptItem): boolean {
  return foldContains(fold, item);
}

/**
 * Reduce one range page into the expanded fold: keep items inside the range, drop nested
 * background placeholders (they expand on their own), and merge/dedupe with cached pages.
 */
export function reduceBackgroundFoldPage(
  fold: TranscriptItem,
  pageItems: readonly TranscriptItem[],
  more: boolean,
  cached?: ExpandedBackgroundFold,
): ExpandedBackgroundFold {
  const expanded = pageItems.filter(item => insideFoldRange(item, fold) && !isServerBackgroundFold(item));
  const merged = mergeFoldItems(cached?.items ?? [], expanded);
  const lastSeq = pageItems.length > 0 ? pageItems[pageItems.length - 1].seq : undefined;
  const through = fold.fold?.through_seq;
  let nextFrom: number | undefined;
  if (more && lastSeq !== undefined) {
    const candidate = lastSeq + 1;
    if (typeof through === 'number' && candidate <= through) nextFrom = candidate;
  }
  return { items: merged, more: more && nextFrom !== undefined, nextFrom };
}

/** Chronological merge of two item lists de-duplicated by id (first occurrence wins). */
export function mergeFoldItems(
  left: readonly TranscriptItem[],
  right: readonly TranscriptItem[],
): TranscriptItem[] {
  const byId = new Map<string, TranscriptItem>();
  for (const item of left) byId.set(item.id, item);
  for (const item of right) if (!byId.has(item.id)) byId.set(item.id, item);
  // Numeric `#part` order, not lexicographic id order (`#10` must follow `#2`).
  return [...byId.values()].sort(compareItems);
}

/**
 * Session-memory-only cache of expanded background folds keyed by `fold.id`. It must never be
 * persisted into the transcript history budget (mirrors the Web `backgroundFoldCache`).
 */
export class BackgroundFoldSessionCache {
  private readonly entries = new Map<string, ExpandedBackgroundFold>();

  get(foldId: string): ExpandedBackgroundFold | undefined {
    return this.entries.get(foldId);
  }

  has(foldId: string): boolean {
    return this.entries.has(foldId);
  }

  put(foldId: string, value: ExpandedBackgroundFold): void {
    this.entries.set(foldId, value);
  }

  /** Merge a fresh page into the cached value for one fold. */
  mergePage(foldId: string, fold: TranscriptItem, pageItems: readonly TranscriptItem[], more: boolean): ExpandedBackgroundFold {
    const reduced = reduceBackgroundFoldPage(fold, pageItems, more, this.entries.get(foldId));
    this.entries.set(foldId, reduced);
    return reduced;
  }

  delete(foldId: string): void {
    this.entries.delete(foldId);
  }

  clear(): void {
    this.entries.clear();
  }

  get size(): number {
    return this.entries.size;
  }
}

/**
 * Tracks the transcript history generation for UI-side expansion state. Replacing a transcript
 * file can reuse the same session/seq/fold ids while the node reports a new `history`
 * (docs/lessons/harmony.md, "Transcript pages belong to one history"); `TranscriptModel` bumps
 * its history epoch and clears `BackgroundFoldSessionCache` at that boundary. The drawer's
 * rendered `backgroundExpansions` must invalidate on the same generation change, otherwise stale
 * expansions from the old history stay mounted under identical fold ids.
 *
 * The first observed generation establishes the baseline without invalidating (the map starts
 * empty); every later change returns true so the caller drops its expansions.
 */
export class BackgroundExpansionGeneration {
  private generation: number = -1;

  /** Feed the model's current history epoch; true when a replacement requires clearing expansions. */
  observe(generation: unknown): boolean {
    const value = typeof generation === 'number' && Number.isSafeInteger(generation) && generation >= 0
      ? generation
      : 0;
    if (this.generation === -1) {
      this.generation = value;
      return false;
    }
    if (value === this.generation) return false;
    this.generation = value;
    return true;
  }

  /** Re-arm the baseline after a full reload (the caller already cleared the map). */
  reset(): void {
    this.generation = -1;
  }

  get current(): number {
    return this.generation;
  }
}

// ---------------------------------------------------------------------------
// Bounded contiguous tail-window merge for backward paging (cache audit)
// ---------------------------------------------------------------------------

/**
 * Merge a newly fetched older page into the contiguous tail window.
 *
 * The result is the largest contiguous newest suffix (by seq) within `maxItems`. Older items are
 * dropped only from the oldest end; whenever anything is dropped (or the server says there is
 * more), `hasMore` is forced to `true` so the UI can keep paging backward. This is the Harmony
 * counterpart of `selectContinuousFeedCachePage` / the Web `loadEarlier` forward-merge.
 */
export function mergeContiguousTailWindow(
  current: readonly TranscriptItem[],
  older: readonly TranscriptItem[],
  serverHasMore: boolean | null | undefined,
  maxItems: number,
): { items: TranscriptItem[]; hasMore: boolean } {
  const byId = new Map<string, TranscriptItem>();
  for (const item of current) byId.set(item.id, item);
  for (const item of older) if (!byId.has(item.id)) byId.set(item.id, item);
  const all = [...byId.values()].sort(compareItems);
  const bounded = maxItems > 0 && all.length > maxItems ? all.slice(all.length - maxItems) : all;
  const trimmed = bounded.length < all.length;
  return { items: bounded, hasMore: serverHasMore === true || trimmed };
}

/** Stable localization key for a category kind; the ArkUI layer resolves it through `tr()`. */
export function unifiedCategoryLabelKey(kind: string): string {
  switch (normalizeCategoryKind(kind)) {
    case 'supervision': return 'bg_cat_supervision';
    case 'conversation': return 'bg_cat_conversation';
    case 'patrol': return 'bg_cat_patrol';
    case 'scheduled_task': return 'bg_cat_scheduled_task';
    case 'internal_review': return 'bg_cat_internal_review';
    case 'settled_approval': return 'bg_cat_settled_approval';
    case 'extension': return 'bg_cat_extension';
    case 'auto_forward': return 'bg_cat_auto_forward';
    case 'auto_routed': return 'bg_cat_auto_routed';
    case 'auto_section': return 'bg_cat_auto_section';
    case 'notice':
    default: return 'bg_cat_notice';
  }
}

export interface UnifiedCategoryView {
  readonly kind: UnifiedBackgroundCategory;
  readonly labelKey: string;
  readonly count: number;
}

/** Compact view model for the single coalesced summary fold row (total + category breakdown). */
export interface UnifiedBackgroundSummaryView {
  readonly total: number;
  readonly groupCount: number;
  readonly categories: readonly UnifiedCategoryView[];
  /** True only when every interval is safely collapsible. */
  readonly allCollapsed: boolean;
  /** True when at least one interval is fail-visible and must stay open. */
  readonly hasFailVisible: boolean;
}

/** Aggregate projected groups into one total plus an ordered category breakdown for the summary row. */
export function summarizeUnifiedBackground(groups: readonly UnifiedBackgroundGroup[]): UnifiedBackgroundSummaryView {
  const counts = new Map<UnifiedBackgroundCategory, number>();
  let total = 0;
  let hasFailVisible = false;
  for (const group of groups) {
    total += group.count;
    if (!group.collapsed) hasFailVisible = true;
    for (const category of group.categories) {
      const kind = normalizeCategoryKind(category.kind);
      counts.set(kind, (counts.get(kind) ?? 0) + category.count);
    }
  }
  const categories = UNIFIED_CATEGORY_ORDER
    .filter((kind: UnifiedBackgroundCategory): boolean => (counts.get(kind) ?? 0) > 0)
    .map((kind: UnifiedBackgroundCategory): UnifiedCategoryView => ({
      kind, labelKey: unifiedCategoryLabelKey(kind), count: counts.get(kind) ?? 0,
    }));
  return { total, groupCount: groups.length, categories, allCollapsed: groups.length > 0 && !hasFailVisible, hasFailVisible };
}

/** View model for a server `scope="background"` placeholder's own total/category summary. */
export interface ServerBackgroundFoldView {
  readonly foldId: string;
  readonly total: number;
  readonly categories: readonly UnifiedCategoryView[];
}

/**
 * Select server background folds that the unified groups reference but that no managed activity
 * round row renders. When one server fold replaces every loose background round between two real
 * owner messages, `splitBackgroundRounds` leaves it in the ignored timeline, so without this the
 * fold has no clickable lazy-expand entry. Folds already owned by a round are excluded because
 * the round's work summary already renders their expand button.
 */
export function selectStandaloneServerFolds(
  items: readonly TranscriptItem[],
  groups: readonly UnifiedBackgroundGroup[],
  renderedFoldIds: ReadonlySet<string>,
): TranscriptItem[] {
  const byId = new Map<string, TranscriptItem>();
  for (const item of items) {
    if (item.kind === 'fold') byId.set(item.id, item);
  }
  const seen = new Set<string>();
  const out: TranscriptItem[] = [];
  for (const group of groups) {
    for (const foldId of group.serverFoldIds) {
      if (seen.has(foldId) || renderedFoldIds.has(foldId)) continue;
      const fold = byId.get(foldId);
      if (fold && isServerBackgroundFold(fold)) {
        seen.add(foldId);
        out.push(fold);
      }
    }
  }
  return out;
}

export function summarizeServerBackgroundFold(item: TranscriptItem): ServerBackgroundFoldView | undefined {
  if (!isServerBackgroundFold(item) || !item.fold) return undefined;
  const categories = parseFoldCategories(item.fold.categories)
    .map((entry: FoldCategoryCount): UnifiedCategoryView => ({
      kind: normalizeCategoryKind(entry.kind), labelKey: unifiedCategoryLabelKey(entry.kind), count: entry.count,
    }))
    .sort((left: UnifiedCategoryView, right: UnifiedCategoryView): number =>
      UNIFIED_CATEGORY_ORDER.indexOf(left.kind) - UNIFIED_CATEGORY_ORDER.indexOf(right.kind));
  return { foldId: item.id, total: serverFoldRoundCount(item.fold), categories };
}
