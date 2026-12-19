// Pure Devices & Resources preview scene (`core/devices.actions`; lazy-loaded).
// Mirrors Machines.tsx header, view-mode switcher, computer cards, setup actions & load footnote with zero network side effects.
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

const REGION_ID = "core/devices.actions";
const HEADER_IDS = new Set([
  "core/devices.connection-details",
  "core/devices.paired-devices",
  "core/devices.add-computer",
]);
const SETUP_IDS = new Set([
  "core/devices.copy-setup",
  "core/devices.share-setup",
]);
const VIEW_MODE_ID = "core/devices.view-mode";
const LOAD_DEF_ID = "core/devices.load-definition";

export function DevicesScene({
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
  const setupExposed = fullSplit.exposed.filter((e) => SETUP_IDS.has(e.item.id));
  const viewModeEntry = fullSplit.exposed.find((e) => e.item.id === VIEW_MODE_ID);
  const loadDefEntry = fullSplit.exposed.find((e) => e.item.id === LOAD_DEF_ID);
  const moreItems = makeMenuItems(REGION_ID, fullSplit.overflow, onSelectItem, moreMenu.anchor);

  const isCompact = formFactor === "compact";

  return (
    <div className="uil-sec-shell" data-testid="uil-preview-devices" data-compact={isCompact ? "true" : undefined}>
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
              <Icon name="machine" size={14} />
            </span>
            <h3 className="uil-sec-header-title">{t("settings-ui-layout.scene_devices")}</h3>
          </div>

          <div className="uil-sec-toolbar">
            {headerExposed.map((entry) => {
              const isPrimary = entry.item.id === "core/devices.add-computer";
              if (isCompact && !isPrimary) {
                return (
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
                );
              }
              return (
                <button
                  key={entry.item.id}
                  type="button"
                  className={isPrimary ? "uil-sec-btn uil-sec-btn-primary" : "uil-sec-btn"}
                  data-ui-placement={entry.item.id}
                  data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
                  data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
                  onClick={pickItem(REGION_ID, entry.item.id)}
                >
                  <Icon name={entry.item.icon} size={12} />
                  <span>{t(entry.item.titleKey)}</span>
                </button>
              );
            })}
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
          <div className="uil-sec-kpi-grid">
            <div className="uil-sec-kpi-card">
              <span className="uil-sec-kpi-val">2 / 2</span>
              <span className="uil-sec-kpi-label">{t("settings-ui-layout.sample_devices_kpi_online")}</span>
            </div>
            <div className="uil-sec-kpi-card">
              <span className="uil-sec-kpi-val">3</span>
              <span className="uil-sec-kpi-label">{t("settings-ui-layout.sample_devices_kpi_tasks")}</span>
            </div>
            {!isCompact && (
              <div className="uil-sec-kpi-card">
                <span className="uil-sec-kpi-val">48.2K</span>
                <span className="uil-sec-kpi-label">{t("settings-ui-layout.sample_devices_kpi_usage")}</span>
              </div>
            )}
          </div>

          <div className="uil-sec-section-head">
            <div className="uil-sec-toolbar">
              <h4 className="uil-sec-section-title">{t("settings-ui-layout.sample_devices_section_computers")}</h4>
              <span className="uil-sec-section-meta">{t("settings-ui-layout.sample_devices_online_summary")}</span>
            </div>
            {viewModeEntry && (
              <button
                type="button"
                className="uil-sec-seg"
                data-ui-placement={viewModeEntry.item.id}
                data-ui-focused={focusedItemId === viewModeEntry.item.id ? "true" : undefined}
                data-ui-ghost={showHidden && viewModeEntry.visibility === "hidden" ? "true" : undefined}
                onClick={pickItem(REGION_ID, viewModeEntry.item.id)}
              >
                <span className="uil-sec-seg-item" data-active="true">
                  {t("settings-ui-layout.sample_devices_view_cards")}
                </span>
                <span className="uil-sec-seg-item">
                  {t("settings-ui-layout.sample_devices_view_matrix")}
                </span>
              </button>
            )}
          </div>

          <div className="uil-sec-devices-grid">
            <div className="uil-sec-device-card">
              <div className="uil-sec-device-head">
                <div className="uil-sec-row-copy">
                  <span className="uil-sec-row-title">{t("settings-ui-layout.sample_devices_card_1")}</span>
                  <span className="uil-sec-row-sub">{t("settings-ui-layout.sample_devices_card_1_meta")}</span>
                </div>
                <span className="uil-sec-pill uil-sec-pill-ok">
                  <span className="uil-sec-dot" aria-hidden="true" />
                  <span>{t("settings-ui-layout.sample_devices_kpi_online")}</span>
                </span>
              </div>
              <div className="uil-sec-device-bars">
                <div className="uil-sec-meter-row">
                  <span>CPU</span>
                  <div className="uil-sec-meter-track">
                    <div className="uil-sec-meter-fill" style={{ width: "28%" }} />
                  </div>
                  <span>28%</span>
                </div>
                <div className="uil-sec-meter-row">
                  <span>RAM</span>
                  <div className="uil-sec-meter-track">
                    <div className="uil-sec-meter-fill uil-sec-meter-fill-ok" style={{ width: "46%" }} />
                  </div>
                  <span>46%</span>
                </div>
              </div>
            </div>

            <div className="uil-sec-device-card">
              <div className="uil-sec-device-head">
                <div className="uil-sec-row-copy">
                  <span className="uil-sec-row-title">{t("settings-ui-layout.sample_devices_card_2")}</span>
                  <span className="uil-sec-row-sub">{t("settings-ui-layout.sample_devices_card_2_meta")}</span>
                </div>
                <span className="uil-sec-pill uil-sec-pill-ok">
                  <span className="uil-sec-dot" aria-hidden="true" />
                  <span>{t("settings-ui-layout.sample_devices_kpi_online")}</span>
                </span>
              </div>
              <div className="uil-sec-device-bars">
                <div className="uil-sec-meter-row">
                  <span>CPU</span>
                  <div className="uil-sec-meter-track">
                    <div className="uil-sec-meter-fill" style={{ width: "14%" }} />
                  </div>
                  <span>14%</span>
                </div>
                <div className="uil-sec-meter-row">
                  <span>RAM</span>
                  <div className="uil-sec-meter-track">
                    <div className="uil-sec-meter-fill uil-sec-meter-fill-ok" style={{ width: "34%" }} />
                  </div>
                  <span>34%</span>
                </div>
              </div>
            </div>
          </div>

          {setupExposed.length > 0 && (
            <div className="uil-sec-setup-strip">
              <span className="uil-sec-row-sub">{t("settings-ui-layout.sample_devices_setup_title")}</span>
              <div className="uil-sec-row-actions">
                {setupExposed.map((entry) => (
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
          )}

          {loadDefEntry && (
            <button
              type="button"
              className="uil-sec-load-footnote"
              data-ui-placement={loadDefEntry.item.id}
              data-ui-focused={focusedItemId === loadDefEntry.item.id ? "true" : undefined}
              data-ui-ghost={showHidden && loadDefEntry.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem(REGION_ID, loadDefEntry.item.id)}
            >
              <Icon name={loadDefEntry.item.icon} size={12} />
              <span>{t("settings-ui-layout.sample_devices_load_note")}</span>
            </button>
          )}
        </div>
      </PreviewZone>
    </div>
  );
}
