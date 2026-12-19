// The Agents list's Filter on the first screen: its row in the title row's ⋯, its count and its menu's host. The menu
// (AgentFilterMenu.tsx) and what the Filter and the chat-list view draw (AgentChatListControls.tsx) load on intent.
import { t } from "../../i18n";
import type { AgentDimensionFilters, AgentFacetCounts } from "../../lib/agent-chatlist-filter";
import { onDemand } from "../../lib/on-demand";
import type { MenuItem } from "../../ui/atoms";
import { lazyOverlay } from "../LazyOverlay";
import { useDeferredMenu } from "../../ui/useDeferredMenu";
const AgentFilterMenu = lazyOverlay(() => import("./AgentFilterMenu").then((m) => m.AgentFilterMenu));
export const preloadAgentFilterMenu = AgentFilterMenu.preload;
// The chat-list view's rows, the filter chips and the filters' rules (AgentChatListControls.tsx): neither the view nor a
// filter is on at first paint, so they load with the first need (the view chosen, a filter, the Filter's menu).
export const chatListParts = onDemand(() => import("./AgentChatListControls"));

/** How many filters are on (the Filter button's count): the query ⌘K put on the list is one, Search as Code is a mode. */
export function activeFilterCount(f: AgentDimensionFilters): number {
  return (
    (f.query.trim() ? 1 : 0) + f.harnesses.length + f.projects.length + f.models.length + f.machines.length + (f.pinnedOnly ? 1 : 0) + (f.scope !== "all" ? 1 : 0) + (f.since ? 1 : 0)
  );
}

// The Agents list's Filter (#4397, #6589): a row of the Agents title row's ⋯ (the owner, 2026-12-02: the fold-all and
// Filter buttons moved into ⋯, so the title row keeps the grouping, ⋯ and +). Chosen, it opens its own menu at the ⋯:
// the scope, Pinned, the four facets and the chat-list view; Search as Code sits one level down under Search in.
// The list has no search field of its own: ⌘K (Search chats) finds sessions with the same words and operators, and its
// "Filter Agents list" puts them on the list.
export function useAgentFilterMenu() {
  return useDeferredMenu(AgentFilterMenu.ready);
}
export type AgentFilterMenuControl = ReturnType<typeof useAgentFilterMenu>;

/** Whether something shapes the list (a filter, Search as Code, the chat-list view): the ⋯ is lit while it does. */
export const agentFilterLit = (filters: AgentDimensionFilters, chatList: boolean) => activeFilterCount(filters) > 0 || filters.searchAsCode || chatList;

/** The ⋯'s Filter row, its count at the end while filters are on; `open` puts the Filter's menu at the ⋯. */
export function agentFilterItem(filters: AgentDimensionFilters, open: () => void): MenuItem {
  const count = activeFilterCount(filters);
  return { key: "filter", label: t("lib-agent-filter.filter"), icon: "filter", hint: count > 0 ? String(count) : undefined, onSelect: open };
}

/** Whether the chips of what filters the list are drawn (AgentChatListControls.tsx AgentFilterChips): a filter or Search as Code. */
export const filterChipsShown = (filters: AgentDimensionFilters) => activeFilterCount(filters) > 0 || filters.searchAsCode;

/** The Filter's menu while it is open (`menu.anchor`, the ⋯), once its facets are counted (`facets`, undefined while
 *  the rules that count them load: the menu then opens with its rows all there). */
export function AgentFilterMenuHost({ menu, filters, onChange, facets, chatList, onToggleChatList }: {
  menu: AgentFilterMenuControl;
  filters: AgentDimensionFilters;
  onChange: (next: AgentDimensionFilters) => void;
  facets: AgentFacetCounts | undefined;
  chatList: boolean;
  onToggleChatList: () => void;
}) {
  if (!menu.anchor || !facets) return null;
  return (
    <AgentFilterMenu
      anchor={menu.anchor}
      filters={filters}
      onChange={onChange}
      facets={facets}
      count={activeFilterCount(filters)}
      chatList={chatList}
      onToggleChatList={onToggleChatList}
      beforeBackClose={menu.beforeBackClose}
      onClose={menu.close}
    />
  );
}
