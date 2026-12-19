// The Tasks page's third pane (#30043): task tree | task detail | the selected task's Agent session. Both Tasks views
// (Workspace and List) draw it through the shared TaskDetailView, so its fold states, its width and the Agent picked
// for a task live here, in one place both read. The fold states and the width are kept in this browser
// (`persona.tasksDetailFolded`, `persona.tasksSessionFolded`, `persona.tasksSessionWidth`, like the tree's
// `persona.tasksSplitWidth`); the layout drawn is worked out from them and the room there is (`resolveTaskPanes`),
// never written back, so a narrow window folding the detail does not change what the owner chose.
import { useCallback, useLayoutEffect, useState, useSyncExternalStore, type RefObject } from "react";
import { TASKS_SPLIT_RIGHT_MIN } from "./tasks-split-layout";

export const TASKS_DETAIL_FOLDED_KEY = "persona.tasksDetailFolded";
export const TASKS_SESSION_FOLDED_KEY = "persona.tasksSessionFolded";
export const TASKS_SESSION_WIDTH_KEY = "persona.tasksSessionWidth";
/** The session pane's width until it is dragged. */
export const TASKS_SESSION_DEFAULT = 480;
/** The narrowest the session pane is drawn: the side panel's least (lib/layout.ts PANEL_MIN), where a chat still fits. */
export const TASKS_SESSION_MIN = 360;
/** The narrowest the task detail is drawn beside the session pane: what it keeps beside the tree. */
export const TASKS_DETAIL_MIN = TASKS_SPLIT_RIGHT_MIN;

export interface TaskPanePrefs {
  detailFolded: boolean;
  sessionFolded: boolean;
  /** The session pane's chosen width (dragged or stored), before the room caps it. */
  sessionWidth: number;
}

/** What the page draws to the right of the tree. */
export interface TaskPaneLayout {
  /** False on phones and windows too narrow for the session pane: the detail alone, as before #30043. */
  available: boolean;
  detail: boolean;
  session: boolean;
  /** The detail is folded only because three panes do not fit (the owner's choice is still both open). */
  detailAutoFolded: boolean;
  /** The session pane's drawn width while it sits beside the detail; with the detail folded it takes the room. */
  sessionWidth: number;
  /** The widest the session pane may be dragged beside the detail. */
  sessionMax: number;
  /** The room right of the tree the two panes share. */
  room: number;
}

function clamp(value: number, min: number, max: number): number {
  return Math.round(Math.max(min, Math.min(max, value)));
}

/**
 * The panes drawn right of the tree, from the owner's choices and the room there (the width of the detail's host).
 * Phones (`narrow`) and a room too small for a session pane keep the detail alone. Otherwise a folded pane stays
 * folded, at least one of the two stays open, and when the room cannot hold both the detail folds first.
 */
export function resolveTaskPanes({ narrow, room, prefs }: { narrow: boolean; room: number; prefs: TaskPanePrefs }): TaskPaneLayout {
  const sessionMax = Math.max(TASKS_SESSION_MIN, Math.floor(room - TASKS_DETAIL_MIN));
  const sessionWidth = clamp(prefs.sessionWidth, TASKS_SESSION_MIN, sessionMax);
  if (narrow || room < TASKS_SESSION_MIN) {
    return { available: false, detail: true, session: false, detailAutoFolded: false, sessionWidth, sessionMax, room };
  }
  if (prefs.sessionFolded) {
    return { available: true, detail: true, session: false, detailAutoFolded: false, sessionWidth, sessionMax, room };
  }
  if (prefs.detailFolded) {
    return { available: true, detail: false, session: true, detailAutoFolded: false, sessionWidth, sessionMax, room };
  }
  const fits = room >= TASKS_DETAIL_MIN + TASKS_SESSION_MIN;
  return { available: true, detail: fits, session: true, detailAutoFolded: !fits, sessionWidth, sessionMax, room };
}

function readFlag(key: string): boolean {
  try {
    return typeof localStorage !== "undefined" && localStorage.getItem(key) === "1";
  } catch {
    return false;
  }
}

function writeFlag(key: string, on: boolean): void {
  try {
    if (on) localStorage.setItem(key, "1");
    else localStorage.removeItem(key);
  } catch {
    // storage refused (private mode): the choice lasts for this page only
  }
}

function readWidth(): number {
  try {
    if (typeof localStorage === "undefined") return TASKS_SESSION_DEFAULT;
    const raw = localStorage.getItem(TASKS_SESSION_WIDTH_KEY);
    const parsed = raw ? Number(raw) : NaN;
    return Number.isFinite(parsed) && parsed > 0 ? Math.max(TASKS_SESSION_MIN, Math.round(parsed)) : TASKS_SESSION_DEFAULT;
  } catch {
    return TASKS_SESSION_DEFAULT;
  }
}

function readPrefs(): TaskPanePrefs {
  return {
    detailFolded: readFlag(TASKS_DETAIL_FOLDED_KEY),
    sessionFolded: readFlag(TASKS_SESSION_FOLDED_KEY),
    sessionWidth: readWidth(),
  };
}

let prefs: TaskPanePrefs = readPrefs();
const prefListeners = new Set<() => void>();

function setPrefs(next: TaskPanePrefs): void {
  if (next.detailFolded === prefs.detailFolded && next.sessionFolded === prefs.sessionFolded && next.sessionWidth === prefs.sessionWidth) return;
  prefs = next;
  prefListeners.forEach((listener) => listener());
}

function subscribePrefs(listener: () => void): () => void {
  prefListeners.add(listener);
  return () => {
    prefListeners.delete(listener);
  };
}

if (typeof addEventListener !== "undefined") {
  addEventListener("storage", (e: StorageEvent) => {
    if (e.key === null || e.key === TASKS_DETAIL_FOLDED_KEY || e.key === TASKS_SESSION_FOLDED_KEY || e.key === TASKS_SESSION_WIDTH_KEY) {
      setPrefs(readPrefs());
    }
  });
}

export function taskPanePrefs(): TaskPanePrefs {
  return prefs;
}

/** Folds or unfolds the detail. Unfolding it never leaves both closed: the session pane opens if it was folded. */
export function setTaskDetailFolded(folded: boolean): void {
  // at least one of the two stays open
  const sessionFolded = folded ? false : prefs.sessionFolded;
  writeFlag(TASKS_DETAIL_FOLDED_KEY, folded);
  writeFlag(TASKS_SESSION_FOLDED_KEY, sessionFolded);
  setPrefs({ ...prefs, detailFolded: folded, sessionFolded });
}

/** Folds or unfolds the session pane; folding it opens the detail if that was folded. */
export function setTaskSessionFolded(folded: boolean): void {
  const detailFolded = folded ? false : prefs.detailFolded;
  writeFlag(TASKS_SESSION_FOLDED_KEY, folded);
  writeFlag(TASKS_DETAIL_FOLDED_KEY, detailFolded);
  setPrefs({ ...prefs, sessionFolded: folded, detailFolded });
}

/** A drag's width, drawn but not kept yet. */
export function setTaskSessionWidth(width: number): void {
  setPrefs({ ...prefs, sessionWidth: Math.max(TASKS_SESSION_MIN, Math.round(width)) });
}

export function commitTaskSessionWidth(width: number): void {
  const next = Math.max(TASKS_SESSION_MIN, Math.round(width));
  try {
    localStorage.setItem(TASKS_SESSION_WIDTH_KEY, String(next));
  } catch {
    // as above
  }
  setPrefs({ ...prefs, sessionWidth: next });
}

export function resetTaskSessionWidth(): void {
  try {
    localStorage.removeItem(TASKS_SESSION_WIDTH_KEY);
  } catch {
    // as above
  }
  setPrefs({ ...prefs, sessionWidth: TASKS_SESSION_DEFAULT });
}

/** Test helper: back to a fresh browser (nothing folded, the default width) and no Agent picked for any task. */
export function resetTaskPanesForTest(): void {
  prefs = readPrefs();
  prefListeners.forEach((listener) => listener());
  clearShownTaskAgents();
}

export function useTaskPanePrefs(): TaskPanePrefs {
  return useSyncExternalStore(subscribePrefs, taskPanePrefs, taskPanePrefs);
}

/** The width of `ref`'s element, followed as it changes (0 until it is measured). */
export function useMeasuredWidth(ref: RefObject<HTMLElement | null>, observeKey?: unknown): number {
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) return;
    const measure = () => {
      const measured = element.getBoundingClientRect().width;
      if (measured > 0) setWidth(Math.round(measured));
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [ref, observeKey]);
  return width;
}

/** The layout for the room `ref`'s element has, following the stored choices. */
export function useTaskPaneLayout(ref: RefObject<HTMLElement | null>, narrow: boolean, observeKey?: unknown): TaskPaneLayout {
  const room = useMeasuredWidth(ref, observeKey);
  const stored = useTaskPanePrefs();
  // before the first measure the room is unknown: draw the detail alone rather than flash three panes
  return resolveTaskPanes({ narrow: narrow || room === 0, room, prefs: stored });
}

// The Agent the owner picked for a task with **Show here** (a linked-Agent row): kept while the Tasks page is open, so
// coming back to the task shows it again; another task shows its own primary Agent. Keyed by manager and task id.
const shownAgents = new Map<string, string>();
const shownListeners = new Set<() => void>();
let shownVersion = 0;

function notifyShown(): void {
  shownVersion++;
  shownListeners.forEach((listener) => listener());
}

export function shownTaskAgentRef(taskKey: string): string | undefined {
  return shownAgents.get(taskKey);
}

export function showTaskAgent(taskKey: string, agentRef: string): void {
  if (shownAgents.get(taskKey) === agentRef) return;
  shownAgents.set(taskKey, agentRef);
  notifyShown();
}

/** Forgets every pick: the Tasks page closed. */
export function clearShownTaskAgents(): void {
  if (shownAgents.size === 0) return;
  shownAgents.clear();
  notifyShown();
}

/** The Agent picked for `taskKey` with Show here, if any ("<machine>/<session>"). */
export function useShownTaskAgentRef(taskKey: string): string | undefined {
  useSyncExternalStore(
    useCallback((listener: () => void) => {
      shownListeners.add(listener);
      return () => {
        shownListeners.delete(listener);
      };
    }, []),
    () => shownVersion,
    () => shownVersion,
  );
  return shownAgents.get(taskKey);
}
