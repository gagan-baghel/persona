// Read-only historical branch view projection (spec/fixtures/rewind-edit/branch_view.json, #18238).
// Loaded lazily off the first screen only when a conversation carries branch metadata or opens history.
import type { FeedItem, FeedKind } from "./feed";
import type { BranchFeedItem, BranchGroup, BranchPayload, BranchSummary, Item } from "./types";

export interface BranchSelection {
  group_id: string;
  branch_id: string;
  group?: BranchGroup;
  prefix?: readonly Item[];
}

export interface BranchSwitcherState {
  group_id: string;
  current_index: number;
  total: number;
  can_prev: boolean;
  can_next: boolean;
}

export interface BranchBannerState {
  version_index: number;
  total: number;
  return_version_index: number;
}

export interface TailDisclosureState {
  count: number;
  branch_ids: string[];
}

export interface BranchViewInput<TFeed extends { id: string; after_item_id?: string; at?: string } = BranchFeedItem> {
  active_items: readonly Item[];
  active_feed: readonly TFeed[];
  tail_branches: readonly BranchSummary[];
  branch_payloads: Readonly<Record<string, BranchPayload | undefined>>;
  selected_branch: BranchSelection | null;
}

export interface BranchViewProjection<TFeed extends { id: string; after_item_id?: string; at?: string } = BranchFeedItem> {
  viewing_history: boolean;
  composer_read_only: boolean;
  banner: BranchBannerState | null;
  visible_items: Item[];
  visible_item_ids: string[];
  visible_feed: TFeed[];
  visible_feed_ids: string[];
  switchers: Record<string, BranchSwitcherState>;
  tail_disclosure: TailDisclosureState | null;
  active_payload: BranchPayload | null;
}

function switcherFromGroup(group: BranchGroup): BranchSwitcherState {
  return {
    group_id: group.group_id,
    current_index: group.current_index,
    total: group.total,
    can_prev: group.current_index > 1,
    can_next: group.current_index < group.total,
  };
}

function lineId(id: string): string {
  return id.split("#")[0];
}

/** Captures the loaded prefix, including a folded or differently split anchor line. */
export function slicePrefix(items: readonly Item[], anchorItemId: string | undefined): Item[] | undefined {
  if (anchorItemId === undefined) return undefined;
  if (anchorItemId === "") return [];
  const idx = items.findIndex((it) => it.id === anchorItemId || it.fold?.through_id === anchorItemId);
  const end = idx >= 0 ? idx : items.findLastIndex((it) => lineId(it.id) === lineId(anchorItemId));
  return end >= 0 ? items.slice(0, end + 1) : undefined;
}

function prefixBeforeReplacement(items: readonly Item[], replacementId: string | undefined, first: Item | undefined): Item[] {
  const replacement = replacementId ? items.findIndex((it) => lineId(it.id) === lineId(replacementId)) : -1;
  if (replacement >= 0) return items.slice(0, replacement);
  if (!first) return [...items];
  const firstTime = Date.parse(first.ts ?? "");
  return items.filter((it) => {
    const at = Date.parse(it.ts ?? "");
    return Number.isFinite(at) && Number.isFinite(firstTime) ? at < firstTime : it.seq < first.seq;
  });
}

function historicalItem(item: Item & { streaming?: unknown }): Item {
  if (!("streaming" in item)) return item;
  const { streaming: _streaming, ...snapshot } = item;
  return snapshot;
}

/** Projects active items/feed + optional selected historical branch per spec/fixtures/rewind-edit/branch_view.json. */
export function projectBranchView<TFeed extends { id: string; after_item_id?: string; at?: string } = BranchFeedItem>(
  input: BranchViewInput<TFeed>,
): BranchViewProjection<TFeed> {
  const { active_items, active_feed, tail_branches, branch_payloads, selected_branch } = input;
  const payload = selected_branch ? branch_payloads[selected_branch.branch_id] ?? null : null;

  if (!selected_branch || !payload) {
    const switchers: Record<string, BranchSwitcherState> = {};
    for (const item of active_items) {
      if (item.branch_group && item.branch_group.total > 1) {
        switchers[item.id] = switcherFromGroup(item.branch_group);
      }
    }
    const tail_disclosure: TailDisclosureState | null = tail_branches.length
      ? { count: tail_branches.length, branch_ids: tail_branches.map((b) => b.branch_id) }
      : null;
    const visible_items = [...active_items];
    const visible_feed = [...active_feed];
    return {
      viewing_history: false,
      composer_read_only: false,
      banner: null,
      visible_items,
      visible_item_ids: visible_items.map((it) => it.id),
      visible_feed,
      visible_feed_ids: visible_feed.map((f) => f.id),
      switchers,
      tail_disclosure,
      active_payload: null,
    };
  }

  const matchedGroup = active_items.find((it) => it.branch_group?.group_id === selected_branch.group_id)?.branch_group
    ?? selected_branch.group;
  const anchorId = matchedGroup?.anchor_item_id ?? payload.anchor_item_id;
  const payloadItems = (payload.items ?? []).map(historicalItem);
  const replacementId = matchedGroup?.versions.find((v) => v.current)?.item_id ?? payload.superseded_by_item_id;
  const prefix = slicePrefix(active_items, anchorId)
    ?? selected_branch.prefix
    ?? prefixBeforeReplacement(active_items, replacementId, payloadItems[0]);
  const prefixIds = new Set(prefix.map((it) => it.id));

  // Keep only active feed entries anchored inside the preserved prefix.
  const prefixEndTs = prefix.length ? Date.parse(prefix[prefix.length - 1]?.ts ?? "") : NaN;
  const prefixFeed = active_feed.filter((entry) => {
    if (entry.after_item_id !== undefined) return prefixIds.has(entry.after_item_id);
    if (!prefix.length) return false;
    if (entry.at && Number.isFinite(prefixEndTs)) {
      const atMs = Date.parse(entry.at);
      return Number.isFinite(atMs) && atMs <= prefixEndTs;
    }
    return false;
  });

  const payloadFeed = (payload.feed ?? []) as unknown as TFeed[];
  const visible_items = [...prefix.map(historicalItem), ...payloadItems];
  const visible_feed = [...prefixFeed, ...payloadFeed];

  const switchers: Record<string, BranchSwitcherState> = {};
  for (const item of prefix) {
    if (item.branch_group && item.branch_group.total > 1) {
      switchers[item.id] = switcherFromGroup(item.branch_group);
    }
  }

  const matchedVersion = matchedGroup?.versions.find((v) => v.branch_id === selected_branch.branch_id);
  const activeVersionIndex = matchedVersion?.version_index ?? payload.version_index;
  const total = (matchedVersion ? matchedGroup?.total : undefined) ?? payload.total;
  const returnVersionIndex = (matchedVersion ? matchedGroup?.current_index : undefined) ?? payload.return_version_index;
  if (matchedGroup && matchedVersion && total && total > 1) {
    const rawTarget = payload.replaced_item_id;
    const targetItemId =
      (rawTarget && payloadItems.some((it) => it.id === rawTarget) ? rawTarget : undefined)
      || (rawTarget ? payloadItems.find((it) => lineId(it.id) === lineId(rawTarget))?.id : undefined)
      || payloadItems[0]?.id
      || rawTarget;
    if (targetItemId) {
      switchers[targetItemId] = {
        group_id: matchedGroup.group_id,
        current_index: activeVersionIndex,
        total,
        can_prev: activeVersionIndex > 1,
        can_next: activeVersionIndex < total,
      };
    }
  }

  return {
    viewing_history: true,
    composer_read_only: true,
    banner: total !== undefined && returnVersionIndex !== undefined ? {
      version_index: activeVersionIndex,
      total,
      return_version_index: returnVersionIndex,
    } : null,
    visible_items,
    visible_item_ids: visible_items.map((it) => it.id),
    visible_feed,
    visible_feed_ids: visible_feed.map((f) => f.id),
    switchers,
    tail_disclosure: null,
    active_payload: payload,
  };
}

/** Resolves clicking prev/next on a BranchGroup into either a BranchSelection or null (return to active current version). */
export function selectBranchVersion(group: BranchGroup, targetIndex: number): BranchSelection | null {
  if (targetIndex < 1 || targetIndex > group.total) return null;
  if (targetIndex === group.current_index) return null;
  const entry = group.versions.find((v) => v.version_index === targetIndex);
  if (!entry || entry.current || !entry.branch_id) return null;
  return { group_id: group.group_id, branch_id: entry.branch_id };
}

const KNOWN_FEED_KINDS = new Set<string>([
  "plan", "task", "answered", "receipt", "routed", "today", "message", "view",
  "review", "report", "notice", "brief", "inbox_suggestion", "urgent_call", "machine_handoff",
]);

/** Converts BranchPayload.feed entries into renderable FeedItem entries for ChatView's displayLines(). */
export function normalizeBranchFeed(
  feed: readonly BranchFeedItem[] | undefined,
  items: readonly Item[],
  conversationId: string,
): FeedItem[] {
  if (!feed?.length) return [];
  const itemTs = new Map<string, string>();
  for (const it of items) if (it.ts) itemTs.set(it.id, it.ts);
  const fallbackTs = items.at(-1)?.ts ?? new Date(0).toISOString();
  return feed.map((entry, idx) => {
    const anchorTs = entry.after_item_id ? itemTs.get(entry.after_item_id) : undefined;
    const baseAt = entry.at || anchorTs || fallbackTs;
    const parsed = Date.parse(baseAt);
    const at = Number.isFinite(parsed) && !entry.at ? new Date(parsed + idx + 1).toISOString() : baseAt;
    const kind: FeedKind = KNOWN_FEED_KINDS.has(entry.kind) ? (entry.kind as FeedKind) : "notice";
    const body = entry.body ?? (entry.title ? { title: entry.title, summary: entry.title } : undefined);
    return {
      id: entry.id,
      conversation: entry.conversation ?? conversationId,
      at,
      kind,
      ref: entry.ref,
      body,
    };
  });
}
