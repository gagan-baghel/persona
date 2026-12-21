// Which platform the browser is on, for the Mod key (⌘ on Apple platforms, Ctrl elsewhere) and the names of keys.
// Kept apart from shortcuts.ts, with no imports, so a lazy view that only names keys (views/extensions/CodeViews.tsx)
// does not pull the shortcut registry into its chunk graph and move the first screen's chunks.
// It also tells a browser tab from a window without browser tabs, for the defaults that would take the browser's own keys.

export type Platform = "mac" | "other";

/** ⌘ is Mod on Apple platforms (Mac, iPad Safari asking for the desktop site), Ctrl everywhere else. */
export function platformOf(nav?: { platform?: string; userAgent?: string; userAgentData?: { platform?: string } }): Platform {
  const hint = nav?.userAgentData?.platform || nav?.platform || nav?.userAgent || "";
  return /mac|iphone|ipad|ipod/i.test(hint) ? "mac" : "other";
}

let detected: Platform | null = null;
export function currentPlatform(): Platform {
  detected ??= platformOf(typeof navigator === "undefined" ? undefined : (navigator as unknown as Parameters<typeof platformOf>[0]));
  return detected;
}

/** What the modifier is called on this platform, for messages: "needs Ctrl" / "needs ⌘". */
export const modName = (p: Platform) => (p === "mac" ? "⌘" : "Ctrl");

/**
 * The kind of window the page is in: a browser "tab", where ⌘/Ctrl+1–9 are the browser's own "go to tab N", or an "app"
 * window, which has no browser tabs: the desktop app (its preload sets `window.personaDesktop`) or the web client
 * installed as an app (`display-mode: standalone`, as lib/pwa.ts reads it; iOS's `navigator.standalone` on the Home Screen).
 */
export type WindowKind = "tab" | "app";

export function windowKindOf(env?: { desktop?: boolean; standalone?: boolean }): WindowKind {
  return env?.desktop || env?.standalone ? "app" : "tab";
}

let kind: WindowKind | null = null;
/** Read once: a page does not move between a browser tab and an app window. */
export function currentWindowKind(): WindowKind {
  kind ??= windowKindOf(
    typeof window === "undefined"
      ? undefined
      : {
          desktop: Boolean(window.personaDesktop),
          standalone:
            (typeof matchMedia === "function" && matchMedia("(display-mode: standalone)")?.matches === true) ||
            (typeof navigator !== "undefined" && (navigator as { standalone?: boolean }).standalone === true),
        },
  );
  return kind;
}
