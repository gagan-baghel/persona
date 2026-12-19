// Settings › Appearance › "Agent icon backdrop" & "Hosting engine badge": device-local presentation choices kept in
// this browser's storage (same pattern as lib/sidebar-icons.ts and ui/look.ts). Defaults ("none" = bare colored mark,
// badge shown = true) store nothing so behavior matches a clean install.
import { useSyncExternalStore } from "react";

export const AGENT_ICON_BACKDROPS = ["none", "circle"] as const;
export type AgentIconBackdrop = (typeof AGENT_ICON_BACKDROPS)[number];

const BACKDROP_KEY = "persona.agent-icon-backdrop";
const ENGINE_BADGE_KEY = "persona.agent-engine-badge";

let fallbackBackdrop: AgentIconBackdrop = "none";
let fallbackEngineBadge = true;

const listeners = new Set<() => void>();
const notify = () => listeners.forEach((l) => l());
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => void listeners.delete(l);
};

export function agentIconBackdrop(): AgentIconBackdrop {
  try {
    if (typeof localStorage === "undefined") return fallbackBackdrop;
    return localStorage.getItem(BACKDROP_KEY) === "circle" ? "circle" : "none";
  } catch {
    return fallbackBackdrop;
  }
}

export function setAgentIconBackdrop(mode: AgentIconBackdrop) {
  fallbackBackdrop = mode;
  try {
    if (typeof localStorage !== "undefined") {
      if (mode === "circle") localStorage.setItem(BACKDROP_KEY, mode);
      else localStorage.removeItem(BACKDROP_KEY);
    }
  } catch {
    // not kept: the next page starts with the default
  }
  notify();
}

export function agentEngineBadgeShown(): boolean {
  try {
    if (typeof localStorage === "undefined") return fallbackEngineBadge;
    return localStorage.getItem(ENGINE_BADGE_KEY) !== "0";
  } catch {
    return fallbackEngineBadge;
  }
}

export function setAgentEngineBadgeShown(shown: boolean) {
  fallbackEngineBadge = shown;
  try {
    if (typeof localStorage !== "undefined") {
      if (shown) localStorage.removeItem(ENGINE_BADGE_KEY);
      else localStorage.setItem(ENGINE_BADGE_KEY, "0");
    }
  } catch {
    // not kept: the next page starts with the default
  }
  notify();
}

if (typeof window !== "undefined") {
  addEventListener("storage", (e) => {
    if (e.key === null || e.key === BACKDROP_KEY || e.key === ENGINE_BADGE_KEY) notify();
  });
}

export const useAgentIconBackdrop = () => useSyncExternalStore(subscribe, agentIconBackdrop, agentIconBackdrop);
export const useAgentEngineBadgeShown = () => useSyncExternalStore(subscribe, agentEngineBadgeShown, agentEngineBadgeShown);
