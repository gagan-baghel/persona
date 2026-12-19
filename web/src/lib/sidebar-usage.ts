// "Launcher quota in the sidebar": when the usage card at the bottom of the sidebar (views/UsageBars.tsx) shows, and
// the alert level, the remaining share below which a quota needs attention (Settings › General › Basics & navigation).
import { useSyncExternalStore } from "react";

/** off: never; attention (the default): while a quota is below the alert level or pinned; always: whenever there is a
 *  reading. Stored as "0" (the old switch's off, still read as off), "always", or nothing; an older web reads any value
 *  but "0" as shown. */
export type SidebarUsageMode = "off" | "attention" | "always";
export const SIDEBAR_USAGE_KEY = "persona.sidebar-usage";

/** The alert level: remaining headroom in percentage points (above a protection reserve, when there is one) below which
 *  a quota turns orange and the card shows. Red stays below 5. A whole number from 10 to 90. */
export const SIDEBAR_USAGE_ALERT_KEY = "persona.sidebar-usage-alert";
export const USAGE_ALERT_DEFAULT = 20;
export const USAGE_ALERT_MIN = 10;
export const USAGE_ALERT_MAX = 90;

function subscribe(l: () => void) {
  addEventListener("storage", l);
  return () => removeEventListener("storage", l);
}

function read(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function sidebarUsageMode(): SidebarUsageMode {
  const v = read(SIDEBAR_USAGE_KEY);
  return v === "0" ? "off" : v === "always" ? "always" : "attention";
}

export function useSidebarUsageMode(shown?: boolean): SidebarUsageMode {
  const local = useSyncExternalStore(subscribe, sidebarUsageMode, (): SidebarUsageMode => "attention");
  if (shown === undefined) return local;
  return shown ? (local === "always" ? "always" : "attention") : "off";
}

/** A stored alert level, or the default for anything that is not a whole number in range. */
export function parseUsageAlert(raw: string | null): number {
  const n = raw === null ? NaN : Number(raw);
  return Number.isInteger(n) && n >= USAGE_ALERT_MIN && n <= USAGE_ALERT_MAX ? n : USAGE_ALERT_DEFAULT;
}

let alertRaw: string | null | undefined;
let alertAt = USAGE_ALERT_DEFAULT;

/** The current alert level. Cheap enough to call for every bar: it parses only when the stored value changed. */
export function usageAlertAt(): number {
  const raw = read(SIDEBAR_USAGE_ALERT_KEY);
  if (raw !== alertRaw) {
    alertRaw = raw;
    alertAt = parseUsageAlert(raw);
  }
  return alertAt;
}

/** Subscribes a view whose colours follow the alert level, so it draws again when the level changes. */
export const useUsageAlertAt = () => useSyncExternalStore(subscribe, usageAlertAt, () => USAGE_ALERT_DEFAULT);
