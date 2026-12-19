// Browser-local Health layout trial (#30935). Loaded only with Health or Settings › Labs.
import { useSyncExternalStore } from "react";

export const HEALTH_WORKSPACE_KEY = "persona.labs.health_workspace";

const listeners = new Set<() => void>();

export function healthWorkspaceLab(): boolean {
  try {
    return localStorage.getItem(HEALTH_WORKSPACE_KEY) === "1";
  } catch {
    return false;
  }
}

export function writeHealthWorkspaceLab(on: boolean): boolean {
  const value = on ? "1" : null;
  try {
    if (value === null) localStorage.removeItem(HEALTH_WORKSPACE_KEY);
    else localStorage.setItem(HEALTH_WORKSPACE_KEY, value);
    if (localStorage.getItem(HEALTH_WORKSPACE_KEY) !== value) return false;
  } catch {
    return false;
  }
  listeners.forEach((listener) => listener());
  return true;
}

export function subscribeHealthWorkspaceLab(listener: () => void): () => void {
  listeners.add(listener);
  const storage = (event: StorageEvent) => {
    if (event.key === null || event.key === HEALTH_WORKSPACE_KEY) listener();
  };
  window.addEventListener("storage", storage);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("storage", storage);
  };
}

export function useHealthWorkspaceLab(): boolean {
  return useSyncExternalStore(subscribeHealthWorkspaceLab, healthWorkspaceLab);
}
