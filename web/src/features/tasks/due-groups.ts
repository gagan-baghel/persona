// "By due date" (#19376): the hub's due buckets for the open to-dos (`board.due`), drawn as they come. The hub decides
// which bucket each to-do is in, their order and their counts, in the owner's time zone; this file only joins its ids
// to the loaded rows and reads the list again when the hub says the buckets next change.
import { useEffect } from "react";
import { TODO_BOARD_DUE_KEYS, type TodoBoardDue, type TodoBoardDueKey } from "../../lib/todo-board-wire";
import type { Todo } from "../../lib/todos";

/** One due bucket as the list draws it: the hub's members in the hub's order that are loaded and pass the list's
 *  search and filter, and the number its title shows. */
export interface TodoDueSection {
  key: TodoBoardDueKey;
  todos: Todo[];
  count: number;
}

/** The hub's buckets joined to the rows, with no bucketing of its own: the hub's count while nothing narrows the
 *  list, else the rows shown (as the status sections count). A bucket this app does not know is left out. */
export function consumeBoardDue(
  due: TodoBoardDue,
  byId: ReadonlyMap<string, Todo>,
  matches?: (todo: Todo) => boolean,
): TodoDueSection[] {
  return due.groups.flatMap((group) => {
    if (!TODO_BOARD_DUE_KEYS.includes(group.key)) return [];
    const todos = group.todo_ids.flatMap((id) => {
      const todo = byId.get(id);
      return todo && (!matches || matches(todo)) ? [todo] : [];
    });
    return [{ key: group.key, todos, count: matches ? todos.length : group.total_count }];
  });
}

/** A little after the hub's boundary, so its clock has passed it too. */
export const DUE_BOUNDARY_GRACE_MS = 1_000;
/** A boundary already past (this device's clock runs ahead, or the read came back unchanged): read again this much
 *  later, at most DUE_BOUNDARY_TRIES times for one boundary. */
export const DUE_BOUNDARY_RETRY_MS = 60_000;
export const DUE_BOUNDARY_TRIES = 3;
/** A boundary days away is waited for in steps no longer than this (a browser timer cannot wait weeks). */
export const DUE_BOUNDARY_STEP_MS = 6 * 60 * 60 * 1_000;

/** Reads the list again at the hub's next due boundary (`board.due.next_boundary`), so a to-do moves from Today to
 *  Overdue, or from Later to Today, without a reload. A new boundary from the read replaces the timer. */
export function useDueBoundary(boundary: string | undefined, refresh: () => void) {
  useEffect(() => {
    const at = boundary ? Date.parse(boundary) : NaN;
    if (!Number.isFinite(at)) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let tries = 0;
    const arm = () => {
      const wait = at - Date.now();
      timer = setTimeout(() => {
        if (Date.now() < at) {
          arm();
          return;
        }
        refresh();
        if (++tries < DUE_BOUNDARY_TRIES) arm();
      }, wait <= 0 ? DUE_BOUNDARY_RETRY_MS : wait > DUE_BOUNDARY_STEP_MS ? DUE_BOUNDARY_STEP_MS : wait + DUE_BOUNDARY_GRACE_MS);
    };
    arm();
    return () => clearTimeout(timer);
  }, [boundary, refresh]);
}
