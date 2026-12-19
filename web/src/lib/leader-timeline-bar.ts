// Browser-local direction view-bar preferences, partitioned per hub and credential with cross-tab synchronization.
import { useSyncExternalStore } from "react";
import { onCredentialChange } from "./api";
import { BASE } from "./base";
import { CREDENTIAL_EPOCH_KEY } from "./credential-epoch";
import { feedCacheScope, scopedKey } from "./feed-cache";

const BAR_SUFFIX = "leader-timeline-bar-hidden";
const FALLBACK_KEY = `persona${BASE}:${BAR_SUFFIX}`;
const legacyModeKey = (sessionKey: string) => `persona.leaderTimelineMode:${sessionKey}`;
const fallbackMemory = new Map<string, boolean>();
const listeners = new Set<() => void>();
const notify = () => listeners.forEach((listener) => listener());

function storageKey(): string {
  return scopedKey(feedCacheScope(), BAR_SUFFIX) ?? FALLBACK_KEY;
}

const storageChanged = (event: StorageEvent) => {
  if (
    event.key === null ||
    event.key === FALLBACK_KEY ||
    event.key.endsWith(`:${BAR_SUFFIX}`) ||
    event.key === "persona.token" ||
    event.key === "persona.tokenId" ||
    event.key === CREDENTIAL_EPOCH_KEY
  ) {
    fallbackMemory.clear();
    notify();
  }
};

function subscribe(listener: () => void): () => void {
  if (!listeners.size && typeof window !== "undefined") window.addEventListener("storage", storageChanged);
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (!listeners.size && typeof window !== "undefined") window.removeEventListener("storage", storageChanged);
  };
}

onCredentialChange(() => {
  fallbackMemory.clear();
  notify();
});

export function leaderTimelineBarHidden(): boolean {
  const key = storageKey();
  if (fallbackMemory.has(key)) return fallbackMemory.get(key)!;
  try {
    return typeof localStorage !== "undefined" && localStorage.getItem(key) === "1";
  } catch {
    return false;
  }
}

export function setLeaderTimelineBarHidden(hidden: boolean): void {
  const key = storageKey();
  try {
    if (typeof localStorage !== "undefined") {
      if (hidden) localStorage.setItem(key, "1");
      else localStorage.removeItem(key);
      fallbackMemory.delete(key);
    } else {
      fallbackMemory.set(key, hidden);
    }
  } catch {
    fallbackMemory.set(key, hidden);
  }
  notify();
}

export function leaderTimelineModeKey(sessionKey: string): string {
  return scopedKey(feedCacheScope(), `leader-timeline-mode:${sessionKey}`) ?? legacyModeKey(sessionKey);
}

/** Read the scoped choice, falling back once to the preference saved before credential partitioning existed. */
export function leaderTimelineFullLog(sessionKey: string): boolean {
  const key = leaderTimelineModeKey(sessionKey), legacy = legacyModeKey(sessionKey);
  try {
    const saved = localStorage.getItem(key);
    return (saved === null && key !== legacy ? localStorage.getItem(legacy) : saved) === "full";
  } catch {
    return false;
  }
}

export const useLeaderTimelineBarHidden = () =>
  useSyncExternalStore(subscribe, leaderTimelineBarHidden, () => false);
