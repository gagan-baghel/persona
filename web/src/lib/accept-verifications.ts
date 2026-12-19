// Accept all in the main conversation's To verify tray (#21863). The hub decides what one press may accept
// (POST /api/v1/tasks/accept-verifications re-checks every item); this file only picks the rows the tray shows as plain
// verifications and names the round each one shows, so a round that changed since is not taken.
import { stampedHeaders } from "./manager-choice";
import { apiTaskTwin } from "./task-twin";
import { refreshTodos } from "./store";
import { reviewState } from "./supervision";
import { openAsk, personalVerificationAsk, type Todo } from "./todos";

/** The fewest plain verifications that show Accept all: one alone keeps its own Pass. */
export const ACCEPT_ALL_MIN = 2;

/** The most one press sends (the hub's limit). */
export const ACCEPT_ALL_MAX = 50;

export interface AcceptVerificationItem {
  todo_id: string;
  /** The verification round the row shows; absent for one no round was raised for (the row's plain Pass). */
  asked_at?: string;
}

export interface AcceptVerificationResult {
  todo_id: string;
  result: "accepted" | "handled" | "skipped" | "failed";
  code?: string;
  error?: string;
}

export interface AcceptVerificationsReply {
  results: AcceptVerificationResult[];
  accepted: number;
  handled: number;
  skipped: number;
  failed: number;
}

/** The row's acceptance as Accept all would send it, or none when the row is not a plain verification: a decision,
 *  a question from its Agent, or a conclusion other than "done" is answered one by one. */
export function verificationItem(todo: Todo, asks: number = 0): AcceptVerificationItem | undefined {
  if (todo.done_at || asks > 0 || reviewState(todo) !== "user_check") return undefined;
  const listed = openAsk(todo);
  const round = personalVerificationAsk(todo) ?? (listed?.outcome === "done" ? listed : undefined);
  if (round) return { todo_id: todo.id, asked_at: round.asked_at };
  // an ask that is not this verification (a decision, "cannot be done") is never pressed for the owner
  if (listed) return undefined;
  return { todo_id: todo.id };
}

/** What Accept all sends for the tray's rows, in their order, at most ACCEPT_ALL_MAX. */
export function acceptAllItems(rows: readonly { todo: Todo; asks?: readonly unknown[] }[]): AcceptVerificationItem[] {
  const out: AcceptVerificationItem[] = [];
  for (const row of rows) {
    const item = verificationItem(row.todo, row.asks?.length ?? 0);
    if (item) out.push(item);
    if (out.length === ACCEPT_ALL_MAX) break;
  }
  return out;
}

/** Accepts items in the main conversation; each item's own result comes back, and the to-dos are read again. */
export async function acceptVerifications(conversation: string, items: readonly AcceptVerificationItem[], manager?: string): Promise<AcceptVerificationsReply> {
  try {
    // Core twin first (#34278): the same handler serves both prefixes. The explicit manager header keeps the
    // non-default manager's batch on its owner on the /tasks relay (taskWriteRelay selects by request only).
    return await apiTaskTwin<AcceptVerificationsReply>("/tasks/accept-verifications", "/todos/accept-verifications", {
      method: "POST",
      json: { conversation, items },
      headers: stampedHeaders(manager),
    });
  } finally {
    void refreshTodos();
  }
}
