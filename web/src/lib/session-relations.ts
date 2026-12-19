import { t } from "../i18n";
import { cleanWorkerTitle, isAtsTaskSession } from "./agent-groups";
import { autoOrigin, type TaskChatFallback } from "./conversation-origins";
import { conversationPage, spacePage } from "./conversation-page";
import { conversationTitle } from "./conversations";
import { sessionTitle } from "./format";
import type { Route } from "./router";
import { timeMs } from "./times";
import type { Todo } from "./todos";
import type { Session } from "./types";

interface SessionAddress {
  sid: string;
  mid: string;
}

export interface SessionRelationLink extends SessionAddress {
  label: string;
  assistant?: boolean;
  manager?: string;
  space?: string;
}

export interface RelatedSession extends SessionRelationLink {
  key: string;
  machineName?: string;
  state: "working" | "needs_you" | "done";
  updatedAt?: string;
}

export interface ConversationDerivedSummary {
  derivedTodos: DerivedTodoSummary[];
  derivedTotal: number;
  derivedActiveCount: number;
  derivedRecentAndActive: RelatedSession[];
  derivedOlder: RelatedSession[];
  originConversation?: SessionRelationLink;
}

export interface DerivedTodoSummary {
  id: string;
  title: string;
  manager?: string;
  state: RelatedSession["state"];
}

interface SessionRelationsInput {
  session: Session;
  sessions: readonly Session[];
  conversations: readonly Session[];
  todos: readonly Todo[];
  main?: SessionAddress & { manager?: string };
  background?: string;
  taskChats?: TaskChatFallback;
  machineNames: ReadonlyMap<string, string>;
}

const BATCH_WINDOW_MS = 90 * 60 * 1000;
const address = (s: Session): SessionAddress => ({ mid: s.machine_id, sid: s.session_id });
const keyOf = ({ mid, sid }: SessionAddress) => `${mid}/${sid}`;
const sessionKey = (s: Session) => keyOf(address(s));
const latestTime = (s: Session) => timeMs(s.updated_at) || timeMs(s.started_at);
const roundTag = (s: Session) => /(?:^|[^A-Za-z0-9])(R\d{1,2})(?=[^0-9A-Za-z]|$)/i.exec(s.title)?.[1].toUpperCase();

function parentAddresses(s: Session): SessionAddress[] {
  const parents: SessionAddress[] = [];
  if (s.parent_session_id && s.parent_session_id !== s.session_id) {
    parents.push({ sid: s.parent_session_id, mid: s.parent_machine_id || s.machine_id });
  }
  if (s.folded_under && s.folded_under !== s.session_id) {
    parents.push({ sid: s.folded_under, mid: s.folded_under_machine_id || s.machine_id });
  }
  return parents;
}

export function sessionRelationParent(s: Session): SessionAddress | undefined {
  return parentAddresses(s)[0];
}

export function hasSessionRelations(s: Session, assistant: boolean, main?: string): boolean {
  return Boolean(s.todo || s.parent_session_id || s.folded_under || (assistant || s.assistant) && s.session_id !== main || isAtsTaskSession(s));
}

function relationState(s: Session): RelatedSession["state"] {
  if (s.state === "needs_you" || s.status === "needs_you") return "needs_you";
  if (s.state === "working" || s.status === "working" || s.starting) return "working";
  return "done";
}

function linkOf(s: Session, fallbackTitle?: string): SessionRelationLink {
  return {
    ...address(s),
    label: s.assistant ? conversationTitle(s) : cleanWorkerTitle(sessionTitle(s), fallbackTitle),
    assistant: s.assistant,
    manager: s.manager,
    space: s.space,
  };
}

function todoRelationState(todo: Todo): RelatedSession["state"] {
  const phase = todo.view?.phase;
  if (phase === "needs_you") return "needs_you";
  if (phase === "working") return "working";
  return "done";
}

function partitionBatches(
  list: Iterable<Session>,
  currentKey: string,
  current: Session,
  machineNames: ReadonlyMap<string, string>,
  fallbackTitle?: string,
) {
  const newestFirst = [...list].sort((a, b) => latestTime(b) - latestTime(a) || sessionKey(a).localeCompare(sessionKey(b)));
  const newest = newestFirst[0];
  const newestMs = newest ? latestTime(newest) : 0;
  const round = (newest && roundTag(newest)) ?? roundTag(current);
  const active: RelatedSession[] = [];
  const recent: RelatedSession[] = [];
  const older: RelatedSession[] = [];
  for (const row of newestFirst) {
    const key = sessionKey(row);
    const state = relationState(row);
    const item: RelatedSession = {
      ...linkOf(row, fallbackTitle),
      key,
      state,
      machineName: machineNames.get(row.machine_id),
      updatedAt: row.updated_at || row.started_at || undefined,
    };
    const at = latestTime(row);
    if (state !== "done") active.push(item);
    else if (key === currentKey || row === newest || (round && roundTag(row) === round) || (at && newestMs - at <= BATCH_WINDOW_MS)) recent.push(item);
    else older.push(item);
  }
  return { recentAndActive: [...active, ...recent], older, activeCount: active.length };
}

function buildRelationSessionMap(
  sessions: readonly Session[],
  conversations: readonly Session[],
  current?: Session,
): Map<string, Session> {
  const byKey = new Map<string, Session>();
  for (const row of conversations) byKey.set(sessionKey(row), { ...row, assistant: true });
  for (const row of current ? [...sessions, current] : sessions) {
    const key = sessionKey(row);
    byKey.set(key, { ...byKey.get(key), ...row });
  }
  return byKey;
}

function resolveDownwardDerived(
  current: Session,
  currentKey: string,
  byKey: ReadonlyMap<string, Session>,
  todos: readonly Todo[],
  machineNames: ReadonlyMap<string, string>,
): ConversationDerivedSummary {
  if (!current.assistant) {
    return { derivedTodos: [], derivedTotal: 0, derivedActiveCount: 0, derivedRecentAndActive: [], derivedOlder: [] };
  }
  const directOwned = todos.filter(
    (td) => td.origin === current.session_id || td.conversation_id === current.session_id || td.supervision?.supervisor === current.session_id,
  );
  const directOwnedIds = new Set(directOwned.map((td) => td.id));
  const parentIdsFromDirect = new Set(
    directOwned.map((td) => td.part_of?.trim()).filter((id): id is string => Boolean(id)),
  );
  const ownedTodos = todos.filter(
    (td) =>
      directOwnedIds.has(td.id) ||
      (td.part_of && directOwnedIds.has(td.part_of)) ||
      (parentIdsFromDirect.has(td.id) && resolveTodoOriginSid(td, todos) === current.session_id),
  );
  const ownedTodoIds = new Set(ownedTodos.map((td) => td.id));
  const ownedTodoTitleById = new Map(ownedTodos.map((td) => [td.id, td.title]));
  const derivedMap = new Map<string, Session>();
  for (const td of ownedTodos) {
    for (const agent of td.agents ?? []) {
      const key = keyOf({ mid: agent.machine_id, sid: agent.session_id });
      if (key === currentKey) continue;
      const row = byKey.get(key);
      if (row?.deleted) continue;
      derivedMap.set(key, row ?? {
        machine_id: agent.machine_id, session_id: agent.session_id,
        title: cleanWorkerTitle(agent.title, td.title), cwd: agent.cwd ?? "",
        status: "done", started_at: agent.linked_at, todo: { id: td.id, title: td.title },
      });
    }
  }
  for (const [key, row] of byKey) {
    if (key === currentKey || row.deleted) continue;
    const childOfCurrent = parentAddresses(row).some((ref) => ref.sid === current.session_id);
    if (childOfCurrent || (row.todo?.id && ownedTodoIds.has(row.todo.id))) {
      derivedMap.set(key, row);
    }
  }
  const derivedBatches = partitionBatches(derivedMap.values(), currentKey, current, machineNames);
  // Annotate derived labels with clean worker title + fallback to owned todo title when helpful.
  const annotateDerived = (item: RelatedSession): RelatedSession => {
    const raw = derivedMap.get(item.key);
    const fb = raw?.todo?.id ? ownedTodoTitleById.get(raw.todo.id) ?? raw.todo.title : undefined;
    return { ...item, label: cleanWorkerTitle(item.label, fb) };
  };
  const derivedRecentAndActive = derivedBatches.recentAndActive.map(annotateDerived);
  const derivedOlder = derivedBatches.older.map(annotateDerived);
  const derivedTodos: DerivedTodoSummary[] = [...ownedTodos]
    .sort((a, b) => Number(Boolean(a.done_at)) - Number(Boolean(b.done_at)) || timeMs(b.updated_at) - timeMs(a.updated_at))
    .map((td) => ({ id: td.id, title: td.title, manager: td.manager, state: todoRelationState(td) }));

  return {
    derivedTodos,
    derivedTotal: derivedMap.size,
    derivedActiveCount: derivedBatches.activeCount,
    derivedRecentAndActive,
    derivedOlder,
  };
}

export function resolveConversationDerived({
  conversation,
  sessions,
  conversations,
  todos,
  machineNames,
}: {
  conversation: Session;
  sessions: readonly Session[];
  conversations: readonly Session[];
  todos: readonly Todo[];
  machineNames: ReadonlyMap<string, string>;
}): ConversationDerivedSummary {
  const normalized = { ...conversation, assistant: true };
  const byKey = buildRelationSessionMap(sessions, conversations, normalized);
  const currentKey = sessionKey(normalized);
  const current = { ...(byKey.get(currentKey) ?? normalized), assistant: true };
  return resolveDownwardDerived(current, currentKey, byKey, todos, machineNames);
}

function directTodoOriginSid(todo: Todo | undefined): string | undefined {
  if (!todo) return undefined;
  return (
    todo.origin ||
    todo.conversation_id ||
    todo.supervision?.supervisor ||
    todo.direction_id ||
    todo.effective_direction_id ||
    undefined
  );
}

/** Resolve originating conversation/session ID via direct fields, ancestor `part_of` chain, or child-task inference. */
export function resolveTodoOriginSid(todo: Todo | undefined, todos: readonly Todo[]): string | undefined {
  if (!todo) return undefined;
  const direct = directTodoOriginSid(todo);
  if (direct) return direct;

  const byId = new Map(todos.map((td) => [td.id, td] as const));
  const visited = new Set<string>([todo.id]);
  let curParentId = todo.part_of?.trim();
  while (curParentId && !visited.has(curParentId)) {
    visited.add(curParentId);
    const anc = byId.get(curParentId);
    if (!anc) break;
    const ancOrigin = directTodoOriginSid(anc);
    if (ancOrigin) return ancOrigin;
    curParentId = anc.part_of?.trim();
  }

  const counts = new Map<string, { count: number; earliest: number }>();
  for (const child of todos) {
    if (child.id === todo.id || child.part_of?.trim() !== todo.id) continue;
    const sid = child.origin || child.conversation_id || child.supervision?.supervisor;
    if (!sid) continue;
    const createdAt = timeMs(child.created_at) || Number.MAX_SAFE_INTEGER;
    const prev = counts.get(sid);
    if (prev) {
      prev.count += 1;
      if (createdAt < prev.earliest) prev.earliest = createdAt;
    } else {
      counts.set(sid, { count: 1, earliest: createdAt });
    }
  }
  let bestSid: string | undefined;
  let bestCount = -1;
  let bestEarliest = Number.MAX_SAFE_INTEGER;
  for (const [sid, stat] of counts) {
    if (stat.count > bestCount || (stat.count === bestCount && stat.earliest < bestEarliest)) {
      bestSid = sid;
      bestCount = stat.count;
      bestEarliest = stat.earliest;
    }
  }
  return bestSid;
}

/** Resolve the originating Persona conversation link for a todo (direct, ancestor, or inferred from subtasks). */
export function resolveTodoOriginConversation({
  todo,
  todos,
  conversations,
  sessions,
  main,
}: {
  todo?: Todo;
  todos: readonly Todo[];
  conversations: readonly Session[];
  sessions: readonly Session[];
  main?: SessionAddress & { manager?: string };
}): SessionRelationLink | undefined {
  if (!todo) return undefined;
  const originSid = resolveTodoOriginSid(todo, todos);
  if (!originSid) return undefined;
  if (main && originSid === main.sid) {
    return { sid: main.sid, mid: main.mid, manager: main.manager, assistant: true, label: t("sidebar.main_chat") };
  }
  const assistantConv = conversations.find((row) => row.session_id === originSid && !row.deleted);
  const match =
    assistantConv ??
    sessions.find((row) => row.session_id === originSid && row.assistant && !row.deleted) ??
    sessions.find((row) => row.session_id === originSid && !row.deleted);
  if (match) {
    const isAssistant = Boolean(match.assistant || assistantConv);
    return {
      sid: match.session_id,
      mid: match.machine_id || main?.mid || "",
      manager: match.manager ?? todo.manager ?? main?.manager,
      space: match.space,
      assistant: isAssistant,
      label: isAssistant ? conversationTitle(match) : sessionTitle(match),
    };
  }
  if (main?.mid) {
    return {
      sid: originSid,
      mid: main.mid,
      manager: todo.manager ?? main.manager,
      assistant: true,
      label: t("todos.detail_origin_fallback"),
    };
  }
  return undefined;
}

/** Resolve derived worker batches and linked todo summary for a sidebar dispatched task row. */
export function resolveTaskDerived({
  title,
  todo,
  todos,
  taskSessions,
  sessions,
  conversations,
  main,
  machineNames,
}: {
  title: string;
  todo?: Todo;
  todos?: readonly Todo[];
  taskSessions: readonly Session[];
  sessions: readonly Session[];
  conversations: readonly Session[];
  main?: SessionAddress & { manager?: string };
  machineNames: ReadonlyMap<string, string>;
}): ConversationDerivedSummary {
  const byKey = buildRelationSessionMap(sessions, conversations);
  const derivedMap = new Map<string, Session>();
  const fallbackTitle = todo?.title || title;

  for (const s of taskSessions) {
    const key = sessionKey(s);
    const row = byKey.get(key);
    if (row?.deleted || s.deleted) continue;
    derivedMap.set(key, row ?? s);
  }
  for (const agent of todo?.agents ?? []) {
    const key = keyOf({ mid: agent.machine_id, sid: agent.session_id });
    const row = byKey.get(key);
    if (row?.deleted) continue;
    derivedMap.set(key, row ?? {
      machine_id: agent.machine_id,
      session_id: agent.session_id,
      title: cleanWorkerTitle(agent.title, fallbackTitle),
      cwd: agent.cwd ?? "",
      status: "done",
      started_at: agent.linked_at,
      ...(todo ? { todo: { id: todo.id, title: todo.title } } : {}),
    });
  }
  if (todo?.id) {
    for (const [key, row] of byKey) {
      if (row.deleted) continue;
      if (row.todo?.id === todo.id) derivedMap.set(key, row);
    }
  }

  const syntheticCurrent: Session = {
    machine_id: "",
    session_id: todo?.id ?? "__task__",
    title: fallbackTitle,
    cwd: "",
    status: "done",
  };
  const batches = partitionBatches(derivedMap.values(), "", syntheticCurrent, machineNames, fallbackTitle);
  const annotate = (item: RelatedSession): RelatedSession => ({
    ...item,
    label: cleanWorkerTitle(item.label, fallbackTitle),
  });
  const originConversation = resolveTodoOriginConversation({
    todo,
    todos: todos ?? [],
    conversations,
    sessions,
    main,
  });
  return {
    derivedTodos: todo ? [{ id: todo.id, title: todo.title, manager: todo.manager, state: todoRelationState(todo) }] : [],
    derivedTotal: derivedMap.size,
    derivedActiveCount: batches.activeCount,
    derivedRecentAndActive: batches.recentAndActive.map(annotate),
    derivedOlder: batches.older.map(annotate),
    originConversation,
  };
}

export function sessionRelationRoute(link: SessionRelationLink | null | undefined): Route | null {
  if (!link?.sid || !link.mid) return null;
  if (link.assistant === false) return { name: "session", mid: link.mid, sid: link.sid };
  return link.space ? spacePage(link.space, link.sid) : conversationPage(link.sid, link.mid, link.manager, undefined, true);
}

export function resolveSessionRelations({ session, sessions, conversations, todos, main, background, taskChats, machineNames }: SessionRelationsInput) {
  const byKey = buildRelationSessionMap(sessions, conversations, session);
  const currentKey = sessionKey(session);
  const current = byKey.get(currentKey) ?? session;
  const root = main && main.sid !== current.session_id ? { ...main, assistant: true, label: t("sidebar.main_chat") } : undefined;
  const parents = parentAddresses(current);
  const knownParent = parents.map((p) => byKey.get(keyOf(p))).find((p) => p && !p.deleted);
  const attached = current.todo;
  const fullTodo = (attached && todos.find((todo) => todo.id === attached.id))
    ?? todos.find((todo) => (todo.agents ?? []).some((agent) => agent.machine_id === current.machine_id && agent.session_id === current.session_id));
  const attachedId = attached?.id ?? fullTodo?.id;
  const todo = attachedId && { id: attachedId, title: fullTodo?.title || attached?.title || "", manager: fullTodo ? fullTodo.manager : current.manager };
  const todoOriginSid = resolveTodoOriginSid(fullTodo, todos);
  const todoOriginConv = todoOriginSid && todoOriginSid !== main?.sid && todoOriginSid !== current.session_id
    ? [...byKey.values()].find((row) => row.session_id === todoOriginSid && row.assistant && !row.deleted)
    : undefined;
  const resolvedOriginConv = todoOriginConv ? { ...todoOriginConv, machine_id: todoOriginConv.machine_id || main?.mid || "" } : undefined;
  const directParent = (knownParent?.session_id === main?.sid ? undefined : knownParent) ?? resolvedOriginConv;
  const parentRef = knownParent ? address(knownParent) : parents[0];
  const taskConversation = current.assistant && current.session_id !== main?.sid && autoOrigin(current, background, taskChats) === "task";
  const candidates = new Map<string, Session>();
  if (attachedId) {
    for (const agent of fullTodo?.agents ?? []) {
      const key = keyOf({ mid: agent.machine_id, sid: agent.session_id });
      const row = byKey.get(key);
      if (row?.deleted || (row?.todo && row.todo.id !== attachedId)) continue;
      candidates.set(key, row ?? {
        machine_id: agent.machine_id, session_id: agent.session_id,
        title: agent.title ?? "", cwd: agent.cwd ?? "", status: "done", started_at: agent.linked_at,
      });
    }
  }
  for (const [key, row] of byKey) {
    if (row.deleted) continue;
    if (attachedId) {
      if (row.todo?.id === attachedId) candidates.set(key, row);
    } else if (parentRef) {
      const refs = parentAddresses(row);
      const canonical = refs.find((ref) => {
        const match = byKey.get(keyOf(ref));
        return match && !match.deleted;
      }) ?? refs[0];
      if (canonical && keyOf(canonical) === keyOf(parentRef)) candidates.set(key, row);
    } else if (taskConversation) {
      if (row.assistant && !row.archived && row.session_id !== main?.sid && autoOrigin(row, background, taskChats) === "task") candidates.set(key, row);
    }
  }
  candidates.set(currentKey, current);

  const siblings = partitionBatches(candidates.values(), currentKey, current, machineNames, todo ? todo.title : undefined);
  const at = siblings.recentAndActive.findIndex((item) => item.key === currentKey);

  const derived = resolveDownwardDerived(current, currentKey, byKey, todos, machineNames);

  return {
    root,
    parent: directParent ? linkOf(directParent) : undefined,
    todo,
    currentKey,
    siblingsTotal: candidates.size,
    recentAndActive: siblings.recentAndActive,
    older: siblings.older,
    prevSibling: siblings.recentAndActive[at - 1],
    nextSibling: siblings.recentAndActive[at + 1],
    ...derived,
    derivedTodos: derived.derivedTodos.slice(0, 6),
  };
}
