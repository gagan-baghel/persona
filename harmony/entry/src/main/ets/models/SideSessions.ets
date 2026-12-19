import { util } from '@kit.ArkTS';
import type { ClientModel } from './ClientModel';
import { ResourceRow, Wire } from './Wire';
import { assistantCardResource } from './AssistantCardLinks';
import { parseMarkdownEntityRoute, stripPersonaUriQuery } from '../core/Markdown';
import {
  buildSideSourceUrl,
  isAside,
  SideQuestionTabBook
} from '../core/SideChat';
import type {
  SideQuestionDraftState,
  SideQuestionQuote,
  SideQuestionTab
} from '../core/SideChat';
import type {
  SideFoldChildrenMeta,
  SideFoldResult,
  SideFoldSession,
  SideRollup,
  SideUnreadSummary
} from '../core/SideFold';
import {
  FOLDED_AS_SIDE,
  SESSIONS_SIDE_FOLD_FEATURE,
  foldSideSessions,
  orderSideSessions
} from '../core/SideFold';

function sideStateLabelKey(state: string): string {
  if (state === 'needs_you') return 'needs_you';
  if (state === 'working') return 'working';
  if (state === 'unread') return 'agent_group_unread';
  if (state === 'error') return 'agent_group_error';
  if (state === 'offline') return 'offline';
  return 'idle';
}

export class SideSessionRow {
  readonly row: ResourceRow;
  readonly key: string;
  readonly sessionId: string;
  readonly machineId: string;
  readonly title: string;
  readonly state: string;
  readonly stateLabelKey: string;
  readonly waitsInBackground: boolean;
  readonly readOnlyAside: boolean;
  readonly updatedAtMs: number;

  constructor(row: ResourceRow, readOnlyAside: boolean = false) {
    this.row = row;
    this.key = row.key();
    this.sessionId = row.session || row.id;
    this.machineId = row.machine;
    const data = row.data();
    this.title = row.title || Wire.text(data, 'title') || this.sessionId;
    this.state = row.state || Wire.text(data, 'state') || 'idle';
    this.stateLabelKey = sideStateLabelKey(this.state);
    this.waitsInBackground = Wire.bool(data, 'waits_in_background');
    this.readOnlyAside = readOnlyAside || isAside(true, Wire.text(data, 'origin'));
    const updated = Date.parse(Wire.text(data, 'updated_at'));
    this.updatedAtMs = Number.isFinite(updated) ? updated : 0;
  }
}

@ObservedV2
export class SideSessionsState {
  @Trace rows: SideSessionRow[] = [];
  @Trace rollup: SideRollup = { sides: 0, working: 0, needsYou: 0, unread: 0 };
  @Trace unreadSummary: SideUnreadSummary | undefined = undefined;

  get count(): number {
    return Math.max(this.rows.length, this.rollup.sides);
  }

  get needsYou(): boolean {
    return this.rollup.needsYou > 0;
  }

  get working(): number {
    return this.rollup.working;
  }

  get isEmpty(): boolean {
    return this.count === 0;
  }
}

export class AppliedSideFold {
  readonly listedRows: ResourceRow[];
  readonly foldResult: SideFoldResult;
  readonly sidesByParentKey: Map<string, SideSessionsState>;
  readonly unreadByParentKey: Map<string, SideUnreadSummary>;
  readonly homeRowByChildKey: Map<string, ResourceRow>;
  readonly chatRowByChildKey: Map<string, ResourceRow>;

  constructor(
    listedRows: ResourceRow[],
    foldResult: SideFoldResult,
    sidesByParentKey: Map<string, SideSessionsState>,
    unreadByParentKey: Map<string, SideUnreadSummary>,
    homeRowByChildKey: Map<string, ResourceRow>,
    chatRowByChildKey: Map<string, ResourceRow>
  ) {
    this.listedRows = listedRows;
    this.foldResult = foldResult;
    this.sidesByParentKey = sidesByParentKey;
    this.unreadByParentKey = unreadByParentKey;
    this.homeRowByChildKey = homeRowByChildKey;
    this.chatRowByChildKey = chatRowByChildKey;
  }
}

function parseTimestampMs(raw: string): number {
  if (!raw) return 0;
  const parsed = Date.parse(raw);
  return Number.isFinite(parsed) ? parsed : 0;
}

function parseChildrenMeta(data: Record<string, Object>): SideFoldChildrenMeta | undefined {
  if (!Wire.has(data, 'children')) return undefined;
  const obj = Wire.object(data, 'children');
  return {
    total: Wire.number(obj, 'total'),
    working: Wire.number(obj, 'working'),
    needsYou: Wire.number(obj, 'needs_you'),
    workers: Wire.number(obj, 'workers'),
    sides: Wire.number(obj, 'sides'),
    sidesWorking: Wire.number(obj, 'sides_working'),
    sidesNeedsYou: Wire.number(obj, 'sides_needs_you'),
    sidesUnread: Wire.number(obj, 'sides_unread')
  };
}

export function resourceRowToSideFoldSession(row: ResourceRow): SideFoldSession {
  const data = row.data();
  const state = row.state || Wire.text(data, 'state') || 'idle';
  const counted = Wire.text(data, 'counted_state') || state;
  const children = parseChildrenMeta(data);
  const pendingCount = Wire.number(data, 'pending_interactions') || (Array.isArray(data['pending_interactions']) ? (data['pending_interactions'] as Object[]).length : 0);
  const sid = row.session || Wire.text(data, 'session_id') || row.id;
  return {
    key: row.key(),
    group: row.group,
    manager: row.manager,
    machineId: row.machine,
    sessionId: sid,
    title: row.title || Wire.text(data, 'title') || sid,
    state,
    countedState: counted,
    status: Wire.text(data, 'status'),
    assistant: row.kind === 'conversation' || Wire.bool(data, 'assistant'),
    awaitsReply: Wire.bool(data, 'awaits_reply'),
    waitsInBackground: Wire.bool(data, 'waits_in_background'),
    pendingInteractions: pendingCount,
    updatedAtMs: parseTimestampMs(Wire.text(data, 'updated_at')),
    stateSinceMs: parseTimestampMs(Wire.text(data, 'state_since')),
    foldedUnder: Wire.text(data, 'folded_under'),
    foldedUnderMachineId: Wire.text(data, 'folded_under_machine_id'),
    foldedAs: Wire.text(data, 'folded_as'),
    foldedSide: Wire.text(data, 'folded_side'),
    parentAgentId: Wire.text(data, 'parent_agent_id'),
    origin: Wire.text(data, 'origin'),
    originRef: Wire.text(data, 'origin_ref'),
    children
  };
}

function parentIdentityKey(group: string, manager: string, machine: string, sessionId: string): string {
  return JSON.stringify([group, manager, machine, sessionId]);
}

function updateFoldedResourceRow(original: ResourceRow, folded: SideFoldSession): ResourceRow {
  const origState = original.state || Wire.text(original.data(), 'state') || 'idle';
  const origData = original.data();
  const origChildren = Wire.object(origData, 'children');
  const nextChildren = folded.children;
  const childrenChanged = !!nextChildren && (
    Wire.number(origChildren, 'sides') !== nextChildren.sides ||
    Wire.number(origChildren, 'sides_working') !== nextChildren.sidesWorking ||
    Wire.number(origChildren, 'sides_needs_you') !== nextChildren.sidesNeedsYou ||
    Wire.number(origChildren, 'sides_unread') !== nextChildren.sidesUnread
  );
  const origPending = Wire.number(origData, 'pending_interactions');
  if (origState === folded.state && !childrenChanged && origPending === folded.pendingInteractions) {
    if (origState === original.state) return original;
  }
  const copy = original.copy();
  const data = copy.data();
  data['state'] = folded.state;
  copy.state = folded.state;
  if (folded.children) {
    const childObj = Wire.has(data, 'children') ? Wire.object(data, 'children') : Wire.payload([], []);
    childObj['total'] = folded.children.total;
    childObj['working'] = folded.children.working;
    childObj['needs_you'] = folded.children.needsYou;
    childObj['workers'] = folded.children.workers;
    childObj['sides'] = folded.children.sides;
    childObj['sides_working'] = folded.children.sidesWorking;
    childObj['sides_needs_you'] = folded.children.sidesNeedsYou;
    childObj['sides_unread'] = folded.children.sidesUnread;
    data['children'] = childObj;
  }
  if (folded.updatedAtMs > 0 && folded.updatedAtMs > parseTimestampMs(Wire.text(data, 'updated_at'))) {
    data['updated_at'] = new Date(folded.updatedAtMs).toISOString();
  }
  copy.raw = JSON.stringify(data);
  return copy;
}

export function applySideFold(
  rows: readonly ResourceRow[],
  owners: readonly ClientModel[],
  fallbackFeatures: readonly string[] = []
): AppliedSideFold {
  const groupsWithFold = new Set<string>();
  for (const owner of owners) {
    if (owner.features.includes(SESSIONS_SIDE_FOLD_FEATURE)) groupsWithFold.add(owner.profile.id);
  }
  if (groupsWithFold.size === 0 && fallbackFeatures.includes(SESSIONS_SIDE_FOLD_FEATURE)) {
    for (const row of rows) groupsWithFold.add(row.group);
  }

  const rowByKey = new Map<string, ResourceRow>();
  const rowByChatIdentity = new Map<string, ResourceRow>();
  const foldInputs: SideFoldSession[] = [];
  for (const row of rows) {
    rowByKey.set(row.key(), row);
    rowByChatIdentity.set(parentIdentityKey(row.group, row.manager, row.machine, row.session || row.id), row);
    foldInputs.push(resourceRowToSideFoldSession(row));
  }

  const result = foldSideSessions(foldInputs, groupsWithFold);
  const listedRows: ResourceRow[] = [];
  const updatedParentByKey = new Map<string, ResourceRow>();

  for (const folded of result.listed) {
    const rawRow = rowByKey.get(folded.key);
    if (!rawRow) continue;
    const next = folded.children || folded.state !== (rawRow.state || Wire.text(rawRow.data(), 'state'))
      ? updateFoldedResourceRow(rawRow, folded)
      : rawRow;
    listedRows.push(next);
    updatedParentByKey.set(rawRow.key(), next);
  }

  const sidesByParentKey = new Map<string, SideSessionsState>();
  const unreadByParentKey = new Map<string, SideUnreadSummary>();

  result.rollupsByParent.forEach((rollup: SideRollup, parentKey: string) => {
    const state = new SideSessionsState();
    const foldedSides = result.sidesByParent.get(parentKey) || [];
    state.rows = foldedSides.flatMap((sideMeta: SideFoldSession): SideSessionRow[] => {
      const r = rowByKey.get(sideMeta.key);
      return r ? [new SideSessionRow(r, false)] : [];
    });
    state.rollup = rollup;
    state.unreadSummary = result.unreadByParent.get(parentKey);
    sidesByParentKey.set(parentKey, state);
    if (state.unreadSummary) unreadByParentKey.set(parentKey, state.unreadSummary);
  });

  const homeRowByChildKey = new Map<string, ResourceRow>();
  result.homeByRow.forEach((parentKey: string, childKey: string) => {
    const parentRow = updatedParentByKey.get(parentKey) || rowByKey.get(parentKey);
    if (parentRow) homeRowByChildKey.set(childKey, parentRow);
  });

  const chatRowByChildKey = new Map<string, ResourceRow>();
  result.chatByRow.forEach((chatIdentity: string, childKey: string) => {
    const sideRow = rowByChatIdentity.get(chatIdentity);
    if (sideRow) chatRowByChildKey.set(childKey, sideRow);
  });

  return new AppliedSideFold(
    listedRows,
    result,
    sidesByParentKey,
    unreadByParentKey,
    homeRowByChildKey,
    chatRowByChildKey
  );
}

export function collectSidesForTarget(
  parentRow: ResourceRow,
  sessions: readonly ResourceRow[],
  conversations: readonly ResourceRow[],
  foldState?: AppliedSideFold
): SideSessionsState {
  const key = parentRow.key();
  if (foldState && foldState.sidesByParentKey.has(key)) {
    return foldState.sidesByParentKey.get(key)!;
  }

  const parentId = parentRow.session || parentRow.id;
  if (!parentId) return new SideSessionsState();

  const isParentAssistant = parentRow.kind === 'conversation' || Wire.bool(parentRow.data(), 'assistant');
  const pool = isParentAssistant ? conversations.concat(sessions) : sessions;
  const collected: ResourceRow[] = [];
  const foldMeta: SideFoldSession[] = [];
  let working = 0;
  let needsYou = 0;
  let unread = 0;

  for (const row of pool) {
    const sid = row.session || row.id;
    if (!sid || sid === parentId) continue;
    const data = row.data();
    const foldedUnder = Wire.text(data, 'folded_under');
    const foldedUnderMachine = Wire.text(data, 'folded_under_machine_id') || row.machine;
    const origin = Wire.text(data, 'origin');
    const originRef = Wire.text(data, 'origin_ref');
    const foldedAs = Wire.text(data, 'folded_as');
    const foldedSide = Wire.text(data, 'folded_side');
    const parentAgent = Wire.text(data, 'parent_agent_id');
    const rowAssistant = row.kind === 'conversation' || Wire.bool(data, 'assistant');

    const matchesParent = isParentAssistant
      ? (isAside(rowAssistant, origin) && (foldedUnder === parentId || originRef === parentId) && (!row.group || !parentRow.group || row.group === parentRow.group))
      : (!rowAssistant &&
          ((foldedUnder === parentId && (!parentRow.machine || foldedUnderMachine === parentRow.machine)) || parentAgent === parentId) &&
          (foldedAs === FOLDED_AS_SIDE || !!foldedSide || parentAgent === parentId) &&
          (!row.group || !parentRow.group || row.group === parentRow.group));
    if (!matchesParent) continue;

    if (foldedAs === FOLDED_AS_SIDE || rowAssistant || parentAgent === parentId) {
      collected.push(row);
      foldMeta.push(resourceRowToSideFoldSession(row));
      if (row.state === 'unread') unread++;
    }
    const counted = Wire.text(data, 'counted_state') || row.state;
    if (counted === 'working') working++;
    if (counted === 'needs_you') needsYou++;
  }

  const orderedMeta = orderSideSessions(foldMeta);
  const byKey = new Map<string, ResourceRow>();
  collected.forEach((r: ResourceRow) => byKey.set(r.key(), r));

  const result = new SideSessionsState();
  result.rows = orderedMeta.flatMap((meta: SideFoldSession): SideSessionRow[] => {
    const r = byKey.get(meta.key);
    return r ? [new SideSessionRow(r, isAside(r.kind === 'conversation' || Wire.bool(r.data(), 'assistant'), Wire.text(r.data(), 'origin')))] : [];
  });
  const parentChildren = parseChildrenMeta(parentRow.data());
  result.rollup = {
    sides: result.rows.length > 0 ? result.rows.length : (parentChildren ? parentChildren.sides : 0),
    working,
    needsYou,
    unread
  };
  return result;
}

class SideParentIdentity {
  machine: string = '';
  session: string = '';
  constructor(machine: string, session: string) {
    this.machine = machine;
    this.session = session;
  }
}

@ObservedV2
export class SideQuestionTabsStore {
  @Trace revision: number = 0;
  private readonly book: SideQuestionTabBook = new SideQuestionTabBook();

  private ownerKey(model: ClientModel): string {
    return (model.profile.hubId || model.profile.id || '') + '|' + (model.profile.manager || '');
  }

  private parentIdentity(row: ResourceRow): SideParentIdentity {
    const data = row.data();
    const foldedUnder = Wire.text(data, 'folded_under') || Wire.text(data, 'origin_ref') || Wire.text(data, 'parent_agent_id');
    const session = foldedUnder || row.session || Wire.text(data, 'session_id') || row.id;
    const machine = Wire.text(data, 'folded_under_machine_id') || row.machine || '';
    return new SideParentIdentity(machine, session);
  }

  tabsFor(model: ClientModel, parentRow: ResourceRow): readonly SideQuestionTab[] {
    const _rev = this.revision;
    void _rev;
    const identity = this.parentIdentity(parentRow);
    return this.book.tabsFor(this.ownerKey(model), identity.machine, identity.session);
  }

  draftsFor(model: ClientModel, parentRow: ResourceRow): readonly SideQuestionTab[] {
    const _rev = this.revision;
    void _rev;
    const identity = this.parentIdentity(parentRow);
    return this.book.draftsFor(this.ownerKey(model), identity.machine, identity.session);
  }

  draftState(draftId: string): SideQuestionDraftState | undefined {
    const _rev = this.revision;
    void _rev;
    return this.book.draftState(draftId);
  }

  rememberLiveTab(model: ClientModel, parentRow: ResourceRow, sideRow: ResourceRow): string {
    const sid = sideRow.session || sideRow.id;
    if (!sid) return '';
    const identity = this.parentIdentity(parentRow);
    this.book.rememberTab(this.ownerKey(model), identity.machine, identity.session, sid, false, '');
    this.revision++;
    return sid;
  }

  openNewDraftTab(
    model: ClientModel,
    parentRow: ResourceRow,
    quote?: SideQuestionQuote,
    initialQuestion: string = ''
  ): string {
    const identity = this.parentIdentity(parentRow);
    const sourceSid = parentRow.session || parentRow.id;
    const draftId = 'draft:' + util.generateRandomUUID();
    this.book.openNewDraftTab(
      this.ownerKey(model),
      identity.machine,
      identity.session,
      sourceSid,
      draftId,
      quote,
      initialQuestion
    );
    this.revision++;
    return draftId;
  }

  updateDraftQuestion(draftId: string, question: string): void {
    this.book.updateDraftQuestion(draftId, question);
    this.revision++;
  }

  removeDraftQuote(draftId: string, index: number): void {
    this.book.removeDraftQuote(draftId, index);
    this.revision++;
  }

  closeTab(model: ClientModel, parentRow: ResourceRow, tabId: string): string | undefined {
    const identity = this.parentIdentity(parentRow);
    const next = this.book.closeTab(this.ownerKey(model), identity.machine, identity.session, tabId);
    this.revision++;
    return next;
  }

  replaceDraftWithSession(model: ClientModel, parentRow: ResourceRow, draftId: string, sessionId: string): void {
    const identity = this.parentIdentity(parentRow);
    this.book.replaceDraftTab(this.ownerKey(model), identity.machine, identity.session, draftId, sessionId);
    this.revision++;
  }

  reopenDraft(model: ClientModel, parentRow: ResourceRow, draftTab: SideQuestionTab): void {
    const identity = this.parentIdentity(parentRow);
    this.book.rememberTab(
      this.ownerKey(model),
      identity.machine,
      identity.session,
      draftTab.id,
      true,
      draftTab.sourceSessionId
    );
    this.revision++;
  }

  clearAll(): void {
    this.book.clearAll();
    this.revision++;
  }

  openSelectionTab(
    model: ClientModel,
    parentRow: ResourceRow,
    text: string,
    from: string,
    isAssistant: boolean,
    itemId: string,
    fallbackTitle: string
  ): string {
    const sid = parentRow.session || parentRow.id;
    const quote: SideQuestionQuote = {
      text: text.trim(),
      from,
      sourceUrl: buildSideSourceUrl(isAssistant, parentRow.machine, sid, itemId),
      sourceLabel: parentRow.title || fallbackTitle,
      messageId: itemId
    };
    return this.openNewDraftTab(model, parentRow, quote, '');
  }
}

export const sideQuestionTabsStore: SideQuestionTabsStore = new SideQuestionTabsStore();

export interface ChatEntityNavigation {
  readonly action: 'jump_message' | 'open_resource' | 'external';
  readonly itemId?: string;
  readonly row?: ResourceRow;
  readonly manager?: string;
  readonly address: string;
}

/**
 * Resolves chat reply entity links and quote source URLs (`/todos/...`, `/s/...`, `/persona/...`, `/docs/...`, `/kb/...`,
 * and `persona://...`) including `?manager=` and `?at=` jump anchors (`#25896`, `#25701`).
 */
export function resolveChatEntityNavigation(
  address: string,
  model: ClientModel,
  managerOverride: string = '',
  defaultTitleForKind?: (kind: string) => string
): ChatEntityNavigation {
  const clean = (address || '').trim();
  const route = parseMarkdownEntityRoute(clean);
  if (!route) {
    return { action: 'external', address: clean, manager: managerOverride || undefined };
  }
  const effectiveManager = route.manager || (managerOverride || '').trim() || model.selected.manager || model.profile.manager;
  const profileId = model.profile.id;
  const selected = model.selected;
  const selectedId = selected.session || selected.id;
  const selectedManager = selected.manager || model.profile.manager;
  const targetMachine = (route.machineId || selected.machine || model.mainMachineId || '').trim();
  const fillTitle = (row: ResourceRow): ResourceRow => {
    if (!row.title && defaultTitleForKind) row.title = defaultTitleForKind(row.kind);
    return row;
  };

  if (
    (route.kind === 'conversation' || route.kind === 'agent') &&
    route.itemId &&
    route.id === selectedId &&
    (!route.machineId || route.machineId === selected.machine) &&
    (!route.manager || route.manager === selectedManager)
  ) {
    return { action: 'jump_message', itemId: route.itemId, manager: effectiveManager, address: clean };
  }

  if (clean.startsWith('persona://')) {
    const baseUri = stripPersonaUriQuery(clean);
    const pool = (model.sessions || []).concat(model.conversations || []);
    const row = assistantCardResource(baseUri, profileId, effectiveManager, pool);
    if (row) {
      return { action: 'open_resource', row: fillTitle(row), itemId: route.itemId, manager: effectiveManager, address: clean };
    }
  }

  if (route.kind === 'conversation') {
    const known = (model.conversations || []).find((item: ResourceRow) =>
      (item.session || item.id) === route.id &&
      (!route.machineId || !item.machine || item.machine === route.machineId) &&
      (!effectiveManager || !item.manager || item.manager === effectiveManager)
    );
    const row = new ResourceRow(known?.id || route.id, known?.title || '', 'conversation');
    row.session = known?.session || route.id;
    row.machine = known?.machine || targetMachine;
    row.group = known?.group || profileId;
    row.manager = effectiveManager;
    if (known) {
      row.path = known.path;
      row.raw = known.raw;
      row.detail = known.detail;
      row.state = known.state;
    }
    return { action: 'open_resource', row: fillTitle(row), itemId: route.itemId, manager: effectiveManager, address: clean };
  }

  if (route.kind === 'agent') {
    const known = (model.sessions || []).find((item: ResourceRow) =>
      (item.session || item.id) === route.id &&
      (!targetMachine || !item.machine || item.machine === targetMachine) &&
      (!effectiveManager || !item.manager || item.manager === effectiveManager)
    );
    const row = new ResourceRow(known?.id || route.id, known?.title || '', 'session');
    row.machine = known?.machine || targetMachine;
    row.session = known?.session || route.id;
    row.group = known?.group || profileId;
    row.manager = effectiveManager;
    if (known) {
      row.path = known.path;
      row.raw = known.raw;
      row.detail = known.detail;
      row.state = known.state;
    }
    return { action: 'open_resource', row: fillTitle(row), itemId: route.itemId, manager: effectiveManager, address: clean };
  }

  if (route.kind === 'task') {
    const known = (model.todos || []).find((item: ResourceRow) =>
      item.id === route.id &&
      (!effectiveManager || !item.manager || item.manager === effectiveManager)
    );
    const row = new ResourceRow(route.id, known?.title || '', 'todo');
    row.group = known?.group || profileId;
    row.manager = effectiveManager;
    if (known) {
      row.raw = known.raw;
      row.detail = known.detail;
      row.state = known.state;
      row.path = known.path;
    }
    return { action: 'open_resource', row: fillTitle(row), manager: effectiveManager, address: clean };
  }

  const docRow = new ResourceRow(route.id, '', 'knowledge');
  docRow.path = route.docKind || 'docs';
  docRow.group = profileId;
  docRow.manager = effectiveManager;
  return { action: 'open_resource', row: fillTitle(docRow), manager: effectiveManager, address: clean };
}
