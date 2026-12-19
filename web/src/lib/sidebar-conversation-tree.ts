import { useSyncExternalStore } from "react";

const KEY = "persona.sidebar-conversation-tree";
const listeners = new Set<() => void>();

export function readSidebarConversationTreeEnabled(): boolean {
  try {
    return localStorage.getItem(KEY) === "1";
  } catch {
    return false;
  }
}

export function writeSidebarConversationTreeEnabled(enabled: boolean): boolean {
  try {
    const value = enabled ? "1" : null;
    if (localStorage.getItem(KEY) === value) return true;
    if (enabled) localStorage.setItem(KEY, "1");
    else localStorage.removeItem(KEY);
  } catch {
    return false;
  }
  listeners.forEach((listener) => listener());
  return true;
}

export function subscribeSidebarConversationTree(listener: () => void): () => void {
  listeners.add(listener);
  const storageChanged = ({ key }: StorageEvent) => {
    if (key === KEY || key === null) listener();
  };
  if (typeof window !== "undefined") window.addEventListener("storage", storageChanged);
  return () => {
    listeners.delete(listener);
    if (typeof window !== "undefined") window.removeEventListener("storage", storageChanged);
  };
}

export function useSidebarConversationTreeEnabled(): boolean {
  return useSyncExternalStore(subscribeSidebarConversationTree, readSidebarConversationTreeEnabled, () => false);
}
