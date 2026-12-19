import { ApiError, enc } from "./api";
import { ownerHeaders } from "./manager-choice";
import { apiTaskTwin, taskOwnerHeaders } from "./task-twin";
import type { TodoRound, TodoTimeline } from "./todo-view-wire";

const TIMELINE_PAGE_LIMIT = 100;

export interface TodoTimelineReadOptions {
  signal?: AbortSignal;
  manager?: string;
  before?: string;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isEntry(value: unknown): boolean {
  if (!isRecord(value) || typeof value.id !== "string" || typeof value.type !== "string" || typeof value.at !== "string") return false;
  if (!isRecord(value.actor) || typeof value.actor.kind !== "string") return false;
  if (value.line !== undefined && (!isRecord(value.line) || (value.line.args !== undefined && !isRecord(value.line.args)))) return false;
  return true;
}

function isRound(value: unknown): value is TodoRound {
  if (!isRecord(value) || typeof value.id !== "string" || typeof value.kind !== "string" || typeof value.at !== "string") return false;
  if (!Array.isArray(value.entries) || !value.entries.every(isEntry)) return false;
  return value.header === undefined || isEntry(value.header);
}

function normalizeTimeline(raw: unknown): TodoTimeline {
  if (!isRecord(raw) || !Array.isArray(raw.rounds)) return { rounds: [] };
  return {
    rounds: raw.rounds.filter(isRound),
    ...(raw.more === true ? { more: true } : {}),
  };
}

function query(before?: string): Record<string, string> {
  return { limit: String(TIMELINE_PAGE_LIMIT), ...(before ? { before } : {}) };
}

/**
 * Reads a to-do's full round history, following the hub's oldest-first pages until `more` is false. The hub answers the
 * first (latest) page newest-window but oldest-first inside the page, and every older page is read with `before` set to
 * the previous page's oldest round id; the pages are merged oldest-window first so the result stays strictly
 * oldest-first. A hub that predates the route is represented as null so the UI can hide itself without a banner or
 * console error; network and service failures remain retryable.
 */
export async function fetchTodoTimeline(
  todoId: string,
  signal?: AbortSignal,
  options: Omit<TodoTimelineReadOptions, "signal"> = {},
): Promise<TodoTimeline | null> {
  const encodedId = enc(todoId);
  // W2-S3 (#34925): /tasks/{id}/rounds is the canonical paged conversation-rounds endpoint with the same
  // {rounds,more} wire shape as the legacy /todos/{id}/timeline. It is a different contract from
  // /tasks/{id}/timeline, which serves the Core lifecycle event stream {id, manager, events} (readTaskTimeline in
  // features/tasks/api.ts): a 200 from that route has no rounds field and must never feed this reader.
  const taskPath = `/tasks/${encodedId}/rounds`;
  // N-1 hubs and older managers only know the legacy route. apiTaskTwin replays it once, solely when the new route is
  // provably absent before its handler ran (a non-JSON/standard-text 404, or the tasks_contracts_unavailable gate).
  const legacyPath = `/todos/${encodedId}/timeline`;
  // An explicit manager keeps the existing ownerHeaders semantics; otherwise reuse the list-stamped owner note so the
  // /tasks relay selects the right manager (the legacy /todos route could resolve ownership from its table).
  const headers = options.manager ? ownerHeaders(options.manager) : taskOwnerHeaders(encodedId);
  // Pages newest-first by fetch order (latest page first, then older windows); reversed at the end to oldest-first.
  const pages: TodoRound[][] = [];
  let before = options.before;
  let restartedAfterMissingRound = false;

  for (;;) {
    try {
      for (;;) {
        const raw = await apiTaskTwin<unknown>(taskPath, legacyPath, {
          query: query(before), signal, ...(headers ? { headers } : {}),
        });
        const page = normalizeTimeline(raw);
        // An empty page, or one whose oldest round is the cursor just asked with, means no older data is coming: stop
        // without merging a duplicate instead of paging in a loop.
        if (page.rounds.length === 0 || page.rounds[0].id === before) break;
        pages.push(page.rounds);
        if (!page.more) break;
        before = page.rounds[0].id;
      }
      return { rounds: pages.reverse().flat() };
    } catch (error) {
      if (error instanceof ApiError && (error.status === 404 || error.status === 501)) return null;
      // A paging cursor can expire while the to-do gains newer rounds. Drop the half-read pages and start over once from
      // the latest page, then continue paging, so no stale window stays merged into the history.
      if (error instanceof ApiError && error.status === 409 && error.code === "round_not_found" && before && !restartedAfterMissingRound) {
        restartedAfterMissingRound = true;
        pages.length = 0;
        before = options.before;
      } else {
        throw error;
      }
    }
  }
}
