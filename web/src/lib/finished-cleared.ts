// Finished rows the owner took off the conversation's Finished tray with its × (#20873): a view preference of this
// browser (localStorage), as shelved restores are (lib/todo-restore.ts). Nothing of the to-do changes and nothing is
// sent to the hub: it stays on the To-dos page with its Agents, reviews and decision records. The mark names the
// moment the task finished, so one that is reopened and finishes again is back in Finished; marks older than the
// Finished window (JUST_DONE_MS) are dropped as one is written.

import { useSyncExternalStore } from "react";
import { JUST_DONE_MS } from "./todo-triage";

const KEY = "persona.assistant.finishedCleared";
const listeners = new Set<() => void>();
let cache: ReadonlyMap<string, number> | undefined;

function read(): ReadonlyMap<string, number> {
  if (cache) return cache;
  const out = new Map<string, number>();
  try {
    const raw = JSON.parse(localStorage.getItem(KEY) ?? "{}") as Record<string, unknown>;
    for (const [id, at] of Object.entries(raw)) if (typeof at === "number" && Number.isFinite(at)) out.set(id, at);
  } catch {
    // a broken value is as none
  }
  cache = out;
  return out;
}

function write(next: Map<string, number>): void {
  cache = next;
  try {
    localStorage.setItem(KEY, JSON.stringify(Object.fromEntries(next)));
  } catch {
    // storage full or off: the mark holds for this page only
  }
  for (const l of listeners) l();
}

/** Takes to-do id, which finished at `finishedAt` (ms), off Finished. */
export function clearFinished(id: string, finishedAt: number, now = Date.now()): void {
  clearFinishedBatch([[id, finishedAt]], now);
}

export function clearFinishedBatch(entries: readonly (readonly [string, number])[], now = Date.now()): void {
  const next = new Map<string, number>();
  for (const [k, at] of read()) if (now - at < JUST_DONE_MS) next.set(k, at);
  for (const [id, at] of entries) next.set(id, at);
  write(next);
}

/** Undo only the completions this action cleared, not a later completion of the same to-do. */
export function unclearFinishedBatch(entries: readonly (readonly [string, number])[]): void {
  const next = new Map(read());
  const size = next.size;
  for (const [id, at] of entries) if (next.get(id) === at) next.delete(id);
  if (next.size !== size) write(next);
}

/** Undo: puts to-do id back in Finished. */
export function unclearFinished(id: string): void {
  const cur = read();
  if (!cur.has(id)) return;
  const next = new Map(cur);
  next.delete(id);
  write(next);
}

/** Whether the completion of to-do id that ended at `finishedAt` (ms) was taken off Finished. */
export function isFinishedCleared(cleared: ReadonlyMap<string, number> | undefined, id: string, finishedAt: number): boolean {
  const at = cleared?.get(id);
  return at !== undefined && at >= finishedAt;
}

function subscribe(l: () => void): () => void {
  listeners.add(l);
  const onStorage = (e: StorageEvent) => {
    if (e.key !== KEY) return;
    cache = undefined;
    l();
  };
  window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(l);
    window.removeEventListener("storage", onStorage);
  };
}

/** The cleared Finished rows: to-do id → when that completion finished (ms). */
export function useClearedFinished(): ReadonlyMap<string, number> {
  return useSyncExternalStore(subscribe, read, read);
}

/** For tests: forget the cached value. */
export function resetClearedFinishedCache(): void {
  cache = undefined;
}
