// Shared resizable split-pane layout constants and synchronized width hook for Core Tasks and Task Workspace
// (#19908 P4-18a). Aligns the default left pane width with the main sidebar (SIDEBAR_DEFAULT = 284px) and keeps
// Workspace <-> List view switches synchronized via one localStorage key with zero jump.
import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import { SIDEBAR_DEFAULT } from "../../lib/layout";
import { useResizableTreeWidth, type ResizableTreeWidth } from "../../ui/TreePaneSplitter";

export const TASKS_SPLIT_WIDTH_KEY = "persona.tasksSplitWidth";
export const TASKS_SPLIT_DEFAULT = SIDEBAR_DEFAULT;
export const TASKS_SPLIT_MIN = 260;
export const TASKS_SPLIT_MAX = 480;
export const TASKS_SPLIT_RIGHT_MIN = 420;
export const TASKS_RAIL_ANIM_MS = 240;

const splitListeners = new Set<(width: number) => void>();

let sharedRailCollapsed = false;
const railListeners = new Set<(collapsed: boolean, animate: boolean) => void>();

function notifyRailListeners(next: boolean, animate: boolean): void {
  railListeners.forEach((listener) => listener(next, animate));
}

export function readTasksRailCollapsed(): boolean {
  return sharedRailCollapsed;
}

export function setTasksRailCollapsed(next: boolean, animate = false): void {
  if (sharedRailCollapsed === next) return;
  sharedRailCollapsed = next;
  notifyRailListeners(next, animate);
}

/** Test helper: clears module-level rail collapse state between test cases. */
export function resetTasksRailCollapsedForTest(): void {
  sharedRailCollapsed = false;
  notifyRailListeners(false, false);
}

export interface TasksRailCollapsedOptions {
  narrow: boolean;
}

export interface TasksRailCollapsedState {
  /** Effective collapsed state for the current viewport (always false on narrow single-pane viewports). */
  collapsed: boolean;
  /** True for TASKS_RAIL_ANIM_MS after a desktop toggle so left-rail width/opacity transitions smoothly. */
  animating: boolean;
  /** Toggle desktop left-rail collapsed state across all Tasks views (no-op on narrow viewports). */
  toggle: () => void;
  /** Set desktop left-rail collapsed state directly without triggering collapse animation. */
  setCollapsed: (next: boolean) => void;
}

export function useTasksRailCollapsed({ narrow }: TasksRailCollapsedOptions): TasksRailCollapsedState {
  const [rawCollapsed, setRawCollapsed] = useState<boolean>(readTasksRailCollapsed);
  const [rawAnimating, setRawAnimating] = useState(false);
  const narrowRef = useRef(narrow);
  const animTimerRef = useRef<number | null>(null);
  narrowRef.current = narrow;

  const clearAnimTimer = useCallback(() => {
    if (animTimerRef.current !== null) {
      window.clearTimeout(animTimerRef.current);
      animTimerRef.current = null;
    }
  }, []);

  useEffect(() => {
    const sync = (next: boolean, animate: boolean) => {
      setRawCollapsed(next);
      if (animate && !narrowRef.current) {
        setRawAnimating(true);
        clearAnimTimer();
        animTimerRef.current = window.setTimeout(() => {
          animTimerRef.current = null;
          setRawAnimating(false);
        }, TASKS_RAIL_ANIM_MS);
      } else {
        clearAnimTimer();
        setRawAnimating(false);
      }
    };
    railListeners.add(sync);
    setRawCollapsed(readTasksRailCollapsed());
    return () => {
      railListeners.delete(sync);
      clearAnimTimer();
    };
  }, [clearAnimTimer]);

  useEffect(() => {
    if (narrow) {
      clearAnimTimer();
      setRawAnimating(false);
    }
  }, [narrow, clearAnimTimer]);

  const toggle = useCallback(() => {
    if (narrowRef.current) return;
    setTasksRailCollapsed(!sharedRailCollapsed, true);
  }, []);

  const setCollapsed = useCallback((next: boolean) => {
    setTasksRailCollapsed(next, false);
  }, []);

  return {
    collapsed: narrow ? false : rawCollapsed,
    animating: narrow ? false : rawAnimating,
    toggle,
    setCollapsed,
  };
}

function clampTasksSplitWidth(value: number, min: number, max: number): number {
  return Math.round(Math.max(min, Math.min(max, value)));
}

export function readStoredTasksSplitWidth(): number {
  try {
    if (typeof localStorage === "undefined") return TASKS_SPLIT_DEFAULT;
    const raw = localStorage.getItem(TASKS_SPLIT_WIDTH_KEY);
    if (raw === null || raw === "") return TASKS_SPLIT_DEFAULT;
    const parsed = Number(raw);
    return Number.isFinite(parsed) && parsed > 0
      ? clampTasksSplitWidth(parsed, TASKS_SPLIT_MIN, TASKS_SPLIT_MAX)
      : TASKS_SPLIT_DEFAULT;
  } catch {
    return TASKS_SPLIT_DEFAULT;
  }
}

function notifySplitListeners(next: number): void {
  splitListeners.forEach((listener) => listener(next));
}

if (typeof addEventListener !== "undefined") {
  addEventListener("storage", (e: StorageEvent) => {
    if (e.key === TASKS_SPLIT_WIDTH_KEY || e.key === null) {
      notifySplitListeners(readStoredTasksSplitWidth());
    }
  });
}

export interface TasksSplitWidthOptions {
  containerRef: RefObject<HTMLElement | null>;
  observeKey?: unknown;
}

export function useTasksSplitWidth({
  containerRef,
  observeKey,
}: TasksSplitWidthOptions): ResizableTreeWidth {
  const pane = useResizableTreeWidth({
    storageKey: TASKS_SPLIT_WIDTH_KEY,
    defaultWidth: TASKS_SPLIT_DEFAULT,
    minWidth: TASKS_SPLIT_MIN,
    maxWidth: TASKS_SPLIT_MAX,
    minViewerWidth: TASKS_SPLIT_RIGHT_MIN,
    containerRef,
    observeKey,
  });

  const { setWidth: rawSetWidth, commitWidth: rawCommitWidth, resetWidth: rawResetWidth, min, max } = pane;

  useEffect(() => {
    const sync = (next: number) => rawSetWidth(next);
    splitListeners.add(sync);
    return () => {
      splitListeners.delete(sync);
    };
  }, [rawSetWidth]);

  // Re-sync from storage whenever the split layout mounts or toggles active so switching
  // between Workspace and List never jumps even if the inactive view stayed mounted.
  useEffect(() => {
    rawSetWidth(readStoredTasksSplitWidth());
  }, [observeKey, rawSetWidth]);

  const commitWidth = useCallback(
    (next: number) => {
      rawCommitWidth(next);
      notifySplitListeners(clampTasksSplitWidth(next, min, max));
    },
    [rawCommitWidth, min, max],
  );

  const resetWidth = useCallback(() => {
    rawResetWidth();
    notifySplitListeners(TASKS_SPLIT_DEFAULT);
  }, [rawResetWidth]);

  return {
    width: pane.width,
    wanted: pane.wanted,
    min,
    max,
    setWidth: rawSetWidth,
    commitWidth,
    resetWidth,
  };
}
