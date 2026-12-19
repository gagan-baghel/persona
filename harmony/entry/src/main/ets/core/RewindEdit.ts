import type { JsonObject, JsonValue, TranscriptItem } from './Domain';
import { DRIVER_FAMILY_CLAUDE, parseDriverDescriptor, resolveDriver } from './DriverDescriptor.ts';
import type { DriverDescriptorWire } from './DriverDescriptor.ts';

export type ViewerRole = 'full' | 'read_only' | 'answer_only';
export type EditActionLabel = 'edit' | 'edit_as_new' | 'none';
export type RewindConfirmNotice = 'agent_conversation' | 'assistant_baseline';
export type RewindBlockReason =
  | 'read_only'
  | 'archived'
  | 'guest'
  | 'non_user_item'
  | 'unsupported'
  | 'retired_segment'
  | 'before_compact'
  | 'offline'
  | 'switching'
  | 'needs_you'
  | 'working'
  | 'queued'
  | 'image_only'
  | 'images_unsupported';

export interface RewindCapabilities {
  readonly read?: boolean;
  readonly send?: boolean;
  readonly rewind?: boolean | null;
  readonly rewindCode?: boolean | null;
  readonly editInPlace?: boolean;
}

export interface RewindEligibilitySession {
  readonly sessionId: string;
  readonly assistant: boolean;
  readonly assistantKind?: string;
  readonly agent: string;
  readonly sourceKind?: string | null;
  readonly isSubagent: boolean;
  readonly guest: boolean;
  readonly archived: boolean;
  readonly readOnly: boolean;
  readonly state: string;
  readonly starting: boolean;
  readonly pendingInteractions: number;
  readonly hasQueuedMessages: boolean;
  readonly hasPendingInput: boolean;
  readonly switching: boolean;
  readonly localSending: boolean;
  readonly capabilities?: RewindCapabilities | null;
  readonly driver?: DriverDescriptorWire | Record<string, Object> | null;
}

export interface RewindEligibilityItem {
  readonly id: string;
  readonly role: string;
  readonly kind: string;
  readonly text: string;
  readonly hasImages: boolean;
  readonly imageOnly: boolean;
  readonly queued: boolean;
  readonly wake: boolean;
  readonly from: string;
  readonly injected: boolean;
  readonly sourceKind: string;
  readonly beforeCompact: boolean;
  readonly retiredSegment: boolean;
  readonly withdrawn?: boolean;
}

export interface RewindEligibility {
  readonly showEditAction: boolean;
  readonly actionLabel: EditActionLabel;
  readonly canEditInPlace: boolean;
  readonly canRewind: boolean;
  readonly canRewindCode: boolean;
  readonly blockReason: RewindBlockReason | null;
  readonly confirmNotice: RewindConfirmNotice | null;
}

export interface BranchVersionEntry {
  readonly branch_id?: string;
  readonly version_index: number;
  readonly current?: boolean;
  readonly item_id?: string;
  readonly kind?: string;
  readonly preview?: string;
  readonly item_count?: number;
  readonly created_at?: string;
  readonly source?: string;
}

export interface BranchGroupMeta {
  readonly group_id: string;
  readonly anchor_item_id: string;
  readonly current_index: number;
  readonly total: number;
  readonly versions: readonly BranchVersionEntry[];
}

export interface TailBranchSummary {
  readonly branch_id: string;
  readonly group_id: string;
  readonly anchor_item_id: string;
  readonly kind: string;
  readonly preview?: string;
  readonly item_count: number;
  readonly created_at?: string;
  readonly source?: string;
}

export interface BranchPayload {
  readonly branch_id: string;
  readonly group_id: string;
  readonly anchor_item_id: string;
  readonly replaced_item_id: string;
  readonly superseded_by_item_id?: string;
  readonly version_index: number;
  readonly total?: number;
  readonly return_version_index?: number;
  readonly kind?: string;
  readonly source?: string;
  readonly read_only: boolean;
  readonly partial: boolean;
  readonly item_count: number;
  readonly created_at?: string;
  readonly items: readonly TranscriptItem[];
  readonly feed: readonly JsonObject[];
}

export interface SelectedBranchRef {
  readonly group_id: string;
  readonly branch_id: string;
}

export interface BranchBannerState {
  readonly version_index: number;
  readonly total: number;
  readonly return_version_index: number;
}

export interface BranchSwitcherState {
  readonly group_id: string;
  readonly current_index: number;
  readonly total: number;
  readonly can_prev: boolean;
  readonly can_next: boolean;
}

export interface TailDisclosureState {
  readonly count: number;
  readonly branch_ids: readonly string[];
}

export interface BranchViewInput {
  readonly active_items: readonly TranscriptItem[];
  readonly active_feed: readonly JsonObject[];
  readonly tail_branches: readonly TailBranchSummary[];
  readonly branch_payloads: Record<string, BranchPayload>;
  readonly selected_branch: SelectedBranchRef | null;
}

export interface BranchViewProjection {
  readonly viewing_history: boolean;
  readonly composer_read_only: boolean;
  readonly banner: BranchBannerState | null;
  readonly visible_items: readonly TranscriptItem[];
  readonly visible_item_ids: readonly string[];
  readonly visible_feed: readonly JsonObject[];
  readonly visible_feed_ids: readonly string[];
  readonly switchers: Record<string, BranchSwitcherState>;
  readonly tail_disclosure: TailDisclosureState | null;
  readonly partial: boolean;
}

export interface BranchStepResult {
  readonly kind: 'none' | 'active' | 'branch';
  readonly selected?: SelectedBranchRef;
}

export interface RewindTurnCounts {
  readonly turnsAfter: number;
  readonly hiddenBackgroundTurns: number;
}

function makeEligibility(
  showEditAction: boolean,
  actionLabel: EditActionLabel,
  canEditInPlace: boolean,
  canRewind: boolean,
  canRewindCode: boolean,
  blockReason: RewindBlockReason | null,
  confirmNotice: RewindConfirmNotice | null,
): RewindEligibility {
  return {
    showEditAction,
    actionLabel,
    canEditInPlace,
    canRewind,
    canRewindCode,
    blockReason,
    confirmNotice,
  };
}

/** Terminal Claude sessions put the rewound prompt back in Claude's input box and need settle + clear_draft. */
export function isTerminalClaudeSession(session: RewindEligibilitySession): boolean {
  const sourceKind = session.sourceKind ?? '';
  if (session.assistant || sourceKind.length > 0) return false;
  if (!session.agent && !session.driver) return true;
  return resolveDriver({ agent: session.agent, sourceKind, driver: session.driver }).family === DRIVER_FAMILY_CLAUDE;
}

/**
 * Evaluates edit and rewind eligibility against the shared cross-platform contract
 * (`spec/fixtures/rewind-edit/eligibility.json`, #18238).
 */
export function evaluateRewindEligibility(
  viewerRole: ViewerRole,
  session: RewindEligibilitySession,
  item: RewindEligibilityItem,
): RewindEligibility {
  if (session.archived) {
    return makeEligibility(false, 'none', false, false, false, 'archived', null);
  }
  const caps = session.capabilities ?? null;
  if (viewerRole !== 'full' || session.readOnly || (caps !== null && caps.send === false)) {
    return makeEligibility(false, 'none', false, false, false, 'read_only', null);
  }
  const isUser =
    item.role === 'user' &&
    !item.withdrawn &&
    !item.queued &&
    !item.wake &&
    item.from === '' &&
    !item.injected &&
    item.sourceKind === '' &&
    (item.kind === 'text' || item.imageOnly);
  if (!isUser) {
    return makeEligibility(false, 'none', false, false, false, 'non_user_item', null);
  }
  if (session.guest) {
    if (item.imageOnly) {
      return makeEligibility(false, 'none', false, false, false, 'guest', null);
    }
    return makeEligibility(true, 'edit_as_new', false, false, false, 'guest', null);
  }

  let rewindSupported = false;
  if (session.isSubagent || session.sessionId.includes('@')) {
    rewindSupported = false;
  } else if (session.assistant) {
    rewindSupported = caps !== null && caps.rewind === true;
  } else if (caps !== null && caps.rewind !== undefined && caps.rewind !== null) {
    rewindSupported = caps.rewind === true;
  } else {
    const parsedDriver = session.driver ? parseDriverDescriptor(session.driver as Object) : undefined;
    if (parsedDriver?.behaviors?.rewind !== undefined) {
      rewindSupported = parsedDriver.behaviors.rewind === true;
    } else {
      rewindSupported = isTerminalClaudeSession(session);
    }
  }

  if (!rewindSupported) {
    if (item.imageOnly) {
      return makeEligibility(false, 'none', false, false, false, 'unsupported', null);
    }
    return makeEligibility(true, 'edit_as_new', false, false, false, 'unsupported', null);
  }

  if (item.retiredSegment) {
    return makeEligibility(
      !item.imageOnly,
      item.imageOnly ? 'none' : 'edit_as_new',
      false,
      false,
      false,
      'retired_segment',
      null,
    );
  }

  if (item.beforeCompact) {
    return makeEligibility(
      !item.imageOnly,
      item.imageOnly ? 'none' : 'edit_as_new',
      false,
      false,
      false,
      'before_compact',
      null,
    );
  }

  const blockTransient = (reason: RewindBlockReason): RewindEligibility =>
    makeEligibility(!item.imageOnly, item.imageOnly ? 'none' : 'edit', false, false, false, reason, null);

  // Idle Assistant conversations at rest are reported as state="offline" while headless processes are released (#22457, #22490).
  if (!session.assistant && (session.state === 'offline' || session.starting)) {
    return blockTransient('offline');
  }
  if (session.switching) {
    return blockTransient('switching');
  }
  if (session.state === 'needs_you' || session.pendingInteractions > 0) {
    return blockTransient('needs_you');
  }
  if (session.state === 'working' || session.localSending || (session.assistant && session.starting)) {
    return blockTransient('working');
  }
  if (session.hasQueuedMessages || session.hasPendingInput) {
    return blockTransient('queued');
  }

  let canCode = false;
  if (!session.assistant) {
    if (caps !== null && caps.rewindCode !== undefined && caps.rewindCode !== null) {
      canCode = caps.rewindCode === true;
    } else {
      canCode = caps === null || caps.rewind === undefined || caps.rewind === null || caps.rewind === false;
    }
  }

  const notice: RewindConfirmNotice = session.assistant ? 'assistant_baseline' : 'agent_conversation';

  const editInPlace = caps !== null && caps.editInPlace === true;
  if (item.imageOnly) {
    return makeEligibility(
      false,
      'none',
      false,
      editInPlace,
      editInPlace ? canCode : false,
      'image_only',
      editInPlace ? notice : null,
    );
  }

  if (item.hasImages && !editInPlace) {
    return makeEligibility(true, 'edit_as_new', false, true, canCode, 'images_unsupported', notice);
  }

  return makeEligibility(true, 'edit', true, true, canCode, null, notice);
}

/** Maps a canonical contract block reason to a HarmonyOS localization key. */
export function blockReasonToStringKey(reason: RewindBlockReason | null): string {
  switch (reason) {
    case 'read_only':
      return 'read_only';
    case 'archived':
      return 'rewind_block_archived';
    case 'guest':
      return 'rewind_block_guest';
    case 'non_user_item':
      return 'session_revision_target_invalid';
    case 'unsupported':
      return 'session_revision_unsupported';
    case 'retired_segment':
      return 'session_revision_retired_segment';
    case 'before_compact':
      return 'session_revision_before_compact';
    case 'offline':
      return 'session_revision_not_running';
    case 'switching':
      return 'session_revision_switching';
    case 'needs_you':
      return 'session_revision_needs_you';
    case 'working':
      return 'session_revision_working';
    case 'queued':
      return 'session_revision_queued';
    case 'image_only':
      return 'session_revision_no_text';
    case 'images_unsupported':
      return 'session_revision_images_unsupported';
    default:
      return '';
  }
}

function asObject(value: JsonValue | Object | undefined | null): JsonObject | null {
  if (value === undefined || value === null || typeof value !== 'object' || Array.isArray(value)) return null;
  return value as JsonObject;
}

function strField(obj: JsonObject, key: string): string {
  const value = obj[key];
  return typeof value === 'string' ? value : '';
}

function numField(obj: JsonObject, key: string, fallback: number = 0): number {
  const value = obj[key];
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback;
}

function boolField(obj: JsonObject, key: string, fallback: boolean = false): boolean {
  const value = obj[key];
  return typeof value === 'boolean' ? value : fallback;
}

/** Safely decodes a `BranchGroup` attached to a transcript `Item`. */
export function parseBranchGroup(raw: JsonValue | Object | undefined | null): BranchGroupMeta | undefined {
  const obj = asObject(raw);
  if (obj === null) return undefined;
  const groupId = strField(obj, 'group_id');
  const total = numField(obj, 'total');
  const currentIndex = numField(obj, 'current_index');
  const rawVersions = obj['versions'];
  if (!groupId || total <= 1 || !Array.isArray(rawVersions) || rawVersions.length === 0) return undefined;
  const versions: BranchVersionEntry[] = [];
  for (const entry of rawVersions) {
    const v = asObject(entry as JsonValue);
    if (v === null) continue;
    const versionIndex = numField(v, 'version_index');
    if (versionIndex <= 0) continue;
    versions.push({
      branch_id: strField(v, 'branch_id') || undefined,
      version_index: versionIndex,
      current: boolField(v, 'current') || undefined,
      item_id: strField(v, 'item_id') || undefined,
      kind: strField(v, 'kind') || undefined,
      preview: strField(v, 'preview') || undefined,
      item_count: numField(v, 'item_count') || undefined,
      created_at: strField(v, 'created_at') || undefined,
      source: strField(v, 'source') || undefined,
    });
  }
  if (versions.length === 0) return undefined;
  return {
    group_id: groupId,
    anchor_item_id: strField(obj, 'anchor_item_id'),
    current_index: currentIndex > 0 ? currentIndex : total,
    total,
    versions,
  };
}

/** Safely decodes top-level `tail_branches` from a `session.items` response. */
export function parseTailBranches(raw: JsonValue | Object | undefined | null): TailBranchSummary[] {
  if (!Array.isArray(raw)) return [];
  const out: TailBranchSummary[] = [];
  for (const entry of raw) {
    const obj = asObject(entry as JsonValue);
    if (obj === null) continue;
    const branchId = strField(obj, 'branch_id');
    const groupId = strField(obj, 'group_id');
    if (!branchId || !groupId) continue;
    out.push({
      branch_id: branchId,
      group_id: groupId,
      anchor_item_id: strField(obj, 'anchor_item_id'),
      kind: strField(obj, 'kind') || 'rewind',
      preview: strField(obj, 'preview') || undefined,
      item_count: numField(obj, 'item_count'),
      created_at: strField(obj, 'created_at') || undefined,
      source: strField(obj, 'source') || undefined,
    });
  }
  return out;
}

/** Safely decodes a lazy-fetched historical branch payload from `/branches/{branch_id}`. */
export function parseBranchPayload(raw: JsonValue | Object | undefined | null): BranchPayload | undefined {
  const obj = asObject(raw);
  if (obj === null) return undefined;
  const branchId = strField(obj, 'branch_id');
  const groupId = strField(obj, 'group_id');
  if (!branchId || !groupId) return undefined;
  const rawItems = obj['items'];
  const items: TranscriptItem[] = [];
  if (Array.isArray(rawItems)) {
    for (const candidate of rawItems) {
      const itemObj = asObject(candidate as JsonValue);
      if (itemObj === null) continue;
      const id = strField(itemObj, 'id');
      const kind = strField(itemObj, 'kind');
      if (!id || !kind) continue;
      items.push(itemObj as TranscriptItem);
    }
  }
  const rawFeed = obj['feed'];
  const feed: JsonObject[] = [];
  if (Array.isArray(rawFeed)) {
    for (const candidate of rawFeed) {
      const cardObj = asObject(candidate as JsonValue);
      if (cardObj !== null && strField(cardObj, 'id')) feed.push(cardObj);
    }
  }
  const versionIndex = numField(obj, 'version_index', 1);
  const rawTotal = numField(obj, 'total', 0);
  const rawReturnIndex = numField(obj, 'return_version_index', 0);
  return {
    branch_id: branchId,
    group_id: groupId,
    anchor_item_id: strField(obj, 'anchor_item_id'),
    replaced_item_id: strField(obj, 'replaced_item_id'),
    superseded_by_item_id: strField(obj, 'superseded_by_item_id') || undefined,
    version_index: versionIndex > 0 ? versionIndex : 1,
    total: rawTotal > 0 ? rawTotal : undefined,
    return_version_index: rawReturnIndex > 0 ? rawReturnIndex : undefined,
    kind: strField(obj, 'kind') || undefined,
    source: strField(obj, 'source') || undefined,
    read_only: boolField(obj, 'read_only', true),
    partial: boolField(obj, 'partial', false),
    item_count: numField(obj, 'item_count', items.length),
    created_at: strField(obj, 'created_at') || undefined,
    items,
    feed,
  };
}

function itemBranchGroup(item: TranscriptItem): BranchGroupMeta | undefined {
  return parseBranchGroup(item['branch_group']);
}

function cardId(card: JsonObject): string {
  return strField(card, 'id');
}

function cardTimestamp(card: JsonObject): number {
  const raw = strField(card, 'at');
  const parsed = raw ? Date.parse(raw) : 0;
  return Number.isFinite(parsed) ? parsed : 0;
}

function itemTimestamp(item: TranscriptItem): number {
  const raw = strField(item, 'ts');
  const parsed = raw ? Date.parse(raw) : 0;
  return Number.isFinite(parsed) ? parsed : 0;
}

/**
 * Projects active and read-only historical branch views against the shared cross-platform contract
 * (`spec/fixtures/rewind-edit/branch_view.json`, #18238).
 */
export function projectBranchView(input: BranchViewInput): BranchViewProjection {
  const activeItems = input.active_items;
  const activeFeed = input.active_feed;
  const tailBranches = input.tail_branches;
  const selected = input.selected_branch;

  const activeSwitchers = (items: readonly TranscriptItem[]): Record<string, BranchSwitcherState> => {
    const out: Record<string, BranchSwitcherState> = {};
    for (const item of items) {
      const group = itemBranchGroup(item);
      if (group === undefined || group.total <= 1) continue;
      out[item.id] = {
        group_id: group.group_id,
        current_index: group.current_index,
        total: group.total,
        can_prev: group.current_index > 1,
        can_next: group.current_index < group.total,
      };
    }
    return out;
  };

  const payload = selected !== null ? input.branch_payloads[selected.branch_id] : undefined;
  if (selected === null || payload === undefined) {
    const tailDisclosure: TailDisclosureState | null =
      tailBranches.length > 0
        ? {
            count: tailBranches.length,
            branch_ids: tailBranches.map((branch: TailBranchSummary) => branch.branch_id),
          }
        : null;
    return {
      viewing_history: false,
      composer_read_only: false,
      banner: null,
      visible_items: activeItems.slice(),
      visible_item_ids: activeItems.map((item: TranscriptItem) => item.id),
      visible_feed: activeFeed.slice(),
      visible_feed_ids: activeFeed.map(cardId).filter((id: string) => id.length > 0),
      switchers: activeSwitchers(activeItems),
      tail_disclosure: tailDisclosure,
      partial: false,
    };
  }

  let matchedGroup: BranchGroupMeta | undefined = undefined;
  let matchedGroupItemIndex = -1;
  for (let index = 0; index < activeItems.length; index++) {
    const group = itemBranchGroup(activeItems[index]);
    if (group !== undefined && group.group_id === selected.group_id) {
      matchedGroup = group;
      matchedGroupItemIndex = index;
      break;
    }
  }
  const matchedTail = tailBranches.find(
    (branch: TailBranchSummary) => branch.branch_id === selected.branch_id || branch.group_id === selected.group_id,
  );

  const anchorId = matchedGroup?.anchor_item_id ?? payload.anchor_item_id ?? matchedTail?.anchor_item_id ?? '';
  let prefix: TranscriptItem[] = [];
  if (anchorId.length > 0) {
    const anchorIndex = activeItems.findIndex((item: TranscriptItem) => item.id === anchorId);
    if (anchorIndex >= 0) {
      prefix = activeItems.slice(0, anchorIndex + 1);
    } else if (matchedGroupItemIndex >= 0) {
      prefix = activeItems.slice(0, matchedGroupItemIndex);
    }
  } else if (matchedGroupItemIndex > 0) {
    prefix = activeItems.slice(0, matchedGroupItemIndex);
  }

  const visibleItems: TranscriptItem[] = prefix.concat(payload.items);
  const prefixIds = new Set<string>(prefix.map((item: TranscriptItem) => item.id));
  const replacedStartAt =
    matchedGroupItemIndex >= 0 && matchedGroupItemIndex < activeItems.length
      ? itemTimestamp(activeItems[matchedGroupItemIndex])
      : 0;
  const lastPrefixAt = prefix.length > 0 ? itemTimestamp(prefix[prefix.length - 1]) : 0;

  const visibleFeed: JsonObject[] = [];
  const seenFeedIds = new Set<string>();
  for (const card of activeFeed) {
    const id = cardId(card);
    if (!id || seenFeedIds.has(id)) continue;
    const afterItemId = strField(card, 'after_item_id');
    let inPrefix = false;
    if (afterItemId.length > 0) {
      inPrefix = prefixIds.has(afterItemId);
    } else if (prefix.length > 0) {
      const at = cardTimestamp(card);
      if (replacedStartAt > 0 && at > 0) inPrefix = at < replacedStartAt;
      else if (lastPrefixAt > 0 && at > 0) inPrefix = at <= lastPrefixAt;
    }
    if (inPrefix) {
      seenFeedIds.add(id);
      visibleFeed.push(card);
    }
  }
  for (const card of payload.feed) {
    const id = cardId(card);
    if (!id || seenFeedIds.has(id)) continue;
    seenFeedIds.add(id);
    visibleFeed.push(card);
  }

  const switchers: Record<string, BranchSwitcherState> = activeSwitchers(prefix);
  let banner: BranchBannerState | null = null;
  if (matchedGroup !== undefined) {
    const matchedVersion = matchedGroup.versions.find((entry: BranchVersionEntry) => entry.branch_id === selected.branch_id);
    const currentVersion = matchedGroup.versions.find((entry: BranchVersionEntry) => entry.current === true);
    const versionIndex = matchedVersion?.version_index ?? payload.version_index;
    const total = matchedGroup.total;
    const returnIndex = currentVersion?.version_index ?? matchedGroup.current_index;
    banner = {
      version_index: versionIndex,
      total,
      return_version_index: returnIndex,
    };
    const rootId = payload.replaced_item_id || (payload.items.length > 0 ? payload.items[0].id : '');
    if (rootId && payload.items.some((item: TranscriptItem) => item.id === rootId)) {
      switchers[rootId] = {
        group_id: matchedGroup.group_id,
        current_index: versionIndex,
        total,
        can_prev: versionIndex > 1,
        can_next: versionIndex < total,
      };
    }
  } else if (typeof payload.total === 'number' && payload.total > 0) {
    const versionIndex = payload.version_index > 0 ? payload.version_index : 1;
    const total = payload.total;
    const returnIndex = typeof payload.return_version_index === 'number' && payload.return_version_index > 0
      ? payload.return_version_index
      : total;
    banner = {
      version_index: versionIndex,
      total,
      return_version_index: returnIndex,
    };
  }

  return {
    viewing_history: true,
    composer_read_only: true,
    banner,
    visible_items: visibleItems,
    visible_item_ids: visibleItems.map((item: TranscriptItem) => item.id),
    visible_feed: visibleFeed,
    visible_feed_ids: visibleFeed.map(cardId).filter((id: string) => id.length > 0),
    switchers,
    tail_disclosure: null,
    partial: payload.partial,
  };
}

/** Resolves stepping backward (`-1`) or forward (`+1`) on a version switcher pill. */
export function resolveBranchStep(
  activeItems: readonly TranscriptItem[],
  selectedBranch: SelectedBranchRef | null,
  groupId: string,
  delta: -1 | 1,
): BranchStepResult {
  let group: BranchGroupMeta | undefined = undefined;
  for (const item of activeItems) {
    const candidate = itemBranchGroup(item);
    if (candidate !== undefined && candidate.group_id === groupId) {
      group = candidate;
      break;
    }
  }
  if (group === undefined) return { kind: 'none' };

  let currentIndex = group.current_index;
  if (selectedBranch !== null && selectedBranch.group_id === groupId) {
    const selectedVersion = group.versions.find((entry: BranchVersionEntry) => entry.branch_id === selectedBranch.branch_id);
    if (selectedVersion !== undefined) currentIndex = selectedVersion.version_index;
  }
  const targetIndex = currentIndex + delta;
  if (targetIndex < 1 || targetIndex > group.total) return { kind: 'none' };

  const target = group.versions.find((entry: BranchVersionEntry) => entry.version_index === targetIndex);
  if (target === undefined) return { kind: 'none' };
  if (target.current === true) return { kind: 'active' };
  if (target.branch_id) {
    return {
      kind: 'branch',
      selected: { group_id: groupId, branch_id: target.branch_id },
    };
  }
  return { kind: 'none' };
}

/** Extracts the source kind string from a transcript item's `source` object or flat `source_kind` field. */
export function transcriptItemSourceKind(item: TranscriptItem): string {
  const flat = item['source_kind'];
  if (typeof flat === 'string' && flat.length > 0) return flat;
  const source = asObject(item['source']);
  if (source !== null) {
    const kind = strField(source, 'kind');
    if (kind.length > 0) return kind;
  }
  return '';
}

/** Returns whether a transcript item represents an automated/injected non-user turn. */
export function isNonUserTranscriptItem(item: TranscriptItem): boolean {
  if (item.role !== 'user') return true;
  if (item['queued'] === true || item.wake === true) return true;
  const from = item['from'];
  if (typeof from === 'string' && from.length > 0) return true;
  const injected = item['injected'];
  if (injected === true || (injected !== undefined && injected !== null && typeof injected === 'object')) return true;
  if (transcriptItemSourceKind(item).length > 0) return true;
  return false;
}

/** Counts subsequent turns and folded/background non-user turns after a target user message. */
export function countLaterTurns(items: readonly TranscriptItem[], targetItemId: string, entryOf: (id: string) => string | undefined): RewindTurnCounts {
  const targetEntry = entryOf(targetItemId);
  let targetIndex = -1;
  for (let index = 0; index < items.length; index++) {
    if (items[index].id === targetItemId) {
      targetIndex = index;
      break;
    }
  }
  if (targetIndex < 0) return { turnsAfter: 0, hiddenBackgroundTurns: 0 };

  let cursor = targetIndex + 1;
  while (cursor < items.length && targetEntry !== undefined && entryOf(items[cursor].id) === targetEntry) {
    cursor++;
  }

  let turnsAfter = 0;
  let hiddenBackgroundTurns = 0;
  const seenUserEntries = new Set<string>();
  for (let index = cursor; index < items.length; index++) {
    const item = items[index];
    if (item.role !== 'user') continue;
    if (item.kind !== 'text' && item.kind !== 'image') continue;
    const toolUse = item.tool_use_id ?? item.toolUseId;
    if (item.kind === 'image' && typeof toolUse === 'string' && toolUse.length > 0) continue;
    if (isNonUserTranscriptItem(item)) {
      if (item.wake === true || transcriptItemSourceKind(item).length > 0 || item['injected'] !== undefined || (typeof item['from'] === 'string' && item['from'].length > 0)) {
        hiddenBackgroundTurns++;
      }
      continue;
    }
    const entry = entryOf(item.id) || item.id;
    if (!seenUserEntries.has(entry)) {
      seenUserEntries.add(entry);
      turnsAfter++;
    }
  }
  return { turnsAfter, hiddenBackgroundTurns };
}

/** Splits any leading structured context prefix from raw prompt text so in-place edits keep hidden context intact. */
export function splitEditablePrefix(rawText: string, displayedText: string): { readonly prefix: string; readonly editable: string } {
  if (displayedText.length > 0 && rawText.endsWith(displayedText)) {
    return {
      prefix: rawText.slice(0, rawText.length - displayedText.length),
      editable: displayedText,
    };
  }
  return { prefix: '', editable: rawText };
}
