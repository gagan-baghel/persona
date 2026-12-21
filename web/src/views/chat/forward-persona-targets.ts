// The lazy forward dialog uses the same conversation order as the sidebar.
// Keep its target headings and overflow calculation with the dialog.
import { t } from "../../i18n";
import { keyOf, type TargetGroup } from "../../lib/forward-targets";
import type { Session } from "../../lib/types";
import type { PersonaChatOrder, PersonaChatSectionVisibility } from "../sidebar-persona-order";
import {
  DEFAULT_SIDEBAR_CONVERSATIONS,
  NAV_CONVERSATION_PINNED_SECTION,
  NAV_CONVERSATION_RECENT_SECTION,
  NAV_CONVERSATION_TAG_GROUPS,
  NAV_CONVERSATION_WAITING_SECTION,
  type ProjectedSidebarConversations,
} from "../sidebar-placements";

type PersonaChatSectionPlacement = PersonaChatSectionVisibility & Pick<ProjectedSidebarConversations, "sectionOrder">;

/** Forward to's Persona groups (lib/forward-targets.ts): the block's, top to bottom, under the sidebar's own headings
 *  (Recent's only where the sidebar gives it one), honoring `core/navigation.sidebar-conversations` section order and
 *  visibility; and the chats it does not show. A direction outside Persona is an Agent's and is listed with the Agents. */
export function personaTargetGroups(
  order: PersonaChatOrder,
  placement: PersonaChatSectionPlacement = DEFAULT_SIDEBAR_CONVERSATIONS,
): { groups: TargetGroup[]; rest: Session[] } {
  const groups: TargetGroup[] = [];
  const directionSessions = order.orthogonal ? [] : order.directions.flatMap((d) => d.conversation ?? []);
  const hasVisibleSubgroups =
    (placement.showPinnedSection && (directionSessions.length > 0 || order.pinned.length > 0)) ||
    (placement.showTagGroups && order.tagGroups.length > 0) ||
    (placement.showWaitingSection && order.plan.waiting.length > 0);

  for (const sectionId of placement.sectionOrder) {
    if (sectionId === NAV_CONVERSATION_PINNED_SECTION) {
      if (placement.showPinnedSection) {
        if (!order.orthogonal) {
          groups.push({ id: "directions", title: t("sidebar.directions"), sessions: directionSessions });
        }
        if (order.pinned.length > 0) {
          groups.push({ id: "pinned", title: t("sidebar.pinned_section"), sessions: order.pinned });
        }
      }
      continue;
    }
    if (sectionId === NAV_CONVERSATION_TAG_GROUPS) {
      if (placement.showTagGroups) {
        for (const g of order.tagGroups) {
          groups.push({ id: `tag:${g.tag}`, title: g.tag, sessions: g.items });
        }
      }
      continue;
    }
    if (sectionId === NAV_CONVERSATION_WAITING_SECTION) {
      if (placement.showWaitingSection) {
        groups.push({ id: "waiting", title: t("sidebar.waiting_chats"), sessions: order.plan.waiting });
      }
      continue;
    }
    if (sectionId === NAV_CONVERSATION_RECENT_SECTION) {
      if (placement.showRecentSection) {
        groups.push({ id: "recent", title: hasVisibleSubgroups ? t("sidebar.recent_chats") : "", sessions: order.plan.recent });
      }
    }
  }

  // Build `rest` as full forwardable candidates minus canonical keys already placed in visible groups,
  // so hiding any sidebar section (such as Directions & Pinned or Recent) never drops or duplicates targets.
  const placed = new Set<string>();
  for (const g of groups) {
    for (const s of g.sessions) placed.add(keyOf(s));
  }
  const rest: Session[] = [];
  const candidates: Session[] = [
    ...directionSessions,
    ...order.pinned,
    ...order.tagGroups.flatMap((g) => g.items),
    ...order.plan.waiting,
    ...order.plan.recent,
    ...order.ungrouped,
    ...order.directions.flatMap((d) => d.conversation ?? []),
  ];
  for (const chat of candidates) {
    const k = keyOf(chat);
    if (placed.has(k)) continue;
    placed.add(k);
    rest.push(chat);
  }
  return { groups, rest };
}
