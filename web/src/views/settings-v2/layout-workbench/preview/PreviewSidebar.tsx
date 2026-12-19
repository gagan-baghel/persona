// Pure Sidebar / Rail 1:1 visual preview for InterfaceLayoutPreview (#28869 Phase 10-5, 10-7 & 11-9).
import { useMemo, useState, type CSSProperties } from "react";
import { t } from "../../../../i18n";
import { ApiError } from "../../../../lib/api";
import {
  isDefaultRowDisplay,
  isProtectedNavPage,
  resetSidebarRowDisplay,
  restoreSidebarRowDisplay,
  setNavPageHidden,
  useHiddenNavPages,
  useSidebarRowDisplay,
} from "../../../../lib/sidebar-display";
import {
  pageKey as canonicalPageKey,
  readSidebarOmitted,
  useSidebarOmitted,
} from "../../../../lib/sidebar-pages";
import { conversationPinsOrthogonal } from "../../../../lib/assistant-conversation-pins";
import { hasSidebarVisibility, patchSidebarVisibility } from "../../../../lib/start-page";
import { useStore } from "../../../../lib/store";
import { IconButton, Menu, SidebarFoldChevron, cx, toast, useMenu } from "../../../../ui/atoms";
import { Icon } from "../../../../ui/icons";
import type { PageArrangement } from "../../../SidebarPageList";
import { pageIconStyle, type NavPage } from "../../../SidebarParts";
import {
  CONVERSATION_ACTION_IDS,
  CONVERSATION_SECTION_IDS,
  DEFAULT_SIDEBAR_CONVERSATION_INDENT,
  NAV_FULLSCREEN,
  NAV_OPEN_SPLIT,
  NAV_SEARCH_CHATS,
  NAV_THEME,
  normalizeSidebarHeaderVariant,
  normalizeSidebarSpacesVariant,
  normalizeSidebarUsageVariant,
} from "../../../sidebar-placements";
import type { ResolvedWorkbenchRegion } from "../../interface-layout-model";
import { useAllSidebarPages, type SidebarMaskSource } from "../useWorkbenchSidebar";
import {
  createPickItem,
  entryOf,
  isEntryShown,
  makeMenuItems,
  navPagePlacementId,
  PreviewZone,
} from "./previewShared";

export interface PreviewSidebarProps {
  assistantName: string;
  regionsById: ReadonlyMap<string, ResolvedWorkbenchRegion>;
  navArrangement: PageArrangement;
  activeRegionId: string;
  focusedItemId: string | null;
  showHidden: boolean;
  onSelectZone: (regionId: string, anchor: HTMLElement | null) => void;
  onSelectItem: (regionId: string, itemId: string, anchor: HTMLElement | null) => void;
}

interface PreviewHiddenNavEntry {
  page: NavPage;
  source: SidebarMaskSource;
}

function sidebarHeaderActionLabel(id: string, fallbackKey: string): string {
  switch (id) {
    case NAV_SEARCH_CHATS:
      return t("sidebar.search_sessions");
    case NAV_OPEN_SPLIT:
      return t("sidebar.open_split");
    case NAV_THEME:
      return t("sidebar.appearance");
    case NAV_FULLSCREEN:
      return t("sidebar.enter_fullscreen");
    default:
      return t(fallbackKey);
  }
}

export function PreviewSidebar({
  assistantName,
  regionsById,
  navArrangement,
  activeRegionId,
  focusedItemId,
  showHidden,
  onSelectZone,
  onSelectItem,
}: PreviewSidebarProps) {
  const [moreNavOpen, setMoreNavOpen] = useState(false);
  const [hiddenNavOpen, setHiddenNavOpen] = useState(false);
  const [pendingRestoreKeys, setPendingRestoreKeys] = useState<ReadonlySet<string>>(() => new Set());

  const allSidebarPages = useAllSidebarPages();
  const localHiddenPages = useHiddenNavPages();
  const localRowDisplay = useSidebarRowDisplay();
  const sharedOmittedPages = useSidebarOmitted();
  const sidebarVisibilitySupported = useStore((s) => hasSidebarVisibility(s.features));
  const orthogonalPins = useStore((s) => conversationPinsOrthogonal(s.assistant));

  const previewHiddenNavPages = useMemo<PreviewHiddenNavEntry[]>(() => {
    const canonicalLocal = localHiddenPages.size ? readSidebarOmitted([...localHiddenPages]) : localHiddenPages;
    if (!canonicalLocal.size && !sharedOmittedPages.size) return [];
    const byKey = new Map(allSidebarPages.map((page) => [page.k, page]));
    const orderedKeys: string[] = [];
    const seen = new Set<string>();
    for (const page of allSidebarPages) {
      if (isProtectedNavPage(page.k)) continue;
      if (sharedOmittedPages.has(page.k) || canonicalLocal.has(page.k)) {
        orderedKeys.push(page.k);
        seen.add(page.k);
      }
    }
    for (const key of [...sharedOmittedPages, ...canonicalLocal]) {
      if (!seen.has(key) && !isProtectedNavPage(key)) {
        orderedKeys.push(key);
        seen.add(key);
      }
    }
    return orderedKeys.map((key) => {
      const inShared = sharedOmittedPages.has(key);
      const inLocal = canonicalLocal.has(key);
      const source: SidebarMaskSource = inShared && inLocal ? "both" : inShared ? "shared" : "local";
      return {
        page: byKey.get(key) ?? { k: key, to: { name: "persona" }, icon: "layers", label: key },
        source,
      };
    });
  }, [allSidebarPages, localHiddenPages, sharedOmittedPages]);

  const setRestorePending = (key: string, pending: boolean) => {
    setPendingRestoreKeys((prev) => {
      if (prev.has(key) === pending) return prev;
      const next = new Set(prev);
      if (pending) next.add(key);
      else next.delete(key);
      return next;
    });
  };

  const clearLocalPageKey = (key: string) => {
    const canonical = canonicalPageKey(key);
    const matches = [...localHiddenPages].filter((raw) => raw === key || canonicalPageKey(raw) === canonical);
    const targets = matches.length ? matches : [key];
    for (const raw of targets) setNavPageHidden(raw, false);
    return targets;
  };

  const handlePreviewRestoreNav = async (entry: PreviewHiddenNavEntry) => {
    const key = entry.page.k;
    if (entry.source === "local" || (entry.source === "both" && !sidebarVisibilitySupported)) {
      const cleared = clearLocalPageKey(key);
      toast(t("settings-ui-layout.nav_local_restore_page_done", { name: entry.page.label }), "ok", {
        label: t("settings-ui-layout.nav_local_clear_undo"),
        run: () => {
          for (const raw of cleared) setNavPageHidden(raw, true);
        },
      });
      return;
    }
    if (!sidebarVisibilitySupported) return;
    setRestorePending(key, true);
    try {
      const res = await patchSidebarVisibility("restore_page", key);
      if (res === "unsupported") {
        toast(t("settings-ui-layout.nav_omit_error_unsupported"), "info");
        return;
      }
      if (entry.source === "both") {
        clearLocalPageKey(key);
      }
      toast(t("settings-ui-layout.nav_restored_done", { name: entry.page.label }), "ok");
    } catch (err) {
      const serverMsg = err instanceof ApiError && typeof err.body?.error === "string" ? err.body.error.trim() : "";
      toast(serverMsg || t("settings-ui-layout.nav_omit_error_generic"), "error");
    } finally {
      setRestorePending(key, false);
    }
  };

  const handleClearPreviewRowMasks = () => {
    const before = resetSidebarRowDisplay();
    toast(t("settings-ui-layout.nav_local_clear_done"), "ok", {
      label: t("settings-ui-layout.nav_local_clear_undo"),
      run: () => restoreSidebarRowDisplay(before),
    });
  };

  const sidebarHeaderRegion = regionsById.get("core/navigation.sidebar-header")!;
  const sidebarConvRegion = regionsById.get("core/navigation.sidebar-conversations")!;
  const sidebarAgentsRegion = regionsById.get("core/navigation.sidebar-agents")!;
  const sidebarFooterRegion = regionsById.get("core/navigation.sidebar-footer")!;

  const sidebarAsRail = sidebarHeaderRegion.variant === "rail";
  const sidebarCompact = sidebarHeaderRegion.variant === "compact";
  const pickItem = createPickItem(onSelectItem);
  const shown = (entry: ReturnType<typeof entryOf>) => isEntryShown(entry, showHidden);
  const shownRowMeta = (entry: ReturnType<typeof entryOf>, localAllowed: boolean) =>
    Boolean(entry && ((entry.visibility !== "hidden" && localAllowed) || showHidden));
  const ghostRowMeta = (entry: ReturnType<typeof entryOf>, localAllowed: boolean) =>
    Boolean(showHidden && (entry?.visibility === "hidden" || !localAllowed));
  const localMaskedRowMeta = (entry: ReturnType<typeof entryOf>, localAllowed: boolean) =>
    Boolean(entry && entry.visibility !== "hidden" && !localAllowed);

  const localRowMaskCount = isDefaultRowDisplay(localRowDisplay)
    ? 0
    : (localRowDisplay.machineBadge ? 0 : 1) +
      (localRowDisplay.originMark ? 0 : 1) +
      (localRowDisplay.timestamp ? 0 : 1) +
      (localRowDisplay.secondaryHints ? 0 : 1);

  const rawHeaderBarEntries = sidebarHeaderRegion.items.filter((entry) => {
    const id = entry.item.id;
    if (id === "core/navigation.switch-assistant" || id === "protected/sidebar.collapse") return false;
    if (entry.visibility === "hidden") return showHidden;
    if (entry.visibility === "more") return false;
    if (id === NAV_THEME) {
      return normalizeSidebarHeaderVariant(entry.variant) === "icon-label";
    }
    return entry.visibility === "pinned";
  });
  const headerBarCap =
    sidebarHeaderRegion.limit !== undefined && sidebarHeaderRegion.limit >= 0
      ? sidebarHeaderRegion.limit
      : undefined;
  let headerPinnedSeen = 0;
  const sidebarHeaderButtons = rawHeaderBarEntries.filter((entry) => {
    if (entry.visibility === "hidden") return true;
    if (headerBarCap !== undefined && headerPinnedSeen >= headerBarCap) return false;
    headerPinnedSeen += 1;
    return true;
  });
  const hasLabeledHeaderBtn = sidebarHeaderButtons.some(
    (entry) => normalizeSidebarHeaderVariant(entry.variant) === "icon-label",
  );
  const sidebarCollapseEntry = sidebarHeaderRegion.items.find((entry) => entry.item.id === "protected/sidebar.collapse");

  const convActionButtons = sidebarConvRegion.items.filter(
    (entry) => CONVERSATION_ACTION_IDS.some((id) => id === entry.item.id) && shown(entry),
  );
  const convStatusCountsEntry = entryOf(sidebarConvRegion, "core/navigation.conversation-status-counts");
  const convHoverCardEntry = entryOf(sidebarConvRegion, "core/navigation.conversation-hover-card");
  const convViewAllEntry = entryOf(sidebarConvRegion, "core/navigation.conversation-view-all");
  const convDirectionTodosEntry = entryOf(sidebarConvRegion, "core/navigation.conversation-direction-todos");
  const convDirectionDetailsEntry = entryOf(sidebarConvRegion, "core/navigation.conversation-direction-details");
  const convRowTodoTagEntry = entryOf(sidebarConvRegion, "core/navigation.conversation-row-todo-tag");
  const convRowMachineEntry = entryOf(sidebarConvRegion, "core/navigation.conversation-row-machine");
  const convRowOriginEntry = entryOf(sidebarConvRegion, "core/navigation.conversation-row-origin");
  const convRowTimestampEntry = entryOf(sidebarConvRegion, "core/navigation.conversation-row-timestamp");
  const convRowSecondaryHintsEntry = entryOf(sidebarConvRegion, "core/navigation.conversation-row-secondary-hints");
  const convRowDirectionBadgeEntry = entryOf(sidebarConvRegion, "core/navigation.conversation-row-direction-badge");
  const convSectionEntries = sidebarConvRegion.items.filter(
    (entry) => CONVERSATION_SECTION_IDS.some((id) => id === entry.item.id) && shown(entry),
  );

  const agentsSectionEntry = entryOf(sidebarAgentsRegion, "core/navigation.sidebar-agents-section");
  const agentsCountsEntry = entryOf(sidebarAgentsRegion, "core/navigation.sidebar-agents-counts");
  const agentsPinnedChipEntry = entryOf(sidebarAgentsRegion, "core/navigation.sidebar-agents-pinned-chip");
  const agentsMenu = useMenu();
  const archiveEntry = entryOf(sidebarAgentsRegion, "core/navigation.sidebar-agents-archives");
  const markSeenEntry = entryOf(sidebarAgentsRegion, "core/navigation.sidebar-agents-mark-all-seen");
  const agentsDisplayEntry = entryOf(sidebarAgentsRegion, "core/navigation.sidebar-agents-display");
  const agentsAddEntry = entryOf(sidebarAgentsRegion, "core/navigation.sidebar-agents-add");
  const sidebarHistoryEntry = entryOf(sidebarAgentsRegion, "core/navigation.sidebar-history");
  const sidebarTerminalEntry = entryOf(sidebarAgentsRegion, "core/navigation.sidebar-terminal");

  const sidebarSpacesEntry = entryOf(sidebarFooterRegion, "core/navigation.sidebar-spaces");
  const sidebarUsageEntry = entryOf(sidebarFooterRegion, "core/navigation.sidebar-usage");

  const sampleRecentChats = [
    { id: "c1", title: t("settings-ui-layout.sample_header_title"), time: "2m", active: true },
    { id: "c2", title: t("settings-ui-layout.sample_recent_chat_2"), time: "18m", active: false },
    { id: "c3", title: t("settings-ui-layout.sample_recent_chat_3"), time: "1h", active: false },
    { id: "c4", title: t("settings-ui-layout.sample_recent_chat_4"), time: "3h", active: false },
    { id: "c5", title: t("settings-ui-layout.sample_recent_chat_5"), time: "1d", active: false },
  ];
  const convLimit = sidebarConvRegion.limit ?? 5;
  const shownChats = convLimit > 0 ? sampleRecentChats.slice(0, convLimit) : sampleRecentChats;
  const convIndent = sidebarConvRegion.indent ?? DEFAULT_SIDEBAR_CONVERSATION_INDENT;
  const convIndentStyle = {
    "--conv-heading-u": convIndent.heading_units,
    "--conv-row-u": convIndent.row_units,
  } as CSSProperties;
  const previewDotSlot = (toneClass: string) => (
    <span className="flex size-3.5 shrink-0 items-center justify-center" data-preview-conv-dot="">
      <span className={cx("uil-preview-dot", toneClass)} aria-hidden="true" />
    </span>
  );

  if (sidebarAsRail) {
    return (
      <div className="uil-real-sidebar-col" data-rail="true" data-testid="uil-preview-rail">
        <PreviewZone
          regionId="core/navigation.sidebar-header"
          activeRegionId={activeRegionId}
          focusedItemId={focusedItemId}
          onSelectZone={onSelectZone}
          className="flex h-full flex-col items-center gap-2 py-3"
        >
          {sidebarCollapseEntry && (
            <div
              data-ui-placement="protected/sidebar.collapse"
              data-ui-protected="true"
              data-ui-focused={focusedItemId === "protected/sidebar.collapse" ? "true" : undefined}
              onClick={pickItem("core/navigation.sidebar-header", "protected/sidebar.collapse")}
            >
              <IconButton icon="sidebar" label={t("sidebar.expand")} onClick={() => {}} />
            </div>
          )}
          <button
            type="button"
            className="uil-preview-avatar"
            data-ui-placement="core/navigation.switch-assistant"
            data-ui-protected="true"
            data-ui-focused={focusedItemId === "core/navigation.switch-assistant" ? "true" : undefined}
            onClick={pickItem("core/navigation.sidebar-header", "core/navigation.switch-assistant")}
          >
            {assistantName.slice(0, 1).toUpperCase()}
          </button>
          {sidebarHeaderButtons.map((entry) => (
            <div
              key={entry.item.id}
              data-ui-placement={entry.item.id}
              data-ui-variant="icon"
              data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
              data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/navigation.sidebar-header", entry.item.id)}
            >
              <IconButton icon={entry.item.icon} label={t(entry.item.titleKey)} onClick={() => {}} />
            </div>
          ))}
          <span className="my-1 h-px w-6 bg-line" aria-hidden="true" />
          {navArrangement.top.slice(0, 4).map((page) => {
            const itemId = navPagePlacementId(page.k);
            return (
              <div
                key={page.k}
                data-ui-placement={itemId}
                data-ui-focused={focusedItemId === itemId ? "true" : undefined}
                onClick={pickItem("core/navigation.sidebar-pages", itemId)}
              >
                <IconButton icon={page.icon} label={page.label} onClick={() => {}} />
              </div>
            );
          })}
          {previewHiddenNavPages.length > 0 && (
            <button
              type="button"
              className="uil-preview-rail-hidden-btn"
              data-preview-rail-hidden-nav="true"
              title={t("settings-ui-layout.preview_hidden_nav_hint", { count: previewHiddenNavPages.length })}
              aria-label={t("settings-ui-layout.preview_hidden_nav_hint", { count: previewHiddenNavPages.length })}
              onClick={(e) => {
                e.stopPropagation();
                onSelectZone("core/navigation.sidebar-pages", e.currentTarget);
              }}
            >
              <Icon name="eyeOff" size={13} />
              <span className="tabular-nums">{previewHiddenNavPages.length}</span>
            </button>
          )}
          {shown(agentsAddEntry) && (
            <div
              className="mt-auto"
              data-ui-placement="core/navigation.sidebar-agents-add"
              data-ui-focused={focusedItemId === "core/navigation.sidebar-agents-add" ? "true" : undefined}
              data-ui-ghost={showHidden && agentsAddEntry?.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/navigation.sidebar-agents", "core/navigation.sidebar-agents-add")}
            >
              <IconButton icon="plus" label={t("sidebar.new_agent")} onClick={() => {}} />
            </div>
          )}
        </PreviewZone>
      </div>
    );
  }

  const hiddenTrayOpen = hiddenNavOpen || showHidden;

  return (
    <div className="uil-real-sidebar-col" data-testid="uil-preview-sidebar">
      <div className={cx("flex h-full min-h-0 flex-col px-2.5 pt-2.5 pb-2", sidebarCompact && "gap-0.5")}>
        {/* Sidebar Header */}
        <PreviewZone
          regionId="core/navigation.sidebar-header"
          activeRegionId={activeRegionId}
          focusedItemId={focusedItemId}
          onSelectZone={onSelectZone}
          className={cx(
            "mb-1.5 flex shrink-0 items-center justify-between gap-1 px-1 py-0.5",
            hasLabeledHeaderBtn && "flex-wrap",
          )}
        >
          <button
            type="button"
            className="flex min-w-0 items-center gap-2 rounded-row px-1.5 py-1 text-left hover:bg-hover"
            data-ui-placement="core/navigation.switch-assistant"
            data-ui-protected="true"
            data-ui-focused={focusedItemId === "core/navigation.switch-assistant" ? "true" : undefined}
            onClick={pickItem("core/navigation.sidebar-header", "core/navigation.switch-assistant")}
          >
            <span className="uil-preview-avatar">{assistantName.slice(0, 1).toUpperCase()}</span>
            <span className="truncate text-meta font-semibold text-ink">{assistantName}</span>
            <Icon name="chevron" size={12} className="shrink-0 text-ink-3" />
          </button>
          <div className={cx("flex items-center gap-0.5", hasLabeledHeaderBtn ? "flex-wrap" : "shrink-0")}>
            {sidebarHeaderButtons.map((entry) => {
              const headerVariant = normalizeSidebarHeaderVariant(entry.variant);
              const label = sidebarHeaderActionLabel(entry.item.id, entry.item.titleKey);
              if (headerVariant === "icon-label") {
                return (
                  <button
                    key={entry.item.id}
                    type="button"
                    className="uil-preview-sidebar-header-btn"
                    data-ui-placement={entry.item.id}
                    data-ui-variant="icon-label"
                    data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                    data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
                    aria-label={label}
                    title={label}
                    onClick={pickItem("core/navigation.sidebar-header", entry.item.id)}
                  >
                    <Icon name={entry.item.icon} size={14} stroke={1.8} className="shrink-0" />
                    <span data-sidebar-header-label className="max-w-16 truncate">{label}</span>
                  </button>
                );
              }
              return (
                <div
                  key={entry.item.id}
                  data-ui-placement={entry.item.id}
                  data-ui-variant="icon"
                  data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                  data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
                  onClick={pickItem("core/navigation.sidebar-header", entry.item.id)}
                >
                  <IconButton icon={entry.item.icon} label={label} size={26} iconSize={14} onClick={() => {}} />
                </div>
              );
            })}
            {sidebarCollapseEntry && (
              <div
                data-ui-placement="protected/sidebar.collapse"
                data-ui-protected="true"
                data-ui-focused={focusedItemId === "protected/sidebar.collapse" ? "true" : undefined}
                onClick={pickItem("core/navigation.sidebar-header", "protected/sidebar.collapse")}
              >
                <IconButton icon="sidebar" label={t("sidebar.collapse")} size={26} iconSize={14} onClick={() => {}} />
              </div>
            )}
          </div>
        </PreviewZone>

        <div className="uil-preview-sidebar-scroll">
          {/* Sidebar Grouped Navigation (1:1 live from sidebar-pages.ts + SidebarParts pure store state) */}
          <PreviewZone
            regionId="core/navigation.sidebar-pages"
            activeRegionId={activeRegionId}
            focusedItemId={focusedItemId}
            onSelectZone={onSelectZone}
            className="mb-1.5 flex flex-col gap-px"
          >
            {navArrangement.top.map((page) => {
              const itemId = navPagePlacementId(page.k);
              return (
                <button
                  key={page.k}
                  type="button"
                  className="uil-preview-nav-row"
                  data-ui-placement={itemId}
                  data-ui-focused={focusedItemId === itemId ? "true" : undefined}
                  onClick={pickItem("core/navigation.sidebar-pages", itemId)}
                >
                  <span className="inline-flex shrink-0 text-ink-3" style={pageIconStyle(page.color, false)}>
                    <Icon name={page.icon} size={14} />
                  </span>
                  <span className="min-w-0 flex-1 truncate">{page.label}</span>
                </button>
              );
            })}
            {navArrangement.groups.map((grp) => (
              <div key={grp.id} className="mt-0.5 flex flex-col gap-px" data-preview-nav-group={grp.id}>
                <div className="flex items-center gap-1.5 px-2 py-0.5 text-submeta font-medium text-ink-3">
                  <SidebarFoldChevron open size={10} stroke={2.2} />
                  <span className="truncate">{grp.title || grp.id}</span>
                </div>
                <div className="flex flex-col gap-px pl-3">
                  {grp.pages.map((page) => {
                    const itemId = navPagePlacementId(page.k);
                    return (
                      <button
                        key={page.k}
                        type="button"
                        className="uil-preview-nav-row"
                        data-ui-placement={itemId}
                        data-ui-focused={focusedItemId === itemId ? "true" : undefined}
                        onClick={pickItem("core/navigation.sidebar-pages", itemId)}
                      >
                        <span className="inline-flex shrink-0 text-ink-3" style={pageIconStyle(page.color, false)}>
                          <Icon name={page.icon} size={14} />
                        </span>
                        <span className="min-w-0 flex-1 truncate">{page.label}</span>
                      </button>
                    );
                  })}
                </div>
              </div>
            ))}
            {navArrangement.more.length > 0 && (
              <div className="mt-0.5 flex flex-col gap-px">
                <button
                  type="button"
                  data-preview-more-toggle="true"
                  className="flex items-center gap-1.5 rounded-row px-2 py-0.5 text-left text-submeta font-medium text-ink-3 hover:bg-hover"
                  onClick={(e) => {
                    e.stopPropagation();
                    setMoreNavOpen((v) => !v);
                  }}
                >
                  <SidebarFoldChevron open={moreNavOpen} size={10} stroke={2.2} />
                  <span>{t("settings-ui-layout.nav_group_more")}</span>
                  <span className="ml-auto tabular-nums">{navArrangement.more.length}</span>
                </button>
                {moreNavOpen && (
                  <div className="flex flex-col gap-px pl-3">
                    {navArrangement.more.map((page) => {
                      const itemId = navPagePlacementId(page.k);
                      return (
                        <button
                          key={page.k}
                          type="button"
                          className="uil-preview-nav-row"
                          data-ui-placement={itemId}
                          data-ui-focused={focusedItemId === itemId ? "true" : undefined}
                          onClick={pickItem("core/navigation.sidebar-pages", itemId)}
                        >
                          <span className="inline-flex shrink-0 text-ink-3" style={pageIconStyle(page.color, false)}>
                            <Icon name={page.icon} size={14} />
                          </span>
                          <span className="min-w-0 flex-1 truncate">{page.label}</span>
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            )}

            {/* Hidden & locally masked nav entries disclosure tray for instant inspection and recovery */}
            {previewHiddenNavPages.length > 0 && (
              <div className="mt-1 flex flex-col gap-px" data-testid="uil-preview-hidden-nav-tray">
                <button
                  type="button"
                  data-preview-hidden-nav-toggle="true"
                  aria-expanded={hiddenTrayOpen}
                  className="uil-preview-hidden-toggle"
                  onClick={(e) => {
                    e.stopPropagation();
                    setHiddenNavOpen((v) => !v);
                  }}
                >
                  <SidebarFoldChevron open={hiddenTrayOpen} size={10} stroke={2.2} />
                  <Icon name="eyeOff" size={11} className="shrink-0" />
                  <span className="truncate">{t("settings-ui-layout.nav_hidden_section")}</span>
                  <span className="ml-auto tabular-nums">{previewHiddenNavPages.length}</span>
                </button>
                {hiddenTrayOpen && (
                  <div className="flex flex-col gap-0.5 pl-2.5 pt-0.5">
                    {previewHiddenNavPages.map((entry) => {
                      const itemId = navPagePlacementId(entry.page.k);
                      const isPending = pendingRestoreKeys.has(entry.page.k);
                      const canRestoreDirectly = entry.source !== "shared" || sidebarVisibilitySupported;
                      const badgeLabel =
                        entry.source === "both"
                          ? t("settings-ui-layout.nav_hidden_badge_both")
                          : entry.source === "local"
                            ? t("settings-ui-layout.nav_hidden_badge_local")
                            : t("settings-ui-layout.nav_hidden_badge_shared");
                      const restoreLabel =
                        entry.source === "local" || (entry.source === "both" && !sidebarVisibilitySupported)
                          ? t("settings-ui-layout.nav_local_restore_btn")
                          : t("settings-ui-layout.nav_restore_btn");
                      return (
                        <div
                          key={entry.page.k}
                          className="uil-preview-hidden-row"
                          data-preview-hidden-nav={entry.page.k}
                          data-mask-source={entry.source}
                          data-ui-ghost="true"
                          data-ui-focused={focusedItemId === itemId ? "true" : undefined}
                        >
                          <button
                            type="button"
                            className="uil-preview-hidden-locate"
                            title={t("settings-ui-layout.preview_hidden_nav_locate", { name: entry.page.label })}
                            onClick={(e) => {
                              e.stopPropagation();
                              onSelectItem("core/navigation.sidebar-pages", itemId, null);
                            }}
                          >
                            <span className="inline-flex shrink-0 text-ink-3" style={pageIconStyle(entry.page.color, false)}>
                              <Icon name={entry.page.icon} size={13} />
                            </span>
                            <span className="min-w-0 flex-1 truncate font-medium">{entry.page.label}</span>
                          </button>
                          <div className="uil-preview-hidden-row-foot">
                            <span
                              className={cx(
                                "uil-preview-mask-chip",
                                entry.source === "local" && "uil-preview-mask-chip-local",
                              )}
                            >
                              {badgeLabel}
                            </span>
                            {canRestoreDirectly && (
                              <button
                                type="button"
                                className="uil-preview-hidden-restore"
                                data-preview-restore-nav={entry.page.k}
                                disabled={isPending}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  void handlePreviewRestoreNav(entry);
                                }}
                              >
                                {restoreLabel}
                              </button>
                            )}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            )}
          </PreviewZone>

          {/* Sidebar Conversation List */}
          <PreviewZone
            regionId="core/navigation.sidebar-conversations"
            activeRegionId={activeRegionId}
            focusedItemId={focusedItemId}
            onSelectZone={onSelectZone}
            className="mt-1 flex flex-col gap-1 border-t border-line pt-2"
          >
            <div className="flex items-center justify-between gap-1 px-2">
              <span className="truncate text-meta font-semibold text-ink">{t("sidebar.persona_chats")}</span>
              <div className="flex shrink-0 items-center gap-0.5">
                {shown(convStatusCountsEntry) && (
                  <button
                    type="button"
                    className="uil-preview-status-counts"
                    data-ui-placement="core/navigation.conversation-status-counts"
                    data-ui-focused={focusedItemId === "core/navigation.conversation-status-counts" ? "true" : undefined}
                    data-ui-ghost={showHidden && convStatusCountsEntry?.visibility === "hidden" ? "true" : undefined}
                    onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-status-counts")}
                  >
                    {t("settings-ui-layout.sample_sidebar_conv_status")}
                  </button>
                )}
                {convActionButtons.map((entry) => (
                  <div
                    key={entry.item.id}
                    data-ui-placement={entry.item.id}
                    data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                    data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
                    onClick={pickItem("core/navigation.sidebar-conversations", entry.item.id)}
                  >
                    <IconButton icon={entry.item.icon} label={t(entry.item.titleKey)} size={22} iconSize={12} onClick={() => {}} />
                  </div>
                ))}
              </div>
            </div>

            <button
              type="button"
              className="uil-preview-nav-row uil-preview-nav-row-active"
              data-ui-placement="protected/sidebar.main-chat"
              data-ui-protected="true"
              data-ui-focused={focusedItemId === "protected/sidebar.main-chat" ? "true" : undefined}
              onClick={pickItem("core/navigation.sidebar-conversations", "protected/sidebar.main-chat")}
            >
              <Icon name="home" size={14} className="shrink-0 text-ink" />
              <span className="min-w-0 flex-1 truncate font-medium text-ink">{t("settings-ui-layout.item_sidebar_main_chat")}</span>
            </button>

            {/* Ordered conversation subsections: Directions & Pinned, Tag Groups, Waiting, Recent */}
            <div
              data-conv-indent={convIndent.anchor}
              data-preview-conv-indent={`${convIndent.heading_units}:${convIndent.row_units}:${convIndent.anchor}`}
              style={convIndentStyle}
              className="flex flex-col gap-1"
            >
            {convSectionEntries.map((sectionEntry) => {
              const isSectionGhost = showHidden && sectionEntry.visibility === "hidden";

              if (sectionEntry.item.id === "core/navigation.conversation-pinned-section") {
                const showDirTodos = shown(convDirectionTodosEntry);
                return (
                  <div
                    key={sectionEntry.item.id}
                    className="flex flex-col gap-px"
                    data-ui-placement={sectionEntry.item.id}
                    data-ui-focused={focusedItemId === sectionEntry.item.id ? "true" : undefined}
                    data-ui-ghost={isSectionGhost ? "true" : undefined}
                    onClick={pickItem("core/navigation.sidebar-conversations", sectionEntry.item.id)}
                  >
                    <div data-conv-heading="" className="flex items-center gap-1 px-2 py-0.5 text-submeta font-semibold text-ink-3">
                      <span className="truncate">{t(orthogonalPins ? "sidebar.pinned_section" : "sidebar.directions")}</span>
                    </div>
                    <div data-conv-rows="" className="flex flex-col gap-px">
                      <div className="sidebar-direction">
                        <div
                          data-conv-leading={showDirTodos ? "" : undefined}
                          data-preview-conv-row="pinned-direction"
                          className={cx("flex items-center rounded-row", showDirTodos ? "pl-1.5 pr-1.5" : "pl-2 pr-1.5")}
                        >
                          {showDirTodos && (
                            <button
                              type="button"
                              className="sidebar-conversation-disclosure flex h-5 shrink-0 items-center justify-center rounded-chip text-ink-3 hover:bg-hover-2 hover:text-ink"
                              data-ui-placement="core/navigation.conversation-direction-todos"
                              data-ui-focused={focusedItemId === "core/navigation.conversation-direction-todos" ? "true" : undefined}
                              data-ui-ghost={showHidden && convDirectionTodosEntry?.visibility === "hidden" ? "true" : undefined}
                              aria-label={t("settings-ui-layout.item_sidebar_conv_direction_todos")}
                              onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-direction-todos")}
                            >
                              <SidebarFoldChevron open size={9} stroke={2.4} />
                            </button>
                          )}
                          <span className="min-w-0 flex-1">
                            <div className={cx("flex items-center gap-2 py-1 text-label text-ink-2", showDirTodos ? "pl-1" : "pl-0")}>
                              {previewDotSlot("uil-preview-dot-working")}
                              <span className="min-w-0 flex-1 truncate">{t("settings-ui-layout.sample_pinned_chat")}</span>
                              {shown(convRowDirectionBadgeEntry) && (
                                <button
                                  type="button"
                                  className="uil-preview-meta-pill"
                                  data-ui-placement="core/navigation.conversation-row-direction-badge"
                                  data-ui-focused={focusedItemId === "core/navigation.conversation-row-direction-badge" ? "true" : undefined}
                                  data-ui-ghost={showHidden && convRowDirectionBadgeEntry?.visibility === "hidden" ? "true" : undefined}
                                  aria-label={t("settings-ui-layout.item_sidebar_conv_row_direction_badge")}
                                  title={t("settings-ui-layout.item_sidebar_conv_row_direction_badge")}
                                  onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-row-direction-badge")}
                                >
                                  <Icon name="target" size={10} stroke={1.9} />
                                </button>
                              )}
                              {shownRowMeta(convRowSecondaryHintsEntry, localRowDisplay.secondaryHints) && (
                                <button
                                  type="button"
                                  className="uil-preview-inline-chip text-status-needs-ink"
                                  data-ui-placement="core/navigation.conversation-row-secondary-hints"
                                  data-ui-focused={focusedItemId === "core/navigation.conversation-row-secondary-hints" ? "true" : undefined}
                                  data-ui-ghost={ghostRowMeta(convRowSecondaryHintsEntry, localRowDisplay.secondaryHints) ? "true" : undefined}
                                  data-local-masked={localMaskedRowMeta(convRowSecondaryHintsEntry, localRowDisplay.secondaryHints) ? "true" : undefined}
                                  title={
                                    localMaskedRowMeta(convRowSecondaryHintsEntry, localRowDisplay.secondaryHints)
                                      ? t("settings-ui-layout.preview_local_row_masked_title")
                                      : undefined
                                  }
                                  onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-row-secondary-hints")}
                                >
                                  {t("settings-ui-layout.sample_pinned_hint")}
                                </button>
                              )}
                            </div>
                          </span>
                        </div>
                        {showDirTodos && (
                          <div
                            className="sidebar-conversation-children flex flex-col gap-px"
                            data-ui-ghost={showHidden && convDirectionTodosEntry?.visibility === "hidden" ? "true" : undefined}
                          >
                            <button
                              type="button"
                              className="uil-preview-subrow"
                              data-ui-placement="core/navigation.conversation-direction-todos"
                              data-ui-focused={focusedItemId === "core/navigation.conversation-direction-todos" ? "true" : undefined}
                              onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-direction-todos")}
                            >
                              <span className="uil-preview-dot uil-preview-dot-needs" aria-hidden="true" />
                              <span className="min-w-0 flex-1 truncate">{t("settings-ui-layout.sample_direction_todo")}</span>
                            </button>
                            {shown(convDirectionDetailsEntry) && (
                              <button
                                type="button"
                                className="uil-preview-view-all py-0.5 pl-1"
                                data-ui-placement="core/navigation.conversation-direction-details"
                                data-ui-focused={focusedItemId === "core/navigation.conversation-direction-details" ? "true" : undefined}
                                data-ui-ghost={showHidden && convDirectionDetailsEntry?.visibility === "hidden" ? "true" : undefined}
                                onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-direction-details")}
                              >
                                <span className="truncate">{t("external-sources.direction_details")}</span>
                                <Icon name="chevronRight" size={9} stroke={2.2} className="shrink-0" />
                              </button>
                            )}
                          </div>
                        )}
                      </div>
                    </div>
                    {!orthogonalPins && (
                      <div data-conv-heading="" className="mt-1 flex items-center gap-1 px-2 py-0.5 text-submeta font-semibold text-ink-3">
                        <span className="truncate">{t("sidebar.pinned_section")}</span>
                      </div>
                    )}
                    <div data-conv-rows="" className="flex flex-col gap-px">
                      <div
                        data-preview-conv-row="pinned-plain"
                        className="flex items-center gap-2 rounded-row px-2 py-1 text-label text-ink-2"
                      >
                        {previewDotSlot("uil-preview-dot-muted")}
                        <span className="min-w-0 flex-1 truncate">{t("settings-ui-layout.sample_pinned_plain_chat")}</span>
                      </div>
                    </div>
                  </div>
                );
              }

              if (sectionEntry.item.id === "core/navigation.conversation-tag-groups") {
                return (
                  <div
                    key={sectionEntry.item.id}
                    className="flex flex-col gap-px"
                    data-ui-placement={sectionEntry.item.id}
                    data-ui-focused={focusedItemId === sectionEntry.item.id ? "true" : undefined}
                    data-ui-ghost={isSectionGhost ? "true" : undefined}
                    onClick={pickItem("core/navigation.sidebar-conversations", sectionEntry.item.id)}
                  >
                    <div data-conv-heading="" className="flex items-center gap-1 px-1 py-0.5">
                      <span className="uil-preview-tag-pill">
                        <span>{t("settings-ui-layout.sample_tag_group_name")}</span>
                        <SidebarFoldChevron open size={8} stroke={2.2} />
                      </span>
                    </div>
                    <div data-conv-rows="" className="relative flex flex-col gap-px">
                      <span
                        aria-hidden="true"
                        style={{
                          position: "absolute",
                          left: "max(1px, calc(var(--conv-row-indent, 12px) - 7px))",
                          top: 3,
                          bottom: 3,
                          width: 2,
                          borderRadius: 1,
                          background: "var(--accent)",
                        }}
                      />
                      <div
                        data-preview-conv-row="tag-group"
                        className="flex items-center gap-2 rounded-row px-2 py-1 text-label text-ink-2"
                      >
                        {previewDotSlot("uil-preview-dot-muted")}
                        <span className="min-w-0 flex-1 truncate">{t("settings-ui-layout.sample_tag_group_chat")}</span>
                      </div>
                    </div>
                  </div>
                );
              }

              if (sectionEntry.item.id === "core/navigation.conversation-waiting-section") {
                return (
                  <div
                    key={sectionEntry.item.id}
                    className="flex flex-col gap-px"
                    data-ui-placement={sectionEntry.item.id}
                    data-ui-focused={focusedItemId === sectionEntry.item.id ? "true" : undefined}
                    data-ui-ghost={isSectionGhost ? "true" : undefined}
                    onClick={pickItem("core/navigation.sidebar-conversations", sectionEntry.item.id)}
                  >
                    <div data-conv-heading="" className="flex items-center gap-1 px-2 py-0.5 text-submeta font-semibold text-ink-3">
                      <span className="truncate">{t("sidebar.waiting_chats")}</span>
                    </div>
                    <div data-conv-rows="" className="flex flex-col gap-px">
                      <div
                        data-preview-conv-row="waiting"
                        className="flex items-center gap-2 rounded-row px-2 py-1 text-label text-ink-2"
                      >
                        {previewDotSlot("uil-preview-dot-needs")}
                        <span className="min-w-0 flex-1 truncate">{t("settings-ui-layout.sample_waiting_chat")}</span>
                      </div>
                    </div>
                  </div>
                );
              }

              if (sectionEntry.item.id === "core/navigation.conversation-recent-section") {
                return (
                  <div
                    key={sectionEntry.item.id}
                    className="flex flex-col gap-px"
                    data-ui-placement={sectionEntry.item.id}
                    data-ui-focused={focusedItemId === sectionEntry.item.id ? "true" : undefined}
                    data-ui-ghost={isSectionGhost ? "true" : undefined}
                    onClick={pickItem("core/navigation.sidebar-conversations", sectionEntry.item.id)}
                  >
                    <div data-conv-heading="" className="flex items-center justify-between gap-1 px-2 py-0.5">
                      <span className="flex min-w-0 items-center gap-1 text-submeta font-semibold text-ink-3">
                        <span className="truncate">{t("sidebar.recent_chats")}</span>
                        <SidebarFoldChevron open size={9} stroke={2.2} />
                      </span>
                      <div className="flex shrink-0 items-center gap-0.5">
                        {shown(convHoverCardEntry) && (
                          <button
                            type="button"
                            className="uil-preview-hover-chip"
                            data-ui-placement="core/navigation.conversation-hover-card"
                            data-ui-focused={focusedItemId === "core/navigation.conversation-hover-card" ? "true" : undefined}
                            data-ui-ghost={showHidden && convHoverCardEntry?.visibility === "hidden" ? "true" : undefined}
                            title={t("settings-ui-layout.item_sidebar_conv_hover_card_desc")}
                            onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-hover-card")}
                          >
                            <Icon name="read" size={10} />
                            <span>{t("settings-ui-layout.item_sidebar_conv_hover_card")}</span>
                          </button>
                        )}
                        <button
                          type="button"
                          className="uil-preview-row-more"
                          data-testid="uil-preview-hover-card-trigger"
                          data-active={activeRegionId === "core/navigation.sidebar-hover-card" ? "true" : undefined}
                          aria-label={t("settings-ui-layout.slot_sidebar_hover_card")}
                          title={t("settings-ui-layout.slot_sidebar_hover_card")}
                          onClick={(e) => {
                            e.stopPropagation();
                            onSelectZone("core/navigation.sidebar-hover-card", e.currentTarget);
                          }}
                        >
                          <Icon name="sliders" size={10} />
                        </button>
                      </div>
                    </div>
                    <div data-conv-rows="" className="flex flex-col gap-px">
                      {shownChats.map((chat, idx) => (
                        <div
                          key={chat.id}
                          data-preview-conv-row={`recent-${chat.id}`}
                          className={cx(
                            "flex items-center gap-2 rounded-row px-2 text-label text-ink-2",
                            sidebarConvRegion.variant === "compact" ? "py-0.5" : "py-1",
                            chat.active && "bg-hover-2 text-ink",
                          )}
                        >
                          {previewDotSlot("uil-preview-dot-muted")}
                          <span className="min-w-0 flex-1 truncate">{chat.title}</span>
                          {idx === 1 && shown(convRowTodoTagEntry) && (
                            <button
                              type="button"
                              className="uil-preview-meta-pill"
                              data-ui-placement="core/navigation.conversation-row-todo-tag"
                              data-ui-focused={focusedItemId === "core/navigation.conversation-row-todo-tag" ? "true" : undefined}
                              data-ui-ghost={showHidden && convRowTodoTagEntry?.visibility === "hidden" ? "true" : undefined}
                              aria-label={t("settings-ui-layout.item_sidebar_conv_row_todo_tag")}
                              onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-row-todo-tag")}
                            >
                              <Icon name="todo" size={10} stroke={2} />
                            </button>
                          )}
                          {idx === 1 && shownRowMeta(convRowMachineEntry, localRowDisplay.machineBadge) && (
                            <button
                              type="button"
                              className="uil-preview-meta-pill"
                              data-ui-placement="core/navigation.conversation-row-machine"
                              data-ui-focused={focusedItemId === "core/navigation.conversation-row-machine" ? "true" : undefined}
                              data-ui-ghost={ghostRowMeta(convRowMachineEntry, localRowDisplay.machineBadge) ? "true" : undefined}
                              data-local-masked={localMaskedRowMeta(convRowMachineEntry, localRowDisplay.machineBadge) ? "true" : undefined}
                              title={
                                localMaskedRowMeta(convRowMachineEntry, localRowDisplay.machineBadge)
                                  ? t("settings-ui-layout.preview_local_row_masked_title")
                                  : undefined
                              }
                              onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-row-machine")}
                            >
                              {t("settings-ui-layout.sample_row_machine")}
                            </button>
                          )}
                          {idx === 2 && shownRowMeta(convRowOriginEntry, localRowDisplay.originMark) && (
                            <button
                              type="button"
                              className="uil-preview-meta-pill"
                              data-ui-placement="core/navigation.conversation-row-origin"
                              data-ui-focused={focusedItemId === "core/navigation.conversation-row-origin" ? "true" : undefined}
                              data-ui-ghost={ghostRowMeta(convRowOriginEntry, localRowDisplay.originMark) ? "true" : undefined}
                              data-local-masked={localMaskedRowMeta(convRowOriginEntry, localRowDisplay.originMark) ? "true" : undefined}
                              aria-label={t("settings-ui-layout.item_sidebar_conv_row_origin")}
                              title={
                                localMaskedRowMeta(convRowOriginEntry, localRowDisplay.originMark)
                                  ? t("settings-ui-layout.preview_local_row_masked_title")
                                  : undefined
                              }
                              onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-row-origin")}
                            >
                              <Icon name="fork" size={10} stroke={2} />
                            </button>
                          )}
                          {chat.active ? (
                            <button
                              type="button"
                              className="uil-preview-row-more"
                              data-testid="uil-preview-conv-menu-trigger"
                              data-active={activeRegionId === "core/navigation.sidebar-conversation-menu" ? "true" : undefined}
                              aria-label={t("settings-ui-layout.slot_sidebar_conv_menu")}
                              title={t("settings-ui-layout.slot_sidebar_conv_menu")}
                              onClick={(e) => {
                                e.stopPropagation();
                                onSelectZone("core/navigation.sidebar-conversation-menu", e.currentTarget);
                              }}
                            >
                              <Icon name="more" size={12} />
                            </button>
                          ) : shownRowMeta(convRowTimestampEntry, localRowDisplay.timestamp) ? (
                            <button
                              type="button"
                              className="uil-preview-inline-chip text-ink-3"
                              data-ui-placement="core/navigation.conversation-row-timestamp"
                              data-ui-focused={focusedItemId === "core/navigation.conversation-row-timestamp" ? "true" : undefined}
                              data-ui-ghost={ghostRowMeta(convRowTimestampEntry, localRowDisplay.timestamp) ? "true" : undefined}
                              data-local-masked={localMaskedRowMeta(convRowTimestampEntry, localRowDisplay.timestamp) ? "true" : undefined}
                              title={
                                localMaskedRowMeta(convRowTimestampEntry, localRowDisplay.timestamp)
                                  ? t("settings-ui-layout.preview_local_row_masked_title")
                                  : undefined
                              }
                              onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-row-timestamp")}
                            >
                              {chat.time}
                            </button>
                          ) : null}
                        </div>
                      ))}
                    </div>
                  </div>
                );
              }
              return null;
            })}

            {localRowMaskCount > 0 && (
              <div className="uil-preview-local-row-mask" data-testid="uil-preview-local-row-mask">
                <Icon name="monitor" size={11} className="shrink-0 text-ink-3" />
                <span className="min-w-0 flex-1 truncate">
                  {t("settings-ui-layout.preview_local_row_mask", { count: localRowMaskCount })}
                </span>
                <button
                  type="button"
                  className="uil-preview-hidden-restore"
                  data-testid="uil-preview-clear-row-masks"
                  onClick={(e) => {
                    e.stopPropagation();
                    handleClearPreviewRowMasks();
                  }}
                >
                  {t("settings-ui-layout.nav_local_clear_btn")}
                </button>
              </div>
            )}

            {shown(convViewAllEntry) && (
              <div data-conv-rows="">
                <button
                  type="button"
                  className="uil-preview-view-all"
                  data-ui-placement="core/navigation.conversation-view-all"
                  data-ui-focused={focusedItemId === "core/navigation.conversation-view-all" ? "true" : undefined}
                  data-ui-ghost={showHidden && convViewAllEntry?.visibility === "hidden" ? "true" : undefined}
                  onClick={pickItem("core/navigation.sidebar-conversations", "core/navigation.conversation-view-all")}
                >
                  <span className="truncate">{t("sidebar.view_all_chats")}</span>
                  <Icon name="chevronRight" size={10} stroke={2.2} className="shrink-0" />
                  <span className="ml-auto shrink-0 tabular-nums">24</span>
                </button>
              </div>
            )}
            </div>
          </PreviewZone>

          {/* Sidebar Agents + History + Terminal */}
          <PreviewZone
            regionId="core/navigation.sidebar-agents"
            activeRegionId={activeRegionId}
            focusedItemId={focusedItemId}
            onSelectZone={onSelectZone}
            className="mt-1.5 flex flex-col gap-1 border-t border-line pt-2"
          >
            {shown(agentsSectionEntry) && (
              <div
                className="flex flex-col gap-0.5"
                data-ui-ghost={showHidden && agentsSectionEntry?.visibility === "hidden" ? "true" : undefined}
              >
                <div className="flex items-center gap-1 px-2">
                  <button
                    type="button"
                    className="flex min-w-0 flex-1 items-center gap-1 rounded-row py-0.5 text-left text-meta font-semibold text-ink hover:text-ink"
                    data-ui-placement="core/navigation.sidebar-agents-section"
                    data-ui-focused={focusedItemId === "core/navigation.sidebar-agents-section" ? "true" : undefined}
                    data-ui-ghost={showHidden && agentsSectionEntry?.visibility === "hidden" ? "true" : undefined}
                    onClick={pickItem("core/navigation.sidebar-agents", "core/navigation.sidebar-agents-section")}
                  >
                    <span className="truncate">Agents</span>
                    <SidebarFoldChevron open size={10} stroke={2.2} className="shrink-0 text-ink-3" />
                  </button>
                  {shown(agentsCountsEntry) && (
                    <button
                      type="button"
                      className="uil-preview-agents-tally"
                      data-ui-placement="core/navigation.sidebar-agents-counts"
                      data-ui-focused={focusedItemId === "core/navigation.sidebar-agents-counts" ? "true" : undefined}
                      data-ui-ghost={showHidden && agentsCountsEntry?.visibility === "hidden" ? "true" : undefined}
                      title={t("settings-ui-layout.item_sidebar_agents_counts")}
                      onClick={pickItem("core/navigation.sidebar-agents", "core/navigation.sidebar-agents-counts")}
                    >
                      <span className="uil-preview-tally-part">
                        <span className="uil-preview-dot uil-preview-dot-needs" aria-hidden="true" />
                        <span>2</span>
                      </span>
                      <span aria-hidden="true">·</span>
                      <span className="uil-preview-tally-part">
                        <span className="uil-preview-dot uil-preview-dot-working" aria-hidden="true" />
                        <span>6</span>
                      </span>
                      <span aria-hidden="true">·</span>
                      <span className="uil-preview-tally-part">
                        <span className="uil-preview-dot uil-preview-dot-done" aria-hidden="true" />
                        <span>3</span>
                      </span>
                    </button>
                  )}
                  {shown(agentsPinnedChipEntry) && (
                    <button
                      type="button"
                      className="uil-preview-agents-chip"
                      data-ui-placement="core/navigation.sidebar-agents-pinned-chip"
                      data-ui-focused={focusedItemId === "core/navigation.sidebar-agents-pinned-chip" ? "true" : undefined}
                      data-ui-ghost={showHidden && agentsPinnedChipEntry?.visibility === "hidden" ? "true" : undefined}
                      title={t("settings-ui-layout.item_sidebar_agents_pinned_chip")}
                      onClick={pickItem("core/navigation.sidebar-agents", "core/navigation.sidebar-agents-pinned-chip")}
                    >
                      <Icon name="pin" size={11} stroke={2} />
                      <span>2</span>
                    </button>
                  )}
                  {markSeenEntry && shown(markSeenEntry) && (
                    <button
                      type="button"
                      className="uil-preview-action-btn"
                      data-ui-placement={markSeenEntry.item.id}
                      data-ui-focused={focusedItemId === markSeenEntry.item.id ? "true" : undefined}
                      data-ui-ghost={markSeenEntry.visibility === "hidden" ? "true" : undefined}
                      aria-label={t(markSeenEntry.item.titleKey)}
                      onClick={pickItem(sidebarAgentsRegion.region.id, markSeenEntry.item.id)}
                    >
                      <Icon name={markSeenEntry.item.icon} size={12} />
                    </button>
                  )}
                  {shown(agentsDisplayEntry) && (
                    <div
                      data-ui-placement="core/navigation.sidebar-agents-display"
                      data-ui-focused={focusedItemId === "core/navigation.sidebar-agents-display" ? "true" : undefined}
                      data-ui-ghost={showHidden && agentsDisplayEntry?.visibility === "hidden" ? "true" : undefined}
                      onClick={pickItem("core/navigation.sidebar-agents", "core/navigation.sidebar-agents-display")}
                    >
                      <IconButton
                        icon="more" label={t("settings-ui-layout.item_sidebar_agents_display")} size={22} iconSize={12}
                        onClick={(e) => {
                          if (!shown(archiveEntry)) return;
                          e.stopPropagation();
                          agentsMenu.open(e);
                        }}
                      />
                      {agentsMenu.anchor && agentsDisplayEntry && archiveEntry && shown(archiveEntry) && (
                        <Menu
                          anchor={agentsMenu.anchor}
                          onClose={agentsMenu.close}
                          items={makeMenuItems(sidebarAgentsRegion.region.id, [agentsDisplayEntry, archiveEntry], onSelectItem, agentsMenu.anchor)}
                        />
                      )}
                    </div>
                  )}
                  {shown(agentsAddEntry) && (
                    <div
                      data-ui-placement="core/navigation.sidebar-agents-add"
                      data-ui-focused={focusedItemId === "core/navigation.sidebar-agents-add" ? "true" : undefined}
                      data-ui-ghost={showHidden && agentsAddEntry?.visibility === "hidden" ? "true" : undefined}
                      onClick={pickItem("core/navigation.sidebar-agents", "core/navigation.sidebar-agents-add")}
                    >
                      <IconButton icon="plus" label={t("settings-ui-layout.item_sidebar_agents_add")} size={22} iconSize={12} onClick={() => {}} />
                    </div>
                  )}
                </div>
                <div className="flex items-center gap-1.5 rounded-row px-2 py-1 text-label text-ink-2">
                  <span className="uil-preview-dot uil-preview-dot-working" aria-hidden="true" />
                  <span className="min-w-0 flex-1 truncate">{t("settings-ui-layout.sample_sidebar_agent_row")}</span>
                  <span className="shrink-0 text-submeta text-ink-3 tabular-nums">1m</span>
                </div>
              </div>
            )}

            {shown(sidebarHistoryEntry) && (
              <button
                type="button"
                className="uil-preview-nav-row"
                data-ui-placement="core/navigation.sidebar-history"
                data-ui-focused={focusedItemId === "core/navigation.sidebar-history" ? "true" : undefined}
                data-ui-ghost={showHidden && sidebarHistoryEntry?.visibility === "hidden" ? "true" : undefined}
                onClick={pickItem("core/navigation.sidebar-agents", "core/navigation.sidebar-history")}
              >
                <Icon name="activity" size={14} className="shrink-0 text-ink-3" />
                <span className="min-w-0 flex-1 truncate">{t("work-entry.title")}</span>
              </button>
            )}

            {shown(sidebarTerminalEntry) && (
              <button
                type="button"
                className="uil-preview-nav-row"
                data-ui-placement="core/navigation.sidebar-terminal"
                data-ui-focused={focusedItemId === "core/navigation.sidebar-terminal" ? "true" : undefined}
                data-ui-ghost={showHidden && sidebarTerminalEntry?.visibility === "hidden" ? "true" : undefined}
                onClick={pickItem("core/navigation.sidebar-agents", "core/navigation.sidebar-terminal")}
              >
                <Icon name="terminal" size={14} className="shrink-0 text-ink-3" />
                <span className="min-w-0 flex-1 truncate">{t("sidebar.nav_shell")}</span>
              </button>
            )}
          </PreviewZone>
        </div>

        {/* Sidebar Footer: Spaces + Model Usage Strip (pure presentational, zero fetches) */}
        <PreviewZone
          regionId="core/navigation.sidebar-footer"
          activeRegionId={activeRegionId}
          focusedItemId={focusedItemId}
          onSelectZone={onSelectZone}
          className="mt-1.5 flex shrink-0 flex-col gap-1 border-t border-line pt-1.5"
        >
          {shown(sidebarSpacesEntry) && (() => {
            const spacesVariant = normalizeSidebarSpacesVariant(sidebarSpacesEntry?.variant);
            const spacesLabel = t("sidebar.spaces");
            const isGhost = showHidden && sidebarSpacesEntry?.visibility === "hidden";
            if (spacesVariant === "icon" || spacesVariant === "icon-badge") {
              const withBadge = spacesVariant === "icon-badge";
              const ariaLabel = withBadge ? `${spacesLabel} (2)` : spacesLabel;
              return (
                <div className="flex items-center">
                  <button
                    type="button"
                    className={cx(
                      "inline-flex items-center justify-center rounded-control text-ink-2 transition-colors hover:bg-hover hover:text-ink",
                      withBadge ? "h-7 gap-1 px-1.5" : "size-7",
                    )}
                    data-ui-placement="core/navigation.sidebar-spaces"
                    data-ui-variant={spacesVariant}
                    data-sidebar-spaces-trigger
                    data-ui-focused={focusedItemId === "core/navigation.sidebar-spaces" ? "true" : undefined}
                    data-ui-ghost={isGhost ? "true" : undefined}
                    aria-label={ariaLabel}
                    title={ariaLabel}
                    onClick={pickItem("core/navigation.sidebar-footer", "core/navigation.sidebar-spaces")}
                  >
                    <Icon name="layers" size={withBadge ? 14 : 15} stroke={1.8} className="shrink-0" />
                    {withBadge && (
                      <span
                        data-spaces-badge
                        className="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-field px-1 text-submeta leading-none font-semibold text-ink-2 tabular-nums"
                      >
                        2
                      </span>
                    )}
                  </button>
                </div>
              );
            }
            return (
              <button
                type="button"
                className="uil-preview-nav-row"
                data-ui-placement="core/navigation.sidebar-spaces"
                data-ui-variant="icon-label"
                data-ui-focused={focusedItemId === "core/navigation.sidebar-spaces" ? "true" : undefined}
                data-ui-ghost={isGhost ? "true" : undefined}
                onClick={pickItem("core/navigation.sidebar-footer", "core/navigation.sidebar-spaces")}
              >
                <Icon name="layers" size={14} className="shrink-0 text-ink-3" />
                <span className="min-w-0 flex-1 truncate">{spacesLabel}</span>
                <span className="shrink-0 text-submeta text-ink-3 tabular-nums">2</span>
              </button>
            );
          })()}
          {shown(sidebarUsageEntry) && (() => {
            const usageVariant = normalizeSidebarUsageVariant(sidebarUsageEntry?.variant);
            const isGhost = showHidden && sidebarUsageEntry?.visibility === "hidden";
            return (
              <div className="flex items-center gap-1">
                {usageVariant === "icon" ? (
                  <button
                    type="button"
                    className="uil-preview-usage-icon-btn"
                    data-ui-placement="core/navigation.sidebar-usage"
                    data-usage-variant="icon"
                    data-ui-variant="icon"
                    data-ui-focused={focusedItemId === "core/navigation.sidebar-usage" ? "true" : undefined}
                    data-ui-ghost={isGhost ? "true" : undefined}
                    aria-label={t("settings-ui-layout.item_sidebar_usage")}
                    title={t("settings-ui-layout.item_sidebar_usage")}
                    onClick={pickItem("core/navigation.sidebar-footer", "core/navigation.sidebar-usage")}
                  >
                    <span className="uil-preview-usage-ring uil-preview-usage-ring-green" aria-hidden="true" />
                  </button>
                ) : usageVariant === "compact" ? (
                  <button
                    type="button"
                    className="uil-preview-usage-strip uil-preview-usage-strip-compact min-w-0 flex-1"
                    data-ui-placement="core/navigation.sidebar-usage"
                    data-usage-variant="compact"
                    data-ui-variant="compact"
                    data-ui-focused={focusedItemId === "core/navigation.sidebar-usage" ? "true" : undefined}
                    data-ui-ghost={isGhost ? "true" : undefined}
                    aria-label={t("settings-ui-layout.item_sidebar_usage")}
                    onClick={pickItem("core/navigation.sidebar-footer", "core/navigation.sidebar-usage")}
                  >
                    <span className="uil-preview-usage-item">
                      <span className="uil-preview-usage-ring uil-preview-usage-ring-green" aria-hidden="true" />
                      <span className="uil-preview-usage-win">7d</span>
                      <span className="uil-preview-usage-pct uil-preview-usage-pct-green">50%</span>
                    </span>
                    <span className="ml-auto shrink-0 text-submeta text-ink-3 tabular-nums">+1</span>
                  </button>
                ) : (
                  <button
                    type="button"
                    className="uil-preview-usage-strip min-w-0 flex-1"
                    data-ui-placement="core/navigation.sidebar-usage"
                    data-usage-variant="summary"
                    data-ui-variant="summary"
                    data-ui-focused={focusedItemId === "core/navigation.sidebar-usage" ? "true" : undefined}
                    data-ui-ghost={isGhost ? "true" : undefined}
                    aria-label={t("settings-ui-layout.item_sidebar_usage")}
                    onClick={pickItem("core/navigation.sidebar-footer", "core/navigation.sidebar-usage")}
                  >
                    <span className="uil-preview-usage-item">
                      <span className="uil-preview-usage-ring uil-preview-usage-ring-green" aria-hidden="true" />
                      <span className="uil-preview-usage-name">Codex</span>
                      <span className="uil-preview-usage-win">7d</span>
                      <span className="uil-preview-usage-pct uil-preview-usage-pct-green">50%</span>
                    </span>
                    <span className="uil-preview-usage-sep" aria-hidden="true" />
                    <span className="uil-preview-usage-item">
                      <span className="uil-preview-usage-ring uil-preview-usage-ring-orange" aria-hidden="true" />
                      <span className="uil-preview-usage-name">Antigravity</span>
                      <span className="uil-preview-usage-win">7d</span>
                      <span className="uil-preview-usage-pct uil-preview-usage-pct-orange">47%</span>
                    </span>
                  </button>
                )}
                <button
                  type="button"
                  className="uil-preview-row-more shrink-0"
                  data-testid="uil-preview-usage-popover-trigger"
                  data-active={activeRegionId === "core/usage.popover" ? "true" : undefined}
                  aria-label={t("settings-ui-layout.slot_usage_popover")}
                  title={t("settings-ui-layout.slot_usage_popover")}
                  onClick={(e) => {
                    e.stopPropagation();
                    onSelectZone("core/usage.popover", e.currentTarget);
                  }}
                >
                  <Icon name="sliders" size={11} />
                </button>
              </div>
            );
          })()}
        </PreviewZone>
      </div>
    </div>
  );
}
