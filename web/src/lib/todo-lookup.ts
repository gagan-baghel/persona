// A row the caught-up to-do list lacks, for a hand-off card (HandoffCards in views/assistant/HandoffGroup.tsx). The list
// keeps every open to-do but only the newest closed ones (TODO_LIST_CLOSED_LIMIT, by creation), so the row may be closed
// long after it was made, not deleted. One read of the row settles it: the row joins the older closed history, or a 404
// marks it gone (State.todoGone). A failed read decides nothing; the card asks again after the next list read. Loaded
// with the hand-off cards, off the first screen.
import { api, ApiError, credentialOwner, enc } from "./api";
import { noteItemManager } from "./manager-choice";
import { getState, updateTodoCache } from "./store";
import { isClosedForHistory, type Todo } from "./todos";

// one read at a time per login and to-do
const asked = new Set<string>();

export function lookUpTodo(id: string) {
  const owner = credentialOwner();
  const key = `${owner}\u0000${id}`;
  if (asked.has(key) || getState().todoGone[id]) return;
  asked.add(key);
  const current = () => owner === credentialOwner();
  api<{ todo?: Todo }>(`/todos/${enc(id)}`, { isAuthContextCurrent: current }).then(({ todo }) => {
    if (!current() || todo?.id !== id) return;
    if (todo.manager) noteItemManager(`/todos/${enc(id)}`, todo.manager);
    updateTodoCache(({ todos, olderClosedTodos }) => todos.some((x) => x.id === id) ? {} : {
      todos: [...todos, todo],
      ...(isClosedForHistory(todo) && { olderClosedTodos: [...olderClosedTodos, todo] }),
    });
  }, (reason) => {
    if (current() && reason instanceof ApiError && reason.status === 404) updateTodoCache(() => ({ todoGone: { ...getState().todoGone, [id]: true } }));
  }).finally(() => asked.delete(key));
}
