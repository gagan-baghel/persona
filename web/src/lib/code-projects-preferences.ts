import { useSyncExternalStore } from "react";
import { uiLabStorageKey } from "./labs-catalog";
import { uiLabPreference } from "./ui-lab-preferences";

// The active lens is a browser preference. Labs only controls whether the lens is available.
export const codeProjectsPreference = uiLabPreference("code_projects");
export const CODE_PROJECTS_LABS_KEY = uiLabStorageKey("code_projects");
export const CODE_PROJECTS_VIEW_KEY = "persona.codeProjects.view";
export const CODE_PROJECTS_GROUPING = "code-projects" as const;

const listeners = new Set<() => void>();

function stored(key: string): string | null {
  try { return localStorage.getItem(key); }
  catch { return null; }
}

function emit() {
  listeners.forEach((listener) => listener());
}

export const codeProjectsEnabled = codeProjectsPreference.read;

export function readCodeProjectsView(): boolean {
  return stored(CODE_PROJECTS_VIEW_KEY) === "1";
}

function write(key: string, on: boolean): boolean {
  const value = on ? "1" : null;
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
    return localStorage.getItem(key) === value;
  } catch {
    return false;
  }
}

export function writeCodeProjectsEnabled(on: boolean): boolean {
  // Leaving the lab on older hubs also leaves the local lens.
  if (!on && readCodeProjectsView() && !write(CODE_PROJECTS_VIEW_KEY, false)) return false;
  if (!codeProjectsPreference.writeLocal(on)) return false;
  emit();
  return true;
}

export function setCodeProjectsView(on: boolean): void {
  if (readCodeProjectsView() === on) return;
  write(CODE_PROJECTS_VIEW_KEY, on);
  emit();
}

export function subscribeCodeProjects(listener: () => void): () => void {
  listeners.add(listener);
  const storage = (event: StorageEvent) => {
    if (event.key === null || event.key === CODE_PROJECTS_VIEW_KEY) listener();
  };
  window.addEventListener("storage", storage);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("storage", storage);
  };
}

export function useCodeProjectsEnabled(): boolean {
  return useSyncExternalStore(codeProjectsPreference.subscribe, codeProjectsEnabled, () => false);
}

export function useCodeProjectsView(): boolean {
  return useSyncExternalStore(subscribeCodeProjects, readCodeProjectsView, () => false);
}
