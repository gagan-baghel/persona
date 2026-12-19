import { useEffect, useMemo, type ReactNode } from "react";
import { useExternalRead } from "../features/external-sources/useExternalRead";
import { resolveTargetTasksCapability } from "../features/tasks/target-capability";
import { lazyPage } from "../lib/lazy-page";
import { useChosenManager } from "../lib/manager-choice";
import { loadRoster, useRoster } from "../lib/managers";
import { navigate, routePath, type Route } from "../lib/router";
import { isPersonalTodosAddress, probeTodosTarget, readPersonalItem, todosLinkFailure, todosSplitTarget, usePersonalTodosReady, type TodosRoute } from "../lib/todos-split";
import { PageLoading } from "../ui/atoms";

const PersonalTodosStarting = lazyPage(() => import("./PersonalTodosStarting").then((m) => m.PersonalTodosStarting), { listed: false });
const LegacyTodosPage = lazyPage(() => import("./TodosLinkPages").then((m) => m.LegacyTodosPage), { listed: false });
const TodosLinkNotice = lazyPage(() => import("./TodosLinkPages").then((m) => m.TodosLinkNotice), { listed: false });

export function TodosSplitGate({ route, onToggleSidebar }: { route: TodosRoute; onToggleSidebar?: () => void }) {
  const roster = useRoster();
  const selectedManager = useChosenManager();
  const { manager, status } = resolveTargetTasksCapability({ roster, linkManager: route.manager, selectedManager });
  const ready = usePersonalTodosReady(manager);

  const probeTarget = useMemo(() => status === "unknown" && manager
    ? (signal: AbortSignal) => probeTodosTarget(manager, signal)
    : null, [status, manager]);
  const probe = useExternalRead(probeTarget);
  const target = resolveTargetTasksCapability({ roster, linkManager: manager, selectedManager, readError: probe.data });

  const planned = todosSplitTarget(route, target, ready);
  const itemId = planned.kind === "read-item" ? planned.id : undefined;
  const readItem = useMemo(() => itemId && manager
    ? (signal: AbortSignal) => readPersonalItem(itemId, manager, signal)
    : null, [itemId, manager]);
  const item = useExternalRead(readItem);
  const destination = item.data === undefined ? planned : todosSplitTarget(route, target, ready, item.data);
  const url = destination.kind === "replace" ? routePath(destination.route) : undefined;
  useEffect(() => {
    if (url) navigate(url, true);
  }, [url]);

  if (destination.kind === "legacy") {
    return <LegacyTodosPage route={route} target={destination.target} onToggleSidebar={onToggleSidebar} />;
  }
  if (destination.kind === "unavailable" && !probe.loading) {
    const retry = () => {
      void loadRoster();
      probe.retry();
    };
    return <TodosLinkNotice status={destination.status} retry={retry} onToggleSidebar={onToggleSidebar} />;
  }
  if (item.error) {
    const { status: failure } = resolveTargetTasksCapability({ roster, linkManager: manager, readError: item.error });
    return <TodosLinkNotice status={todosLinkFailure(failure)} retry={item.retry} onToggleSidebar={onToggleSidebar} />;
  }
  return <PageLoading />;
}

/** Keep calendar setup and its requests scoped to the manager in the address. */
export function PersonalTodosGate({ route, onToggleSidebar, children }: { route: Route; onToggleSidebar?: () => void; children: ReactNode }) {
  const roster = useRoster();
  const selectedManager = useChosenManager();
  const linkManager = route.name === "module" ? route.manager
    : route.name === "not-found" ? new URLSearchParams(route.path.split("?", 2)[1]).get("manager") ?? undefined : undefined;
  const target = resolveTargetTasksCapability({ roster, linkManager, selectedManager });
  const ready = usePersonalTodosReady(target.manager);
  if (target.status === "supported" && !ready && isPersonalTodosAddress(route)) {
    return <PersonalTodosStarting key={target.manager} targetManager={target.manager} onToggleSidebar={onToggleSidebar} />;
  }
  return children;
}
