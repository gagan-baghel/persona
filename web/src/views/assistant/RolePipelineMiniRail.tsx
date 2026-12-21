// The compact concurrent-pipeline rail for trays, boards and lists. It reads the to-do's already-projected
// role_pipeline summary (no request per row) and only loads the role catalog when its quick-swap menu is opened.
import { useCallback, useState } from "react";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import { hotSwapRole, readCollaborationRoles, shortHead, type CollaborationRole } from "../../lib/role-pipeline";
import { refreshTodos, useStore } from "../../lib/store";
import type { RolePipelineSummary } from "../../lib/task-core-wire";
import { cx, Menu, toast, useMenu } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { useStoppedStage, type StoppedStage } from "./role-pipeline-status";
import { VerifySeatPills } from "./role-pipeline-seats";

const stageTone = (done: boolean, current: boolean, sentBack: boolean, rework: boolean, stopped?: StoppedStage) =>
  stopped ? (stopped.red ? "border-red/30 bg-red-tint text-red" : "border-orange/40 bg-orange-tint text-orange")
    : sentBack ? "border-orange/40 bg-orange-tint text-orange"
    : current ? (rework ? "border-orange/50 bg-orange-tint text-orange" : "border-accent/30 bg-accent-tint/40 text-ink")
      : done ? "border-green/30 bg-green-tint text-ink-2"
        : "border-line bg-inset text-ink-3";

/** The compact fields a to-do projection and a Core Task summary share; the rail reads nothing else. */
export interface RolePipelineMiniSource {
  id: string;
  manager?: string;
  role_pipeline?: RolePipelineSummary;
}

/** A one- or two-line rail of the to-do's stages, state, last receipt and swap tag. */
export default function RolePipelineMiniRail({ todo, className }: { todo: RolePipelineMiniSource; className?: string }) {
  const on = useStore((s) => s.assistant?.collaboration_roles === true);
  const summary = todo.role_pipeline;
  const [roles, setRoles] = useState<CollaborationRole[] | null>(null);
  const [busy, setBusy] = useState(false);
  const menu = useMenu();

  const openSwap = useCallback((e: React.MouseEvent<HTMLButtonElement>) => {
    if (menu.anchor) { menu.close(); return; }
    const anchor = e.currentTarget;
    if (roles) { menu.openAt(anchor); return; }
    setBusy(true);
    void readCollaborationRoles(todo.manager).then((list) => {
      setRoles(list);
      menu.openAt(anchor);
    }).catch((err) => toast(errorText(err), "error")).finally(() => setBusy(false));
  }, [menu, roles, todo.manager]);

  const swapTo = useCallback((role: string) => {
    menu.close();
    setBusy(true);
    void hotSwapRole(todo.id, todo.manager, role, t("role-pipeline.hot_swap_reason")).then(async () => {
      await refreshTodos();
      toast(t("role-pipeline.hot_swapped", { role }), "ok");
    }).catch((err) => toast(errorText(err), "error")).finally(() => setBusy(false));
  }, [menu, todo.id, todo.manager]);

  // A stage whose Agent stopped without a receipt shows the task's own status, as the stage line does (#33033).
  const stopped = useStoppedStage(todo.id, todo.manager, summary?.state);
  if (!on || !summary) return null;
  const rework = summary.state === "rework" || summary.state === "needs_user";
  const active = summary.state === "running" || summary.state === "rework";
  const parallelCurrent = (summary.stages[summary.current]?.verify_seats?.length ?? 0) > 1;
  // A review that already passed must not keep painting the old sent-back state orange. The projection clears these
  // while it is not actively reworking, and this guard keeps an older manager's summary from doing it too.
  const finding = rework
    ? summary.last_finding || (summary.last_swap ? `${summary.last_swap.from_role} → ${summary.last_swap.to_role}` : "")
    : "";
  const swapTag = !rework && summary.last_swap ? `${summary.last_swap.from_role} → ${summary.last_swap.to_role}` : "";
  return (
    <section data-role-pipeline-mini={summary.state} aria-label={t("role-pipeline.mini_title")} className={cx("mt-1 flex min-w-0 flex-col gap-1", className)}>
      <div className="flex min-w-0 flex-wrap items-center gap-1 text-xs">
        <Icon name="workflow" size={12} className="shrink-0 text-ink-3" />
        {summary.stages.map((stage, i) => {
          const halted = stage.current ? stopped : undefined;
          return (
            <span key={`${stage.id}-${i}`} className="flex items-center gap-1">
              <span data-mini-stage={i} data-mini-stage-stopped={halted?.stop}
                className={cx("whitespace-nowrap rounded-full border px-1.5 py-px", stageTone(!!stage.done, !!stage.current, rework && !!stage.sent_back, rework, halted))}>
                {(rework && stage.sent_back) || halted ? "!" : stage.done ? "✓" : stage.current ? "●" : "○"} {stage.role}
              </span>
              {i < summary.stages.length - 1 && <span className="text-ink-3" aria-hidden>→</span>}
            </span>
          );
        })}
        {stopped && (
          <span data-role-pipeline-mini-stopped={stopped.stop}
            className={cx("whitespace-nowrap rounded-full border px-1.5 py-px font-medium", stopped.red ? "border-red/30 bg-red-tint text-red" : "border-orange/40 bg-orange-tint text-orange")}>
            {stopped.label}
          </span>
        )}
        {summary.state === "rework" && summary.max_rework_rounds > 0 && (
          <span data-role-pipeline-mini-rework className="whitespace-nowrap rounded-full border border-orange/50 bg-orange-tint px-1.5 py-px font-medium text-orange">
            {t("role-pipeline.rework_count", { count: summary.rework_rounds, max: summary.max_rework_rounds })}
          </span>
        )}
        {active && (
          <button type="button" data-role-pipeline-mini-swap disabled={busy || parallelCurrent} onClick={openSwap}
            className="touch-hit flex shrink-0 items-center gap-0.5 rounded-full border border-line bg-surface px-1.5 py-px text-ink-2 hover:bg-hover disabled:opacity-50">
            <Icon name="arrowLeftRight" size={10} /> {t("role-pipeline.swap_short")}
          </button>
        )}
      </div>
      {summary.stages.map((stage, i) => (stage.verify_seats?.length ?? 0) > 1 ? (
        <div key={`seats-${stage.id}-${i}`} data-role-pipeline-mini-seats={i} className="flex min-w-0 flex-wrap items-center gap-1 text-xs">
          <span className="shrink-0 text-ink-3">{t("role-pipeline.parallel_label")}</span>
          <VerifySeatPills seats={stage.verify_seats!} />
        </div>
      ) : null)}
      {(summary.last_head || summary.last_artifact || finding || swapTag) && (
        <div className="flex min-w-0 items-center gap-1.5 text-xs text-ink-3">
          {summary.last_head && <span className="shrink-0 font-mono">{shortHead(summary.last_head)}</span>}
          {summary.last_artifact && <span className="max-w-[45%] shrink-0 truncate">{summary.last_artifact}</span>}
          {finding && <span data-role-pipeline-mini-finding className={cx("min-w-0 truncate", rework && "text-orange")}>{finding}</span>}
          {swapTag && <span data-role-pipeline-mini-swap-tag className="min-w-0 truncate">{swapTag}</span>}
        </div>
      )}
      {menu.anchor && (
        <Menu anchor={menu.anchor} onClose={menu.close} width={250} items={(roles ?? []).map((role) => ({
          key: role.role,
          label: `${role.role} · ${role.name}`,
          detail: [role.capability, role.readonly ? t("role-pipeline.readonly") : role.worktree ? t("role-pipeline.worktree") : ""].filter(Boolean).join(" · "),
          checked: summary.stages[summary.current]?.role === role.role,
          onSelect: () => swapTo(role.role),
        }))} />
      )}
    </section>
  );
}
