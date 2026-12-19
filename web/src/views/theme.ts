import { storedValue, storeValue } from "../lib/compatibility";
import { parseTheme, THEME_KEY } from "../lib/settings/appearance-prefs";
import { useSyncExternalStore } from "react";

export type Theme = "system" | "light" | "dark";

const listeners = new Set<() => void>();
const media = matchMedia("(prefers-color-scheme: dark)");

export function themePreference(): Theme {
  return parseTheme(storedValue(THEME_KEY));
}

function apply(syncDesktop = false) {
  const t = themePreference();
  document.documentElement.classList.toggle("dark", t === "dark" || (t === "system" && media.matches));
  // The browser's / installed app's bar (index.html's theme-color metas): the system's scheme, or the one picked here.
  document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]').forEach((m) => {
    m.media = t === "system" ? `(prefers-color-scheme: ${m.dataset.scheme})` : m.dataset.scheme === t ? "all" : "not all";
  });
  if (syncDesktop && typeof window !== "undefined") window.personaDesktop?.setThemeSource?.(t);
}

media.addEventListener("change", () => apply(false));

// Another tab of this browser picked a theme (or its storage was cleared): this one follows at once, and its Settings
// show the theme it shows (they read the stored choice).
if (typeof window !== "undefined")
  window.addEventListener("storage", (e) => {
    if (e.key !== null && e.key !== THEME_KEY) return;
    apply(true);
    listeners.forEach((l) => l());
  });

export function setTheme(t: Theme) {
  storeValue(THEME_KEY, t);
  apply(true);
  listeners.forEach((l) => l());
}

export function useTheme(): Theme {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    themePreference,
  );
}
