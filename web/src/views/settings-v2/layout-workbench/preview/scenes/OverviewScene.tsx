// Pure Overview preview scene (`core/overview.header` + live `core/overview.cards-and-sections`; lazy-loaded).
import { t } from "../../../../../i18n";
import { Icon } from "../../../../../ui/icons";
import { createPickItem, PreviewZone, type PreviewSceneCommonProps } from "../previewShared";

function overviewMetricKeyFor(id: string): string {
  switch (id) {
    case "core/overview.computers":
      return "settings-ui-layout.sample_overview_computers_metric";
    case "core/overview.tokens":
      return "settings-ui-layout.sample_overview_tokens_metric";
    case "core/overview.knowledge":
      return "settings-ui-layout.sample_overview_knowledge_metric";
    default:
      return "settings-ui-layout.sample_overview_persona_metric";
  }
}

export function OverviewScene({
  regionsById,
  activeRegionId,
  focusedItemId,
  showHidden,
  onSelectZone,
  onSelectItem,
}: PreviewSceneCommonProps) {
  const overviewHeaderRegion = regionsById.get("core/overview.header")!;
  const overviewCardsRegion = regionsById.get("core/overview.cards-and-sections")!;
  const pickItem = createPickItem(onSelectItem);

  const visibleOverviewCards = overviewCardsRegion.items.filter(
    (entry) => entry.visibility !== "hidden" || showHidden,
  );

  return (
    <div className="uil-real-overview-pane" data-testid="uil-preview-overview">
      <PreviewZone
        regionId="core/overview.header"
        activeRegionId={activeRegionId}
        focusedItemId={focusedItemId}
        onSelectZone={onSelectZone}
        className="uil-real-overview-head flex flex-wrap items-center justify-between gap-2"
      >
        <div className="flex min-w-0 flex-col gap-0.5">
          <h3 className="m-0 text-base font-semibold text-ink">{t("settings-ui-layout.overview_preview_greeting")}</h3>
          <p className="m-0 text-label text-ink-2">{t("settings-ui-layout.overview_preview_summary")}</p>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          {overviewHeaderRegion.items
            .filter((e) => e.visibility !== "hidden" || showHidden)
            .map((entry) => (
              <button
                key={entry.item.id}
                type="button"
                className="uil-preview-action-btn"
                data-ui-placement={entry.item.id}
                data-ui-protected={entry.item.hostProtected ? "true" : undefined}
                data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
                onClick={pickItem("core/overview.header", entry.item.id)}
              >
                <Icon name={entry.item.icon} size={12} />
                <span>{t(entry.item.titleKey)}</span>
              </button>
            ))}
        </div>
      </PreviewZone>
      <PreviewZone
        regionId="core/overview.cards-and-sections"
        activeRegionId={activeRegionId}
        focusedItemId={focusedItemId}
        onSelectZone={onSelectZone}
        className="uil-overview-cards-grid"
      >
        {visibleOverviewCards.length === 0 ? (
          <div className="uil-overview-preview-empty">{t("settings-ui-layout.overview_preview_empty")}</div>
        ) : (
          visibleOverviewCards.map((entry) => (
            <button
              key={entry.item.id}
              type="button"
              className="uil-overview-preview-card"
              data-ui-placement={entry.item.id}
              data-overview-preview-card={entry.item.id}
              data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
              data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/overview.cards-and-sections", entry.item.id)}
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 items-center gap-2">
                  <Icon name={entry.item.icon} size={14} className="shrink-0 text-ink-2" />
                  <span className="truncate text-meta font-semibold text-ink">{t(entry.item.titleKey)}</span>
                </div>
                <Icon name="chevronRight" size={12} className="shrink-0 text-ink-3" />
              </div>
              <div className="text-label font-medium text-ink-2">{t(overviewMetricKeyFor(entry.item.id))}</div>
              <div className="text-submeta text-ink-3">{t(entry.item.descKey)}</div>
            </button>
          ))
        )}
      </PreviewZone>
    </div>
  );
}
