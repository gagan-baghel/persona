// Pure Web & Document Preview scene (`core/web-and-document-preview.toolbar`; lazy-loaded).
// Mirrors LinkPanel.tsx PanelHeader toolbar & document reader body with zero network side effects.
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

const REGION_ID = "core/web-and-document-preview.toolbar";

export function WebDocumentPreviewScene({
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

  const split = visibleForBar(region.items, showHidden, region.limit);
  const moreItems = makeMenuItems(REGION_ID, split.overflow, onSelectItem, moreMenu.anchor);
  const isCompact = formFactor === "compact";

  return (
    <div className="uil-sec-shell" data-testid="uil-preview-web-preview" data-compact={isCompact ? "true" : undefined}>
      <div className="uil-sec-reader-split">
        {!isCompact && (
          <aside className="uil-sec-reader-context" aria-hidden="true">
            <span className="uil-sec-section-title">{t("settings-ui-layout.sample_web_preview_chat_link")}</span>
            <div className="uil-sec-msg-bubble">
              <p className="uil-sec-msg-bubble-text">{t("settings-ui-layout.sample_user_msg")}</p>
            </div>
            <div className="uil-sec-reader-link-card">
              <span className="uil-sec-header-icon">
                <Icon name="read" size={14} />
              </span>
              <div className="uil-sec-row-copy">
                <span className="uil-sec-row-title">{t("settings-ui-layout.sample_web_preview_doc_title")}</span>
                <span className="uil-sec-row-sub">{t("settings-ui-layout.sample_web_preview_doc_subtitle")}</span>
              </div>
            </div>
          </aside>
        )}

        <div className="uil-sec-reader-pane">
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
                  <Icon name="read" size={14} />
                </span>
                <div className="uil-sec-header-copy">
                  <h3 className="uil-sec-header-title">{t("settings-ui-layout.sample_web_preview_doc_title")}</h3>
                  <span className="uil-sec-header-sub">{t("settings-ui-layout.sample_web_preview_doc_subtitle")}</span>
                </div>
              </div>

              <div className="uil-sec-toolbar" data-testid="uil-web-preview-toolbar-actions">
                {split.exposed.map((entry) => (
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
                        width={200}
                        items={moreItems}
                      />
                    )}
                  </>
                )}
              </div>
            </header>

            <div className="uil-sec-reader-body">
              <article className="uil-sec-reader-article">
                <h1 className="uil-sec-reader-h1">{t("settings-ui-layout.sample_web_preview_doc_title")}</h1>
                <div className="uil-sec-reader-meta">{t("settings-ui-layout.sample_web_preview_doc_meta")}</div>

                <section className="uil-sec-reader-summary">
                  <div className="uil-sec-reader-summary-head">
                    <Icon name="sparkles" size={13} />
                    <span>{t("settings-ui-layout.sample_web_preview_summary_title")}</span>
                  </div>
                  <p className="uil-sec-reader-summary-body">
                    {t("settings-ui-layout.sample_web_preview_summary_body")}
                  </p>
                </section>

                <h2 className="uil-sec-reader-h2">{t("settings-ui-layout.sample_web_preview_section_heading")}</h2>
                <p className="uil-sec-reader-p">{t("settings-ui-layout.sample_web_preview_section_body")}</p>
              </article>
            </div>
          </PreviewZone>
        </div>
      </div>
    </div>
  );
}
