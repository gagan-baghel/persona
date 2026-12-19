// Core Task Kernel HTTP client (#19908).
// Talks exclusively to `/api/v1/tasks*` (never requests `board` or `/api/v1/todos*`).
// Supports per-manager capability negotiation, cursor + ETag + X-Persona-Tasks-Revision
// reads, independent `(manager, id)` cold-read detail, and all Core write commands.

import { api, apiBlob, ApiError, credentialOwner, enc } from "../../lib/api";
import { uuid } from "../../lib/format";
import { currentHeaders, MANAGER_HEADER } from "../../lib/manager-choice";
import { apiOp, isTransient } from "../../lib/ops";
import type { Manager, ManagerList } from "../../lib/managers";
import type { AssistantInfo } from "../../lib/types";
import type {
  TaskAcceptInput,
  TaskAcceptReply,
  TaskAskAnswered,
  TaskAskAnswerInput,
  TaskCapability,
  TaskCreateInput,
  TaskDecisionDismissalReply,
  TaskDecisionInput,
  TaskDecisionRow,
  TaskDetailsResponse,
  TaskDoneCheckReply,
  TaskEditInput,
  TaskExternalRun,
  TaskExternalRunReply,
  TaskGateInput,
  TaskGateRecord,
  TaskGateReply,
  TaskGatesReply,
  TaskFromInboxInput,
  TaskFromInboxReply,
  TaskInboxBindingInput,
  TaskInboxBindingReply,
  TaskInboxFiling,
  TaskInboxLinkInput,
  TaskInboxLinkReply,
  TaskInboxRebindInput,
  TaskInboxUndo,
  TaskLinkInput,
  TaskLinkRecord,
  TaskLinkReply,
  TaskLinksReply,
  TaskList,
  TaskRevisionReply,
  TaskTimeline,
  TaskWriteOK,
  TaskWriteReply,
} from "./types";
import {
  CAPABILITY_TASKS_CONTRACTS,
  CAPABILITY_TASKS_INBOX,
  CAPABILITY_TASKS_WRITE_ROUTES,
  CODE_TASK_NOT_FOUND,
  CODE_TASK_SEARCH_UNAVAILABLE,
  TASK_REVISION_HEADER,
} from "./types";

import type { TaskListApiFilter } from "./cache";

// Kept apart so the first screen can tell these refusals apart without loading this client.
export { isTaskManagerOfflineError, isTasksContractsUnavailableError } from "./errors";

export interface TasksListReadOptions {
  /** Target a specific manager via X-Persona-Manager; omit to follow the current scope. */
  manager?: string;
  /** Optional server-side tab filter (`active` | `needs_you` | `closed`); older servers safely ignore it. */
  filter?: TaskListApiFilter;
  limit?: number;
  cursor?: string;
  /** The words the managers search titles and notes by (`q`); only where `tasksSearchOnHub` says they take it. */
  search?: string;
  etag?: string;
  signal?: AbortSignal;
  owner?: string;
}

export type TasksListReadResult =
  | {
      notModified: true;
      etag?: string;
      revision?: string;
    }
  | {
      notModified: false;
      data: TaskList;
      etag?: string;
      revision?: string;
    };

export interface TaskReadOptions {
  manager?: string;
  signal?: AbortSignal;
  owner?: string;
  dedupe?: boolean;
}

export interface TasksCapabilityInput {
  features?: readonly string[];
  assistant?: Pick<AssistantInfo, "tasks_kernel"> | null;
  roster?: ManagerList | null;
  targetManager?: string;
}

function managerHeaders(manager?: string): Record<string, string> | undefined {
  const m = manager?.trim();
  return m ? { [MANAGER_HEADER]: m } : currentHeaders();
}

function authFence(owner?: string): (() => boolean) | undefined {
  return owner ? () => owner === credentialOwner() : undefined;
}

/**
 * Negotiates Core Task read/write capabilities against the Hub's roster and features.
 * - When `targetManager` is named and present in `roster`, uses that manager's advertised flags.
 * - When evaluating multiple managers without a single target, requires every online manager to advertise support
 *   (falling back to hub `features` / `assistant.tasks_kernel` before the roster arrives).
 */
export function resolveTasksCapability({
  features = [],
  assistant,
  roster,
  targetManager,
}: TasksCapabilityInput): TaskCapability {
  const target = targetManager?.trim();
  if (roster && roster.managers.length > 0) {
    if (target) {
      const entry = roster.managers.find((m) => m.id === target);
      if (entry) {
        return capabilityOfManager(entry, assistant, target === roster.default);
      }
    } else {
      const online = roster.managers.filter((m) => m.online);
      if (online.length > 0) {
        const canRead = online.every((m) => m.tasks_contracts_v1 === true);
        const canWrite = canRead && online.every((m) => m.tasks_write_routes_v1 === true);
        return { canRead, canWrite, known: true };
      }
    }
  }
  const hubRead = features.includes(CAPABILITY_TASKS_CONTRACTS);
  const hubWrite = features.includes(CAPABILITY_TASKS_WRITE_ROUTES);
  const assistantOn = assistant?.tasks_kernel === true;
  const known = hubRead || typeof assistant?.tasks_kernel === "boolean";
  return {
    canRead: hubRead || assistantOn,
    canWrite: hubWrite || assistantOn,
    known,
  };
}

function capabilityOfManager(
  entry: Manager,
  assistant: Pick<AssistantInfo, "tasks_kernel"> | null | undefined,
  isDefault: boolean,
): TaskCapability {
  const canRead = entry.tasks_contracts_v1 === true || (isDefault && assistant?.tasks_kernel === true && entry.tasks_contracts_v1 !== false);
  const canWrite = entry.tasks_write_routes_v1 === true || (canRead && entry.tasks_write_routes_v1 !== false && isDefault && assistant?.tasks_kernel === true);
  return { canRead, canWrite, known: true };
}

/** The Inbox commands must be explicitly advertised by their target. */
export function supportsTasksInbox({ features = [], roster, targetManager }: TasksCapabilityInput): boolean {
  const entry = roster?.managers.find((m) => m.id === (targetManager ?? roster.default));
  return entry ? entry.online && entry.tasks_inbox_v1 === true : features.includes(CAPABILITY_TASKS_INBOX);
}

/** Strict 404 predicate: only an authoritative `404 task_not_found` confirms a task was deleted or does not exist. */
export function isTaskNotFoundError(err: unknown): boolean {
  return err instanceof ApiError && err.status === 404 && err.code === CODE_TASK_NOT_FOUND;
}

/** Whether the hub refused a search a manager it would ask cannot serve (#25604): search the loaded rows instead. */
export function isTaskSearchUnavailableError(err: unknown): boolean {
  return err instanceof ApiError && err.status === 409 && err.code === CODE_TASK_SEARCH_UNAVAILABLE;
}

/**
 * Whether the Tasks list is searched on the managers (#25604, `tasks_search_v1`): the roster entry of the manager
 * read, or of every online manager for a merged read. Never from the hello alone, which an older hub may fill from a
 * newer default manager; without it the page searches the rows it has loaded.
 */
export function tasksSearchOnHub({ roster, targetManager }: { roster?: ManagerList | null; targetManager?: string }): boolean {
  if (!roster) return false;
  const target = targetManager?.trim();
  if (target) {
    const entry = roster.managers.find((m) => m.id === target);
    return entry?.online === true && entry.tasks_search_v1 === true;
  }
  const online = roster.managers.filter((m) => m.online);
  return online.length > 0 && online.every((m) => m.tasks_search_v1 === true);
}

// ── Thin flat list & revision reads (never requests `board`) ─────────────────

export async function listTasks(opts: TasksListReadOptions = {}): Promise<TasksListReadResult> {
  const query: Record<string, string> = {};
  if (opts.filter) query.filter = opts.filter;
  if (opts.limit !== undefined) query.limit = String(opts.limit);
  if (opts.cursor) query.cursor = opts.cursor;
  if (opts.search?.trim()) query.q = opts.search.trim();
  const headers: Record<string, string> = { ...(managerHeaders(opts.manager) ?? {}) };
  if (opts.etag) headers["If-None-Match"] = opts.etag;

  let status = 200;
  let etag: string | undefined;
  let revision: string | undefined;
  const data = await api<TaskList>("/tasks", {
    query: Object.keys(query).length ? query : undefined,
    headers: Object.keys(headers).length ? headers : undefined,
    signal: opts.signal,
    dedupe: !opts.etag,
    isAuthContextCurrent: authFence(opts.owner),
    onResponse: (resHeaders, resStatus) => {
      status = resStatus;
      etag = resHeaders.get("ETag") ?? undefined;
      revision = resHeaders.get(TASK_REVISION_HEADER) ?? undefined;
    },
  });
  if (status === 304) {
    return { notModified: true, etag: etag ?? opts.etag, revision };
  }
  return {
    notModified: false,
    data: {
      tasks: Array.isArray(data.tasks) ? data.tasks : [],
      counts: data.counts ?? { open: 0, closed: 0, needs_you: 0 },
      ...(data.next_cursor ? { next_cursor: data.next_cursor } : {}),
    },
    etag,
    revision,
  };
}

export async function readTasksRevision(
  opts: { manager?: string; etag?: string; signal?: AbortSignal; owner?: string } = {},
): Promise<{ notModified: boolean; revision?: string; etag?: string }> {
  const headers: Record<string, string> = { ...(managerHeaders(opts.manager) ?? {}) };
  if (opts.etag) headers["If-None-Match"] = opts.etag;
  let status = 200;
  let etag: string | undefined;
  let revision: string | undefined;
  const body = await api<TaskRevisionReply>("/tasks/revision", {
    headers: Object.keys(headers).length ? headers : undefined,
    signal: opts.signal,
    dedupe: !opts.etag,
    isAuthContextCurrent: authFence(opts.owner),
    onResponse: (resHeaders, resStatus) => {
      status = resStatus;
      etag = resHeaders.get("ETag") ?? undefined;
      revision = resHeaders.get(TASK_REVISION_HEADER) ?? undefined;
    },
  });
  return {
    notModified: status === 304,
    revision: revision ?? body.revision,
    etag: etag ?? opts.etag,
  };
}

// ── Independent (manager, id) cold-read detail, timeline & private images ───

export async function readTaskDetail(id: string, opts: TaskReadOptions = {}): Promise<TaskDetailsResponse> {
  const headers = managerHeaders(opts.manager);
  const res = await api<TaskDetailsResponse>(`/tasks/${enc(id)}`, {
    headers,
    signal: opts.signal,
    dedupe: opts.dedupe,
    isAuthContextCurrent: authFence(opts.owner),
  });
  return {
    ...res,
    criteria: Array.isArray(res.criteria) ? res.criteria : [],
    rounds: Array.isArray(res.rounds) ? res.rounds : [],
    decisions: Array.isArray(res.decisions) ? res.decisions : [],
    links: Array.isArray(res.links) ? res.links : [],
    gates: Array.isArray(res.gates) ? res.gates : [],
    handoffs: Array.isArray(res.handoffs) ? res.handoffs : [],
    task: {
      ...res.task,
      agents: Array.isArray(res.task?.agents) ? res.task.agents : [],
    },
  };
}

export async function readTaskTimeline(id: string, opts: TaskReadOptions = {}): Promise<TaskTimeline> {
  const res = await api<TaskTimeline>(`/tasks/${enc(id)}/timeline`, {
    headers: managerHeaders(opts.manager),
    signal: opts.signal,
    dedupe: opts.dedupe,
    isAuthContextCurrent: authFence(opts.owner),
  });
  return {
    ...res,
    events: Array.isArray(res.events) ? res.events : [],
  };
}

/** Validates and normalizes a Core Task private image path before fetching its bytes via `apiBlob`. */
export function taskImagePath(taskId: string, imageId: string, rawUrl?: string): string | null {
  const expectedPrefix = `/api/v1/tasks/${enc(taskId)}/images/${enc(imageId)}`;
  if (rawUrl) {
    const bare = rawUrl.split("?")[0];
    if (bare !== expectedPrefix) return null;
  }
  return `/tasks/${enc(taskId)}/images/${enc(imageId)}`;
}

export function readTaskImageBlob(
  taskId: string,
  imageId: string,
  opts: { manager?: string; rawUrl?: string; signal?: AbortSignal; owner?: string } = {},
): Promise<Blob> {
  const path = taskImagePath(taskId, imageId, opts.rawUrl);
  if (!path) return Promise.reject(new Error("Invalid task image path"));
  return apiBlob(path, {
    headers: managerHeaders(opts.manager),
    signal: opts.signal,
    isAuthContextCurrent: authFence(opts.owner),
  });
}

// ── Core Task write operations ───────────────────────────────────────────────

// The hub keeps a receipt for a create or an answer under its X-Persona-Op-Id and takes only a bare UUID there.
export interface TaskCreateRetry {
  /** Uncertain creates by immutable draft-and-credential signature; one draft settling never clears another's operation id. */
  pending?: Record<string, string>;
  /** The credential partition `pending` belongs to; signing out or pairing again starts it over. */
  owner?: string;
}

export async function createTask(input: TaskCreateInput, manager?: string, opId = uuid(), retry?: TaskCreateRetry): Promise<TaskWriteReply> {
  const owner = credentialOwner();
  const headers = managerHeaders(manager);
  // A hub receipt is stored per principal, so ids from a replaced credential are never retried under the new one.
  if (retry && retry.owner !== owner) {
    retry.owner = owner;
    delete retry.pending;
  }
  const signature = JSON.stringify([owner, [...new Headers(headers)], input.title, input.notes ?? null]);
  const id = retry?.pending?.[signature] ?? opId;
  try {
    const result = await apiOp<TaskWriteReply>("/tasks", {
      method: "POST",
      headers: { ...headers, "X-Persona-Op-Id": id },
      json: { title: input.title, ...(input.notes !== undefined ? { notes: input.notes } : {}) },
      opId: id,
      isAuthContextCurrent: authFence(owner),
    });
    if (retry) {
      if (retry.owner === owner && credentialOwner() !== owner) {
        delete retry.pending;
        delete retry.owner;
      } else if (retry.pending?.[signature] === id) {
        delete retry.pending[signature];
      }
    }
    return result;
  } catch (e) {
    if (retry) {
      if (retry.owner === owner && credentialOwner() !== owner) {
        delete retry.pending;
        delete retry.owner;
      } else if (!isTransient(e)) {
        if (retry.pending?.[signature] === id) delete retry.pending[signature];
      } else if (retry.owner === owner) {
        // A late failure from a replaced credential must not seed the new owner's map.
        (retry.pending ??= {})[signature] = id;
      }
    }
    throw e;
  }
}

export async function editTask(id: string, patch: TaskEditInput, manager?: string): Promise<TaskWriteReply> {
  return api<TaskWriteReply>(`/tasks/${enc(id)}`, {
    method: "PATCH",
    headers: managerHeaders(manager),
    json: patch,
  });
}

export async function deleteTask(id: string, manager?: string): Promise<TaskWriteOK> {
  return api<TaskWriteOK>(`/tasks/${enc(id)}`, {
    method: "DELETE",
    headers: managerHeaders(manager),
  });
}

export async function setTaskQuiet(id: string, quiet: boolean, manager?: string): Promise<TaskWriteReply> {
  return api<TaskWriteReply>(`/tasks/${enc(id)}/quiet`, {
    method: "PUT",
    headers: managerHeaders(manager),
    json: { quiet },
  });
}

export async function markTaskSeen(id: string, manager?: string): Promise<TaskWriteReply> {
  return api<TaskWriteReply>(`/tasks/${enc(id)}/seen`, {
    method: "PUT",
    headers: managerHeaders(manager),
  });
}

export async function unmarkTaskSeen(id: string, manager?: string): Promise<TaskWriteReply> {
  return api<TaskWriteReply>(`/tasks/${enc(id)}/seen`, {
    method: "DELETE",
    headers: managerHeaders(manager),
  });
}

export async function acceptTask(id: string, input: TaskAcceptInput, manager?: string): Promise<TaskAcceptReply> {
  return api<TaskAcceptReply>(`/tasks/${enc(id)}/accept`, {
    method: "POST",
    headers: managerHeaders(manager),
    json: input,
  });
}

export async function answerTaskAsk(
  id: string,
  askId: string,
  input: TaskAskAnswerInput,
  manager?: string,
  opId = uuid(),
): Promise<TaskAskAnswered> {
  const headers: Record<string, string> = { ...(managerHeaders(manager) ?? {}), "X-Persona-Op-Id": opId };
  return api<TaskAskAnswered>(`/tasks/${enc(id)}/asks/${enc(askId)}/answer`, {
    method: "POST",
    headers,
    json: input,
  });
}

export async function dismissTaskDecision(
  id: string,
  reviewAt: string,
  manager?: string,
): Promise<TaskDecisionDismissalReply> {
  return api<TaskDecisionDismissalReply>(`/tasks/${enc(id)}/decision-dismiss`, {
    method: "POST",
    headers: managerHeaders(manager),
    json: { review_at: reviewAt },
  });
}

export async function undoDismissTaskDecision(
  id: string,
  reviewAt: string,
  dismissalId: string,
  manager?: string,
): Promise<TaskDecisionDismissalReply> {
  return api<TaskDecisionDismissalReply>(`/tasks/${enc(id)}/decision-undo-dismiss`, {
    method: "POST",
    headers: managerHeaders(manager),
    json: { review_at: reviewAt, dismissal_id: dismissalId },
  });
}

export async function doneCheckTask(id: string, apply = true, manager?: string): Promise<TaskDoneCheckReply> {
  return api<TaskDoneCheckReply>(`/tasks/${enc(id)}/done-check`, {
    method: "POST",
    headers: managerHeaders(manager),
    json: { apply },
  });
}

export async function retryTaskStart(id: string, body?: Record<string, unknown>, manager?: string): Promise<Record<string, unknown>> {
  return api<Record<string, unknown>>(`/tasks/${enc(id)}/retry`, {
    method: "POST",
    headers: managerHeaders(manager),
    ...(body ? { json: body } : {}),
  });
}

// ── Decisions ────────────────────────────────────────────────────────────────

export async function listTaskDecisions(id: string, all = false, manager?: string): Promise<TaskDecisionRow[]> {
  const res = await api<{ decisions?: TaskDecisionRow[] }>(`/tasks/${enc(id)}/decisions`, {
    query: all ? { all: "1" } : undefined,
    headers: managerHeaders(manager),
  });
  return Array.isArray(res.decisions) ? res.decisions : [];
}

export async function recordTaskDecision(
  id: string,
  input: TaskDecisionInput,
  manager?: string,
): Promise<{ decision: TaskDecisionRow; inserted: boolean }> {
  return api<{ decision: TaskDecisionRow; inserted: boolean }>(`/tasks/${enc(id)}/decisions`, {
    method: "POST",
    headers: managerHeaders(manager),
    json: input,
  });
}

export async function editTaskDecision(
  id: string,
  decisionId: string,
  supersedesId: string,
  manager?: string,
): Promise<{ decision: TaskDecisionRow }> {
  return api<{ decision: TaskDecisionRow }>(`/tasks/${enc(id)}/decisions/${enc(decisionId)}`, {
    method: "PATCH",
    headers: managerHeaders(manager),
    json: { supersedes_id: supersedesId },
  });
}

// ── Gates ────────────────────────────────────────────────────────────────────

export async function listTaskGates(id: string, manager?: string): Promise<TaskGateRecord[]> {
  const res = await api<TaskGatesReply>(`/tasks/${enc(id)}/gates`, {
    headers: managerHeaders(manager),
  });
  return Array.isArray(res.gates) ? res.gates : [];
}

export async function addTaskGate(id: string, input: TaskGateInput, manager?: string): Promise<TaskGateReply> {
  return api<TaskGateReply>(`/tasks/${enc(id)}/gates`, {
    method: "POST",
    headers: managerHeaders(manager),
    json: input,
  });
}

export async function satisfyTaskGate(id: string, gateId: string, manager?: string): Promise<TaskWriteOK> {
  return api<TaskWriteOK>(`/tasks/${enc(id)}/gates/${enc(gateId)}/satisfy`, {
    method: "POST",
    headers: managerHeaders(manager),
  });
}

export async function removeTaskGate(id: string, gateId: string, manager?: string): Promise<TaskWriteOK> {
  return api<TaskWriteOK>(`/tasks/${enc(id)}/gates/${enc(gateId)}`, {
    method: "DELETE",
    headers: managerHeaders(manager),
  });
}

// ── Links ────────────────────────────────────────────────────────────────────

export async function listTaskLinks(id: string, manager?: string): Promise<TaskLinkRecord[]> {
  const res = await api<TaskLinksReply>(`/tasks/${enc(id)}/links`, {
    headers: managerHeaders(manager),
  });
  return Array.isArray(res.links) ? res.links : [];
}

export async function addTaskLink(id: string, input: TaskLinkInput, manager?: string): Promise<TaskLinkReply> {
  return api<TaskLinkReply>(`/tasks/${enc(id)}/links`, {
    method: "POST",
    headers: managerHeaders(manager),
    json: input,
  });
}

export async function updateTaskLink(id: string, input: TaskLinkInput, manager?: string): Promise<TaskLinkReply> {
  return api<TaskLinkReply>(`/tasks/${enc(id)}/links`, {
    method: "PUT",
    headers: managerHeaders(manager),
    json: input,
  });
}

export async function removeTaskLink(id: string, linkId: string, manager?: string): Promise<TaskWriteOK> {
  return api<TaskWriteOK>(`/tasks/${enc(id)}/links`, {
    method: "DELETE",
    query: { id: linkId },
    headers: managerHeaders(manager),
  });
}

export function linkInboxItemsToTask(id: string, input: TaskInboxLinkInput, manager?: string): Promise<TaskInboxLinkReply> {
  return api(`/tasks/${enc(id)}/inbox-items`, { method: "POST", json: input, headers: managerHeaders(manager) });
}

export function unlinkInboxItemFromTask(id: string, inboxId: string, manager?: string): Promise<void> {
  return api(`/tasks/${enc(id)}/inbox-items/${enc(inboxId)}`, { method: "DELETE", headers: managerHeaders(manager) });
}

export function confirmInboxItemTaskLink(id: string, inboxId: string, manager?: string): Promise<TaskLinkReply> {
  return api<TaskLinkReply>(`/tasks/${enc(id)}/inbox-items/${enc(inboxId)}/confirm`, {
    method: "POST",
    headers: managerHeaders(manager),
  });
}

export function rebindInboxItemTaskLink(
  id: string,
  inboxId: string,
  input: TaskInboxRebindInput,
  manager?: string,
): Promise<TaskLinkReply> {
  return api<TaskLinkReply>(`/tasks/${enc(id)}/inbox-items/${enc(inboxId)}/rebind`, {
    method: "POST",
    json: input,
    headers: managerHeaders(manager),
  });
}

export function undoTaskInboxFiling(id: string, input: TaskInboxUndo, manager?: string): Promise<TaskInboxFiling> {
  return api(`/tasks/${enc(id)}/inbox-items/undo`, { method: "POST", json: input, headers: managerHeaders(manager) });
}

export function createTaskFromInbox(input: TaskFromInboxInput, manager?: string): Promise<TaskFromInboxReply> {
  return api("/tasks/from-inbox", { method: "POST", json: input, headers: managerHeaders(manager) });
}

export function bindInboxEntityToTask(id: string, input: TaskInboxBindingInput, manager?: string): Promise<TaskInboxBindingReply> {
  return api(`/tasks/${enc(id)}/inbox-entity-binding`, { method: "POST", json: input, headers: managerHeaders(manager) });
}

// ── External run & agent bindings ────────────────────────────────────────────

export async function putTaskExternalRun(id: string, run: TaskExternalRun, manager?: string): Promise<TaskExternalRunReply> {
  return api<TaskExternalRunReply>(`/tasks/${enc(id)}/external-run`, {
    method: "PUT",
    headers: managerHeaders(manager),
    json: run,
  });
}

export async function clearTaskExternalRun(id: string, manager?: string): Promise<TaskExternalRunReply> {
  return api<TaskExternalRunReply>(`/tasks/${enc(id)}/external-run`, {
    method: "DELETE",
    headers: managerHeaders(manager),
  });
}

export async function bindTaskAgent(id: string, mid: string, sid: string, manager?: string): Promise<TaskWriteOK> {
  return api<TaskWriteOK>(`/tasks/${enc(id)}/agents/${enc(mid)}/${enc(sid)}`, {
    method: "PUT",
    headers: managerHeaders(manager),
  });
}

export async function unbindTaskAgent(id: string, mid: string, sid: string, manager?: string): Promise<TaskWriteOK> {
  return api<TaskWriteOK>(`/tasks/${enc(id)}/agents/${enc(mid)}/${enc(sid)}`, {
    method: "DELETE",
    headers: managerHeaders(manager),
  });
}
