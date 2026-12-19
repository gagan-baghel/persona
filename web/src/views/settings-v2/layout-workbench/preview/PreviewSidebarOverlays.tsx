// Pure Sidebar floating preview overlays (Hover Card, Usage Popover, Conversation Context Menu).
// Lazy-loaded only when the user focuses one of these overlay regions on the Chat canvas.
import { t } from "../../../../i18n";
import type { UIPlacementFormFactor } from "../../../../lib/ui-placements-projection";
import { IconButton, cx } from "../../../../ui/atoms";
import { Icon } from "../../../../ui/icons";
import type { ResolvedWorkbenchRegion } from "../../interface-layout-model";
import { createPickItem, entryOf, isEntryShown, PreviewZone } from "./previewShared";

export interface PreviewSidebarOverlaysProps {
  formFactor: UIPlacementFormFactor;
  sidebarAsRail: boolean;
  regionsById: ReadonlyMap<string, ResolvedWorkbenchRegion>;
  activeRegionId: string;
  focusedItemId: string | null;
  showHidden: boolean;
  onSelectZone: (regionId: string, anchor: HTMLElement | null) => void;
  onSelectItem: (regionId: string, itemId: string, anchor: HTMLElement | null) => void;
}

function hoverDetailSampleText(id: string): string {
  switch (id) {
    case "core/navigation.hover-activity":
      return t("settings-ui-layout.sample_hover_activity");
    case "core/navigation.hover-machine":
      return t("settings-ui-layout.sample_row_machine");
    case "core/navigation.hover-workspace":
      return "~/workspace/persona";
    case "core/navigation.hover-branch":
      return "feat/ui-placements";
    case "core/navigation.hover-source":
      return t("settings-ui-layout.sample_hover_source");
    case "core/navigation.hover-todo":
      return t("settings-ui-layout.sample_direction_todo");
    default:
      return "";
  }
}

export function PreviewSidebarOverlays({
  formFactor,
  sidebarAsRail,
  regionsById,
  activeRegionId,
  focusedItemId,
  showHidden,
  onSelectZone,
  onSelectItem,
}: PreviewSidebarOverlaysProps) {
  const pickItem = createPickItem(onSelectItem);
  const shown = (entry: ReturnType<typeof entryOf>) => isEntryShown(entry, showHidden);

  if (activeRegionId === "core/navigation.sidebar-hover-card") {
    const sidebarHoverCardRegion = regionsById.get("core/navigation.sidebar-hover-card")!;
    const hoverPreviewEntry = entryOf(sidebarHoverCardRegion, "core/navigation.hover-preview");
    const hoverChipsEntry = entryOf(sidebarHoverCardRegion, "core/navigation.hover-chips");
    const hoverDetailEntries = sidebarHoverCardRegion.items.filter(
      (e) =>
        (e.item.id === "core/navigation.hover-activity" ||
          e.item.id === "core/navigation.hover-machine" ||
          e.item.id === "core/navigation.hover-workspace" ||
          e.item.id === "core/navigation.hover-branch" ||
          e.item.id === "core/navigation.hover-source" ||
          e.item.id === "core/navigation.hover-todo") &&
        shown(e),
    );
    return (
      <PreviewZone
        regionId="core/navigation.sidebar-hover-card"
        activeRegionId={activeRegionId}
        focusedItemId={focusedItemId}
        onSelectZone={onSelectZone}
        className={cx(
          "uil-hover-card-preview",
          formFactor === "compact" && "uil-hover-card-preview-phone",
          sidebarAsRail && formFactor === "regular" && "uil-hover-card-preview-rail",
        )}
      >
        <div className="uil-hover-card-preview-box" data-testid="uil-preview-hover-card">
          <button
            type="button"
            className="uil-hover-card-title"
            data-ui-placement="protected/hover-card.title"
            data-ui-protected="true"
            data-ui-focused={focusedItemId === "protected/hover-card.title" ? "true" : undefined}
            onClick={pickItem("core/navigation.sidebar-hover-card", "protected/hover-card.title")}
          >
            {t("settings-ui-layout.sample_header_title")}
          </button>
          {shown(hoverPreviewEntry) && (
            <button
              type="button"
              className="uil-hover-card-preview-text"
              data-ui-placement="core/navigation.hover-preview"
              data-ui-focused={focusedItemId === "core/navigation.hover-preview" ? "true" : undefined}
              data-ui-ghost={showHidden && hoverPreviewEntry?.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/navigation.sidebar-hover-card", "core/navigation.hover-preview")}
            >
              {t("settings-ui-layout.sample_hover_preview")}
            </button>
          )}
          {shown(hoverChipsEntry) && (
            <button
              type="button"
              className="uil-hover-card-chips"
              data-ui-placement="core/navigation.hover-chips"
              data-ui-focused={focusedItemId === "core/navigation.hover-chips" ? "true" : undefined}
              data-ui-ghost={showHidden && hoverChipsEntry?.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/navigation.sidebar-hover-card", "core/navigation.hover-chips")}
            >
              <span className="uil-hover-card-chip">
                <span className="uil-preview-dot uil-preview-dot-working" aria-hidden="true" />
                <span>{t("settings-ui-layout.sample_hover_status")}</span>
              </span>
              <span className="uil-hover-card-chip">Claude Code</span>
              <span className="uil-hover-card-chip">Sonnet 4.5</span>
            </button>
          )}
          {hoverDetailEntries.length > 0 && (
            <div className="uil-hover-card-details" data-testid="uil-preview-hover-details">
              {hoverDetailEntries.map((entry) => (
                <button
                  key={entry.item.id}
                  type="button"
                  className="uil-hover-card-detail-row"
                  data-ui-placement={entry.item.id}
                  data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                  data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
                  onClick={pickItem("core/navigation.sidebar-hover-card", entry.item.id)}
                >
                  <Icon name={entry.item.icon} size={12} className="shrink-0 text-ink-3" />
                  <span className="min-w-0 flex-1 truncate">{hoverDetailSampleText(entry.item.id)}</span>
                </button>
              ))}
            </div>
          )}
        </div>
      </PreviewZone>
    );
  }

  if (activeRegionId === "core/usage.popover") {
    const usagePopoverRegion = regionsById.get("core/usage.popover")!;
    const usageHeaderEntries = usagePopoverRegion.items.filter(
      (e) =>
        (e.item.id === "core/usage.refresh" ||
          e.item.id === "core/usage.scale-toggle" ||
          e.item.id === "core/usage.view-toggle") &&
        shown(e),
    );
    const usagePinnedBarEntry = entryOf(usagePopoverRegion, "core/usage.pinned-bar");
    const usageTimelineEntry = entryOf(usagePopoverRegion, "core/usage.reset-timeline");
    const usageUnconnectedEntry = entryOf(usagePopoverRegion, "core/usage.unconnected");

    return (
      <PreviewZone
        regionId="core/usage.popover"
        activeRegionId={activeRegionId}
        focusedItemId={focusedItemId}
        onSelectZone={onSelectZone}
        className={cx(
          "uil-usage-popover-preview",
          formFactor === "compact" && "uil-usage-popover-preview-phone",
          sidebarAsRail && formFactor === "regular" && "uil-usage-popover-preview-rail",
        )}
      >
        <div className="uil-usage-popover-card" data-testid="uil-preview-usage-popover">
          <div className="uil-usage-pop-head">
            <span className="truncate text-meta font-semibold text-ink">{t("usage.title")}</span>
            <div className="flex shrink-0 items-center gap-1">
              {usageHeaderEntries.map((entry) => {
                const ghost = showHidden && entry.visibility === "hidden";
                if (entry.item.id === "core/usage.refresh") {
                  return (
                    <div
                      key={entry.item.id}
                      data-ui-placement={entry.item.id}
                      data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                      data-ui-ghost={ghost ? "true" : undefined}
                      onClick={pickItem("core/usage.popover", entry.item.id)}
                    >
                      <IconButton icon="retry" size={22} iconSize={12} label={t("usage.refresh_now")} onClick={() => {}} />
                    </div>
                  );
                }
                if (entry.item.id === "core/usage.scale-toggle") {
                  return (
                    <button
                      key={entry.item.id}
                      type="button"
                      className="uil-usage-pop-seg"
                      data-ui-placement={entry.item.id}
                      data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                      data-ui-ghost={ghost ? "true" : undefined}
                      onClick={pickItem("core/usage.popover", entry.item.id)}
                    >
                      <span className="uil-usage-pop-seg-active">{t("usage.scale_remaining")}</span>
                      <span>{t("usage.scale_used")}</span>
                    </button>
                  );
                }
                if (entry.item.id === "core/usage.view-toggle") {
                  return (
                    <button
                      key={entry.item.id}
                      type="button"
                      className="uil-usage-pop-seg"
                      data-ui-placement={entry.item.id}
                      data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                      data-ui-ghost={ghost ? "true" : undefined}
                      onClick={pickItem("core/usage.popover", entry.item.id)}
                    >
                      <span className="uil-usage-pop-seg-active">{t("usage.view_cards")}</span>
                      <span>{t("usage.view_table")}</span>
                    </button>
                  );
                }
                return null;
              })}
            </div>
          </div>

          {shown(usagePinnedBarEntry) && (
            <button
              type="button"
              className="uil-usage-pop-pinned"
              data-ui-placement="core/usage.pinned-bar"
              data-ui-focused={focusedItemId === "core/usage.pinned-bar" ? "true" : undefined}
              data-ui-ghost={showHidden && usagePinnedBarEntry?.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/usage.popover", "core/usage.pinned-bar")}
            >
              <span className="truncate text-ink-3">{t("usage.pinned_summary", { count: 2 })}</span>
              <span className="shrink-0 font-medium text-accent-ink">{t("usage.reset_pinned")}</span>
            </button>
          )}

          <div className="uil-usage-pop-sample-provider">
            <div className="flex items-center justify-between gap-2 text-label font-medium text-ink">
              <span>Codex</span>
              <span className="text-submeta tabular-nums text-green">50%</span>
            </div>
            <div className="uil-usage-pop-bar">
              <span className="uil-usage-pop-bar-fill" />
            </div>
          </div>

          {(shown(usageTimelineEntry) || shown(usageUnconnectedEntry)) && (
            <div className="uil-usage-pop-footer">
              {shown(usageTimelineEntry) && (
                <button
                  type="button"
                  className="uil-usage-pop-disclosure"
                  data-ui-placement="core/usage.reset-timeline"
                  data-ui-focused={focusedItemId === "core/usage.reset-timeline" ? "true" : undefined}
                  data-ui-ghost={showHidden && usageTimelineEntry?.visibility === "hidden" ? "true" : undefined}
                  onClick={pickItem("core/usage.popover", "core/usage.reset-timeline")}
                >
                  <Icon name="clock" size={12} className="shrink-0 text-ink-3" />
                  <span className="min-w-0 flex-1 truncate">{t("usage.timeline_title")}</span>
                  <span className="shrink-0 text-submeta text-ink-3 tabular-nums">5h · 2h</span>
                  <Icon name="chevronRight" size={10} className="shrink-0 text-ink-3" />
                </button>
              )}
              {shown(usageUnconnectedEntry) && (
                <button
                  type="button"
                  className="uil-usage-pop-disclosure"
                  data-ui-placement="core/usage.unconnected"
                  data-ui-focused={focusedItemId === "core/usage.unconnected" ? "true" : undefined}
                  data-ui-ghost={showHidden && usageUnconnectedEntry?.visibility === "hidden" ? "true" : undefined}
                  onClick={pickItem("core/usage.popover", "core/usage.unconnected")}
                >
                  <Icon name="link" size={12} className="shrink-0 text-ink-3" />
                  <span className="min-w-0 flex-1 truncate">{t("usage.unconnected_title")}</span>
                  <span className="shrink-0 rounded-chip bg-inset px-1.5 text-submeta text-ink-3 tabular-nums">2</span>
                  <Icon name="chevronRight" size={10} className="shrink-0 text-ink-3" />
                </button>
              )}
            </div>
          )}
        </div>
      </PreviewZone>
    );
  }

  if (activeRegionId === "core/navigation.sidebar-conversation-menu") {
    const sidebarConvMenuRegion = regionsById.get("core/navigation.sidebar-conversation-menu")!;
    const convMenuPinned = sidebarConvMenuRegion.items.filter((e) => e.visibility === "pinned");
    const convMenuMore = sidebarConvMenuRegion.items.filter((e) => e.visibility === "more");
    const convMenuHidden = showHidden ? sidebarConvMenuRegion.items.filter((e) => e.visibility === "hidden") : [];
    const convMenuVisibleEntries = [...convMenuPinned, ...convMenuMore, ...convMenuHidden];

    return (
      <PreviewZone
        regionId="core/navigation.sidebar-conversation-menu"
        activeRegionId={activeRegionId}
        focusedItemId={focusedItemId}
        onSelectZone={onSelectZone}
        className={cx(
          "uil-conv-menu-preview",
          formFactor === "compact" && "uil-conv-menu-preview-phone",
          sidebarAsRail && formFactor === "regular" && "uil-conv-menu-preview-rail",
        )}
      >
        <div className="uil-conv-menu-preview-card" data-testid="uil-preview-conv-menu">
          {convMenuVisibleEntries.length === 0 ? (
            <div className="uil-conv-menu-preview-empty">{t("settings-ui-layout.conv_menu_preview_empty")}</div>
          ) : (
            convMenuVisibleEntries.map((entry, idx) => {
              const dividerBefore =
                (convMenuPinned.length > 0 && idx === convMenuPinned.length) ||
                (convMenuHidden.length > 0 && idx === convMenuPinned.length + convMenuMore.length) ||
                (idx > 0 && entry.item.id === "core/navigation.conversation-delete");
              const isDanger = entry.item.id === "core/navigation.conversation-delete";
              return (
                <div key={entry.item.id}>
                  {dividerBefore && <div className="uil-conv-menu-preview-div" aria-hidden="true" />}
                  <button
                    type="button"
                    className={cx("uil-conv-menu-preview-row", isDanger && "uil-conv-menu-preview-danger")}
                    data-ui-placement={entry.item.id}
                    data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                    data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
                    onClick={pickItem("core/navigation.sidebar-conversation-menu", entry.item.id)}
                  >
                    <Icon name={entry.item.icon} size={13} className="shrink-0" />
                    <span className="min-w-0 flex-1 truncate">{t(entry.item.titleKey)}</span>
                  </button>
                </div>
              );
            })
          )}
        </div>
      </PreviewZone>
    );
  }

  return null;
}
