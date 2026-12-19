import { useSyncExternalStore } from "react";

export type MainChatReturnPosition = "latest" | "restore";

const KEY = "persona.main-chat-return-position";
const listeners = new Set<() => void>();

export function mainChatReturnPosition(): MainChatReturnPosition {
  try {
    return localStorage.getItem(KEY) === "restore" ? "restore" : "latest";
  } catch {
    return "latest";
  }
}

export function setMainChatReturnPosition(position: MainChatReturnPosition): void {
  try {
    if (position === "restore") localStorage.setItem(KEY, "restore");
    else localStorage.removeItem(KEY);
  } catch {
    // Storage unavailable. The browser keeps the default.
  }
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  window.addEventListener("storage", listener);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("storage", listener);
  };
}

export const useMainChatReturnPosition = () => useSyncExternalStore(subscribe, mainChatReturnPosition, () => "latest");
