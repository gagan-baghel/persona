// Settings › Appearance › "Show token speed (TPS) in Assistant chats" (#26174): browser-local preference (default off)
// controlling whether Persona Assistant chats display live and latest-turn token generation speed (tok/s) and
// click-to-open speed details above the composer. Syncs across tabs via storage events.
import { useSyncExternalStore } from "react";

export const ASSISTANT_TOKEN_SPEED_KEY = "persona.assistantTokenSpeed";
let fallback = false;
const listeners = new Set<() => void>();
const notify = () => listeners.forEach((l) => l());
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
};

export function assistantTokenSpeedShown(): boolean {
  try {
    if (typeof localStorage === "undefined") return fallback;
    const raw = localStorage.getItem(ASSISTANT_TOKEN_SPEED_KEY);
    return raw === "1" || raw === "true";
  } catch {
    return fallback;
  }
}

export function setAssistantTokenSpeedShown(shown: boolean) {
  fallback = shown;
  try {
    if (typeof localStorage !== "undefined") {
      if (shown) localStorage.setItem(ASSISTANT_TOKEN_SPEED_KEY, "1");
      else localStorage.removeItem(ASSISTANT_TOKEN_SPEED_KEY);
    }
  } catch {
    // Keep fallback in memory when storage is unavailable.
  }
  notify();
}

if (typeof window !== "undefined") {
  addEventListener("storage", (e) => {
    if (e.key === null || e.key === ASSISTANT_TOKEN_SPEED_KEY) notify();
  });
}

export const useAssistantTokenSpeed = () =>
  useSyncExternalStore(subscribe, assistantTokenSpeedShown, assistantTokenSpeedShown);
