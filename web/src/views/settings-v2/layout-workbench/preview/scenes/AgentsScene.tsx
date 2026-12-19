// Pure Agents & Workspaces preview scene (lazy-loaded on scene selection).
import { t } from "../../../../../i18n";
import { Icon } from "../../../../../ui/icons";
import type { ResolvedWorkbenchRegion } from "../../../interface-layout-model";
import { createPickItem, PreviewZone, type PreviewSceneCommonProps } from "../previewShared";

const AGENT_SCENE_REGION_IDS = [
  "core/agents.directory-actions",
  "core/agents.row-menu",
  "core/agents.worktree-actions",
  "core/agents.history-actions",
  "core/agents.workspace-board-toolbar",
] as const;

export function AgentsScene({
  regionsById,
  activeRegionId,
  focusedItemId,
  showHidden,
  onSelectZone,
  onSelectItem,
}: PreviewSceneCommonProps) {
  const pickItem = createPickItem(onSelectItem);

  const renderAgentsChipGroup = (region: ResolvedWorkbenchRegion | undefined) => {
    if (!region) return null;
    const shown = region.items.filter((e) => e.visibility !== "hidden" || showHidden);
    return (
      <PreviewZone
        key={region.region.id}
        regionId={region.region.id}
        activeRegionId={activeRegionId}
        focusedItemId={focusedItemId}
        onSelectZone={onSelectZone}
        className="flex flex-col gap-1.5 rounded-card border border-line bg-surface p-3 shadow-card"
      >
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-1.5 text-label font-semibold text-ink">
            <Icon name={region.region.icon} size={13} className="shrink-0 text-ink-3" />
            <span>{t(region.region.titleKey)}</span>
          </div>
          <span className="text-submeta text-ink-3 tabular-nums">{shown.length}</span>
        </div>
        <div className="flex flex-wrap items-center gap-1">
          {shown.map((entry) => (
            <button
              key={entry.item.id}
              type="button"
              className="uil-preview-action-btn"
              data-ui-placement={entry.item.id}
              data-ui-protected={entry.item.hostProtected ? "true" : undefined}
              data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
              data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem(region.region.id, entry.item.id)}
            >
              <Icon name={entry.item.icon} size={12} />
              <span>{t(entry.item.titleKey)}</span>
            </button>
          ))}
        </div>
      </PreviewZone>
    );
  };

  return (
    <div className="uil-real-inbox-pane" data-testid="uil-preview-agents">
      <div className="flex flex-col gap-2.5 overflow-y-auto">
        {AGENT_SCENE_REGION_IDS.map((regionId) => renderAgentsChipGroup(regionsById.get(regionId)))}
      </div>
    </div>
  );
}
