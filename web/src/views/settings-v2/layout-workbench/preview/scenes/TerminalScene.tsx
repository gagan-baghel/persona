// Pure Terminal preview scene for InterfaceLayoutPreview (lazy-loaded on scene selection).
import { t } from "../../../../../i18n";
import { IconButton, Menu, cx, useMenu } from "../../../../../ui/atoms";
import { Icon } from "../../../../../ui/icons";
import {
  createPickItem,
  makeMenuItems,
  PreviewZone,
  visibleForBar,
  type PreviewSceneCommonProps,
} from "../previewShared";

export function TerminalScene({
  regionsById,
  activeRegionId,
  focusedItemId,
  showHidden,
  onSelectZone,
  onSelectItem,
}: PreviewSceneCommonProps) {
  const terminalMoreMenu = useMenu();
  const terminalRegion = regionsById.get("core/terminal.history-and-pane-actions")!;
  const pickItem = createPickItem(onSelectItem);

  const terminalSplit = visibleForBar(terminalRegion.items, showHidden);
  const terminalMoreItems = makeMenuItems(
    "core/terminal.history-and-pane-actions",
    terminalSplit.overflow,
    onSelectItem,
    terminalMoreMenu.anchor,
  );

  return (
    <div className="uil-real-main-col" data-testid="uil-preview-terminal">
      <div
        className={cx(
          "flex shrink-0 items-center justify-between gap-2 border-b border-line bg-page px-4",
          terminalRegion.variant === "compact" ? "h-10" : "h-12",
        )}
      >
        <div className="flex min-w-0 items-center gap-2">
          <Icon name="terminal" size={14} className="shrink-0 text-ink-3" />
          <span className="truncate text-meta font-semibold text-ink">zsh · workspace</span>
        </div>
        <PreviewZone
          regionId="core/terminal.history-and-pane-actions"
          activeRegionId={activeRegionId}
          focusedItemId={focusedItemId}
          onSelectZone={onSelectZone}
          className="inline-flex shrink-0 flex-nowrap items-center gap-0.5"
        >
          {terminalSplit.exposed.map((entry) => (
            <div
              key={entry.item.id}
              data-ui-placement={entry.item.id}
              data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
              data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/terminal.history-and-pane-actions", entry.item.id)}
            >
              <IconButton icon={entry.item.icon} label={t(entry.item.titleKey)} size={26} iconSize={13} onClick={() => {}} />
            </div>
          ))}
          {terminalMoreItems.length > 0 && (
            <>
              <IconButton
                icon="more"
                label={t("settings-ui-layout.item_header_more")}
                size={26}
                iconSize={13}
                active={Boolean(terminalMoreMenu.anchor)}
                onClick={(e) => {
                  e.stopPropagation();
                  onSelectZone("core/terminal.history-and-pane-actions", null);
                  terminalMoreMenu.open(e);
                }}
              />
              {terminalMoreMenu.anchor && (
                <Menu
                  anchor={terminalMoreMenu.anchor}
                  onClose={terminalMoreMenu.close}
                  align="right"
                  width={196}
                  items={terminalMoreItems}
                />
              )}
            </>
          )}
        </PreviewZone>
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-2 bg-inset p-4 font-mono text-label text-ink-2">
        <div className="text-ink">$ git status -sb</div>
        <div>## main...origin/main</div>
        <div>{t("settings-ui-layout.sample_action_step")}</div>
      </div>
    </div>
  );
}
