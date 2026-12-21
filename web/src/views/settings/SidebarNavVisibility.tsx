// Settings › Appearance › "Show in sidebar & More": which pages the sidebar and its More list show at all (#27527's
// checklist, moved here from the sliders button under the sidebar's page list). One check per built-in page, Settings
// always on (Required), the extensions' pages under their own heading, and Reset to defaults with Undo.
// A hidden page stays reachable from search
// and its link. Where the shown pages sit (the list or More, their order and groups) is "Sidebar pages", just above.
import { useState } from "react";
import { t } from "../../i18n";
import { feedCacheScope } from "../../lib/feed-cache";
import {
  isProtectedNavPage,
  resetHiddenNavPages,
  restoreHiddenNavPages,
  toggleNavPageHidden,
} from "../../lib/sidebar-display";
import { setPageShown, sidebarPageEnabled, useSidebarPrefs } from "../../lib/sidebar-pages";
import { patchSidebarVisibility } from "../../lib/start-page";
import { Button, cx, toast } from "../../ui/atoms";
import { CheckMark } from "../../ui/CheckMark";
import { useNavPages, type NavPage } from "../SidebarParts";
import { NavPageIcon } from "../extensions/NavPageIcon";
import { Group } from "./SettingsParts";

function PageCheck({ page, shown, pending, onToggle }: { page: NavPage; shown: boolean; pending: boolean; onToggle: () => void }) {
  const required = isProtectedNavPage(page.k);
  return (
    <button
      type="button"
      role="checkbox"
      aria-checked={shown}
      disabled={required || pending}
      data-nav-visibility={page.k}
      onClick={onToggle}
      className={cx(
        "flex min-h-11 w-full items-center gap-3 px-3 py-2 text-left transition-colors",
        required ? "cursor-default" : "hover:bg-hover",
      )}
    >
      <CheckMark on={shown} className={required ? "opacity-60" : undefined} />
      <span aria-hidden className="flex size-7 shrink-0 items-center justify-center rounded-control bg-inset text-ink-2 shadow-hairline">
        <NavPageIcon icon={page.icon} navIconUrl={page.navIconUrl} manager={page.manager} size={14} templateSize={15} />
      </span>
      <span className="min-w-0 flex-1 break-words text-meta text-ink">{page.label}</span>
      {required && <span className="shrink-0 text-submeta text-ink-3">{t("sidebar-display.required")}</span>}
    </button>
  );
}

export function SidebarNavVisibilityGroup() {
  const { all, hiddenNavPages: hidden, syncedVisibility } = useNavPages();
  const [pending, setPending] = useState(false);
  const scope = feedCacheScope();
  const prefs = useSidebarPrefs();
  const builtIn = all.filter((p) => !p.k.startsWith("p:"));
  const extensions = all.filter((p) => p.k.startsWith("p:"));
  const save = async (keys: string[], hide: boolean) => {
    setPending(true);
    try {
      for (const key of keys) {
        const result = scope === feedCacheScope() && await patchSidebarVisibility(hide ? "omit_page" : "restore_page", key);
        if (result !== "saved") {
          toast(t("sidebar-display.save_failed"), "error");
          return false;
        }
      }
      return true;
    } catch {
      toast(t("sidebar-display.save_failed"), "error");
      return false;
    } finally {
      setPending(false);
    }
  };

  const renderPage = (page: NavPage) => {
    const enabled = sidebarPageEnabled(page, prefs);
    const shown = enabled && !hidden.has(page.k);
    const toggle = async () => {
      if (enabled || hidden.has(page.k)) {
        if (syncedVisibility) {
          if (!await save([page.k], shown) || scope !== feedCacheScope()) return;
        } else toggleNavPageHidden(page.k);
      }
      if (!enabled) setPageShown(page.k, true);
    };
    return <PageCheck key={page.k} page={page} shown={shown} pending={pending} onToggle={toggle} />;
  };

  const reset = async () => {
    const before = syncedVisibility ? [...hidden] : resetHiddenNavPages();
    if (syncedVisibility && !await save(before, false)) return;
    toast(t("sidebar-display.nav_reset_done"), "info", {
      label: t("sidebar-display.undo"),
      run: () => syncedVisibility ? void save(before, true) : restoreHiddenNavPages(before),
    });
  };

  return (
    <Group
      anchor="sidebar-visibility"
      title={t("sidebar-display.nav_header")}
      right={hidden.size > 0 ? <Button tone="quiet" disabled={pending} onClick={reset} className="-mb-1 h-6 px-2 text-submeta">{t("sidebar-display.reset")}</Button> : undefined}
    >
      {builtIn.map(renderPage)}
      {extensions.length > 0 && (
        <div className="flex min-h-11 items-center bg-inset px-3 py-1.5">
          <h3 className="min-w-0 flex-1 break-words text-meta font-medium text-ink-2">{t("sidebar-display.extensions_group")}</h3>
        </div>
      )}
      {extensions.map(renderPage)}
    </Group>
  );
}
