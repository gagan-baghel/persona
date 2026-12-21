// The Agents filter's click-open menu, loaded on demand; its entry is in AgentFilterEntry.tsx, the chips in
// AgentChatListControls.tsx.
import { useMemo, useState } from "react";
import { t } from "../../i18n";
import {
  SEARCH_SCOPES,
  toggleFacetValue,
  type AgentDimensionFilters,
  type AgentFacetCounts,
  type SearchScope,
} from "../../lib/agent-chatlist-filter";
import { usePublicUIPlacements } from "../../lib/ui-placements-client";
import { PHONE, useMedia } from "../../lib/viewport";
import { Menu, type MenuItem } from "../../ui/atoms";
import { FACET_PAGES, resetOf, type FilterPage } from "./agent-filter-shared";
import { projectAgentsDirectory } from "./agents-directory-placements";

export function AgentFilterMenu({ anchor, filters, onChange, facets, count, chatList, onToggleChatList, beforeBackClose, onClose }: {
  anchor: HTMLElement;
  filters: AgentDimensionFilters;
  onChange: (next: AgentDimensionFilters) => void;
  facets: AgentFacetCounts;
  count: number;
  chatList: boolean;
  onToggleChatList: () => void;
  beforeBackClose?: () => void;
  onClose: () => void;
}) {
  const [page, setPage] = useState<FilterPage>("root");
  const publicPlacements = usePublicUIPlacements();
  const formFactor = useMedia(PHONE) ? "compact" : "regular";
  const dirPlacements = useMemo(() => projectAgentsDirectory(publicPlacements, formFactor), [publicPlacements, formFactor]);
  const showFilters = dirPlacements.showFilters;
  const showStyle = dirPlacements.styleVisibility !== "hidden";
  const activeScope = SEARCH_SCOPES.find((s) => s.key === filters.scope) ?? SEARCH_SCOPES[0];

  if (!showFilters && !showStyle) return null;

  const menuItems = (): MenuItem[] => {
    const back: MenuItem =
      // submenu back navigation inside projected filter menu
      { key: "back", label: t("sidebar.back"), keepOpen: true, onSelect: () => setPage("root") };
    if (showFilters && page === "scope") {
      return [
        back,
        ...SEARCH_SCOPES.map((sc, i) => ({
          key: sc.key,
          label: t(sc.labelKey),
          divider: i === 0,
          radio: true,
          checked: filters.scope === sc.key,
          keepOpen: true,
          onSelect: () => onChange({ ...filters, scope: sc.key as SearchScope }),
        })),
        // projected core/agents.directory-filters search-as-code option
        {
          key: "search-as-code",
          label: t("lib-agent-filter.search_as_code"),
          divider: true,
          checked: filters.searchAsCode,
          onSelect: () => onChange({ ...filters, searchAsCode: !filters.searchAsCode, customPlanCode: undefined }),
        },
      ];
    }
    if (showFilters && page !== "root" && page !== "scope") {
      const options = facets[page];
      const selected = filters[page];
      const allIds = options.map((o) => o.id);
      const set = (next: string[]) => onChange({ ...filters, [page]: next });
      return [
        back,
        // projected core/agents.directory-filters facet clear option
        { key: "__all__", label: t("lib-agent-filter.all"), divider: true, checked: selected.length === 0, keepOpen: true, onSelect: () => set([]) },
        ...options.map((o) => ({
          key: o.id,
          label: o.label,
          hint: String(o.count),
          checked: selected.includes(o.id),
          keepOpen: true,
          onSelect: () => set(toggleFacetValue(selected, o.id, allIds)),
        })),
      ];
    }
    const facetRows = showFilters
      ? FACET_PAGES.filter((f) => facets[f.key].length > 1 || filters[f.key].length > 0).map(
          (f, i): MenuItem => ({
            key: f.key,
            label: t(f.labelKey),
            hint: filters[f.key].length > 0 ? String(filters[f.key].length) : t("lib-agent-filter.all"),
            divider: i === 0,
            submenu: true,
            onSelect: () => setPage(f.key),
          }),
        )
      : [];
    return [
      ...(showFilters
        ? [
            // projected core/agents.directory-filters scope submenu
            { key: "scope", label: t("lib-agent-filter.search_in"), hint: t(activeScope.labelKey), submenu: true, onSelect: () => setPage("scope") },
            // projected core/agents.directory-filters pinned toggle
            {
              key: "pinned",
              label: t("lib-agent-filter.filter_pinned"),
              hint: facets.pinned > 0 ? String(facets.pinned) : undefined,
              checked: filters.pinnedOnly,
              keepOpen: true,
              onSelect: () => onChange({ ...filters, pinnedOnly: !filters.pinnedOnly }),
            },
            ...facetRows,
          ]
        : []),
      ...(showStyle
        ? [
            // projected core/agents.directory-style view toggle
            { key: "chat-list", label: t("lib-agent-filter.chat_list_view"), divider: showFilters, checked: chatList, onSelect: onToggleChatList },
          ]
        : []),
      ...(showFilters && count > 0
        ? [
            // projected core/agents.directory-filters reset action
            { key: "reset", label: t("lib-agent-filter.reset_filters"), divider: true, onSelect: () => onChange(resetOf(filters)) },
          ]
        : []),
    ];
  };

  return (
    // menu for projected core/agents.directory-filters and directory-style
    <Menu anchor={anchor} onClose={onClose} beforeBackClose={beforeBackClose} align="right" width={220} header={t("lib-agent-filter.filter")} items={menuItems()} />
  );
}
