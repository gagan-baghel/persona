/**
 * Direct `part_of` subtasks filtering, sorting, and parent status rollup helpers
 * aligned with `apple/Persona/Views/Todos/TodoDetailView.swift` & `TodoTriage.swift`.
 * Pure TypeScript with zero ArkUI imports.
 */

export interface TodoSubtaskCandidate {
  readonly id: string;
  readonly manager: string;
  readonly title: string;
  readonly partOf: string;
  readonly doneAt: string;
  readonly startError: string;
  readonly working: boolean;
  readonly waiting: boolean;
  readonly updatedAt: string;
  readonly createdAt: string;
}

export function isSubtaskWaiting(candidate: TodoSubtaskCandidate): boolean {
  return !candidate.doneAt && !candidate.working && candidate.waiting;
}

export function isSubtaskActive(candidate: TodoSubtaskCandidate): boolean {
  return !candidate.doneAt && (candidate.working || candidate.waiting);
}

/**
 * Returns direct `part_of` subtasks of `parentId` within the same manager,
 * including active (`working`), `waiting`, open, and closed subtasks.
 */
export function selectDirectSubtasks<T extends TodoSubtaskCandidate>(
  parentId: string,
  manager: string,
  items: readonly T[]
): T[] {
  const cleanParent = (parentId || '').trim();
  if (!cleanParent) return [];
  const out: T[] = [];
  for (const item of items) {
    if (!item.id || item.id === cleanParent || item.id.startsWith('todo_od_')) continue;
    if ((item.partOf || '').trim() !== cleanParent) continue;
    if (manager && item.manager && item.manager !== manager) continue;
    out.push(item);
  }
  out.sort((a: T, b: T) => {
    const aDone = a.doneAt ? 1 : 0;
    const bDone = b.doneAt ? 1 : 0;
    if (aDone !== bDone) return aDone - bDone;
    const aRank = a.working ? 0 : a.waiting ? 1 : a.startError ? 2 : 3;
    const bRank = b.working ? 0 : b.waiting ? 1 : b.startError ? 2 : 3;
    if (aRank !== bRank) return aRank - bRank;
    const ta = a.updatedAt || a.createdAt;
    const tb = b.updatedAt || b.createdAt;
    if (ta !== tb) return ta < tb ? 1 : -1;
    return a.id.localeCompare(b.id);
  });
  return out;
}

/**
 * Computes rolled-up active status (`'working'`, `'waiting'`, or `''`) from direct
 * open subtasks so idle parent goals surface subtask work including `waiting`.
 */
export function rollupSubtasksState(
  parentId: string,
  manager: string,
  items: readonly TodoSubtaskCandidate[]
): '' | 'working' | 'waiting' {
  let sawWaiting = false;
  for (const item of items) {
    if (!item.id || item.id === parentId || item.id.startsWith('todo_od_')) continue;
    if ((item.partOf || '').trim() !== parentId) continue;
    if (manager && item.manager && item.manager !== manager) continue;
    if (item.doneAt) continue;
    if (item.working) return 'working';
    if (item.waiting) sawWaiting = true;
  }
  return sawWaiting ? 'waiting' : '';
}
