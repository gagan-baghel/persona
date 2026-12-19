/**
 * Pure-TS unified multi-select & batch action eligibility engine shared across
 * Inbox, To-Dos, Agents, and All Chats.
 *
 * Supports toggle, `Shift+Click` contiguous range select against the live ordered ID list,
 * Select All / Clear, list-refresh reconciliation, and per-domain action eligibility.
 */

export type BatchDomain = 'inbox' | 'todos' | 'agents' | 'chats';

export interface BatchSelectionState {
  readonly active: boolean;
  readonly selectedIds: readonly string[];
  readonly anchorId: string;
}

export interface BatchDomainItemMeta {
  readonly id: string;
  readonly done?: boolean;
  readonly unread?: boolean;
  readonly working?: boolean;
  readonly hasDue?: boolean;
  readonly canArchive?: boolean;
  readonly canMarkSeen?: boolean;
  readonly canInterrupt?: boolean;
  readonly canReschedule?: boolean;
  readonly canClearDue?: boolean;
  readonly canDelete?: boolean;
  readonly canHandoff?: boolean;
}

export interface BatchActionEligibility {
  readonly count: number;
  readonly totalCount: number;
  readonly canSelectAll: boolean;
  readonly allSelected: boolean;
  readonly canMarkDone: boolean;
  readonly canReopen: boolean;
  readonly canAddTodo: boolean;
  readonly canMerge: boolean;
  readonly canReschedule: boolean;
  readonly canClearDue: boolean;
  readonly canDelete: boolean;
  readonly canHandoff: boolean;
  readonly canMarkSeen: boolean;
  readonly canArchive: boolean;
  readonly canInterrupt: boolean;
}

export type TodoReschedulePreset = 'today' | 'tomorrow' | 'next_week';

export interface BatchTodoDueTarget {
  readonly at: string;
  readonly day: string;
  readonly clear?: boolean;
}

export type BatchExecutionSummaryKind = 'none' | 'all_succeeded' | 'partial' | 'all_failed';

export interface BatchExecutionSummary {
  readonly kind: BatchExecutionSummaryKind;
  readonly total: number;
  readonly succeeded: number;
  readonly failed: number;
}

export function createBatchSelectionState(): BatchSelectionState {
  return {
    active: false,
    selectedIds: [],
    anchorId: ''
  };
}

export function enterBatchSelection(initialId: string = ''): BatchSelectionState {
  const clean = (initialId || '').trim();
  return {
    active: true,
    selectedIds: clean ? [clean] : [],
    anchorId: clean
  };
}

export function exitBatchSelection(): BatchSelectionState {
  return createBatchSelectionState();
}

export function isBatchItemSelected(state: BatchSelectionState, id: string): boolean {
  if (!state.active || !id) return false;
  return state.selectedIds.includes(id);
}

/**
 * Toggles a single row or selects a contiguous `Shift+Click` range from `state.anchorId`
 * to `id` along `orderedIds`.
 */
export function toggleBatchItem(
  state: BatchSelectionState,
  id: string,
  orderedIds: readonly string[],
  shiftRange: boolean = false
): BatchSelectionState {
  const cleanId = (id || '').trim();
  if (!cleanId) return state;

  if (shiftRange && state.anchorId && orderedIds.length > 0) {
    const anchorIndex = orderedIds.indexOf(state.anchorId);
    const targetIndex = orderedIds.indexOf(cleanId);
    if (anchorIndex >= 0 && targetIndex >= 0) {
      const start = Math.min(anchorIndex, targetIndex);
      const end = Math.max(anchorIndex, targetIndex);
      const merged = new Set<string>(state.selectedIds);
      for (let i = start; i <= end; i++) {
        if (orderedIds[i]) merged.add(orderedIds[i]);
      }
      const orderedSelection: string[] = [];
      for (const candidate of orderedIds) {
        if (merged.has(candidate)) {
          orderedSelection.push(candidate);
          merged.delete(candidate);
        }
      }
      merged.forEach((extra: string) => orderedSelection.push(extra));
      return {
        active: true,
        selectedIds: orderedSelection,
        anchorId: cleanId
      };
    }
  }

  const already = state.selectedIds.includes(cleanId);
  const nextIds = already
    ? state.selectedIds.filter((item: string) => item !== cleanId)
    : state.selectedIds.concat([cleanId]);
  return {
    active: true,
    selectedIds: nextIds,
    anchorId: already ? (nextIds.length > 0 ? nextIds[nextIds.length - 1] : '') : cleanId
  };
}

export function selectAllBatchItems(orderedIds: readonly string[]): BatchSelectionState {
  const seen = new Set<string>();
  const unique: string[] = [];
  for (const id of orderedIds) {
    const clean = (id || '').trim();
    if (clean && !seen.has(clean)) {
      seen.add(clean);
      unique.push(clean);
    }
  }
  return {
    active: true,
    selectedIds: unique,
    anchorId: unique.length > 0 ? unique[unique.length - 1] : ''
  };
}

export function clearBatchItems(state: BatchSelectionState): BatchSelectionState {
  return {
    active: state.active,
    selectedIds: [],
    anchorId: ''
  };
}

export function reconcileBatchSelection(
  state: BatchSelectionState,
  availableIds: readonly string[]
): BatchSelectionState {
  if (!state.active || state.selectedIds.length === 0) return state;
  const available = new Set<string>(availableIds);
  const kept = state.selectedIds.filter((id: string) => available.has(id));
  if (kept.length === state.selectedIds.length) return state;
  return {
    active: state.active,
    selectedIds: kept,
    anchorId: available.has(state.anchorId) ? state.anchorId : (kept.length > 0 ? kept[kept.length - 1] : '')
  };
}

export function computeBatchEligibility(
  domain: BatchDomain,
  selectedIds: readonly string[],
  items: readonly BatchDomainItemMeta[]
): BatchActionEligibility {
  const selectedSet = new Set<string>(selectedIds);
  const picked: BatchDomainItemMeta[] = [];
  for (const item of items) {
    if (selectedSet.has(item.id)) picked.push(item);
  }
  const count = picked.length;
  const totalCount = items.length;
  const allSelected = totalCount > 0 && count === totalCount;
  const canSelectAll = totalCount > 0 && !allSelected;

  const hasOpen = picked.some((item: BatchDomainItemMeta) => item.done !== true);
  const hasDone = picked.some((item: BatchDomainItemMeta) => item.done === true);
  const hasMarkSeen = picked.some((item: BatchDomainItemMeta) => item.canMarkSeen === true || item.unread === true);
  const hasArchive = picked.some((item: BatchDomainItemMeta) => item.canArchive === true);
  const hasInterrupt = picked.some((item: BatchDomainItemMeta) => item.canInterrupt === true || item.working === true);
  const hasReschedule = picked.some((item: BatchDomainItemMeta) => item.canReschedule !== false);
  const hasClearDue = picked.some(
    (item: BatchDomainItemMeta) => item.canReschedule !== false && item.canClearDue !== false && item.hasDue === true
  );
  const hasDelete = picked.some((item: BatchDomainItemMeta) => item.canDelete !== false);
  const hasHandoff = picked.some((item: BatchDomainItemMeta) => item.canHandoff !== false);

  return {
    count: count,
    totalCount: totalCount,
    canSelectAll: canSelectAll,
    allSelected: allSelected,
    canMarkDone: (domain === 'inbox' || domain === 'todos') && count > 0 && hasOpen,
    canReopen: (domain === 'inbox' || domain === 'todos') && count > 0 && hasDone,
    canAddTodo: domain === 'inbox' && count > 0,
    canMerge: domain === 'inbox' && count >= 2,
    canReschedule: domain === 'todos' && count > 0 && hasReschedule,
    canClearDue: domain === 'todos' && count > 0 && hasClearDue,
    canDelete: domain === 'todos' && count > 0 && hasDelete,
    canHandoff: (domain === 'inbox' || domain === 'todos') && count > 0 && hasHandoff,
    canMarkSeen: (domain === 'agents' || domain === 'chats') && count > 0 && hasMarkSeen,
    canArchive: (domain === 'agents' || domain === 'chats') && count > 0 && hasArchive,
    canInterrupt: domain === 'agents' && count > 0 && hasInterrupt
  };
}

export function formatLocalDayKey(date: Date): string {
  const year = String(date.getFullYear());
  const month = String(date.getMonth() + 1).padStart(2, '0');
  const day = String(date.getDate()).padStart(2, '0');
  return year + '-' + month + '-' + day;
}

/**
 * Computes a local YYYY-MM-DD reschedule date matching `TodoCalendarDue` (`{ at: '', day }`)
 * for Today, Tomorrow, and Next Week (+7 days).
 */
export function computeTodoRescheduleDue(
  preset: TodoReschedulePreset,
  now: Date = new Date()
): BatchTodoDueTarget {
  const offsetDays = preset === 'today' ? 0 : preset === 'tomorrow' ? 1 : 7;
  const target = new Date(now.getFullYear(), now.getMonth(), now.getDate() + offsetDays);
  return {
    at: '',
    day: formatLocalDayKey(target)
  };
}

/**
 * Computes a reschedule target for an arbitrary picked calendar `date`, preserving the item's
 * existing local `due_at` clock time when `existingDueAt` is valid, otherwise scheduling an all-day `YYYY-MM-DD`.
 */
export function computeTodoRescheduleForDate(
  date: Date,
  existingDueAt: string = ''
): BatchTodoDueTarget {
  const cleanAt = (existingDueAt || '').trim();
  const parsedAt = cleanAt ? Date.parse(cleanAt) : Number.NaN;
  if (Number.isFinite(parsedAt)) {
    const previous = new Date(parsedAt);
    const updated = new Date(
      date.getFullYear(),
      date.getMonth(),
      date.getDate(),
      previous.getHours(),
      previous.getMinutes(),
      previous.getSeconds(),
      0
    );
    return {
      at: updated.toISOString(),
      day: ''
    };
  }
  return {
    at: '',
    day: formatLocalDayKey(date)
  };
}

/**
 * Computes a reschedule target for `preset` while keeping `existingDueAt`'s clock time if set.
 */
export function computeTodoRescheduleDueForItem(
  preset: TodoReschedulePreset,
  existingDueAt: string = '',
  now: Date = new Date()
): BatchTodoDueTarget {
  const offsetDays = preset === 'today' ? 0 : preset === 'tomorrow' ? 1 : 7;
  const target = new Date(now.getFullYear(), now.getMonth(), now.getDate() + offsetDays);
  return computeTodoRescheduleForDate(target, existingDueAt);
}

/** Computes a target that clears `due_at` / `due_date` via `PATCH /api/v1/todos/{id}`. */
export function computeTodoClearDue(): BatchTodoDueTarget {
  return {
    at: '',
    day: '',
    clear: true
  };
}

export function summarizeBatchExecution(succeeded: number, failed: number): BatchExecutionSummary {
  const cleanSucceeded = Math.max(0, Math.floor(succeeded));
  const cleanFailed = Math.max(0, Math.floor(failed));
  const total = cleanSucceeded + cleanFailed;
  let kind: BatchExecutionSummaryKind = 'none';
  if (total > 0) {
    if (cleanFailed === 0) kind = 'all_succeeded';
    else if (cleanSucceeded === 0) kind = 'all_failed';
    else kind = 'partial';
  }
  return {
    kind,
    total,
    succeeded: cleanSucceeded,
    failed: cleanFailed
  };
}
