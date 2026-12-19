// Lightweight derived-count index for Persona sidebar conversations, kept separate from session-relations.ts
// so the cold first screen does not pull full relation resolution logic into FIRST_SCREEN_BUDGET.
import { activityOf } from "./format";
import type { Todo } from "./todos";
import type { Session } from "./types";

export interface ConversationDerivedIndexEntry {
  working: number;
  needs: number;
  total: number;
}

const sessionKey = (s: Pick<Session, "machine_id" | "session_id">) => `${s.machine_id}/${s.session_id}`;

/** Index derived worker/todo activity and total counts per conversation session ID for sidebar badges and popovers. */
export function indexDerivedByConversation(
  conversations: readonly Session[],
  sessions: readonly Session[],
  todos: readonly Todo[],
): Map<string, ConversationDerivedIndexEntry> {
  const out = new Map<string, ConversationDerivedIndexEntry>();
  const totalKeys = new Map<string, Set<string>>();
  const ensure = (sid: string) => {
    let entry = out.get(sid);
    if (!entry) {
      entry = { working: 0, needs: 0, total: 0 };
      out.set(sid, entry);
    }
    return entry;
  };
  const bumpActive = (sid: string | undefined, kind: "working" | "needs") => {
    if (!sid) return;
    const entry = ensure(sid);
    if (kind === "needs") entry.needs += 1;
    else entry.working += 1;
  };
  const addKey = (sid: string | undefined, key: string) => {
    if (!sid) return;
    ensure(sid);
    let set = totalKeys.get(sid);
    if (!set) {
      set = new Set();
      totalKeys.set(sid, set);
    }
    set.add(key);
  };

  const todoById = new Map(todos.map((td) => [td.id, td]));
  const ownerOfTodo = (td: Todo): string | undefined => {
    const parent = td.part_of ? todoById.get(td.part_of) : undefined;
    return td.origin || td.supervision?.supervisor || parent?.origin || parent?.supervision?.supervisor;
  };
  const bySessionKey = new Map(sessions.map((s) => [sessionKey(s), s]));
  const activeByTodoId = new Map<string, { working: boolean; needs: boolean }>();

  for (const s of sessions) {
    if (s.deleted) continue;
    const key = sessionKey(s);
    if (s.parent_session_id && s.parent_session_id !== s.session_id) addKey(s.parent_session_id, key);
    if (s.folded_under && s.folded_under !== s.session_id) addKey(s.folded_under, key);
    if (s.todo?.id) {
      const td = todoById.get(s.todo.id);
      if (td) addKey(ownerOfTodo(td), key);
    }
    if (s.assistant) continue;
    const act = activityOf(s);
    if (act !== "working" && act !== "needs_you") continue;
    if (s.todo?.id) {
      const cur = activeByTodoId.get(s.todo.id) ?? { working: false, needs: false };
      if (act === "needs_you") cur.needs = true;
      else cur.working = true;
      activeByTodoId.set(s.todo.id, cur);
    }
    if (s.parent_session_id) bumpActive(s.parent_session_id, act === "needs_you" ? "needs" : "working");
    if (s.folded_under && s.folded_under !== s.parent_session_id) bumpActive(s.folded_under, act === "needs_you" ? "needs" : "working");
  }

  for (const td of todos) {
    const owner = ownerOfTodo(td);
    if (!owner) continue;
    addKey(owner, `todo:${td.id}`);
    for (const ag of td.agents ?? []) {
      const key = `${ag.machine_id}/${ag.session_id}`;
      const live = bySessionKey.get(key);
      if (live?.deleted) continue;
      addKey(owner, key);
    }
    if (td.done_at) continue;
    const liveTodo = activeByTodoId.get(td.id);
    const phase = td.view?.phase;
    let needs = phase === "needs_you" || Boolean(liveTodo?.needs);
    let working = phase === "working" || Boolean(liveTodo?.working);
    for (const ag of td.agents ?? []) {
      const live = bySessionKey.get(`${ag.machine_id}/${ag.session_id}`);
      if (!live) continue;
      const act = activityOf(live);
      if (act === "needs_you") needs = true;
      else if (act === "working") working = true;
    }
    if (needs) bumpActive(owner, "needs");
    else if (working) bumpActive(owner, "working");
  }

  for (const c of conversations) {
    const count = totalKeys.get(c.session_id)?.size ?? 0;
    const hint = Math.max(count, c.children?.total ?? 0, c.children?.sides ?? 0);
    if (hint > 0) {
      ensure(c.session_id).total = hint;
    }
  }
  return out;
}
