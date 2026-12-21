// Persona chats held still while someone is using the sidebar (the user, 2026-12-11: a click landed on another chat when
// an update re-sorted Recent under the pointer), as the Agents list already is (lib/sidebar-engaged.ts, lib/agent-sort.ts).
// While the pointer is over the sidebar or keyboard focus is in it, each chat keeps the time and the kind (等你回复, at
// work, unread) the order read when the hold began: its row's state, time and words update in place, and nothing moves.
// A chat that was not there then waits until the hold ends, since one drawn above would push every row under the
// pointer down; the open one is the exception, being the one the user just opened (New chat), and the hold starts again
// from it. The user's own edits (a press and hold, a group, 设为常驻, Show more) are the order's other inputs and are
// never held. Released, the block takes the latest order.
import { useLayoutEffect, useMemo, useRef } from "react";
import type { AgentMutes } from "../lib/agent-groups";
import type { AlwaysKind } from "../lib/sidebar-recent";
import { useSidebarTimeSort, useStabilizedTimeSnapshot } from "../lib/sidebar-time-sort";
import type { Session } from "../lib/types";
import { alwaysKind } from "./sidebar-persona-order";

interface HeldChat {
  time: string | undefined;
  kind: AlwaysKind | undefined;
}

export interface HeldPersonaChats {
  /** The chats to order: those the hold began with (and the open one), as they are now. */
  conversations: readonly Session[];
  /** A chat's time for the order, as of the hold; none while not held. */
  timeOf?: (c: Session) => string | undefined;
  /** A chat's kind for the order, as of the hold; none while not held. */
  kindOf?: (c: Session) => AlwaysKind | undefined;
  /** Stabilized time-bucketed comparator when opt-in stabilized sorting is enabled. */
  compare?: (a: Session, b: Session) => number;
}

/** What the Persona chats block orders by: `conversations` as they are while not `frozen`; while it is, their times and
 *  kinds as of the last render that was not, without the chats that came since (but `openId`, the open chat).
 *  When stabilized time sorting is enabled, also layers bucketed ordering and refresh cadence on top of hover/focus hold.
 *  `treeRunningIds`: the chats whose conversation tree has work running, which count as at work (personaChatOrder). */
export function useHeldPersonaChats(
  conversations: readonly Session[],
  frozen: boolean,
  mutes: AgentMutes,
  openId?: string,
  treeRunningIds?: ReadonlySet<string>,
  pinnedIds?: ReadonlySet<string>,
): HeldPersonaChats {
  const timeSort = useSidebarTimeSort();
  const snapshot = useStabilizedTimeSnapshot(
    conversations,
    (c) => c.session_id,
    (c) => c.updated_at,
    {
      mode: timeSort,
      frozen,
    },
  );
  const live = useMemo(
    () => new Map(conversations.map((c): [string, HeldChat] => [c.session_id, { time: c.updated_at, kind: alwaysKind(c, mutes, treeRunningIds?.has(c.session_id)) }])),
    [conversations, mutes, treeRunningIds],
  );
  const held = useRef(live);
  if (!frozen || held.current.size === 0 || (openId !== undefined && live.has(openId) && !held.current.has(openId))) held.current = live;
  const order = held.current;

  const shownConversations = useMemo(
    () => (order === live ? conversations : conversations.filter((c) => order.has(c.session_id) || Boolean(pinnedIds?.has(c.session_id)))),
    [conversations, order, live, pinnedIds],
  );

  useLayoutEffect(() => {
    if (!snapshot.active) return;
    const sortedIds = [...shownConversations].sort(snapshot.compare).map((c) => c.session_id);
    snapshot.noteOrder(sortedIds);
  }, [shownConversations, snapshot]);

  return useMemo(() => {
    const compare = snapshot.active ? snapshot.compare : undefined;
    if (order === live) return compare ? { conversations: shownConversations, compare } : { conversations: shownConversations };
    return {
      conversations: shownConversations,
      timeOf: (c) => (order.has(c.session_id) ? order.get(c.session_id)!.time : c.updated_at),
      kindOf: (c) => (order.has(c.session_id) ? order.get(c.session_id)!.kind : alwaysKind(c, mutes, treeRunningIds?.has(c.session_id))),
      ...(compare ? { compare } : {}),
    };
  }, [shownConversations, order, live, mutes, treeRunningIds, snapshot]);
}
