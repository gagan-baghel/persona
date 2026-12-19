// A row's page in a tab of its own (the user, 2026-12-11): in a plain browser a sidebar row's menu offers "Open in new
// tab", as ⌘ / Ctrl-click, a middle click and the browser's own menu (Shift + right click) on the row's link do. The
// desktop app has no tabs and keeps its own windows, so its menus offer none of this.
import { t } from "../i18n";
import type { MenuItem } from "../ui/menu-model";

/** Inside the desktop app (its preload sets `window.personaDesktop`), not a browser tab. */
export const inDesktopApp = () => typeof window !== "undefined" && Boolean(window.personaDesktop);

/** The words of the command that opens a page beside this one: a new tab in a browser. */
export const openInNewTabLabel = () => t("conversation-menu.open_in_new_tab");

/** "Open in new tab" for the page at `url` (a row link's own `href`), or nothing in the desktop app. */
export function openInNewTabItems(url: string): MenuItem[] {
  if (inDesktopApp()) return [];
  return [{ key: "open-tab", label: openInNewTabLabel(), icon: "external", onSelect: () => void window.open(url, "_blank", "noopener") }];
}
