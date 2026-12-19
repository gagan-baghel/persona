// Both sidebar layouts bind the same group actions at menu-open / pointerdown, before any lazy import.
import { useCallback, useLayoutEffect, useRef, useState } from "react";
import { captureGroupWrite, type GroupWriteContext } from "../lib/conversation-groups-scope";
import type { AssistantInfo, ConversationGroup, Session } from "../lib/types";
import type { MenuAt } from "../ui/menu-model";
import type { RowMenuFn } from "./SidebarParts";

export interface GroupEditorSource { action: GroupWriteContext; anchor: HTMLElement; chat?: Session; tag?: string }
type RowMenu = { s: Session; anchor: HTMLElement; at?: MenuAt; main?: boolean; action?: GroupWriteContext };
const groupWrites = () => import("../lib/conversation-groups-save");

export function useSidebarGroups(profile: AssistantInfo | null, groups: readonly ConversationGroup[], chats: readonly Session[], onChoose?: () => void) {
  const [convMenu, setConvMenu] = useState<RowMenu | null>(null);
  const [editor, setEditor] = useState<GroupEditorSource | null>(null);
  // Memoized rows keep their menu callback. Read the committed render synchronously at the event, never at selection or release.
  const source = useRef({ profile, groups, chats });
  useLayoutEffect(() => { source.current = { profile, groups, chats }; }, [profile, groups, chats]);
  const capture = () => captureGroupWrite(profile, groups);
  const onConvMenu = useCallback<RowMenuFn>((s, anchor, at) => {
    const start = source.current;
    // A row can decorate its live status. Take tags from the actual chat in the rendered list, not the decorated copy.
    const chat = start.chats.find(c => c.session_id === s.session_id && c.machine_id === s.machine_id);
    const action = chat && captureGroupWrite(start.profile, start.groups);
    setConvMenu(m => !at && m?.anchor === anchor ? null : { s: chat ?? s, anchor, at, action });
  }, []);
  const onMainMenu = useCallback<RowMenuFn>((s, anchor, at) => {
    setConvMenu(m => !at && m?.anchor === anchor ? null : { s, anchor, at, main: true });
  }, []);
  const prepareDrop = (id: string) => {
    const chat = chats.find(c => c.session_id === id);
    const action = chat && capture();
    if (chat && action) return (tag: string) => {
      if (!tag || action.expected.some(g => g.tag === tag)) void groupWrites().then(m => m.moveToGroup(action, chat, tag));
    };
  };
  return {
    convMenu, setConvMenu, onConvMenu, onMainMenu, prepareDrop, editor,
    groupSource: convMenu?.action && { action: convMenu.action, chat: convMenu.s, onChoose, edit: setEditor },
    closeEditor: () => setEditor(current => current === editor ? null : current),
    capsule: { capture, onEdit: (action: GroupWriteContext, tag: string, anchor: HTMLElement) => setEditor({ action, tag, anchor }) },
  };
}
