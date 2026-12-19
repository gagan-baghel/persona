// Pure logic for Side Sessions Fold (`SideFold`), Side Unread summary, and foldable split posture.
// Ported from apple/Shared/SideFold.swift and web/src/lib/side-fold.ts; strict ArkTS compatible.
import type { FoldPostureKind } from './FoldPosture';

export const SESSIONS_SIDE_FOLD_FEATURE: string = 'sessions_side_fold';
export const FOLDED_AS_SIDE: string = 'side';
export const FOLDED_AS_WORKER: string = 'worker';

export interface SideFoldChildrenMeta {
  total: number;
  working: number;
  needsYou: number;
  workers: number;
  sides: number;
  sidesWorking: number;
  sidesNeedsYou: number;
  sidesUnread: number;
}

export interface SideFoldSession {
  key: string;
  group: string;
  manager: string;
  machineId: string;
  sessionId: string;
  title: string;
  state: string;
  countedState: string;
  status: string;
  assistant: boolean;
  awaitsReply: boolean;
  waitsInBackground: boolean;
  pendingInteractions: number;
  updatedAtMs: number;
  stateSinceMs: number;
  foldedUnder: string;
  foldedUnderMachineId: string;
  foldedAs: string;
  foldedSide: string;
  parentAgentId: string;
  origin: string;
  originRef: string;
  children?: SideFoldChildrenMeta;
}

export interface SideRollup {
  sides: number;
  working: number;
  needsYou: number;
  unread: number;
}

export interface SideUnreadSummary {
  parentKey: string;
  latestKey: string;
  latestSessionId: string;
  latestMachineId: string;
  latestTitle: string;
  count: number;
  extraCount: number;
  otherTitles: string[];
  replacesPreview: boolean;
}

export interface SideFoldInteraction {
  group: string;
  machineId: string;
  sessionId: string;
  foldedUnder: string;
  foldedUnderMachineId: string;
  foldedAs: string;
  foldedSide: string;
}

export interface SideFoldResult {
  listed: SideFoldSession[];
  sidesByParent: Map<string, SideFoldSession[]>;
  homeByRow: Map<string, string>;
  chatByRow: Map<string, string>;
  rollupsByParent: Map<string, SideRollup>;
  unreadByParent: Map<string, SideUnreadSummary>;
}

export function isSideRow(s: SideFoldSession): boolean {
  if (s.assistant) return false;
  if (!s.foldedUnder || s.foldedUnder === s.sessionId) return false;
  return s.foldedAs === FOLDED_AS_SIDE || !!s.foldedSide;
}

export function isSideCard(ix: SideFoldInteraction): boolean {
  if (!ix.foldedUnder || ix.foldedUnder === ix.sessionId) return false;
  return ix.foldedAs === FOLDED_AS_SIDE || !!ix.foldedSide;
}

export function sideChatTargetSessionId(sessionId: string, foldedAs: string, foldedSide: string): string {
  return foldedAs === FOLDED_AS_SIDE ? sessionId : (foldedSide || sessionId);
}

export function isLiveSideState(state: string, status: string): boolean {
  if (status === 'offline') return false;
  return state === 'idle' || state === 'working' || state === 'needs_you' || state === 'unread';
}

export function rollupFromChildren(c?: SideFoldChildrenMeta): SideRollup {
  if (!c) return { sides: 0, working: 0, needsYou: 0, unread: 0 };
  return {
    sides: c.sides,
    working: c.sidesWorking,
    needsYou: c.sidesNeedsYou,
    unread: c.sidesUnread
  };
}

export function foldedSideState(
  ownState: string,
  awaitsReply: boolean,
  r: SideRollup
): string {
  if (ownState === 'needs_you' || r.needsYou > 0) return 'needs_you';
  if (r.working > 0 && ownState !== 'unread' && !(ownState === 'idle' && awaitsReply)) return 'working';
  if (ownState === 'unread' || (ownState !== 'working' && r.unread > 0)) return 'unread';
  return ownState;
}

export function unreadSides(rows: readonly SideFoldSession[]): SideFoldSession[] {
  return rows
    .filter((s: SideFoldSession) => s.foldedAs === FOLDED_AS_SIDE && s.state === 'unread')
    .slice()
    .sort((a: SideFoldSession, b: SideFoldSession) => {
      if (a.updatedAtMs !== b.updatedAtMs) return b.updatedAtMs - a.updatedAtMs;
      return a.sessionId < b.sessionId ? -1 : a.sessionId > b.sessionId ? 1 : 0;
    });
}

export function buildSideUnreadSummary(
  parentKey: string,
  parentFoldedState: string,
  ownRawState: string,
  sides: readonly SideFoldSession[] | undefined,
  hubChildren?: SideFoldChildrenMeta
): SideUnreadSummary | undefined {
  if (parentFoldedState !== 'unread') return undefined;
  const ownUnread = ownRawState === 'unread';
  if (sides && sides.length > 0) {
    const unread = unreadSides(sides);
    if (!unread.length) return undefined;
    const first = unread[0];
    return {
      parentKey,
      latestKey: first.key,
      latestSessionId: first.sessionId,
      latestMachineId: first.machineId,
      latestTitle: first.title,
      count: unread.length,
      extraCount: first.key ? Math.max(0, unread.length - 1) : 0,
      otherTitles: unread.slice(1).map((item: SideFoldSession) => item.title),
      replacesPreview: !ownUnread
    };
  }
  const hubCount = hubChildren ? hubChildren.sidesUnread : 0;
  if (hubCount <= 0) return undefined;
  return {
    parentKey,
    latestKey: '',
    latestSessionId: '',
    latestMachineId: '',
    latestTitle: '',
    count: hubCount,
    extraCount: 0,
    otherTitles: [],
    replacesPreview: !ownUnread
  };
}

export function orderSideSessions(sides: readonly SideFoldSession[]): SideFoldSession[] {
  const rank = (s: SideFoldSession): number => {
    if (s.countedState === 'needs_you') return 0;
    if (s.countedState === 'working') return 1;
    return isLiveSideState(s.state, s.status) ? 2 : 3;
  };
  const indexed: number[] = sides.map((_s: SideFoldSession, index: number) => index);
  indexed.sort((i: number, j: number) => {
    const a = sides[i];
    const b = sides[j];
    const rx = rank(a);
    const ry = rank(b);
    if (rx !== ry) return rx - ry;
    if (a.updatedAtMs !== b.updatedAtMs) return b.updatedAtMs - a.updatedAtMs;
    return i - j;
  });
  return indexed.map((i: number) => sides[i]);
}

function parentLookupKey(group: string, manager: string, machineId: string, sessionId: string): string {
  return JSON.stringify([group, manager, machineId, sessionId]);
}

export function foldSideSessions(
  sessions: readonly SideFoldSession[],
  groupsWithFold: ReadonlySet<string>
): SideFoldResult {
  const sidesByParent = new Map<string, SideFoldSession[]>();
  const homeByRow = new Map<string, string>();
  const chatByRow = new Map<string, string>();
  const rollupsByParent = new Map<string, SideRollup>();
  const unreadByParent = new Map<string, SideUnreadSummary>();

  if (groupsWithFold.size === 0 || sessions.length === 0) {
    return {
      listed: sessions.slice(),
      sidesByParent,
      homeByRow,
      chatByRow,
      rollupsByParent,
      unreadByParent
    };
  }

  const candidateIndices: number[] = [];
  let hasRollup = false;
  for (let i = 0; i < sessions.length; i++) {
    const s = sessions[i];
    if (!groupsWithFold.has(s.group)) continue;
    if (isSideRow(s)) candidateIndices.push(i);
    else if (s.children && s.children.sides > 0) hasRollup = true;
  }

  if (candidateIndices.length === 0 && !hasRollup) {
    return {
      listed: sessions.slice(),
      sidesByParent,
      homeByRow,
      chatByRow,
      rollupsByParent,
      unreadByParent
    };
  }

  const indexByIdentity = new Map<string, number>();
  for (let i = 0; i < sessions.length; i++) {
    const s = sessions[i];
    const id = parentLookupKey(s.group, s.manager, s.machineId, s.sessionId);
    if (!indexByIdentity.has(id)) indexByIdentity.set(id, i);
  }

  const parentOfIndex: number[] = new Array<number>(sessions.length).fill(-1);
  const membersByParentIndex = new Map<number, number[]>();

  for (const idx of candidateIndices) {
    const s = sessions[idx];
    const targetMachine = s.foldedUnderMachineId || s.machineId;
    let pIdx = indexByIdentity.get(parentLookupKey(s.group, s.manager, targetMachine, s.foldedUnder));
    if (pIdx === undefined && targetMachine === s.machineId) {
      // Fall back across empty manager if single-manager host snapshot
      for (let k = 0; k < sessions.length; k++) {
        const candidate = sessions[k];
        if (candidate.group === s.group && candidate.machineId === targetMachine && candidate.sessionId === s.foldedUnder) {
          pIdx = k;
          break;
        }
      }
    }
    if (pIdx === undefined || pIdx === idx) continue;
    const parentRow = sessions[pIdx];
    if (parentRow.assistant || isSideRow(parentRow)) continue;
    parentOfIndex[idx] = pIdx;
    const list = membersByParentIndex.get(pIdx) || [];
    list.push(idx);
    membersByParentIndex.set(pIdx, list);
  }

  membersByParentIndex.forEach((memberIndices: number[], pIdx: number) => {
    const parentRow = sessions[pIdx];
    const collectedSides: SideFoldSession[] = [];
    let working = 0;
    let needsYou = 0;
    let unread = 0;

    for (const mIdx of memberIndices) {
      const member = sessions[mIdx];
      homeByRow.set(member.key, parentRow.key);
      const chatSid = sideChatTargetSessionId(member.sessionId, member.foldedAs, member.foldedSide);
      chatByRow.set(member.key, parentLookupKey(member.group, member.manager, member.machineId, chatSid));
      if (member.countedState === 'needs_you') needsYou++;
      if (member.countedState === 'working') working++;
      if (member.foldedAs === FOLDED_AS_SIDE) {
        collectedSides.push(member);
        if (member.state === 'unread') unread++;
      }
    }

    const totalSides = collectedSides.length > 0 ? collectedSides.length : (parentRow.children ? parentRow.children.sides : 0);
    sidesByParent.set(parentRow.key, orderSideSessions(collectedSides));
    rollupsByParent.set(parentRow.key, { sides: totalSides, working, needsYou, unread });
  });

  const listed: SideFoldSession[] = [];
  for (let i = 0; i < sessions.length; i++) {
    if (parentOfIndex[i] >= 0) continue;
    const raw = sessions[i];
    const members = membersByParentIndex.get(i);
    if (members && rollupsByParent.has(raw.key)) {
      const rollup = rollupsByParent.get(raw.key)!;
      const memberRows = members.map((idx: number) => sessions[idx]);
      const nextState = foldedSideState(raw.state, raw.awaitsReply, rollup);
      let nextStateSince = raw.stateSinceMs;
      if (nextState === 'needs_you' && raw.state !== 'needs_you') {
        let minSince = 0;
        for (const m of memberRows) {
          if (m.countedState !== 'needs_you') continue;
          const stamp = m.stateSinceMs > 0 ? m.stateSinceMs : m.updatedAtMs;
          if (stamp > 0 && (minSince === 0 || stamp < minSince)) minSince = stamp;
        }
        if (minSince > 0) nextStateSince = minSince;
      }
      let extraInteractions = 0;
      let newestUpdated = raw.updatedAtMs;
      for (const m of memberRows) {
        extraInteractions += m.pendingInteractions;
        if (m.updatedAtMs > newestUpdated) newestUpdated = m.updatedAtMs;
      }
      const nextChildren: SideFoldChildrenMeta = {
        total: raw.children ? raw.children.total : 0,
        working: raw.children ? raw.children.working : 0,
        needsYou: raw.children ? raw.children.needsYou : 0,
        workers: raw.children ? raw.children.workers : 0,
        sides: rollup.sides,
        sidesWorking: rollup.working,
        sidesNeedsYou: rollup.needsYou,
        sidesUnread: rollup.unread
      };
      const updatedRow: SideFoldSession = {
        key: raw.key,
        group: raw.group,
        manager: raw.manager,
        machineId: raw.machineId,
        sessionId: raw.sessionId,
        title: raw.title,
        state: nextState,
        countedState: raw.countedState,
        status: raw.status,
        assistant: raw.assistant,
        awaitsReply: raw.awaitsReply,
        waitsInBackground: raw.waitsInBackground,
        pendingInteractions: raw.pendingInteractions + extraInteractions,
        updatedAtMs: newestUpdated,
        stateSinceMs: nextStateSince,
        foldedUnder: raw.foldedUnder,
        foldedUnderMachineId: raw.foldedUnderMachineId,
        foldedAs: raw.foldedAs,
        foldedSide: raw.foldedSide,
        parentAgentId: raw.parentAgentId,
        origin: raw.origin,
        originRef: raw.originRef,
        children: nextChildren
      };
      const summary = buildSideUnreadSummary(raw.key, nextState, raw.state, sidesByParent.get(raw.key), nextChildren);
      if (summary) unreadByParent.set(raw.key, summary);
      listed.push(updatedRow);
    } else if (groupsWithFold.has(raw.group) && raw.children && raw.children.sides > 0 && !rollupsByParent.has(raw.key)) {
      const rollup = rollupFromChildren(raw.children);
      rollupsByParent.set(raw.key, rollup);
      const nextState = foldedSideState(raw.state, raw.awaitsReply, rollup);
      const summary = buildSideUnreadSummary(raw.key, nextState, raw.state, undefined, raw.children);
      if (summary) unreadByParent.set(raw.key, summary);
      listed.push({
        key: raw.key,
        group: raw.group,
        manager: raw.manager,
        machineId: raw.machineId,
        sessionId: raw.sessionId,
        title: raw.title,
        state: nextState,
        countedState: raw.countedState,
        status: raw.status,
        assistant: raw.assistant,
        awaitsReply: raw.awaitsReply,
        waitsInBackground: raw.waitsInBackground,
        pendingInteractions: raw.pendingInteractions,
        updatedAtMs: raw.updatedAtMs,
        stateSinceMs: raw.stateSinceMs,
        foldedUnder: raw.foldedUnder,
        foldedUnderMachineId: raw.foldedUnderMachineId,
        foldedAs: raw.foldedAs,
        foldedSide: raw.foldedSide,
        parentAgentId: raw.parentAgentId,
        origin: raw.origin,
        originRef: raw.originRef,
        children: raw.children
      });
    } else {
      listed.push(raw);
    }
  }

  return {
    listed,
    sidesByParent,
    homeByRow,
    chatByRow,
    rollupsByParent,
    unreadByParent
  };
}

export function unreadClearedBySeen(
  hubRows: readonly SideFoldSession[],
  visibleRows: readonly SideFoldSession[],
  groupsWithFold: ReadonlySet<string>
): number {
  const hubFold = foldSideSessions(hubRows, groupsWithFold);
  const visibleFold = foldSideSessions(visibleRows, groupsWithFold);
  const visibleByKey = new Map<string, SideFoldSession>();
  for (const row of visibleFold.listed) {
    if (!visibleByKey.has(row.key)) visibleByKey.set(row.key, row);
  }
  let cleared = 0;
  for (const row of hubFold.listed) {
    if (row.assistant || row.state !== 'unread') continue;
    const shown = visibleByKey.get(row.key);
    if (shown && shown.state !== 'unread') cleared++;
  }
  return cleared;
}

export function shouldUseSideSplitPane(posture: FoldPostureKind, widthVp: number): boolean {
  if (widthVp > 0 && widthVp < 560) return false;
  if (widthVp >= 720) return true;
  return posture === 'dual_unfolded' || posture === 'trifold_unfolded' || posture === 'trifold_angled' || posture === 'book_half_open';
}
