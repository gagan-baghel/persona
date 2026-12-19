import { useSyncExternalStore } from "react";
import { moduleOn, useModuleStates } from "../core/module-host";
import type { TargetTasksCapability } from "../features/tasks/target-capability";
import { api, ApiError, enc } from "./api";
import { stampedHeaders, useShownManager } from "./manager-choice";
import { currentRoster, onRoster, useRoster } from "./managers";
import type { Route } from "./router";
import { PERSONAL_TODOS_PAGE } from "./personal-todos-address";
import { useStore } from "./store";

export { isPersonalTodosAddress, PERSONAL_TODOS_PAGE } from "./personal-todos-address";

/** Whether the Task Kernel reads are on for the assistant shown: its roster entry's flag, else the hub's. */
export function useTodosSplit(): boolean {
  const roster = useRoster();
  const shown = useShownManager();
  const hub = useStore((s) => s.features.includes("tasks_contracts_v1") || s.assistant?.tasks_kernel === true);
  const entry = roster?.managers.find((m) => m.id === shown);
  return entry ? entry.tasks_contracts_v1 === true : hub;
}

/** Side-effect-free variant of `useTodosSplit()` that reads only already-loaded roster and store state (zero network fetches). */
export function useTodosSplitReadOnly(): boolean {
  const roster = useSyncExternalStore(onRoster, currentRoster, currentRoster);
  const shown = useShownManager();
  const hub = useStore((s) => s.features.includes("tasks_contracts_v1") || s.assistant?.tasks_kernel === true);
  const entry = roster?.managers.find((m) => m.id === shown);
  return entry ? entry.tasks_contracts_v1 === true : hub;
}

/** Whether the Personal To-dos module's page is up (served and not switched off here). */
export function usePersonalTodosReady(manager?: string): boolean {
  useModuleStates();
  return moduleOn(PERSONAL_TODOS_PAGE, undefined, manager);
}

export type TodosRoute = Extract<Route, { name: "todos" }>;
type LegacyTarget = Extract<TargetTasksCapability, { status: "confirmed_legacy" }>;
export type TodosLinkStatus = "unknown" | "offline" | "forbidden";

export function todosLinkFailure(status: TargetTasksCapability["status"]): TodosLinkStatus | "failed" {
  return status === "supported" || status === "confirmed_legacy" ? "failed" : status;
}

type TodosDestination =
  | { kind: "legacy"; target: LegacyTarget }
  | { kind: "unavailable"; status: TodosLinkStatus }
  | { kind: "read-item"; manager: string; id: string }
  | { kind: "replace"; route: Extract<Route, { name: "tasks" | "module" }> };

/** Normalize an old address using only its target's capability and, when needed, its item projection. */
export function todosSplitTarget(route: TodosRoute, target: TargetTasksCapability, ready: boolean, personalItem?: boolean): TodosDestination {
  if (target.status === "confirmed_legacy") return { kind: "legacy", target };
  if (target.status !== "supported") return { kind: "unavailable", status: target.status };

  const { id, direction, conversation, mode, date } = route;
  const manager = route.manager ? { manager: target.manager } : {};
  const personal = (path: string[]): Extract<Route, { name: "module" }> => ({ name: "module", module: PERSONAL_TODOS_PAGE, base: PERSONAL_TODOS_PAGE, path, ...manager });
  if (route.view === "calendar" && !id && !conversation && !direction) {
    const path = ["calendar", ...(mode || date ? [mode ?? "default"] : []), ...(date ? [date] : [])];
    return { kind: "replace", route: personal(path) };
  }
  if (id && ready && !conversation && !direction) {
    if (personalItem === undefined) return { kind: "read-item", manager: target.manager, id };
    if (personalItem) return { kind: "replace", route: personal(["items", id]) };
  }
  return { kind: "replace", route: { name: "tasks", ...manager, ...(id && { id }), ...(direction && { direction }), ...(conversation && { conversation }) } };
}

/** The roster omits its Core flag until the first snapshot. A scoped 409 can also occur in that window. */
export async function probeTodosTarget(manager: string, signal: AbortSignal): Promise<unknown> {
  // The Tasks client loads with the first probe, not with the first screen: only a to-do link opened before the
  // roster's flag is known gets here.
  const { isTasksContractsUnavailableError, readTasksRevision } = await import("../features/tasks/api");
  try {
    await readTasksRevision({ manager, signal });
  } catch (readError) {
    if (!isTasksContractsUnavailableError(readError)) return readError;
    try {
      const profile = await api<{ tasks_kernel?: boolean }>("/assistant", { headers: stampedHeaders(manager), signal });
      if (profile.tasks_kernel !== true) return readError;
    } catch (profileError) {
      return profileError;
    }
  }
  return undefined;
}

/** A task with a personal schedule remains a Core task. */
export async function readPersonalItem(id: string, manager: string, signal: AbortSignal): Promise<boolean> {
  try {
    const { item } = await api<{ item?: { schedule_only?: boolean } }>(`/modules/personal-todos/items/${enc(id)}`, { headers: stampedHeaders(manager), signal });
    return item !== undefined && item.schedule_only !== true;
  } catch (e) {
    if (e instanceof ApiError && e.status === 404 && e.code !== "no_manager") return false;
    throw e;
  }
}
