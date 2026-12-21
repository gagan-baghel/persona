import { createContext, useContext } from "react";
import { t } from "../../../i18n";
import { useSidebarRowDisplay, type SidebarRowDisplayPrefs } from "../../../lib/sidebar-display";
import type { Session } from "../../../lib/types";
import { cx } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import {
  DEFAULT_SIDEBAR_CONVERSATIONS,
  NAV_CONVERSATION_ROW_DIRECTION_BADGE,
  NAV_CONVERSATION_ROW_TODO_TAG,
  type ProjectedSidebarConversations,
} from "../../sidebar-placements";

export const SidebarConversationsPlacementContext = createContext<ProjectedSidebarConversations>(DEFAULT_SIDEBAR_CONVERSATIONS);

export function useSidebarConversationsPlacement(): ProjectedSidebarConversations {
  return useContext(SidebarConversationsPlacementContext);
}

export function useConversationRowDisplay() {
  return useSidebarRowDisplay(useSidebarConversationsPlacement().rowDisplay);
}

// Only the direction badge follows the sidebar preference in All Chats. Its origin, computer and time
// remain ordinary metadata there. Each list keeps its own order and space for the row menu.
export function renderConversationRowDecorations({ rowDisplay, isDirection, todo, className }: {
  rowDisplay: SidebarRowDisplayPrefs;
  isDirection: boolean;
  todo?: Session["todo"];
  className?: string;
}) {
  return (
    <>
      {rowDisplay.todoTag && todo && (
        <span
          data-ui-placement={NAV_CONVERSATION_ROW_TODO_TAG}
          className={cx("flex shrink-0 items-center justify-center rounded bg-hover px-1 py-0.5 text-ink-3", className)}
          title={t("sidebar.todo_tag", { title: todo.title })}
          aria-label={t("sidebar.todo_tag", { title: todo.title })}
        >
          <Icon name="todo" size={10} stroke={2} />
        </span>
      )}
      {rowDisplay.directionBadge && isDirection && (
        <span
          data-direction-indicator=""
          data-ui-placement={NAV_CONVERSATION_ROW_DIRECTION_BADGE}
          title={t("sidebar.direction_badge")}
          aria-label={t("sidebar.direction_badge")}
          className={cx("inline-flex shrink-0 items-center text-ink-3", className)}
        >
          <Icon name="target" size={11} stroke={1.9} />
        </span>
      )}
    </>
  );
}

export function conversationMachineProps(session: Session, computer: string, className?: string) {
  return {
    "data-execution-machine": session.execution_machine_id,
    title: t("chat-chatview.running_on_computer", { computer }),
    className: cx("max-w-24 shrink-0 truncate rounded-full bg-field px-1.5 py-0.5 text-label text-ink-3", className),
  };
}
