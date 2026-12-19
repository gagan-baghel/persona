import { isAtsTaskSession } from "./agent-groups";
import { activityOf, stateOf } from "./format";
import { timeMs } from "./times";
import type { Todo } from "./todos";
import type { Session } from "./types";

export type DispatchedTaskBucket = "active" | "queued" | "done";

export interface DispatchedTaskItem {
  key: string;
  title: string;
  todo?: Todo;
  isFallback?: boolean;
  bucket: DispatchedTaskBucket;
  sessions: Session[];
  working: number;
  needs: number;
  total: number;
  latestMs: number;
}

export interface DispatchedTasksModel {
  active: DispatchedTaskItem[];
  queued: DispatchedTaskItem[];
  done: DispatchedTaskItem[];
  activeBadgeCount: number;
  localSessions: Session[];
  localActiveCount: number;
  dispatchedKeys: ReadonlySet<string>;
}

const latestTime = (s: Session) => timeMs(s.updated_at) || timeMs(s.started_at);
const sessionKey = (s: Pick<Session, "machine_id" | "session_id">) => `${s.machine_id}/${s.session_id}`;

export function isAttentionSession(s: Session): "needs_you" | "working" | "done" {
  const act = activityOf(s);
  const st = stateOf(s);
  if (act === "needs_you" || st === "needs_you") return "needs_you";
  if (act === "working" || st === "working" || s.starting) return "working";
  return "done";
}

function titleTokens(text: string): Set<string> {
  const out = new Set<string>();
  const lower = text.toLowerCase();
  for (const m of lower.matchAll(/[a-z0-9_]{3,}/g)) {
    const tok = m[0];
    if (tok !== "ats" && tok !== "todo" && tok !== "final" && tok !== "review" && tok !== "track") out.add(tok);
  }
  for (const m of lower.matchAll(/[\u4e00-\u9fff]{2,}/g)) {
    const seq = m[0];
    for (let i = 0; i <= seq.length - 2; i++) {
      const bi = seq.slice(i, i + 2);
      if (!/^(?:的|与|及|和|只读|正式|独立|评审|复评|终审|仲裁|任务|待办|补派)$/.test(bi)) out.add(bi);
    }
  }
  return out;
}

export function buildDispatchedTasksModel({
  sessions,
  todos,
}: {
  sessions: readonly Session[];
  todos: readonly Todo[];
}): DispatchedTasksModel {
  const todoById = new Map<string, Todo>();
  const todoByAgentKey = new Map<string, Todo>();
  const todoTokenCache = new Map<string, Set<string>>();
  const atsTodos: Todo[] = [];
  const buckets = new Map<string, { todo?: Todo; title: string; sessions: Session[]; isFallback?: boolean }>();

  for (const td of todos) {
    todoById.set(td.id, td);
    buckets.set(td.id, { todo: td, title: td.title, sessions: [] });
    const hasAts = Boolean(td.origin) || (td.agents ?? []).some((a) => (a.cwd ?? "").includes("/worktrees/task_"));
    if (hasAts) {
      atsTodos.push(td);
      todoTokenCache.set(td.id, titleTokens(td.title));
    }
    for (const ag of td.agents ?? []) {
      const k = sessionKey(ag);
      const existing = todoByAgentKey.get(k);
      if (!existing || (!td.done_at && existing.done_at)) todoByAgentKey.set(k, td);
    }
  }

  const deletedKeys = new Set<string>();
  const resolveTodoForSession = (s: Session): Todo | undefined => {
    if (s.todo?.id) return todoById.get(s.todo.id);
    const rev = todoByAgentKey.get(sessionKey(s));
    if (rev) return rev;
    // Ordinary local sessions (`started_by_persona === false`) without structured Todo linkage stay in "Local"
    // even if their prompt/title mentions a `todo_<hex>` ID.
    if (s.started_by_persona === false) return undefined;
    const explicitId = /\b(todo_[a-f0-9]+)\b/i.exec(s.title ?? "")?.[1];
    if (explicitId && todoById.has(explicitId)) return todoById.get(explicitId);
    if (!isAtsTaskSession(s) || !s.title) return undefined;
    const tokens = titleTokens(s.title);
    if (tokens.size < 2) return undefined;
    let best: Todo | undefined;
    let bestScore = 0;
    for (const td of atsTodos) {
      const tdTokens = todoTokenCache.get(td.id);
      if (!tdTokens) continue;
      let overlap = 0;
      for (const tok of tokens) if (tdTokens.has(tok)) overlap++;
      if (overlap >= 2) {
        const bonus = td.done_at ? 0 : 0.5;
        if (overlap + bonus > bestScore) {
          bestScore = overlap + bonus;
          best = td;
        }
      }
    }
    return best;
  };

  const dispatchedKeys = new Set<string>();
  const localSessions: Session[] = [];
  let localActiveCount = 0;

  for (const s of sessions) {
    if (s.deleted) {
      deletedKeys.add(sessionKey(s));
      continue;
    }
    if (s.assistant) continue;
    const key = sessionKey(s);
    const matched = resolveTodoForSession(s);
    if (matched) {
      dispatchedKeys.add(key);
      buckets.get(matched.id)!.sessions.push(s);
      continue;
    }
    if (s.todo?.id) {
      dispatchedKeys.add(key);
      const id = s.todo.id;
      let b = buckets.get(id);
      if (!b) {
        b = { title: s.todo.title || id, sessions: [] };
        buckets.set(id, b);
      }
      b.sessions.push(s);
      continue;
    }
    if (isAtsTaskSession(s) || s.started_by_persona === true) {
      dispatchedKeys.add(key);
      const fallbackKey = "__other_dispatched__";
      let b = buckets.get(fallbackKey);
      if (!b) {
        b = { title: "", sessions: [], isFallback: true };
        buckets.set(fallbackKey, b);
      }
      b.sessions.push(s);
      continue;
    }
    localSessions.push(s);
    if (isAttentionSession(s) !== "done") localActiveCount++;
  }

  const active: DispatchedTaskItem[] = [];
  const queued: DispatchedTaskItem[] = [];
  const done: DispatchedTaskItem[] = [];

  for (const [key, bucket] of buckets) {
    if (bucket.isFallback && bucket.sessions.length === 0) continue;
    const newestFirst = [...bucket.sessions].sort((a, b) => latestTime(b) - latestTime(a) || sessionKey(a).localeCompare(sessionKey(b)));
    let working = 0;
    let needs = 0;
    const memberKeys = new Set<string>();
    for (const s of newestFirst) {
      memberKeys.add(sessionKey(s));
      const att = isAttentionSession(s);
      if (att === "needs_you") needs++;
      else if (att === "working") working++;
    }
    for (const ag of bucket.todo?.agents ?? []) {
      const k = sessionKey(ag);
      if (!deletedKeys.has(k)) memberKeys.add(k);
    }

    const total = memberKeys.size;
    const latestMs = (newestFirst[0] ? latestTime(newestFirst[0]) : 0)
      || (bucket.todo ? timeMs(bucket.todo.updated_at) || timeMs(bucket.todo.created_at) : 0);

    const td = bucket.todo;
    const phase = td?.view?.phase;
    const isDone = Boolean(td?.done_at) || (Boolean(bucket.isFallback) && working === 0 && needs === 0);
    const isActive = !isDone && (
      needs > 0
      || working > 0
      || phase === "needs_you"
      || phase === "working"
      || (total > 0 && !td?.wait && !(td?.prerequisite_blockers?.length))
    );
    const taskBucket: DispatchedTaskBucket = isDone ? "done" : isActive ? "active" : "queued";

    const item: DispatchedTaskItem = {
      key,
      title: bucket.title,
      todo: td,
      isFallback: bucket.isFallback,
      bucket: taskBucket,
      sessions: newestFirst,
      working,
      needs,
      total,
      latestMs,
    };
    if (taskBucket === "done") done.push(item);
    else if (taskBucket === "active") active.push(item);
    else queued.push(item);
  }

  active.sort((a, b) =>
    Number(b.needs > 0) - Number(a.needs > 0)
    || Number(b.working > 0) - Number(a.working > 0)
    || b.latestMs - a.latestMs
    || a.key.localeCompare(b.key),
  );
  const byLatest = (a: DispatchedTaskItem, b: DispatchedTaskItem) => b.latestMs - a.latestMs || a.key.localeCompare(b.key);
  queued.sort(byLatest);
  done.sort(byLatest);

  return {
    active,
    queued,
    done,
    activeBadgeCount: active.filter((item) => item.needs > 0 || item.working > 0).length,
    localSessions,
    localActiveCount,
    dispatchedKeys,
  };
}
