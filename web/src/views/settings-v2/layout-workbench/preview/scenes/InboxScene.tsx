// Pure Inbox preview scene (real InboxBar + Inbox Detail Toolbar; lazy-loaded on scene selection).
import { useState } from "react";
import { t } from "../../../../../i18n";
import type { BarChoice, BarEntry } from "../../../../../lib/inbox-bar";
import { IconButton, Menu, Pill, cx, useMenu } from "../../../../../ui/atoms";
import { Icon } from "../../../../../ui/icons";
import { InboxBar } from "../../../../inbox/InboxBar";
import {
  createPickItem,
  makeMenuItems,
  PreviewZone,
  visibleForBar,
  type PreviewSceneCommonProps,
} from "../previewShared";

const SAMPLE_INBOX_ENTRIES: BarEntry[] = [
  { id: "action", count: 2, tone: "needs" },
  { id: "working", count: 3, tone: "neutral" },
  { id: "fyi", count: 5, tone: "neutral" },
  { id: "done", count: 0, tone: null },
  { id: "all", count: 10, tone: null },
];

export function InboxScene({
  formFactor,
  regionsById,
  activeRegionId,
  focusedItemId,
  showHidden,
  onSelectZone,
  onSelectItem,
}: PreviewSceneCommonProps) {
  const [inboxChoice, setInboxChoice] = useState<BarChoice>("action");
  const inboxDetailMoreMenu = useMenu();
  const inboxRegion = regionsById.get("core/inbox.list-toolbar")!;
  const inboxDetailRegion = regionsById.get("core/inbox.detail-toolbar")!;
  const pickItem = createPickItem(onSelectItem);

  const inboxDetailHeaderCandidates = inboxDetailRegion.items.filter(
    (e) =>
      !e.item.hostProtected &&
      e.item.id !== "core/inbox.detail-status" &&
      e.item.id !== "core/inbox.reply-quote" &&
      e.item.id !== "core/inbox.handoff-images",
  );
  const inboxDetailSplit = visibleForBar(inboxDetailHeaderCandidates, showHidden);
  const inboxDetailMoreItems = makeMenuItems(
    "core/inbox.detail-toolbar",
    inboxDetailSplit.overflow,
    onSelectItem,
    inboxDetailMoreMenu.anchor,
  );
  const inboxDetailStatusEntry = inboxDetailRegion.items.find((e) => e.item.id === "core/inbox.detail-status");
  const inboxDetailQuoteEntry = inboxDetailRegion.items.find((e) => e.item.id === "core/inbox.reply-quote");
  const inboxReplyProtected = inboxDetailRegion.items.find((e) => e.item.id === "protected/inbox.reply-delivery");

  const inboxListCard = (
    <div className="flex min-w-0 flex-1 flex-col gap-3">
      <PreviewZone
        regionId="core/inbox.list-toolbar"
        activeRegionId={activeRegionId}
        focusedItemId={focusedItemId}
        onSelectZone={onSelectZone}
        className={cx(inboxRegion.variant === "compact" && "py-0.5")}
      >
        <div className="flex flex-col gap-2">
          <InboxBar
            entries={SAMPLE_INBOX_ENTRIES}
            chosen={inboxChoice}
            onPick={setInboxChoice}
            grouping="source"
            groupable
            onGrouping={() => {}}
            channels
          />
          <div className="flex flex-wrap items-center gap-1">
            {inboxRegion.items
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
                  onClick={pickItem("core/inbox.list-toolbar", entry.item.id)}
                >
                  <Icon name={entry.item.icon} size={12} />
                  <span>{t(entry.item.titleKey)}</span>
                </button>
              ))}
          </div>
        </div>
      </PreviewZone>

      <div className="uil-real-inbox-list">
        <div className="uil-real-inbox-card">
          <div className="flex items-center justify-between gap-2">
            <span className="text-meta font-medium text-ink">{t("settings-ui-layout.sample_inbox_title_1")}</span>
            <Pill tone="accent">Mail</Pill>
          </div>
          <span className="text-label text-ink-2">{t("settings-ui-layout.sample_user_msg")}</span>
        </div>
        <div className="uil-real-inbox-card">
          <div className="flex items-center justify-between gap-2">
            <span className="text-meta font-medium text-ink">{t("settings-ui-layout.sample_inbox_title_2")}</span>
            <Pill>Lark</Pill>
          </div>
          <span className="text-label text-ink-2">{t("settings-ui-layout.sample_selection_text")}</span>
        </div>
      </div>
    </div>
  );

  const inboxDetailCard = (
    <PreviewZone
      regionId="core/inbox.detail-toolbar"
      activeRegionId={activeRegionId}
      focusedItemId={focusedItemId}
      onSelectZone={onSelectZone}
      className="flex min-w-0 flex-1 flex-col gap-3 rounded-card border border-line bg-surface p-3"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line pb-2">
        <span className="truncate text-meta font-semibold text-ink">{t("settings-ui-layout.sample_inbox_title_1")}</span>
        <div className="flex flex-wrap items-center gap-1">
          {inboxDetailSplit.exposed.map((entry) => (
            <button
              key={entry.item.id}
              type="button"
              className="uil-preview-action-btn"
              data-ui-placement={entry.item.id}
              data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
              data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/inbox.detail-toolbar", entry.item.id)}
            >
              <Icon name={entry.item.icon} size={12} />
              <span>{t(entry.item.titleKey)}</span>
            </button>
          ))}
          {inboxDetailMoreItems.length > 0 && (
            <>
              <IconButton
                icon="more"
                label={t("settings-ui-layout.item_header_more")}
                size={24}
                iconSize={13}
                active={Boolean(inboxDetailMoreMenu.anchor)}
                onClick={(e) => {
                  e.stopPropagation();
                  onSelectZone("core/inbox.detail-toolbar", null);
                  inboxDetailMoreMenu.open(e);
                }}
              />
              {inboxDetailMoreMenu.anchor && (
                <Menu
                  anchor={inboxDetailMoreMenu.anchor}
                  onClose={inboxDetailMoreMenu.close}
                  align="right"
                  width={196}
                  items={inboxDetailMoreItems}
                />
              )}
            </>
          )}
        </div>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 text-label text-ink-2">
        <span className="min-w-0 flex-1">{t("settings-ui-layout.sample_assistant_lead")}</span>
        <div className="flex items-center gap-1">
          {inboxDetailStatusEntry && (inboxDetailStatusEntry.visibility !== "hidden" || showHidden) && (
            <button
              type="button"
              className="uil-preview-action-btn"
              data-ui-placement={inboxDetailStatusEntry.item.id}
              data-ui-focused={focusedItemId === inboxDetailStatusEntry.item.id ? "true" : undefined}
              data-ui-ghost={showHidden && inboxDetailStatusEntry.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/inbox.detail-toolbar", inboxDetailStatusEntry.item.id)}
            >
              <Icon name={inboxDetailStatusEntry.item.icon} size={12} />
              <span>{t(inboxDetailStatusEntry.item.titleKey)}</span>
            </button>
          )}
          {inboxDetailQuoteEntry && (inboxDetailQuoteEntry.visibility !== "hidden" || showHidden) && (
            <button
              type="button"
              className="uil-preview-action-btn"
              data-ui-placement={inboxDetailQuoteEntry.item.id}
              data-ui-focused={focusedItemId === inboxDetailQuoteEntry.item.id ? "true" : undefined}
              data-ui-ghost={showHidden && inboxDetailQuoteEntry.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/inbox.detail-toolbar", inboxDetailQuoteEntry.item.id)}
            >
              <Icon name={inboxDetailQuoteEntry.item.icon} size={12} />
              <span>{t(inboxDetailQuoteEntry.item.titleKey)}</span>
            </button>
          )}
        </div>
      </div>

      {inboxReplyProtected && (
        <div className="mt-auto flex items-center justify-between gap-2 rounded-control border border-line bg-inset px-2.5 py-1.5">
          <span className="truncate text-label text-ink-3">{t("settings-ui-layout.sample_inbox_reply_placeholder")}</span>
          <button
            type="button"
            className="uil-preview-action-btn"
            data-ui-placement={inboxReplyProtected.item.id}
            data-ui-protected="true"
            data-ui-focused={focusedItemId === inboxReplyProtected.item.id ? "true" : undefined}
            onClick={pickItem("core/inbox.detail-toolbar", inboxReplyProtected.item.id)}
          >
            <Icon name={inboxReplyProtected.item.icon} size={12} />
            <span>{t(inboxReplyProtected.item.titleKey)}</span>
          </button>
        </div>
      )}
    </PreviewZone>
  );

  return (
    <div className="uil-real-inbox-pane" data-testid="uil-preview-inbox">
      {formFactor === "regular" ? (
        <div className="grid min-h-0 flex-1 grid-cols-2 gap-3">
          {inboxListCard}
          {inboxDetailCard}
        </div>
      ) : activeRegionId === "core/inbox.detail-toolbar" ? (
        inboxDetailCard
      ) : (
        inboxListCard
      )}
    </div>
  );
}
