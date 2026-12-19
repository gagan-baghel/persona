import { ApiError } from "../../lib/api";
import type { ManagerList } from "../../lib/managers";
import { isTaskManagerOfflineError, isTasksContractsUnavailableError } from "./errors";

export type TargetTasksCapability =
  | { status: "supported"; manager: string; canWrite: boolean }
  | { status: "confirmed_legacy"; manager: string; canWrite: false }
  | { status: "unknown" | "offline" | "forbidden"; manager: string | undefined; canWrite: false };

/** Resolve one target from its link, the current selection, or the roster's default. */
export function resolveTargetTasksCapability({ roster, linkManager, selectedManager, readError }: {
  roster?: ManagerList | null;
  linkManager?: string;
  selectedManager?: string | null;
  /** A Core Task read failure for this target. Aggregate failures cannot speak for an individual manager. */
  readError?: unknown;
}): TargetTasksCapability {
  const manager = linkManager?.trim() || selectedManager?.trim() || roster?.default;
  const entry = roster?.managers.find((item) => item.id === manager);
  if (readError instanceof ApiError) {
    if (readError.status === 401 || readError.status === 403) {
      return { status: "forbidden", manager, canWrite: false };
    }
    if (readError.status === 404 && readError.code === "no_manager") {
      return { status: "unknown", manager, canWrite: false };
    }
  }
  if (entry?.online === false || isTaskManagerOfflineError(readError)) {
    return { status: "offline", manager, canWrite: false };
  }
  if (manager && (entry?.tasks_contracts_v1 === false || isTasksContractsUnavailableError(readError))) {
    return { status: "confirmed_legacy", manager, canWrite: false };
  }
  if (entry?.tasks_contracts_v1 === true) {
    return { status: "supported", manager: entry.id, canWrite: entry.tasks_write_routes_v1 === true };
  }
  // The hub can omit flags before a new connection's first snapshot. A scoped contract refusal confirms unavailability.
  return { status: "unknown", manager, canWrite: false };
}
