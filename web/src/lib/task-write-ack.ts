// Parsing and adaptation for the Core `/tasks` write receipt (assistantwire.TaskWritten), including the additive
// W2-S2 `tasks_write_ack_v2` scalars (#34745, #34278, W2-S5a).
//
// A `/tasks/{id}` PATCH/seen write answers with the *scalar* committed row `{ task: TaskWritten }`, whereas the legacy
// `/todos/{id}` write answers with the rich `TodoWriteDelta` (`{ todo, summary, counts, … }`). The store and the
// optimistic Seen settle already consume a `Todo` plus an optional count delta, so this module folds the scalar back
// onto the known client row. It is deliberately pure and defensive: the four v2 scalars are additive and absent from
// older Managers, so their absence never clears a value the client already knows (the following list read reconciles).
import type { Todo } from "./todos";
import type { TodoWriteDelta } from "./todo-board-wire";
import type { TodoStillRunning } from "./todo-view-wire";

/**
 * The committed scalar row a Core Task write returns. Field names mirror `assistantwire.TaskWritten`. The four
 * `tasks_write_ack_v2` scalars (`cancelled_at`, `due_at`, `project`, `priority`) are optional: an older Manager omits
 * them. The lifecycle clocks (`done_at`, `reopened_at`, `seen_at`) predate v2 and use `omitzero`, so an absent value
 * means the zero state (open / never reopened / unseen).
 */
export interface TaskWriteAck {
  id: string;
  manager?: string;
  title?: string;
  notes?: string;
  created_at?: string;
  updated_at?: string;
  done_at?: string;
  reopened_at?: string;
  seen_at?: string;
  /** v2: cancellation boundary normalized server-side; present only when cancelled. */
  cancelled_at?: string;
  /** v2: the due *moment* (not the personal `due_date` day field); present only when set. */
  due_at?: string;
  /** v2: opaque knowledge-base project slug; present only when set. */
  project?: string;
  /** v2: closed CoreTaskPriority set: high / normal / low. */
  priority?: string;
  quiet?: boolean;
}

/** The envelope of a scalar `/tasks` write reply. */
export interface TaskWriteAckReply {
  task: TaskWriteAck;
  still_running?: TodoStillRunning | null;
}

function nonEmptyString(value: unknown): string | undefined {
  return typeof value === "string" && value.length > 0 ? value : undefined;
}

/**
 * Parse and validate one `TaskWritten` scalar. Returns null unless it carries a non-empty string `id`; malformed or
 * foreign bodies (for example a legacy rich reply) are rejected so callers keep their legacy adaptation.
 */
export function parseTaskWriteAck(raw: unknown): TaskWriteAck | null {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
  const r = raw as Record<string, unknown>;
  const id = nonEmptyString(r.id);
  if (!id) return null;
  const ack: TaskWriteAck = { id };
  const manager = nonEmptyString(r.manager);
  if (manager) ack.manager = manager;
  const title = typeof r.title === "string" ? r.title : undefined;
  if (title !== undefined) ack.title = title;
  if (typeof r.notes === "string") ack.notes = r.notes;
  for (const key of ["created_at", "updated_at", "done_at", "reopened_at", "seen_at", "cancelled_at", "due_at", "project", "priority"] as const) {
    const value = nonEmptyString(r[key]);
    if (value !== undefined) {
      // The key list is the closed set of optional string scalars above; assign through the parsed record boundary.
      (ack as unknown as Record<string, string>)[key] = value;
    }
  }
  if (typeof r.quiet === "boolean") ack.quiet = r.quiet;
  return ack;
}

/** Whether a raw reply is the scalar `{ task: TaskWritten }` envelope. */
export function parseTaskWriteAckReply(raw: unknown): TaskWriteAckReply | null {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
  const envelope = raw as Record<string, unknown>;
  const task = parseTaskWriteAck(envelope.task);
  if (!task) return null;
  return {
    task,
    still_running: (envelope.still_running ?? null) as TodoStillRunning | null,
  };
}

/**
 * Fold a scalar receipt onto the known client row. Base lifecycle clocks are authoritative across every Task-written
 * version (an absent `omitzero` clock means cleared), so they replace the base values with `null` when missing. The
 * additive v2 scalars are applied only when the Manager sent them: an absent v2 field on an older Manager must not
 * erase a value the list projection already holds. Unknown or unparsable fields are left to the next full list read.
 */
export function taskWriteAckToTodo(ack: TaskWriteAck, base?: Todo): Todo {
  const next: Todo = { ...(base as Todo) };
  next.id = ack.id;
  if (ack.manager) next.manager = ack.manager;
  if (ack.title !== undefined) next.title = ack.title;
  if (ack.notes !== undefined) next.notes = ack.notes;
  if (ack.created_at !== undefined) next.created_at = ack.created_at;
  if (ack.updated_at !== undefined) next.updated_at = ack.updated_at;
  // omitzero clocks: absent is the zero/cleared state.
  next.done_at = ack.done_at ?? null;
  next.reopened_at = ack.reopened_at ?? null;
  next.seen_at = ack.seen_at ?? null;
  if (ack.quiet !== undefined) next.quiet = ack.quiet;
  // v2 additive scalars: only overwrite when the receipt carried them.
  if (ack.cancelled_at !== undefined) next.cancelled_at = ack.cancelled_at;
  if (ack.due_at !== undefined) next.due_at = ack.due_at;
  if (ack.project !== undefined) next.project = ack.project;
  if (ack.priority !== undefined) {
    // The client Todo vocabulary folds the explicit "normal" alias to the stored empty default (task-core-wire).
    next.priority = ack.priority === "normal" ? "" : ack.priority;
  }
  return next;
}

/**
 * The normalized write reply. It stays assignable to `TodoWriteDelta` (whose `still_running` is a non-null optional);
 * an explicit JSON `null` scalar is folded to `undefined`, which every consumer treats as "nothing still running".
 */
export type NormalizedTaskWriteReply = TodoWriteDelta & { todo?: Todo };

/**
 * Normalize either write-reply shape into the `TodoWriteDelta & { todo? }` the existing confirmation/settle path
 * consumes. A scalar `/tasks` receipt is folded onto `base`; a legacy `/todos` rich reply is returned untouched so its
 * summary/counts delta keeps its exact behavior. `still_running` is hoisted for callers that need the close-work notice.
 */
export function normalizeTaskWriteReply(raw: unknown, base?: Todo): NormalizedTaskWriteReply {
  const scalar = parseTaskWriteAckReply(raw);
  if (scalar) {
    return { todo: taskWriteAckToTodo(scalar.task, base), still_running: scalar.still_running ?? undefined };
  }
  return (raw ?? {}) as NormalizedTaskWriteReply;
}
