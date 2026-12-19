import { useEffect, useRef, useState } from "react";
import { api, ApiError } from "./api";
import { extRoot } from "./extension-api";
import { EXTENSIONS_CHANGED, type QuickPrompt } from "./extension-prompts";
import { afterFirstMessages } from "./first-screen-gate";
import { documentPage, latestRequest, visiblePoll } from "./visible-poll";
import { onHubEvent, useStore } from "./store";

const EMPTY: never[] = [];

// Declarative lists refresh on reconnect, visibility and local extension changes, never while the page is hidden.
export function watchDeclaredList<T>(
  read: () => Promise<Record<string, T[]>>, key: string, refreshMs: number,
  update: (items: T[]) => void, requested?: () => boolean,
): () => void {
  const request = latestRequest<Record<string, T[]>>(
    (result) => {
      const items = result?.[key];
      if (Array.isArray(items)) update(items);
    },
    // A 404 confirms absence. A transport or server failure leaves the last answer in place.
    (error) => { if (error instanceof ApiError && error.status === 404) update(EMPTY); },
  );
  const load = () => {
    if (documentPage.visible() && requested?.() !== false) void request.run(read);
  };
  const stopPoll = visiblePoll(load, refreshMs, documentPage);
  const off = onHubEvent("hello", load);
  window.addEventListener(EXTENSIONS_CHANGED, load);
  return () => { request.dispose(); off(); stopPoll(); window.removeEventListener(EXTENSIONS_CHANGED, load); };
}

export function useDeclaredResult<T>(
  path: string, key: string, refreshMs = 0, options?: { need?: boolean; skip?: boolean },
): { items: T[]; loaded: boolean } {
  const skip = options?.skip ?? false;
  const enabled = useStore((s) => s.features.includes("extensions") || s.features.includes("plugins")) && !skip;
  const known = useStore((s) => s.conn === "online");
  const [items, setItems] = useState<T[]>();
  const ready = useRef(false);
  const pending = useRef<(() => void) | null>(null);
  const need = options?.need;
  const defer = need !== undefined;
  useEffect(() => {
    if (!enabled) { setItems(undefined); return; }
    let stop: (() => void) | undefined;
    const start = () => {
      pending.current = null;
      ready.current = true;
      stop = watchDeclaredList(() => api<Record<string, T[]>>(`${extRoot()}/-/${path}`), key, refreshMs, setItems);
    };
    if (!defer || ready.current) start();
    else {
      // The first read covers refresh hints received while the transcript is loading.
      pending.current = start;
      void afterFirstMessages().then(() => { if (pending.current === start) start(); });
    }
    return () => { pending.current = null; stop?.(); };
  }, [enabled, path, key, refreshMs, defer]);
  useEffect(() => { if (need) pending.current?.(); }, [enabled, need]);
  // A skipped catalog has no answer even when the hub is online.
  return { items: enabled ? items ?? EMPTY : EMPTY, loaded: !skip && (enabled ? !!items : known) };
}

export function useDeclaredList<T>(path: string, key: string): T[] { return useDeclaredResult<T>(path, key).items; }
export function useQuickPrompts(need: boolean): QuickPrompt[] {
  return useDeclaredResult<QuickPrompt>("prompts", "prompts", 0, { need }).items;
}
