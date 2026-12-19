// Sidebar header fullscreen toggle (`core/navigation.fullscreen`, #28869 Phase 3-a3).
// Mounted only when `core/navigation.fullscreen` is pinned in `core/navigation.sidebar-header`,
// so default layouts attach zero listeners and read zero extra copy on first paint.
import { useEffect, useState } from "react";
import { t } from "../i18n";
import { cx } from "../ui/atoms";
import { Icon } from "../ui/icons";
import type { SidebarHeaderVariant } from "./sidebar-placements";

type FullscreenDocument = Document & {
  webkitFullscreenElement?: Element | null;
  webkitFullscreenEnabled?: boolean;
  webkitExitFullscreen?: () => Promise<void> | void;
};
type FullscreenRoot = HTMLElement & { webkitRequestFullscreen?: () => Promise<void> | void };

export const SIDEBAR_HEADER_BTN = "touch-hit flex shrink-0 items-center justify-center rounded-control transition-[background-color,transform] duration-150 hover:bg-hover hover:text-ink active:scale-[0.96]";
export const SIDEBAR_HEADER_LABELED = "h-7 gap-1 px-1.5 text-label font-medium whitespace-nowrap";

export function SidebarFullscreenButton({ placementId, variant = "icon" }: { placementId: string; variant?: SidebarHeaderVariant }) {
  const doc = document as FullscreenDocument;
  const root = doc.documentElement as FullscreenRoot;
  const current = () => Boolean(doc.fullscreenElement || doc.webkitFullscreenElement);
  const [full, setFull] = useState(current);

  useEffect(() => {
    const changed = () => setFull(current());
    doc.addEventListener("fullscreenchange", changed);
    doc.addEventListener("webkitfullscreenchange", changed);
    changed();
    return () => {
      doc.removeEventListener("fullscreenchange", changed);
      doc.removeEventListener("webkitfullscreenchange", changed);
    };
  }, []);

  const standard = typeof root.requestFullscreen === "function" && typeof doc.exitFullscreen === "function" && doc.fullscreenEnabled !== false;
  const webkit = typeof root.webkitRequestFullscreen === "function" && typeof doc.webkitExitFullscreen === "function" && doc.webkitFullscreenEnabled !== false;
  if (!standard && !webkit) return null;

  const label = t(full ? "sidebar.exit_fullscreen" : "sidebar.enter_fullscreen");
  const toggle = () => {
    try {
      const result = current()
        ? doc.fullscreenElement ? doc.exitFullscreen() : doc.webkitExitFullscreen?.()
        : standard ? root.requestFullscreen() : root.webkitRequestFullscreen?.();
      void Promise.resolve(result).catch(() => {});
    } catch {
      // Browsers may reject fullscreen requests even when they advertise the API.
    }
  };

  const labeled = variant === "icon-label";
  return (
    // renders the projected sidebar fullscreen action
    <button
      type="button"
      data-sidebar-fullscreen-btn
      data-ui-placement={placementId}
      data-ui-variant={labeled ? "icon-label" : undefined}
      aria-label={label}
      aria-pressed={full}
      title={label}
      onClick={toggle}
      className={cx(SIDEBAR_HEADER_BTN, "text-ink-2", labeled ? SIDEBAR_HEADER_LABELED : "size-7")}
    >
      <Icon name={full ? "collapse" : "expand"} size={labeled ? 14 : 15} stroke={1.8} className="shrink-0" />
      {labeled && <span data-sidebar-header-label className="max-w-16 truncate @max-[200px]:hidden">{label}</span>}
    </button>
  );
}

function toggleThemeMod(mod: typeof import("./theme"), cur: ReturnType<typeof mod.themePreference>) {
  mod.setTheme(cur === "light" ? "dark" : cur === "dark" ? "light" : document.documentElement.classList.contains("dark") ? "light" : "dark");
}

function SidebarThemeLoaded({ mod, placementId }: { mod: typeof import("./theme"); placementId: string }) {
  const theme = mod.useTheme();
  const label = t(theme === "light" ? "sidebar.theme_light" : theme === "dark" ? "sidebar.theme_dark" : "sidebar.theme_system");
  const title = `${t("sidebar.appearance")}: ${label}`;
  return (
    // renders the projected sidebar theme quick action
    <button type="button" data-sidebar-theme-btn data-ui-placement={placementId} data-ui-variant="icon-label" aria-label={title} title={title} onClick={() => toggleThemeMod(mod, theme)} className={cx(SIDEBAR_HEADER_BTN, "text-ink-2", SIDEBAR_HEADER_LABELED)}>
      <Icon name={theme === "light" ? "sun" : theme === "dark" ? "moon" : "monitor"} size={14} stroke={1.8} className="shrink-0" />
      <span data-sidebar-header-label className="max-w-16 truncate @max-[200px]:hidden">{label}</span>
    </button>
  );
}

/** Lazy-loaded sidebar header theme toggle, mounted only when `core/navigation.theme` uses `icon-label`. */
export function SidebarThemeButton({ placementId }: { placementId: string }) {
  const [mod, setMod] = useState<typeof import("./theme") | null>(null);
  useEffect(() => {
    let active = true;
    void import("./theme").then((loaded) => { if (active) setMod(loaded); });
    return () => { active = false; };
  }, []);
  if (mod) return <SidebarThemeLoaded mod={mod} placementId={placementId} />;
  const label = t("sidebar.appearance");
  return (
    // renders the projected sidebar theme quick action
    <button type="button" data-sidebar-theme-btn data-ui-placement={placementId} data-ui-variant="icon-label" aria-label={label} title={label} onClick={() => void import("./theme").then((m) => { setMod(m); toggleThemeMod(m, m.themePreference()); })} className={cx(SIDEBAR_HEADER_BTN, "text-ink-2", SIDEBAR_HEADER_LABELED)}>
      <Icon name="monitor" size={14} stroke={1.8} className="shrink-0" />
      <span data-sidebar-header-label className="max-w-16 truncate @max-[200px]:hidden">{label}</span>
    </button>
  );
}
