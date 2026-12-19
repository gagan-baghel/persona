import { useCallback, useRef } from "react";
import { t } from "../../i18n";
import { api, credentialOwner, enc, errorText } from "../../lib/api";
import { currentHeaders, noteItemManager, sameManager } from "../../lib/manager-choice";
import { getState, putTodo, refreshTodos, updateTodoCache } from "../../lib/store";
import type { TodoActiveBlocker } from "../../lib/todo-board-wire";
import { updateTodo, updateTodoReply, type Todo, type TodoPatch } from "../../lib/todos";
import { sayStillRunning } from "../../lib/still-running";
import type { TodoStillRunning } from "../../lib/todo-view-wire";
import { toast } from "../../ui/atoms";

/** Takes a confirmed deletion out of the loaded rows. */
export function dropTodo(id: string, manager?: string) {
  noteItemManager(`/todos/${encodeURIComponent(id)}`, undefined);
  updateTodoCache((cache) => {
    const matches = (todo: Todo) => todo.id === id && (!manager || sameManager(todo.manager, manager));
    return {
      todos: cache.todos.filter((todo) => !matches(todo)),
      olderClosedTodos: cache.olderClosedTodos.filter((todo) => !matches(todo)),
    };
  }, true);
}

export function useTodoCompletion(owner: string, setReportingConcern?: (todo: Todo) => void) {
  // `open`: the row's checkbox shows it open (`checksAsOpen`): a failed start waiting on the owner is ticked to close it
  const completing = useRef(new Set<string>());
  const toggleDone = useCallback(async function toggle(todo: Todo, open = !todo.done_at, offerUndo = true) {
    if (open && todo.kind === "concern") {
      setReportingConcern?.(todo);
      return;
    }
    const key = JSON.stringify([todo.manager, todo.id]);
    if (completing.current.has(key) || owner !== credentialOwner()) return;
    completing.current.add(key);
    let saved: Todo;
    let stillRunning: TodoStillRunning | null | undefined;
    try {
      ({ todo: saved, stillRunning } = await updateTodoReply(todo.id, { done: open }, todo.manager));
    } catch (error) {
      if (owner === credentialOwner()) toast(t("todos.action_failed", { error: errorText(error) }), "error");
      return;
    } finally {
      completing.current.delete(key);
    }
    if (owner !== credentialOwner()) return;
    if (saved) putTodo({ ...saved, manager: todo.manager, view: saved.view, done_at: saved.done_at ?? null,
      seen_at: saved.seen_at ?? null, cancelled_at: saved.cancelled_at, done_by: saved.done_by, start_error: saved.start_error });
    const undo = () => {
      const current = getState().todos.find((td) => td.id === todo.id && sameManager(td.manager, todo.manager));
      if (current && (current.done_at ?? null) === (saved?.done_at ?? null) &&
          (current.reopened_at ?? null) === (saved?.reopened_at ?? null)) void toggle(current, !open, false);
    };
    // closed while its Agent still runs something (#25811): say what, with View and Undo, instead of the plain Done
    if (offerUndo && saved && !(open && sayStillRunning(stillRunning, todo.title, false, undo))) toast(open ? t("todos.completed") : t("todos.reopened"), "ok", {
      label: t("lib-agents.undo"), durationMs: 4000, run: undo,
    });
    void refreshTodos().catch(() => {});
  }, [owner, setReportingConcern]);
  return toggleDone;
}

// a to-do dragged to another time or day on the calendar (#2045): saved at once, said when it fails (it goes back)
export async function moveTodo(id: string, patch: TodoPatch) {
  try {
    await updateTodo(id, patch);
    await refreshTodos();
  } catch (e) {
    toast(t("todos.calendar_move_failed", { error: errorText(e) }), "error");
  }
}

// a priority, due date or reminder chosen in a row's menu: saved at once, as the to-do's page saves its fields; false
// when it failed (said in a toast)
export async function savePlan(id: string, patch: TodoPatch): Promise<boolean> {
  try {
    await updateTodo(id, patch);
    await refreshTodos();
    return true;
  } catch (e) {
    toast(t("todos.save_plan_failed", { error: errorText(e) }), "error");
    return false;
  }
}

/** Adds an external PR blocker edge to an open to-do under todos_v2 (#16198, #16199). */
export async function addTodoExternalPRBlocker(id: string, targetRef: string): Promise<TodoActiveBlocker> {
  const r = await api<{ blocker: TodoActiveBlocker }>(`/todos/${enc(id)}/blockers`, {
    method: "POST",
    headers: currentHeaders(),
    json: { kind: "external_pr", target_ref: targetRef.trim() },
  });
  return r.blocker;
}

/** Cancels an active blocker edge on a to-do under todos_v2 (#16198, #16199). */
export async function cancelTodoBlocker(id: string, blockerId: string): Promise<void> {
  await api<{ ok?: boolean }>(`/todos/${enc(id)}/blockers/${enc(blockerId)}`, {
    method: "DELETE",
    headers: currentHeaders(),
  });
}
