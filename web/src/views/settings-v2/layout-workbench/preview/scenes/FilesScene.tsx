// Pure Files & Workspace preview scene for InterfaceLayoutPreview (lazy-loaded on scene selection).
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

export function FilesScene({
  formFactor,
  regionsById,
  activeRegionId,
  focusedItemId,
  showHidden,
  onSelectZone,
  onSelectItem,
}: PreviewSceneCommonProps) {
  const fileBrowserMoreMenu = useMenu();
  const workspaceTabsMoreMenu = useMenu();
  const fileMoreMenu = useMenu();

  const fileBrowserRegion = regionsById.get("core/files.browser-toolbar")!;
  const workspaceTabsRegion = regionsById.get("core/files.workspace-tabs")!;
  const fileToolbarRegion = regionsById.get("core/files.preview-toolbar")!;
  const filePreviewRegion = regionsById.get("core/files.preview")!;
  const pickItem = createPickItem(onSelectItem);

  const workspaceTabsSplit = visibleForBar(workspaceTabsRegion.items, showHidden);
  const workspaceTabsMoreItems = makeMenuItems(
    "core/files.workspace-tabs",
    workspaceTabsSplit.overflow,
    onSelectItem,
    workspaceTabsMoreMenu.anchor,
  );
  const fileBrowserSplit = visibleForBar(fileBrowserRegion.items, showHidden);
  const fileBrowserMoreItems = makeMenuItems(
    "core/files.browser-toolbar",
    fileBrowserSplit.overflow,
    onSelectItem,
    fileBrowserMoreMenu.anchor,
  );
  const fileToolbarSplit = visibleForBar(fileToolbarRegion.items, showHidden);
  const fileMoreItems = makeMenuItems(
    "core/files.preview-toolbar",
    fileToolbarSplit.overflow,
    onSelectItem,
    fileMoreMenu.anchor,
  );

  return (
    <div className="flex h-full min-h-0 flex-col bg-page">
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-1.5 border-b border-line bg-inset px-3 py-1.5">
        <PreviewZone
          regionId="core/files.workspace-tabs"
          activeRegionId={activeRegionId}
          focusedItemId={focusedItemId}
          onSelectZone={onSelectZone}
          className="inline-flex min-w-0 flex-wrap items-center gap-0.5"
        >
          {workspaceTabsSplit.exposed.map((entry) => (
            <div
              key={entry.item.id}
              data-ui-placement={entry.item.id}
              data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
              data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/files.workspace-tabs", entry.item.id)}
            >
              <IconButton icon={entry.item.icon} label={t(entry.item.titleKey)} size={24} iconSize={12} onClick={() => {}} />
            </div>
          ))}
          {workspaceTabsMoreItems.length > 0 && (
            <>
              <IconButton
                icon="more"
                label={t("settings-ui-layout.item_header_more")}
                size={24}
                iconSize={12}
                active={Boolean(workspaceTabsMoreMenu.anchor)}
                onClick={(e) => {
                  e.stopPropagation();
                  onSelectZone("core/files.workspace-tabs", null);
                  workspaceTabsMoreMenu.open(e);
                }}
              />
              {workspaceTabsMoreMenu.anchor && (
                <Menu
                  anchor={workspaceTabsMoreMenu.anchor}
                  onClose={workspaceTabsMoreMenu.close}
                  align="right"
                  width={196}
                  items={workspaceTabsMoreItems}
                />
              )}
            </>
          )}
        </PreviewZone>
        <PreviewZone
          regionId="core/files.browser-toolbar"
          activeRegionId={activeRegionId}
          focusedItemId={focusedItemId}
          onSelectZone={onSelectZone}
          className="inline-flex shrink-0 flex-nowrap items-center gap-0.5"
        >
          {fileBrowserSplit.exposed.map((entry) => (
            <div
              key={entry.item.id}
              data-ui-placement={entry.item.id}
              data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
              data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/files.browser-toolbar", entry.item.id)}
            >
              <IconButton icon={entry.item.icon} label={t(entry.item.titleKey)} size={24} iconSize={12} onClick={() => {}} />
            </div>
          ))}
          {fileBrowserMoreItems.length > 0 && (
            <>
              <IconButton
                icon="more"
                label={t("settings-ui-layout.item_header_more")}
                size={24}
                iconSize={12}
                active={Boolean(fileBrowserMoreMenu.anchor)}
                onClick={(e) => {
                  e.stopPropagation();
                  onSelectZone("core/files.browser-toolbar", null);
                  fileBrowserMoreMenu.open(e);
                }}
              />
              {fileBrowserMoreMenu.anchor && (
                <Menu
                  anchor={fileBrowserMoreMenu.anchor}
                  onClose={fileBrowserMoreMenu.close}
                  align="right"
                  width={196}
                  items={fileBrowserMoreItems}
                />
              )}
            </>
          )}
        </PreviewZone>
      </div>
      <div className="flex h-12 shrink-0 flex-nowrap items-center justify-between gap-2 border-b border-line px-3">
        <div className="flex min-w-0 flex-1 items-center gap-1.5">
          {formFactor === "compact" && (
            <IconButton icon="chevronLeft" label={t("settings.back")} onClick={() => {}} />
          )}
          <Icon name="file" size={14} className="shrink-0 text-ink-3" />
          <span className="truncate text-label font-medium text-ink">notes/release-plan.md</span>
        </div>
        <PreviewZone
          regionId="core/files.preview-toolbar"
          activeRegionId={activeRegionId}
          focusedItemId={focusedItemId}
          onSelectZone={onSelectZone}
          className="inline-flex shrink-0 flex-nowrap items-center gap-0.5"
        >
          {fileToolbarSplit.exposed.map((entry) => (
            <div
              key={entry.item.id}
              data-ui-placement={entry.item.id}
              data-ui-focused={focusedItemId === entry.item.id ? "true" : undefined}
              data-ui-ghost={showHidden && entry.visibility === "hidden" ? "true" : undefined}
              onClick={pickItem("core/files.preview-toolbar", entry.item.id)}
            >
              <IconButton icon={entry.item.icon} label={t(entry.item.titleKey)} size={26} iconSize={13} onClick={() => {}} />
            </div>
          ))}
          {fileMoreItems.length > 0 && (
            <>
              <IconButton
                icon="more"
                label={t("settings-ui-layout.item_header_more")}
                size={26}
                iconSize={13}
                active={Boolean(fileMoreMenu.anchor)}
                onClick={(e) => {
                  e.stopPropagation();
                  onSelectZone("core/files.preview-toolbar", null);
                  fileMoreMenu.open(e);
                }}
              />
              {fileMoreMenu.anchor && (
                <Menu
                  anchor={fileMoreMenu.anchor}
                  onClose={fileMoreMenu.close}
                  align="right"
                  width={196}
                  items={fileMoreItems}
                />
              )}
            </>
          )}
        </PreviewZone>
      </div>

      <PreviewZone
        regionId="core/files.preview"
        activeRegionId={activeRegionId}
        focusedItemId={focusedItemId}
        onSelectZone={onSelectZone}
        className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-4"
      >
        {filePreviewRegion.variant !== "default" && (
          <div className="flex items-center gap-1.5 rounded-control bg-accent-tint px-2.5 py-1 text-submeta font-medium text-accent-ink">
            <Icon name="sparkles" size={12} />
            <span>
              {t(
                filePreviewRegion.variant === "outline"
                  ? "settings-ui-layout.ribbon_preview_outline"
                  : "settings-ui-layout.ribbon_preview_enhanced",
              )}
            </span>
          </div>
        )}
        <h4 className="m-0 text-base font-semibold text-ink">{t("settings-ui-layout.sample_header_title")}</h4>
        <p className="m-0 text-label leading-relaxed text-ink-2">{t("settings-ui-layout.sample_assistant_lead")}</p>
        <div className="flex flex-col gap-2 rounded-card border border-line bg-inset p-3 text-label text-ink">
          <div>1. {t("settings-ui-layout.sample_assistant_bullet_1")}</div>
          <div>2. {t("settings-ui-layout.sample_assistant_bullet_2")}</div>
        </div>
      </PreviewZone>
    </div>
  );
}
