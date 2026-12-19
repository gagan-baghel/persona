// A row the caught-up to-do list lacks, for a hand-off card (HandoffCards in views/assistant/HandoffGroup.tsx) or a
// Finished row of the hub's tray (views/assistant/Tasks.tsx). The list keeps every open to-do but only the newest closed
// ones (TODO_LIST_CLOSED_LIMIT, by creation), so the row may be closed long after it was made, not deleted. One read of
// the row settles it: the row joins the older closed history, or a 404 marks it gone (State.todoGone). A failed read
// decides nothing; the card asks again after the next list read. Loaded with the hand-off cards, off the first screen.
//
// A page of cards can lack dozens of rows at once. The rows asked for in one tick are one batch: its reads go out at
// most LOOKUP_CONCURRENCY at a time, beside the opened chat's own reads, and its answers reach the store in one update
// rather than one render per row. Every row read joins olderClosedTodos, which a full list read keeps (store.ts
// applyTodos): the caught-up list lacked it, so the hub's window counts it closed, even where isClosedForHistory reads
// it open. Such a row is a start that failed and that its supervisor then cancelled, stored before #5322 without a
// done_by: the hub's Todo.Cancelled reads it cancelled (#24264), the web's isCancelled does not. A row read in the last
// LOOKUP_REMEMBER_MS is not read again: asked for once more, the row read is put back.
import { api, ApiError, credentialOwner, enc } from "./api";
import { noteItemManager } from "./manager-choice";
import { getState, updateTodoCache } from "./store";
import type { Todo } from "./todos";

/** Row reads out at once. */
export const LOOKUP_CONCURRENCY = 4;
/** How long a row read answers a later ask for it. */
export const LOOKUP_REMEMBER_MS = 60_000;

interface Batch {
  owner: string;
  /** Reads queued or out. */
  left: number;
  /** No more asks join it. */
  closed: boolean;
  keys: string[];
  rows: Todo[];
  gone: string[];
}

// one read at a time per login and to-do, from its ask until its batch reaches the store
const asked = new Set<string>();
const answered = new Map<string, { todo: Todo; at: number }>();
const queue: { id: string; key: string; batch: Batch }[] = [];
let out = 0;
let open: Batch | undefined;

export function lookUpTodo(id: string) {
  const owner = credentialOwner();
  const key = `${owner}\u0000${id}`;
  if (asked.has(key) || getState().todoGone[id]) return;
  const batch = openBatch(owner);
  const kept = answered.get(key);
  if (kept && Date.now() - kept.at < LOOKUP_REMEMBER_MS) {
    batch.rows.push(kept.todo);
    return;
  }
  answered.delete(key);
  asked.add(key);
  batch.keys.push(key);
  batch.left++;
  queue.push({ id, key, batch });
  pump();
}

/** Forgets every ask and answer (tests; another login's keys never match anyway). */
export function resetTodoLookups() {
  asked.clear();
  answered.clear();
  queue.length = 0;
  open = undefined;
}

function openBatch(owner: string): Batch {
  if (open?.owner === owner) return open;
  const batch: Batch = { owner, left: 0, closed: false, keys: [], rows: [], gone: [] };
  open = batch;
  queueMicrotask(() => {
    if (open === batch) open = undefined;
    batch.closed = true;
    if (batch.left === 0) settle(batch);
  });
  return batch;
}

function pump() {
  for (let next = queue.shift(); next; next = out < LOOKUP_CONCURRENCY ? queue.shift() : undefined) {
    if (out >= LOOKUP_CONCURRENCY) {
      queue.unshift(next);
      return;
    }
    const { id, key, batch } = next;
    out++;
    const current = () => batch.owner === credentialOwner();
    api<{ todo?: Todo }>(`/todos/${enc(id)}`, { isAuthContextCurrent: current }).then(({ todo }) => {
      if (!current() || todo?.id !== id) return;
      if (todo.manager) noteItemManager(`/todos/${enc(id)}`, todo.manager);
      answered.set(key, { todo, at: Date.now() });
      batch.rows.push(todo);
    }, (reason) => {
      if (reason instanceof ApiError && reason.status === 404) batch.gone.push(id);
    }).finally(() => {
      out--;
      batch.left--;
      if (batch.closed && batch.left === 0) settle(batch);
      pump();
    });
  }
}

function settle({ owner, keys, rows, gone }: Batch) {
  for (const key of keys) asked.delete(key);
  if (owner !== credentialOwner()) return;
  const state = getState();
  const missing = rows.filter((row) => !state.todos.some((x) => x.id === row.id));
  if (missing.length === 0 && gone.length === 0) return;
  updateTodoCache(({ todos, olderClosedTodos }) => {
    const listed = new Set(todos.map((x) => x.id));
    const add: Todo[] = [];
    for (const row of missing) {
      if (listed.has(row.id)) continue;
      listed.add(row.id);
      add.push(row);
    }
    const older = new Set(add.map((x) => x.id));
    return {
      ...(add.length > 0 && { todos: [...todos, ...add], olderClosedTodos: [...olderClosedTodos.filter((x) => !older.has(x.id)), ...add] }),
      ...(gone.length > 0 && { todoGone: { ...getState().todoGone, ...Object.fromEntries(gone.map((id) => [id, true])) } }),
    };
  });
}
