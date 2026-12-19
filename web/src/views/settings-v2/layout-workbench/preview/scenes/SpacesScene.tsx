// Pure Spaces preview scene (`core/projects.spaces-actions`; lazy-loaded).
// Mirrors Space.tsx + SpacePage.tsx header actions, linked tasks bar, and Space Notes card with zero network side effects.
import "../../styles/scenes-secondary.css";
import { t } from "../../../../../i18n";
import { IconButton, Menu, useMenu } from "../../../../../ui/atoms";
import { Icon } from "../../../../../ui/icons";
import {
  createPickItem,
  makeMenuItems,
  PreviewZone,
  visibleForBar,
  type PreviewSceneCommonProps,
} from "../previewShared";

const REGION_ID = "core/projects.spaces-actions";
const HEADER_IDS = new Set([
  "core/projects.space-history",
  "core/projects.space-new-chat",
  "core/projects.space-refresh",
  "core/projects.space-pin",
  "core/projects.space-mute",
  "core/projects.space-archive",
]);
const TODO_IDS = new Set([
  "core/projects.space-link-todo",
  "core/projects.space-unlink-todo",
]);
const EDIT_README_ID = "core/projects.space-edit-readme";

export function SpacesScene({
  formFactor,
  regionsById,
  activeRegionId,
  focusedItemId,
  showHidden,
  onSelectZone,
  onSelectItem,
}: PreviewSceneCommonProps) {
  const moreMenu = useMenu();
  const region = regionsById.get(REGION_ID)!;
  const pickItem = createPickItem(onSelectItem);

  const fullSplit = visibleForBar(region.items, showHidden, region.limit);
  const headerExposed = fullSplit.exposed.filter((e) => HEADER_IDS.has(e.item.id));
  const todoExposed = fullSplit.exposed.filter((e) => TODO_IDS.has(e.item.id));
  const editReadmeEntry = fullSplit.exposed.find((e) => e.item.id === EDIT_README_ID);
  const moreItems = makeMenuItems(REGION_ID, fullSplit.overflow, onSelectItem, moreMenu.anchor).map((item) =>
    item.key === "core/projects.space-archive" ? { ...item, danger: true } : item,
  );

  const isCompact = formFactor === "compact";

  return (
    <div className="uil-sec-shell" data-testid="uil-preview-spaces" data-compact={isCompact ? "true" : undefined}>
      <PreviewZone
        regionId={REGION_ID}
        activeRegionId={activeRegionId}
        focusedItemId={focusedItemId}
        onSelectZone={onSelectZone}
        className="uil-sec-zone-fill"
      >
        <header className="uil-sec-header">
          <div className="uil-sec-header-title-wrap">
            <span className="uil-sec-header-icon">
              <Icon name="layers" size={14} />
            </span>
            <h3 className="uil-sec-header-title">{t("settings-ui-layout.sample_spaces_title")}</h3>
          </div>

          <div className="uil-sec-toolbar" data-testid="uil-spaces-header-actions">
            {headerExposed.map((entry) => (
              <div
                key={entry.item.id}
                className="uil-sec-icon-wrap"
                data-ui-placement={entry.item.id}
                data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
                onClick={pickItem(REGION_ID, entry.item.id)}
              >
                <IconButton
                  icon={entry.item.icon}
                  label={t(entry.item.titleKey)}
                  size={28}
                  iconSize={14}
                  onClick={() => {}}
                />
              </div>
            ))}
            {moreItems.length > 0 && (
              <>
                <IconButton
                  icon="more"
                  label={t("settings-ui-layout.item_header_more")}
                  size={28}
                  iconSize={14}
                  active={Boolean(moreMenu.anchor)}
                  onClick={(e) => {
                    e.stopPropagation();
                    onSelectZone(REGION_ID, null);
                    moreMenu.open(e);
                  }}
                />
                {moreMenu.anchor && (
                  <Menu
                    anchor={moreMenu.anchor}
                    onClose={moreMenu.close}
                    align="right"
                    width={212}
                    items={moreItems}
                  />
                )}
              </>
            )}
          </div>
        </header>

        <div className="uil-sec-scroll">
          <div className="uil-sec-space-col">
            <div className="uil-sec-space-hero">
              <span className="uil-sec-space-badge">
                <Icon name="layers" size={18} />
              </span>
              <h4 className="uil-sec-space-title">{t("settings-ui-layout.sample_spaces_title")}</h4>
              <p className="uil-sec-space-desc">{t("settings-ui-layout.sample_spaces_desc")}</p>
            </div>

            <div className="uil-sec-space-composer">
              <span>{t("settings-ui-layout.sample_spaces_ask_placeholder")}</span>
              <Icon name="send" size={13} />
            </div>

            <section>
              <div className="uil-sec-section-head">
                <h5 className="uil-sec-section-title">{t("settings-ui-layout.sample_spaces_linked_tasks")}</h5>
                <div className="uil-sec-row-actions">
                  {todoExposed.map((entry) => (
                    <button
                      key={entry.item.id}
                      type="button"
                      className="uil-sec-btn uil-sec-btn-quiet"
                      data-ui-placement={entry.item.id}
                      data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                      data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
                      onClick={pickItem(REGION_ID, entry.item.id)}
                    >
                      <Icon name={entry.item.icon} size={12} />
                      <span>{t(entry.item.titleKey)}</span>
                    </button>
                  ))}
                </div>
              </div>

              <div className="uil-sec-card">
                <div className="uil-sec-row-list">
                  <div className="uil-sec-row">
                    <Icon name="todo" size={13} />
                    <span className="uil-sec-row-title">{t("settings-ui-layout.sample_spaces_task_1")}</span>
                  </div>
                  <div className="uil-sec-row">
                    <Icon name="todo" size={13} />
                    <span className="uil-sec-row-title">{t("settings-ui-layout.sample_spaces_task_2")}</span>
                  </div>
                </div>
              </div>
            </section>

            <section>
              <div className="uil-sec-section-head">
                <h5 className="uil-sec-section-title">{t("settings-ui-layout.sample_spaces_readme_title")}</h5>
                {editReadmeEntry && (
                  <button
                    type="button"
                    className="uil-sec-btn uil-sec-btn-quiet"
                    data-ui-placement={editReadmeEntry.item.id}
                    data-ui-focused={focusedItemId === editReadmeEntry.item.id ? "true" : undefined}
                    data-ui-ghost={showHidden && editReadmeEntry.visibility === "hidden" ? "true" : undefined}
                    onClick={pickItem(REGION_ID, editReadmeEntry.item.id)}
                  >
                    <Icon name={editReadmeEntry.item.icon} size={12} />
                    <span>{t(editReadmeEntry.item.titleKey)}</span>
                  </button>
                )}
              </div>
              <div className="uil-sec-card uil-sec-card-pad">
                <p className="uil-sec-space-readme">{t("settings-ui-layout.sample_spaces_readme_body")}</p>
              </div>
            </section>
          </div>
        </div>
      </PreviewZone>
    </div>
  );
}
