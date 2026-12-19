// Settings › Appearance › "Top conversation topics bar": browser-local preference (default off) controlling whether
// ConversationTopicsSlot mounts the top ConversationTopicsBar in chats. Syncs across tabs via storage events.
import { useSyncExternalStore } from "react";

const KEY = "persona.conversation-topics-bar";
let fallback = false;
const listeners = new Set<() => void>();
const notify = () => listeners.forEach((l) => l());
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
};

export function conversationTopicsBarShown(): boolean {
  try {
    if (typeof localStorage === "undefined") return fallback;
    const raw = localStorage.getItem(KEY);
    return raw === "true" || raw === "1";
  } catch {
    return fallback;
  }
}

export function setConversationTopicsBarShown(shown: boolean) {
  fallback = shown;
  try {
    if (typeof localStorage !== "undefined") {
      if (shown) localStorage.setItem(KEY, "true");
      else localStorage.removeItem(KEY);
    }
  } catch {
    // Keep fallback in memory when storage is unavailable.
  }
  notify();
}

if (typeof window !== "undefined") {
  addEventListener("storage", (e) => {
    if (e.key === null || e.key === KEY) notify();
  });
}

export const useConversationTopicsBarShown = () =>
  useSyncExternalStore(subscribe, conversationTopicsBarShown, conversationTopicsBarShown);
