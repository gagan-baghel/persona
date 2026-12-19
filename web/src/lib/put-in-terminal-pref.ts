// Settings › Agents › "Offer Put in terminal on commands in chats" (docs/web/web.md "Put in terminal"): on unless turned
// off, kept by this browser like the Terminal row's switch (lib/shell-entry.ts). Read by the chat's button and Settings,
// never by the first screen.
import { useSyncExternalStore } from "react";

const KEY = "chat.putInTerminal";
const listeners = new Set<() => void>();

export function getPutInTerminal(): boolean {
  try {
    return localStorage.getItem(KEY) !== "0";
  } catch {
    return true;
  }
}

export function setPutInTerminal(on: boolean): void {
  try {
    if (on) localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, "0");
  } catch {
    // storage unavailable: nothing is kept, the default (on) stays
  }
  listeners.forEach((l) => l());
}

const subscribe = (l: () => void) => {
  listeners.add(l);
  if (typeof window !== "undefined") window.addEventListener("storage", l);
  return () => {
    listeners.delete(l);
    if (typeof window !== "undefined") window.removeEventListener("storage", l);
  };
};

export function usePutInTerminalSetting(): boolean {
  return useSyncExternalStore(subscribe, getPutInTerminal, () => true);
}
