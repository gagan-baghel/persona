// A Persona conversation's menu in the sidebar (matching iOS AssistantSidebar):
// - Non-main conversations: pin/unpin as direction leader, Rename…, Archive, Copy session ID, Delete, and End… while live.
// - Main conversation: capability-gated Compact context, Clear context, and New main chat… (matching iOS MainConversationMenu),
//   plus Copy session ID and End… while live; never made a leader, renamed, archived, or deleted.
// - Built-in background supervisor (#5082, lib/background-supervisor.ts): only Copy session ID.
import { api, enc, errorText, sessionPath } from "../lib/api";
import { COMPACT_REQUESTED_EVENT, compactBody, compactPath } from "../lib/compaction";
import { sessionTitle } from "../lib/format";
import { clearMainContext } from "../lib/main-clear";
import { refreshAssistant, setConversationArchived } from "../lib/store";
import type { Session } from "../lib/types";
import { copyText, toast, type MenuItem, type ToastAction } from "../ui/atoms";
import { t } from "../i18n";

/** What the hub does for the menu; tests swap it. */
export interface ConversationMenuDeps {
  rename: (s: Session, title: string) => Promise<unknown>;
  archive: (s: Session) => Promise<unknown>;
  unarchive: (s: Session) => Promise<unknown>;
  end: (s: Session) => Promise<unknown>;
  refresh: () => Promise<unknown>;
  /** Makes the conversation a direction leader or ends it, on the hub for every device. */
  lead: (s: Session, on: boolean) => Promise<unknown>;
  /** Pins or unpins an ordinary conversation on the hub for every device (#31269). */
  pin?: (s: Session, on: boolean) => Promise<unknown>;
  /** Atomically ends a real direction and pins the conversation (#31269). */
  endAndPin?: (s: Session) => Promise<unknown>;
  /** Compacts the conversation's context on the hub. */
  compact?: (s: Session) => Promise<unknown>;
  /** Clears the main conversation's context in place on the hub. */
  clearMain?: (s: Session) => Promise<unknown>;
  copy: (text: string) => unknown;
  notify: (text: string, tone: "ok" | "error", action?: ToastAction) => void;
  /** The user's Mark as read (#7356); the store's when not given. */
  markRead?: (s: Session) => void;
  /** Optimistically marks the live session row archived/restored so the sidebar
   *  drops it before the WS sessions push arrives (#26006). */
  setArchived?: (s: Session, archived: boolean) => void;
}

export const conversationMenuDeps: ConversationMenuDeps = {
  rename: (s, title) => api(`${sessionPath(s.machine_id, s.session_id)}/rename`, { method: "POST", json: { title } }),
  archive: (s) => api(`/assistant/conversations/${enc(s.session_id)}/archive`, { method: "POST", json: {} }),
  unarchive: (s) => api(`/assistant/conversations/${enc(s.session_id)}/unarchive`, { method: "POST", json: {} }),
  end: (s) => api(`${sessionPath(s.machine_id, s.session_id)}/close`, { method: "POST" }),
  refresh: () => refreshAssistant(),
  lead: (s, on) => api(`/assistant/directions/${enc(s.session_id)}/${on ? "make" : "end"}`, { method: "POST", json: {} }),
  compact: async (s) => {
    await api(compactPath(s.session_id), { method: "POST", json: compactBody(s.machine_id) });
    if (typeof window !== "undefined") {
      window.dispatchEvent(new CustomEvent(COMPACT_REQUESTED_EVENT, { detail: { mid: s.machine_id, sid: s.session_id } }));
    }
  },
  clearMain: (s) => clearMainContext(s.session_id),
  copy: copyText,
  notify: (...args) => toast(...args),
  setArchived: (s, archived) => setConversationArchived(s.machine_id, s.session_id, archived),
};

const reread = (deps: ConversationMenuDeps) => void deps.refresh().catch(() => {});

async function undoArchive(s: Session, title: string, deps: ConversationMenuDeps) {
  try {
    await deps.unarchive(s);
    deps.setArchived?.(s, false);
    deps.notify(t("conversation-menu.unarchived", { title }), "ok");
  } catch (e) {
    deps.notify(t("conversation-menu.undo_failed", { error: errorText(e) }), "error");
  }
  reread(deps);
}

/** Archive is the same reversible action in a sidebar row and the open conversation's title menu (#6565). */
export function conversationArchiveItem(s: Session, deps: ConversationMenuDeps = conversationMenuDeps): MenuItem {
  const title = sessionTitle(s);
  return (
    // rendered through projected sidebar-conversation-menu and chat-header placements
    {
    key: "archive",
    label: t("conversation-menu.archive"),
    icon: "archive",
    onSelect: async () => {
      try {
        await deps.archive(s);
        // Mark the live row immediately: refreshAssistant() drops the archived
        // conversation from the assistant snapshot, but the WS sessions list can
        // lag and would otherwise re-inject the stale row into Recent (#26006).
        deps.setArchived?.(s, true);
        // Undo puts it back as it was (an open conversation stays open: its page reads the machine's sessions)
        deps.notify(t("conversation-menu.archived", { title }), "ok", { label: t("conversation-menu.undo"), run: () => void undoArchive(s, title, deps) });
      } catch (e) {
        deps.notify(errorText(e), "error");
      }
      reread(deps);
    },
  });
}

export interface ConversationMenuOptions {
  main: boolean;
  leader?: boolean;
  pinned?: boolean;
  canPin?: boolean;
  canConvertToPin?: boolean;
  /** True when the Hub advertises `conversation_pins_orthogonal` (unified Pin + Direction… menu, #32533). */
  orthogonalPins?: boolean;
  builtIn?: boolean;
  canDelete?: boolean;
  onDelete?: () => void;
  onMoveToDirection?: () => void;
  /** Opens the unified 3-state Direction assignment dialog in orthogonal mode (#32533). */
  onManageDirection?: () => void;
  canCompact?: boolean;
  canClearMain?: boolean;
  canNewMain?: boolean;
  clearingMain?: boolean;
  onNewMain?: () => void;
}

/** Context actions shared by the header and sidebar. The sidebar keeps the menu owner mounted to host the dialog. */
export function assistantContextItems(
  s: Session,
  o: Pick<ConversationMenuOptions, "canCompact" | "canClearMain" | "canNewMain" | "clearingMain" | "onNewMain">,
  keepMenuOpen: boolean,
  deps: ConversationMenuDeps = conversationMenuDeps,
): MenuItem[] {
  const compacting = s.compaction?.state === "running";
  const compactAction = deps.compact ?? conversationMenuDeps.compact!;
  const clearMainAction = deps.clearMain ?? conversationMenuDeps.clearMain!;
  return [
    ...(o.canCompact
      ? [
          // projected through core/navigation.conversation-compact in sidebar menu
          {
          key: "compact",
          label: compacting ? t("assistant-assistantchat.compacting") : t("assistant-assistantchat.compact"),
          icon: "layers" as const,
          disabled: compacting,
          onSelect: async () => {
            try {
              await compactAction(s);
            } catch (e) {
              deps.notify(t("assistant-assistantchat.compact_start_failed", { error: errorText(e) }), "error");
            }
          },
        }]
      : []),
    ...(o.canClearMain
      ? [
          // projected through core/navigation.conversation-clear in sidebar menu
          {
          key: "clear",
          label: t("assistant-assistantchat.clear"),
          icon: "retry" as const,
          disabled: Boolean(o.clearingMain),
          onSelect: () => clearMainAction(s),
        }]
      : []),
    ...(o.canNewMain && o.onNewMain
      ? [
          // projected through core/navigation.conversation-new-main in sidebar menu
          {
          key: "newmain",
          label: t("assistant-assistantchat.new_main_ellipsis"),
          icon: "repeat" as const,
          keepOpen: keepMenuOpen,
          disabled: Boolean(o.clearingMain),
          onSelect: o.onNewMain,
        }]
      : []),
  ];
}
