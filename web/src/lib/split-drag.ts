// Lightweight drag-and-drop bus for dragging sidebar sessions or split pane headers into Split Stage.
// Kept tiny so first-screen modules (SidebarRows, App) can subscribe without loading the full split-stage chunk.
import { useSyncExternalStore } from "react";

export const SPLIT_SESSION_DRAG_MIME = "application/x-persona-split-session";
export const SPLIT_TEXT_DRAG_PREFIX = "persona-split:";

export type SplitDragPayload =
  | { kind: "session"; mid: string; sid: string; title?: string }
  | { kind: "pane"; paneId: string; target: { mid: string; sid: string } | null; title?: string };

let activeDrag: SplitDragPayload | null = null;
const dragListeners = new Set<() => void>();

function notifyDragListeners() {
  dragListeners.forEach((fn) => fn());
}

if (typeof window !== "undefined") {
  const clearIfActive = () => {
    if (activeDrag !== null) {
      activeDrag = null;
      notifyDragListeners();
    }
  };
  window.addEventListener("dragend", clearIfActive, true);
  window.addEventListener("drop", clearIfActive, true);
}

export function startSplitDrag(payload: SplitDragPayload, dt?: DataTransfer | null) {
  activeDrag = payload;
  notifyDragListeners();
  if (!dt) return;
  const serialized = JSON.stringify(payload);
  try {
    dt.setData(SPLIT_SESSION_DRAG_MIME, serialized);
    dt.setData("text/plain", `${SPLIT_TEXT_DRAG_PREFIX}${serialized}`);
    dt.effectAllowed = "move";
  } catch {
    // Ignore DataTransfer restrictions in synthetic/headless environments.
  }
}

export function endSplitDrag() {
  if (activeDrag === null) return;
  activeDrag = null;
  notifyDragListeners();
}

export function getActiveSplitDrag(): SplitDragPayload | null {
  return activeDrag;
}

export function useActiveSplitDrag(): SplitDragPayload | null {
  return useSyncExternalStore(
    (cb) => {
      dragListeners.add(cb);
      return () => {
        dragListeners.delete(cb);
      };
    },
    getActiveSplitDrag,
    getActiveSplitDrag,
  );
}

export function hasSplitDragData(dt?: DataTransfer | null): boolean {
  if (activeDrag !== null) return true;
  if (!dt) return false;
  try {
    const types = Array.from(dt.types ?? []);
    return types.includes(SPLIT_SESSION_DRAG_MIME);
  } catch {
    return false;
  }
}

export function parseSplitDragPayload(raw: string | null | undefined): SplitDragPayload | null {
  if (!raw) return null;
  const trimmed = raw.startsWith(SPLIT_TEXT_DRAG_PREFIX) ? raw.slice(SPLIT_TEXT_DRAG_PREFIX.length) : raw;
  try {
    const parsed = JSON.parse(trimmed) as unknown;
    if (!parsed || typeof parsed !== "object") return null;
    const o = parsed as Record<string, unknown>;
    if (o.kind === "pane" && typeof o.paneId === "string" && o.paneId) {
      let target: { mid: string; sid: string } | null = null;
      if (o.target && typeof o.target === "object") {
        const t = o.target as Record<string, unknown>;
        if (typeof t.mid === "string" && t.mid && typeof t.sid === "string" && t.sid) {
          target = { mid: t.mid, sid: t.sid };
        }
      }
      return {
        kind: "pane",
        paneId: o.paneId,
        target,
        title: typeof o.title === "string" ? o.title : undefined,
      };
    }
    if (typeof o.mid === "string" && o.mid && typeof o.sid === "string" && o.sid) {
      return {
        kind: "session",
        mid: o.mid,
        sid: o.sid,
        title: typeof o.title === "string" ? o.title : undefined,
      };
    }
  } catch {
    return null;
  }
  return null;
}

export function readSplitDragPayload(dt?: DataTransfer | null): SplitDragPayload | null {
  if (dt) {
    try {
      const fromMime = parseSplitDragPayload(dt.getData(SPLIT_SESSION_DRAG_MIME));
      if (fromMime) return fromMime;
      const plain = dt.getData("text/plain");
      if (plain.startsWith(SPLIT_TEXT_DRAG_PREFIX)) {
        const fromText = parseSplitDragPayload(plain);
        if (fromText) return fromText;
      }
    } catch {
      // Fall through to activeDrag.
    }
  }
  return activeDrag;
}
