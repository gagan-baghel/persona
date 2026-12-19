// Settings › Labs: refined one-line chat status line and expanded session insights popover.
// Local to this browser (localStorage), off by default. Off preserves the previous footer and popover fully.
import { useSyncExternalStore } from "react";
export const SESSION_INSIGHTS_LAB_KEY = "persona.labs.session_insights";
const listeners = new Set<() => void>();

/** Whether the Session Insights & refined status line lab is enabled in this browser; unreadable storage reads as off. */
export function sessionInsightsLab(): boolean {
  try {
    return localStorage.getItem(SESSION_INSIGHTS_LAB_KEY) === "1";
  } catch {
    return false;
  }
}

export function writeSessionInsightsLab(enabled: boolean): boolean {
  const raw = enabled ? "1" : null;
  try {
    if (raw === null) localStorage.removeItem(SESSION_INSIGHTS_LAB_KEY);
    else localStorage.setItem(SESSION_INSIGHTS_LAB_KEY, raw);
    if (localStorage.getItem(SESSION_INSIGHTS_LAB_KEY) !== raw) return false;
  } catch {
    return false;
  }
  listeners.forEach((listener) => listener());
  return true;
}

export function subscribeSessionInsightsLab(listener: () => void): () => void {
  listeners.add(listener);
  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key === SESSION_INSIGHTS_LAB_KEY) listener();
  };
  if (typeof window !== "undefined") window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(listener);
    if (typeof window !== "undefined") window.removeEventListener("storage", onStorage);
  };
}

/** Reactive browser-local flag for the Session Insights & refined status line lab (default false). */
export function useSessionInsightsLab(): boolean {
  return useSyncExternalStore(subscribeSessionInsightsLab, sessionInsightsLab, () => false);
}
