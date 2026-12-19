import { lazy, Suspense, useCallback, useMemo, useState } from "react";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import type { DirectionDetailRead } from "../../lib/direction-sessions";
import { useDirectionSessionsOn } from "../../lib/direction-sessions-gate";
import { directionTitle, useDirectionTree } from "../../lib/direction-tree";
import { sameManager, useShownManager } from "../../lib/manager-choice";
import { navigate, type Route } from "../../lib/router";
import { useStore } from "../../lib/store";
import { isCancelled, openAsk } from "../../lib/todos";
import { Button, IconButton, Loading } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { DirectionStateText } from "../../views/DirectionMarks";
import { RowFailed } from "../../views/settings/SettingsParts";
import { readExternalDirections } from "./api";
import { ExternalSourcesEntry } from "./ExternalSourcesEntry";
import { useExternalRead } from "./useExternalRead";

const DirectionFiledSessionsCard = lazy(() =>
  import("./DirectionFiledSessionsCard").then((m) => ({ default: m.DirectionFiledSessionsCard })),
);

export function DirectionDetail({ id, manager: named, onToggleSidebar, backRoute = { name: "todos" } }: {
  id: string;
  manager?: string;
  onToggleSidebar?: () => void;
  backRoute?: Route;
}) {
  const current = useShownManager();
  const manager = named ?? current;
  const allTodos = useStore((s) => s.todos);
  const directionTree = useDirectionTree();
  const showFiledSessions = useDirectionSessionsOn();
  const [filedDetail, setFiledDetail] = useState<DirectionDetailRead | null>(null);
  const directions = useExternalRead(useCallback((signal: AbortSignal) => readExternalDirections(manager, signal), [manager]));
  const direction = directions.data?.find((entry) => entry.id === id);
  const treeNode = useMemo(() => directionTree?.directions.find((d) => d.id === id && !d.secretary), [directionTree, id]);
  const title = direction?.name || direction?.title || (treeNode ? directionTitle(treeNode) : "") || filedDetail?.name || t("external-sources.untitled");
  const hasKnownTitle = Boolean(direction || treeNode || filedDetail?.name);

  const projectedTasks = sameManager(current, manager) ? treeNode?.tasks : undefined;
  const legacyTasks = useMemo(() => {
    if (projectedTasks) return [];
    const now = Date.now();
    return allTodos.filter((td) => {
      if (td.manager && !sameManager(td.manager, manager)) return false;
      const dirId = td.effective_direction_id?.trim() || td.direction_id?.trim();
      if (dirId !== id) return false;
      if (td.done_at || isCancelled(td)) return false;
      if (td.view?.section === "someday" || (td.someday_until && Date.parse(td.someday_until) > now)) return false;
      return true;
    });
  }, [projectedTasks, allTodos, id, manager]);

  const activeTasks = projectedTasks ?? legacyTasks;
  const visibleTasks = activeTasks;
  const needsYouCount = projectedTasks
    ? treeNode?.counts.needs_you ?? 0
    : legacyTasks.filter((td) => td.view?.section === "needs_you" || Boolean(openAsk(td))).length;

  const handleBack = () => {
    const state = history.state as { fromTodos?: boolean } | null;
    if (state?.fromTodos && history.length > 1) {
      history.back();
      return;
    }
    navigate(backRoute);
  };

  return (
    <div className="h-full min-w-0 overflow-y-auto">
      <div className="mx-auto max-w-3xl px-4 py-4 sm:px-6">
        <div className="flex flex-wrap items-center gap-2">
          <Button tone="quiet" className="-ml-4 min-h-11" icon="chevronLeft" onClick={handleBack}>{t("todos.back_to_list")}</Button>
          {onToggleSidebar && <IconButton icon="sidebar" label={t("agents-agentsview.sidebar")} onClick={onToggleSidebar} className="ml-auto lg:hidden" />}
        </div>
        <h1 className="mt-3 text-card-title font-semibold text-ink [overflow-wrap:anywhere]">{hasKnownTitle ? title : t("external-sources.direction_details")}</h1>
        {activeTasks.length > 0 && (
          <section
            data-testid="direction-detail-todos-summary"
            aria-label={t("todos.v2_direction_active_summary_label")}
            className="mt-3 rounded-card border border-line bg-inset px-3.5 py-2.5"
          >
            <div className="flex flex-wrap items-center justify-between gap-2 text-label text-ink-2">
              <span className="inline-flex items-center gap-1.5 font-medium text-ink">
                <Icon name="target" size={13} className="shrink-0 text-ink-3" />
                <span>{t("todos.v2_direction_active_count", { count: activeTasks.length })}</span>
              </span>
              {needsYouCount > 0 && (
                <span className="inline-flex items-center gap-1 rounded-full bg-field px-2 py-0.5 text-submeta font-medium text-status-needs-ink tabular-nums">
                  <span className="size-1.5 rounded-full bg-status-needs" aria-hidden />
                  {t("todos.v2_header_needs_you", { count: needsYouCount })}
                </span>
              )}
            </div>
            <ul className="mt-2 flex flex-col gap-1">
              {visibleTasks.map((td) => (
                <li key={td.id}>
                  <button
                    type="button"
                    onClick={() => navigate({ name: "todos", id: td.id, manager })}
                    className="flex w-full items-center justify-between gap-2 rounded-control px-2 py-1 text-left text-meta text-ink transition-colors hover:bg-hover focus-visible:outline-2 focus-visible:outline-accent"
                  >
                    <span className="min-w-0 flex-1 truncate">{td.title}</span>
                    {"state" in td && <DirectionStateText state={td.state} waitKind={td.wait_kind} />}
                    <Icon name="chevronRight" size={12} className="shrink-0 text-ink-3" />
                  </button>
                </li>
              ))}
            </ul>
          </section>
        )}
        {showFiledSessions && (
          <Suspense fallback={null}>
            <DirectionFiledSessionsCard id={id} manager={manager} onDetailLoaded={setFiledDetail} />
          </Suspense>
        )}
        {directions.loading && <Loading />}
        {directions.error !== undefined && <RowFailed text={errorText(directions.error)} retry={t("todos.retry")} onRetry={directions.retry} />}
        {directions.data && !direction && !showFiledSessions && <p className="mt-3 text-meta text-ink-3">{t("external-sources.direction_unavailable")}</p>}
        {direction && <ExternalSourcesEntry id={id} manager={manager} kind="direction" title={title} />}
      </div>
    </div>
  );
}
