import type { TriageSection } from "../../lib/todo-triage";
import { isSupersededFailedStart, type Todo, type TodoStatus } from "../../lib/todos";

/** Maps a server `board.status_groups[*].key` to the Web To-dos section identifier. */
export function boardSectionToTriageSection(key: string): TriageSection {
  switch (key) {
    case "can_wait": return "can_wait";
    case "todo": return "todo";
    case "cancelled": return "cancelled";
    case "needs_you":
      return "waiting";
    case "in_progress":
      return "working";
    case "pending_review":
      return "just_done";
    case "waiting":
      return "parked";
    case "someday":
      return "shelved";
    case "done":
      return "done";
    default:
      return "other";
  }
}

/** Translate the server's placement to the status used by the existing row and detail controls. */
export function boardRowStatus(todo: Todo, section?: TriageSection): TodoStatus | undefined {
  if (isSupersededFailedStart(todo)) return "done";
  if (todo.view?.reason === "queued") return "queued";
  switch (section) {
    case "waiting":
      if (todo.view?.reason === "failed_start") return "failed";
      if (todo.view?.reason === "interrupted") return "interrupted";
      return "needs_you";
    case "can_wait": return "waiting";
    case "working": return "working";
    case "just_done": return "unread";
    case "parked": return todo.view?.reason === "usage_limit" ? "usage_limit" : "waiting";
    case "todo": return (todo.child_summary?.working ?? 0) > 0 ? "working" : "not_started";
    case "shelved": return "follow_up";
    case "done":
    case "cancelled": return "done";
    default: return undefined;
  }
}
