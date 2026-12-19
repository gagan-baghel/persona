import { safeWebURL } from "../../lib/format";
import type { TodoActiveBlocker } from "../../lib/todo-board-wire";
import type { TodoPrimaryWait } from "../../lib/todo-wait-wire";

/** Match a displayed PR link to the manager's repository and PR identity. */
export function primaryWaitMatchesPR(wait: TodoPrimaryWait, link?: string): boolean {
  if (wait.target_kind !== "pull_request" || !wait.repo_key || !wait.pr_number) return false;
  const safe = safeWebURL(link, true);
  if (!safe) return false;
  const url = new URL(safe);
  const path = (url.host + url.pathname).toLowerCase();
  return ["/pull/", "/-/merge_requests/", "/merge_requests/"].some((delimiter) => {
    const target = wait.repo_key + delimiter + wait.pr_number;
    return path === target || path.startsWith(target + "/");
  });
}

export function primaryWaitBlocker(wait: TodoPrimaryWait, blockers: readonly TodoActiveBlocker[]) {
  return blockers.find((blocker) => {
    if (blocker.state !== "active") return false;
    if (blocker.id === wait.blocker_id) return true;
    switch (wait.target_kind) {
      case "todo":
        return (blocker.kind === "todo_done" || blocker.kind === "todo_stage") && blocker.target_ref === wait.todo_id;
      case "pull_request":
        return (blocker.kind === "external_pr" || blocker.kind === "merge_train") && primaryWaitMatchesPR(wait, blocker.target_ref);
      default:
        return false;
    }
  });
}
