// The Tasks refusals the first screen has to recognize (target-capability.ts, behind App's to-do links), kept apart
// from the Tasks client (api.ts, which re-exports them) so recognizing one does not load the client.
import { ApiError } from "../../lib/api";
import { CODE_ASSISTANT_OFFLINE, CODE_TASKS_CONTRACTS_UNAVAILABLE } from "./types";

/** Whether the error indicates Task Kernel / Core Task routes are turned off or unsupported on the target Manager. */
export function isTasksContractsUnavailableError(err: unknown): boolean {
  return err instanceof ApiError && err.status === 409 && err.code === CODE_TASKS_CONTRACTS_UNAVAILABLE;
}

/** Whether the error indicates the owning Manager is currently offline. */
export function isTaskManagerOfflineError(err: unknown): boolean {
  return err instanceof ApiError && err.status === 503 && err.code === CODE_ASSISTANT_OFFLINE;
}
