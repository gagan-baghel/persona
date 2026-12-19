// Pure Schedules & Automation preview scene (`core/schedules.automation-toolbar`; lazy-loaded).
// Mirrors Routines.tsx header, routine rows, ExternalWatchesSection & Subscriptions toolbar with zero network side effects.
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

const REGION_ID = "core/schedules.automation-toolbar";
const NEW_ROUTINE_ID = "core/schedules.new-routine";
const ROUTINE_ROW_IDS = new Set([
  "core/schedules.run-routine",
  "core/schedules.skip-next",
  "core/schedules.edit-routine",
  "core/schedules.delete-routine",
]);
const WATCH_BAR_IDS = new Set([
  "core/schedules.filter-sources",
  "core/schedules.refresh-subscriptions",
]);
const REMOVE_WATCH_ID = "core/schedules.remove-watch";

export function SchedulesScene({
  formFactor,
  regionsById,
  activeRegionId,
  focusedItemId,
  showHidden,
  onSelectZone,
  onSelectItem,
}: PreviewSceneCommonProps) {
  const headerMoreMenu = useMenu();
  const rowMoreMenu = useMenu();
  const region = regionsById.get(REGION_ID)!;
  const pickItem = createPickItem(onSelectItem);

  const fullSplit = visibleForBar(region.items, showHidden, region.limit);
  const exposedIds = new Set(fullSplit.exposed.map((e) => e.item.id));

  const newRoutineEntry = fullSplit.exposed.find((e) => e.item.id === NEW_ROUTINE_ID);
  const routineRowExposed = fullSplit.exposed.filter((e) => ROUTINE_ROW_IDS.has(e.item.id));
  const routineRowOverflow = fullSplit.overflow.filter((e) => ROUTINE_ROW_IDS.has(e.item.id));
  const headerOverflow = fullSplit.overflow.filter((e) => !ROUTINE_ROW_IDS.has(e.item.id));
  const watchBarExposed = fullSplit.exposed.filter((e) => WATCH_BAR_IDS.has(e.item.id));
  const removeWatchEntry = exposedIds.has(REMOVE_WATCH_ID)
    ? fullSplit.exposed.find((e) => e.item.id === REMOVE_WATCH_ID)
    : undefined;

  const headerMoreItems = makeMenuItems(REGION_ID, headerOverflow, onSelectItem, headerMoreMenu.anchor);
  const rowMoreItems = makeMenuItems(REGION_ID, routineRowOverflow, onSelectItem, rowMoreMenu.anchor).map((item) =>
    item.key === "core/schedules.delete-routine" ? { ...item, danger: true } : item,
  );

  const isCompact = formFactor === "compact";

  return (
    <div className="uil-sec-shell" data-testid="uil-preview-schedules" data-compact={isCompact ? "true" : undefined}>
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
              <Icon name="clock" size={14} />
            </span>
            <h3 className="uil-sec-header-title">{t("settings-ui-layout.scene_schedules")}</h3>
          </div>

          <div className="uil-sec-toolbar">
            {newRoutineEntry && (
              <button
                type="button"
                className="uil-sec-btn uil-sec-btn-primary"
                data-ui-placement={newRoutineEntry.item.id}
                data-ui-focused={focusedItemId === newRoutineEntry.item.id ? "true" : undefined}
                data-ui-ghost={showHidden && newRoutineEntry.visibility === "hidden" ? "true" : undefined}
                onClick={pickItem(REGION_ID, newRoutineEntry.item.id)}
              >
                <Icon name={newRoutineEntry.item.icon} size={12} />
                <span>{t(newRoutineEntry.item.titleKey)}</span>
              </button>
            )}
            {headerMoreItems.length > 0 && (
              <>
                <IconButton
                  icon="more"
                  label={t("settings-ui-layout.item_header_more")}
                  size={28}
                  iconSize={14}
                  active={Boolean(headerMoreMenu.anchor)}
                  onClick={(e) => {
                    e.stopPropagation();
                    onSelectZone(REGION_ID, null);
                    headerMoreMenu.open(e);
                  }}
                />
                {headerMoreMenu.anchor && (
                  <Menu
                    anchor={headerMoreMenu.anchor}
                    onClose={headerMoreMenu.close}
                    align="right"
                    width={212}
                    items={headerMoreItems}
                  />
                )}
              </>
            )}
          </div>
        </header>

        <div className="uil-sec-scroll">
          <div className="uil-sec-sched-grid">
            <div className="uil-sec-col">
              <section>
                <div className="uil-sec-section-head">
                  <h4 className="uil-sec-section-title">{t("settings-ui-layout.sample_schedules_section_routines")}</h4>
                  <span className="uil-sec-section-meta">2</span>
                </div>
                <div className="uil-sec-card">
                  <div className="uil-sec-row-list">
                    <div className="uil-sec-row">
                      <span className="uil-sec-header-icon">
                        <Icon name="sun" size={13} />
                      </span>
                      <div className="uil-sec-row-copy">
                        <span className="uil-sec-row-title">{t("settings-ui-layout.sample_schedules_routine_1")}</span>
                        <span className="uil-sec-row-sub">{t("settings-ui-layout.sample_schedules_routine_1_rule")}</span>
                      </div>
                      <div className="uil-sec-row-actions">
                        {routineRowExposed.map((entry) => (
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
                        {rowMoreItems.length > 0 && (
                          <>
                            <IconButton
                              icon="more"
                              label={t("settings-ui-layout.item_header_more")}
                              size={26}
                              iconSize={13}
                              active={Boolean(rowMoreMenu.anchor)}
                              onClick={(e) => {
                                e.stopPropagation();
                                onSelectZone(REGION_ID, null);
                                rowMoreMenu.open(e);
                              }}
                            />
                            {rowMoreMenu.anchor && (
                              <Menu
                                anchor={rowMoreMenu.anchor}
                                onClose={rowMoreMenu.close}
                                align="right"
                                width={196}
                                items={rowMoreItems}
                              />
                            )}
                          </>
                        )}
                        <span className="uil-sec-switch" aria-hidden="true">
                          <span className="uil-sec-switch-knob" />
                        </span>
                      </div>
                    </div>

                    <div className="uil-sec-row">
                      <span className="uil-sec-header-icon">
                        <Icon name="read" size={13} />
                      </span>
                      <div className="uil-sec-row-copy">
                        <span className="uil-sec-row-title">{t("settings-ui-layout.sample_schedules_routine_2")}</span>
                        <span className="uil-sec-row-sub">{t("settings-ui-layout.sample_schedules_routine_2_rule")}</span>
                      </div>
                      <span className="uil-sec-switch" aria-hidden="true">
                        <span className="uil-sec-switch-knob" />
                      </span>
                    </div>
                  </div>
                </div>
              </section>

              <section>
                <div className="uil-sec-section-head">
                  <h4 className="uil-sec-section-title">{t("settings-ui-layout.sample_schedules_section_watches")}</h4>
                  <div className="uil-sec-row-actions">
                    {watchBarExposed.map((entry) => (
                      <button
                        key={entry.item.id}
                        type="button"
                        className="uil-sec-btn"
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
                  <div className="uil-sec-row">
                    <span className="uil-sec-header-icon">
                      <Icon name="eye" size={13} />
                    </span>
                    <div className="uil-sec-row-copy">
                      <span className="uil-sec-row-title">{t("settings-ui-layout.sample_schedules_watch_1")}</span>
                      <span className="uil-sec-row-sub">{t("settings-ui-layout.sample_schedules_watch_1_meta")}</span>
                    </div>
                    {removeWatchEntry && (
                      <button
                        type="button"
                        className="uil-sec-btn uil-sec-btn-quiet"
                        data-ui-placement={removeWatchEntry.item.id}
                        data-ui-focused={focusedItemId === removeWatchEntry.item.id ? "true" : undefined}
                        data-ui-ghost={showHidden && removeWatchEntry.visibility === "hidden" ? "true" : undefined}
                        onClick={pickItem(REGION_ID, removeWatchEntry.item.id)}
                      >
                        <Icon name={removeWatchEntry.item.icon} size={12} />
                        <span>{t(removeWatchEntry.item.titleKey)}</span>
                      </button>
                    )}
                  </div>
                </div>
              </section>
            </div>

            {!isCompact && (
              <aside className="uil-sec-col">
                <section>
                  <div className="uil-sec-section-head">
                    <h4 className="uil-sec-section-title">{t("settings-ui-layout.sample_schedules_section_upcoming")}</h4>
                  </div>
                  <div className="uil-sec-card">
                    <div className="uil-sec-row">
                      <span className="uil-sec-upcoming-time">08:30</span>
                      <div className="uil-sec-row-copy">
                        <span className="uil-sec-row-title">{t("settings-ui-layout.sample_schedules_routine_1")}</span>
                        <span className="uil-sec-row-sub">{t("settings-ui-layout.sample_schedules_routine_1_rule")}</span>
                      </div>
                    </div>
                  </div>
                </section>

                <section>
                  <div className="uil-sec-section-head">
                    <h4 className="uil-sec-section-title">{t("settings-ui-layout.sample_schedules_section_runs")}</h4>
                  </div>
                  <div className="uil-sec-card">
                    <div className="uil-sec-row">
                      <span className="uil-sec-dot" aria-hidden="true" />
                      <div className="uil-sec-row-copy">
                        <span className="uil-sec-row-title">{t("settings-ui-layout.sample_schedules_routine_1")}</span>
                        <span className="uil-sec-row-sub">{t("settings-ui-layout.sample_schedules_run_ok")}</span>
                      </div>
                    </div>
                  </div>
                </section>
              </aside>
            )}
          </div>
        </div>
      </PreviewZone>
    </div>
  );
}
