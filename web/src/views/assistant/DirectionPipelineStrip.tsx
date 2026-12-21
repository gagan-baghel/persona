// A Direction Leader conversation's concurrent pipelines, right under its header: the outer command plane for the
// direction's parallel tasks. Borderless compact cards keep each task to two lines, with a strict single-line stage
// trail. It reads the to-dos' projected summaries (no per-card request) and loads the dynamic role catalog only when a
// Swap menu is opened. Mounted only while collaboration_roles is on and this direction has work.
import { useCallback, useState } from "react";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import { openTask } from "../../lib/handoff";
import { hotSwapRole, readCollaborationRoles, type CollaborationRole } from "../../lib/role-pipeline";
import { refreshTodos, useStore } from "../../lib/store";
import { cx, Menu, toast, useMenu } from "../../ui/atoms";
import { DisclosureButton } from "../../ui/Disclosure";
import { Icon } from "../../ui/icons";
import { useStoppedStages } from "./role-pipeline-status";
import { VerifySeatPills } from "./role-pipeline-seats";

const ACTIVE: readonly string[] = ["running", "rework", "pending_review"];

const dot = (state: string) => state === "rework" || state === "needs_user"
  ? "bg-orange"
  : state === "pending_review" ? "bg-green"
    : "bg-accent-ink";

export default function DirectionPipelineStrip({ sid, name, manager }: { sid: string; name: string; manager?: string }) {
  const on = useStore((s) => s.assistant?.collaboration_roles === true);
  const todos = useStore((s) => s.todos);
  const [collapsed, setCollapsed] = useState(false);
  const [roles, setRoles] = useState<CollaborationRole[] | null>(null);
  const [busy, setBusy] = useState(false);
  const menu = useMenu();
  const [swapTodo, setSwapTodo] = useState<string | null>(null);

  const pipelines = on ? todos.filter((todo) => !todo.done_at && todo.role_pipeline && ACTIVE.includes(todo.role_pipeline.state) &&
    (todo.effective_direction_id === sid || todo.direction_id === sid)) : [];
  const reworks = pipelines.filter((todo) => todo.role_pipeline?.state === "rework").length;
  // A card whose stage Agent stopped without a receipt says the task's own status, as its row does (#33033).
  const stops = useStoppedStages(pipelines);

  const openSwap = useCallback((e: React.MouseEvent<HTMLButtonElement>, todoId: string) => {
    if (menu.anchor) { menu.close(); return; }
    const anchor = e.currentTarget;
    setSwapTodo(todoId);
    if (roles) { menu.openAt(anchor); return; }
    setBusy(true);
    void readCollaborationRoles(manager).then((list) => { setRoles(list); menu.openAt(anchor); })
      .catch((err) => toast(errorText(err), "error")).finally(() => setBusy(false));
  }, [menu, roles, manager]);

  const swapTo = useCallback((role: string) => {
    const todoId = swapTodo;
    menu.close();
    if (!todoId) return;
    setBusy(true);
    void hotSwapRole(todoId, manager, role, t("role-pipeline.hot_swap_reason")).then(async () => {
      await refreshTodos();
      toast(t("role-pipeline.hot_swapped", { role }), "ok");
    }).catch((err) => toast(errorText(err), "error")).finally(() => setBusy(false));
  }, [menu, manager, swapTodo]);

  if (!on || pipelines.length === 0) return null;
  return (
    <section data-direction-pipeline-strip data-direction-pipeline-count={pipelines.length} aria-label={t("role-pipeline.direction_title", { name })}
      className="shrink-0 border-b border-line bg-surface">
      <div className="flex min-w-0 items-center gap-2 px-4 py-1.5">
        <Icon name="workflow" size={13} className="shrink-0 text-ink-3" />
        <span className="min-w-0 flex-1 truncate text-meta font-medium text-ink">{t("role-pipeline.direction_summary", { count: pipelines.length, reworks })}</span>
        <DisclosureButton kind="details" open={!collapsed} onToggle={() => setCollapsed((c) => !c)}
          data-direction-pipeline-collapse className="shrink-0" />
      </div>
      {!collapsed && (
        <div data-direction-pipeline-cards className="flex snap-x gap-2 overflow-x-auto px-4 pb-2">
          {pipelines.map((todo, at) => {
            const rp = todo.role_pipeline!;
            const stopped = stops[at];
            const rework = rp.state === "rework" || rp.state === "needs_user";
            const active = rp.state === "running" || rp.state === "rework";
            const parallelCurrent = (rp.stages[rp.current]?.verify_seats?.length ?? 0) > 1;
            const shown = rp.stages.slice(0, 3);
            const more = rp.stages.length - shown.length;
            return (
              <div key={todo.id} data-direction-pipeline-card={todo.id} data-direction-pipeline-state={rp.state}
                data-direction-pipeline-stopped={stopped?.stop}
                className={cx("flex w-64 shrink-0 snap-start flex-col gap-1 rounded-card border-l-2 p-2.5",
                  stopped ? (stopped.red ? "border-red bg-red-tint/50" : "border-orange bg-orange-tint/60")
                    : rework ? "border-orange bg-orange-tint/60" : "border-transparent bg-inset")}>
                <div className="flex min-w-0 items-center gap-1.5">
                  <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", stopped ? (stopped.red ? "bg-red" : "bg-orange") : dot(rp.state))} />
                  <button type="button" onClick={() => openTask(todo.id)} className="min-w-0 flex-1 truncate text-left text-meta font-medium text-ink hover:underline" title={todo.title}>
                    {todo.title}
                  </button>
                  {stopped ? (
                    <span data-direction-pipeline-stopped-label className={cx("shrink-0 whitespace-nowrap text-xs font-medium", stopped.red ? "text-red" : "text-orange")}>
                      {stopped.label}
                    </span>
                  ) : rework ? (
                    <span data-direction-pipeline-rework className="shrink-0 whitespace-nowrap rounded-full bg-orange-tint px-1.5 py-px text-xs font-medium text-orange">
                      {rp.max_rework_rounds > 0 ? t("role-pipeline.rework_count", { count: rp.rework_rounds, max: rp.max_rework_rounds }) : t("role-pipeline.state_rework")}
                    </span>
                  ) : (
                    <span className="shrink-0 whitespace-nowrap text-xs text-ink-3">{t(`role-pipeline.state_${rp.state}`)}</span>
                  )}
                  {active && (
                    <button type="button" data-direction-pipeline-swap disabled={busy || parallelCurrent} onClick={(e) => openSwap(e, todo.id)}
                      aria-label={t("role-pipeline.hot_swap")}
                      className="touch-hit shrink-0 rounded-full p-0.5 text-ink-3 hover:bg-hover hover:text-ink disabled:opacity-50">
                      <Icon name="arrowLeftRight" size={11} />
                    </button>
                  )}
                </div>
                <div className="flex min-w-0 items-center gap-1 overflow-hidden whitespace-nowrap text-xs">
                  {shown.map((stage, i) => {
                    const sentBack = rework && stage.sent_back;
                    const halted = stage.current && stopped !== undefined;
                    const glyph = sentBack || halted ? "!" : stage.done ? "✓" : stage.current ? "●" : "○";
                    const tone = halted ? (stopped.red ? "text-red" : "text-orange") : sentBack ? "text-orange" : stage.done ? "text-green"
                      : stage.current ? (rework ? "text-orange" : "text-accent-ink") : "text-ink-3";
                    return (
                      <span key={`${stage.id}-${i}`} className="flex shrink-0 items-center gap-1">
                        <span className={`text-xs ${tone}`} aria-hidden>{glyph}</span>
                        <span className={stage.current ? "font-medium text-ink-2" : "text-ink-3"}>{stage.role}</span>
                        {i < shown.length - 1 && <span className="text-ink-3" aria-hidden>›</span>}
                      </span>
                    );
                  })}
                  {more > 0 && <span className="shrink-0 text-ink-3">· +{more}</span>}
                </div>
                {rp.stages.map((stage, i) => (stage.verify_seats?.length ?? 0) > 1 ? (
                  <div key={`seats-${stage.id}-${i}`} data-direction-pipeline-seats={i} className="flex min-w-0 flex-wrap items-center gap-1 text-xs">
                    <span className="shrink-0 text-ink-3">{t("role-pipeline.parallel_label")}</span>
                    <VerifySeatPills seats={stage.verify_seats!} />
                  </div>
                ) : null)}
              </div>
            );
          })}
        </div>
      )}
      {menu.anchor && (
        <Menu anchor={menu.anchor} onClose={menu.close} width={250} items={(roles ?? []).map((role) => ({
          key: role.role,
          label: `${role.role} · ${role.name}`,
          detail: [role.capability, role.readonly ? t("role-pipeline.readonly") : role.worktree ? t("role-pipeline.worktree") : ""].filter(Boolean).join(" · "),
          onSelect: () => swapTo(role.role),
        }))} />
      )}
    </section>
  );
}
