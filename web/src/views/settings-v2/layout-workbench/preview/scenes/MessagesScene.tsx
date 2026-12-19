// Pure Messages workspace preview scene (`core/messages.workspace-toolbar`; lazy-loaded).
// Mirrors Messages.tsx split header + CollabThread.tsx quarantine tray & quick-mention chips with zero network side effects.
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

const REGION_ID = "core/messages.workspace-toolbar";
const HEADER_IDS = new Set([
  "core/messages.pin",
  "core/messages.refresh",
  "core/messages.new-collaboration",
  "core/messages.settings",
]);
const COLLAB_MENTIONS_ID = "core/messages.collaboration-mentions";
const COLLAB_QUARANTINE_ID = "core/messages.collaboration-quarantine";

export function MessagesScene({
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

  // Split according to authoritative projection (order, pinned, more, limit, hidden X-Ray).
  const fullSplit = visibleForBar(region.items, showHidden, region.limit);
  const exposedHeader = fullSplit.exposed.filter((entry) => HEADER_IDS.has(entry.item.id));
  const moreItems = makeMenuItems(REGION_ID, fullSplit.overflow, onSelectItem, moreMenu.anchor);

  const mentionsEntry = fullSplit.exposed.find((e) => e.item.id === COLLAB_MENTIONS_ID);
  const quarantineEntry = fullSplit.exposed.find((e) => e.item.id === COLLAB_QUARANTINE_ID);

  const isCompact = formFactor === "compact";

  return (
    <div className="uil-sec-shell" data-testid="uil-preview-messages" data-compact={isCompact ? "true" : undefined}>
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
              <Icon name="chat" size={14} />
            </span>
            <div className="uil-sec-header-copy">
              <h3 className="uil-sec-header-title">{t("settings-ui-layout.scene_messages")}</h3>
            </div>
          </div>

          <div className="uil-sec-toolbar" data-testid="uil-messages-header-actions">
            {exposedHeader.map((entry) => (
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

        <div className="uil-sec-msg-split">
          {!isCompact && (
            <aside className="uil-sec-msg-list">
              <div className="uil-sec-msg-row" data-active="true">
                <span className="uil-sec-msg-avatar">
                  <Icon name="users" size={14} />
                </span>
                <div className="uil-sec-msg-row-copy">
                  <div className="uil-sec-msg-row-top">
                    <span className="uil-sec-msg-name">{t("settings-ui-layout.sample_messages_collab_group")}</span>
                    <span className="uil-sec-msg-time">09:42</span>
                  </div>
                  <span className="uil-sec-msg-preview">{t("settings-ui-layout.sample_messages_collab_preview")}</span>
                </div>
                <span className="uil-sec-msg-badge">2</span>
              </div>

              <div className="uil-sec-msg-row">
                <span className="uil-sec-msg-avatar">
                  <Icon name="spark" size={14} />
                </span>
                <div className="uil-sec-msg-row-copy">
                  <div className="uil-sec-msg-row-top">
                    <span className="uil-sec-msg-name">{t("settings-ui-layout.sample_messages_assistant_dm")}</span>
                    <span className="uil-sec-msg-time">08:30</span>
                  </div>
                  <span className="uil-sec-msg-preview">{t("settings-ui-layout.sample_messages_assistant_preview")}</span>
                </div>
              </div>
            </aside>
          )}

          <div className="uil-sec-msg-thread">
            <div className="uil-sec-msg-thread-head">
              <span className="uil-sec-msg-name">{t("settings-ui-layout.sample_messages_collab_group")}</span>
              <span className="uil-sec-pill">3</span>
            </div>

            <div className="uil-sec-msg-thread-body">
              <div className="uil-sec-msg-bubble">
                <div className="uil-sec-msg-bubble-meta">
                  <span>{t("settings-ui-layout.sample_messages_assistant_dm")}</span>
                  <span>09:38</span>
                </div>
                <p className="uil-sec-msg-bubble-text">{t("settings-ui-layout.sample_messages_thread_msg_1")}</p>
              </div>

              <div className="uil-sec-msg-bubble" data-mine="true">
                <p className="uil-sec-msg-bubble-text">{t("settings-ui-layout.sample_messages_thread_msg_2")}</p>
              </div>

              {quarantineEntry && (
                <button
                  type="button"
                  className="uil-sec-msg-quarantine"
                  data-ui-placement={quarantineEntry.item.id}
                  data-ui-focused={focusedItemId === quarantineEntry.item.id ? "true" : undefined}
                  data-ui-ghost={showHidden && quarantineEntry.visibility === "hidden" ? "true" : undefined}
                  onClick={pickItem(REGION_ID, quarantineEntry.item.id)}
                >
                  <Icon name={quarantineEntry.item.icon} size={13} />
                  <span>{t("settings-ui-layout.sample_messages_quarantine_label")}</span>
                </button>
              )}
            </div>

            <div className="uil-sec-msg-composer">
              {mentionsEntry && (
                <button
                  type="button"
                  className="uil-sec-msg-mentions"
                  data-ui-placement={mentionsEntry.item.id}
                  data-ui-focused={focusedItemId === mentionsEntry.item.id ? "true" : undefined}
                  data-ui-ghost={showHidden && mentionsEntry.visibility === "hidden" ? "true" : undefined}
                  onClick={pickItem(REGION_ID, mentionsEntry.item.id)}
                >
                  <span className="uil-sec-msg-mention-chip">
                    <Icon name={mentionsEntry.item.icon} size={11} />
                    <span>{t(mentionsEntry.item.titleKey)}</span>
                  </span>
                  <span className="uil-sec-msg-mention-chip">@Persona</span>
                </button>
              )}

              <div className="uil-sec-msg-input-box">
                <span>{t("settings-ui-layout.sample_messages_reply_placeholder")}</span>
                <Icon name="send" size={13} />
              </div>
            </div>
          </div>
        </div>
      </PreviewZone>
    </div>
  );
}
