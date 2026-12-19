// Assistant-Private Saved Prompts body shared between the Feed card and Fullscreen Inspector.
import { useState } from "react";
import { t } from "../../../i18n";
import type { UIPlacementVisibility } from "../../../lib/ui-placements-wire";
import { Icon } from "../../../ui/icons";
import type { ResolvedSavedPromptPlacement } from "../interface-layout-model";
import type { WorkbenchController } from "./useWorkbenchController";
import {
  formatManagementLinkText,
  SAVED_PROMPTS_MANAGEMENT_LINK,
} from "./workbenchFormatters";

const PRIVATE_MODES: readonly UIPlacementVisibility[] = ["pinned", "more", "hidden"];

export interface PrivateSavedPromptsEditorProps {
  compact: boolean;
  onlyHidden?: boolean;
  controller: WorkbenchController;
}

export function PrivateSavedPromptsEditor({
  compact,
  onlyHidden = false,
  controller,
}: PrivateSavedPromptsEditorProps) {
  const { navigation, layout, status, edits } = controller;
  const { deckFilter, jumpToManagement } = navigation;
  const { assistantName, privateReadOnlyReason, privateResolved } = layout;
  const { canWritePrivate, privateConflictNotice, dismissPrivateConflict } = status;
  const { handlePrivateVisibilityChange, handlePrivateReorder, handlePrivateMoveItem } = edits;

  const [dragId, setDragId] = useState<string | null>(null);
  const [dropTarget, setDropTarget] = useState<{ id: string; pos: "before" | "after" } | null>(null);

  const showOnlyHidden = onlyHidden || (compact && deckFilter === "hidden");
  const visibleItems = showOnlyHidden
    ? privateResolved.items.filter((entry) => entry.visibility === "hidden")
    : privateResolved.items;

  const renderPromptRow = (entry: ResolvedSavedPromptPlacement) => {
    const isLive = entry.source === "live";
    const isDraggable = isLive && canWritePrivate && privateResolved.liveEntryIds.length > 1;
    const isDragging = dragId === entry.id;
    const dropPos = dropTarget?.id === entry.id ? dropTarget.pos : undefined;
    const displayLabel = entry.name ? `/${entry.name}` : t("settings-ui-layout.private_loading_prompt");

    return (
      <div
        key={entry.id}
        role="listitem"
        draggable={isDraggable}
        className="uil-linear-row"
        data-deck-row={entry.id}
        data-private-prompt-row={entry.promptId}
        data-entry-source={entry.source}
        data-dragging={isDragging ? "true" : undefined}
        data-drop-pos={dropPos}
        onDragStart={(e) => {
          if (!isDraggable) return;
          setDragId(entry.id);
          e.dataTransfer.effectAllowed = "move";
          e.dataTransfer.setData("text/plain", entry.id);
        }}
        onDragOver={(e) => {
          if (!isDraggable || !dragId || dragId === entry.id) return;
          e.preventDefault();
          e.dataTransfer.dropEffect = "move";
          const rect = e.currentTarget.getBoundingClientRect();
          const pos: "before" | "after" = e.clientY < rect.top + rect.height / 2 ? "before" : "after";
          setDropTarget((prev) => (prev && prev.id === entry.id && prev.pos === pos ? prev : { id: entry.id, pos }));
        }}
        onDrop={(e) => {
          if (!isDraggable) return;
          e.preventDefault();
          const sourceId = dragId || e.dataTransfer.getData("text/plain");
          if (sourceId && sourceId !== entry.id) {
            handlePrivateMoveItem(sourceId, entry.id, dropPos ?? "before");
          }
          setDragId(null);
          setDropTarget(null);
        }}
        onDragEnd={() => {
          setDragId(null);
          setDropTarget(null);
        }}
      >
        <div className="uil-linear-main" title={entry.text || displayLabel}>
          <button
            type="button"
            className="uil-drag-handle"
            disabled={!isDraggable}
            aria-label={t("settings-ui-layout.drag_reorder_hint")}
            title={t("settings-ui-layout.drag_reorder_hint")}
            onKeyDown={(e) => {
              if (!isDraggable) return;
              if (e.key === "ArrowUp") {
                e.preventDefault();
                handlePrivateReorder(entry.id, -1);
              } else if (e.key === "ArrowDown") {
                e.preventDefault();
                handlePrivateReorder(entry.id, 1);
              }
            }}
          >
            <Icon name="grip" size={12} />
          </button>
          <span className="uil-linear-icon">
            <Icon name="spark" size={14} stroke={1.85} />
          </span>
          <span className="uil-linear-name">{displayLabel}</span>
          {!compact && entry.text && <span className="uil-linear-sub">{entry.text}</span>}
        </div>

        <div className="uil-linear-state">
          <div
            className="uil-seg uil-seg-compact"
            data-disabled={!canWritePrivate ? "true" : undefined}
            role="group"
            aria-label={displayLabel}
          >
            {PRIVATE_MODES.map((mode) => (
              <button
                key={mode}
                type="button"
                className="uil-seg-btn"
                disabled={!canWritePrivate}
                data-vis-btn={`${entry.id}:${mode}`}
                aria-pressed={entry.visibility === mode}
                onClick={() => handlePrivateVisibilityChange(entry, mode)}
              >
                {t(`settings-ui-layout.vis_${mode}`)}
              </button>
            ))}
          </div>
        </div>
      </div>
    );
  };

  const pinnedList: ResolvedSavedPromptPlacement[] = [];
  const moreList: ResolvedSavedPromptPlacement[] = [];
  const hiddenList: ResolvedSavedPromptPlacement[] = [];
  for (const entry of visibleItems) {
    if (entry.visibility === "pinned") pinnedList.push(entry);
    else if (entry.visibility === "more") moreList.push(entry);
    else hiddenList.push(entry);
  }
  const sections = [
    { key: "pinned", label: t("settings-ui-layout.section_exposed"), items: pinnedList },
    { key: "more", label: t("settings-ui-layout.section_in_more"), items: moreList },
    { key: "hidden", label: t("settings-ui-layout.section_hidden"), items: hiddenList },
  ].filter((sec) => sec.items.length > 0);

  return (
    <>
      <p className="uil-private-desc">
        {t("settings-ui-layout.private_saved_prompts_desc", { assistant: assistantName })}
      </p>

      {privateReadOnlyReason === "unsupported" && (
        <div className="uil-private-banner" role="status" data-testid="uil-private-readonly-banner" data-reason="unsupported">
          <Icon name="info" size={13} className="shrink-0 text-ink-2" />
          <span>{t("settings-ui-layout.private_readonly_unsupported", { assistant: assistantName })}</span>
        </div>
      )}
      {privateReadOnlyReason === "owner_unavailable" && (
        <div className="uil-private-banner" role="status" data-testid="uil-private-readonly-banner" data-reason="owner_unavailable">
          <Icon name="warning" size={13} className="shrink-0 text-orange" />
          <span>{t("settings-ui-layout.private_readonly_offline", { assistant: assistantName })}</span>
        </div>
      )}
      {privateConflictNotice && (
        <div className="uil-private-banner" role="status" data-testid="uil-private-conflict-banner">
          <Icon name="info" size={13} className="shrink-0 text-accent-ink" />
          <span>{privateConflictNotice}</span>
          <button type="button" className="uil-subtle-btn ml-auto" onClick={dismissPrivateConflict}>
            {t("settings-ui-layout.popover_close")}
          </button>
        </div>
      )}

      <div className="uil-list-section" data-testid="uil-private-saved-prompts-list">
        {visibleItems.length === 0 ? (
          <div className="uil-private-empty" data-testid="uil-private-saved-prompts-empty">
            <span>
              {showOnlyHidden
                ? t("settings-ui-layout.filter_empty")
                : t("settings-ui-layout.private_empty", { assistant: assistantName })}
            </span>
            {!showOnlyHidden && (
              <button
                type="button"
                className="uil-setting-link"
                data-jump-setting="skills"
                onClick={() =>
                  jumpToManagement(SAVED_PROMPTS_MANAGEMENT_LINK, t("settings-ui-layout.slot_composer_saved_prompts"))
                }
              >
                <span>{formatManagementLinkText(SAVED_PROMPTS_MANAGEMENT_LINK, assistantName, false)}</span>
                <Icon name="arrowUpRight" size={11} stroke={2} />
              </button>
            )}
          </div>
        ) : (
          <div className="uil-nav-groups" data-testid="uil-private-action-sections">
            {sections.map((sec) => (
              <div key={sec.key} className="uil-nav-group-sec" data-action-section={sec.key}>
                <div className="uil-nav-group-head">
                  <span className="uil-nav-group-name">{sec.label}</span>
                  <span className="uil-nav-group-count">{sec.items.length}</span>
                </div>
                <div className="uil-linear-list" role="list">
                  {sec.items.map(renderPromptRow)}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </>
  );
}
