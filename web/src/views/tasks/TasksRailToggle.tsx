// Unified desktop left-rail collapse/expand icon button shared across Core Tasks (List & Detail)
// and Task Workspace canvas headers (#24130, Refs #19908), and the same button for the detail and session panes
// (#30043): each sits beside the pane it folds.
import { t } from "../../i18n";
import { stateName } from "../../lib/state-labels";
import { cx } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import type { PaneDotState } from "./task-linked-agents";
import "./tasks-core.css";

export interface TasksRailToggleProps {
  collapsed: boolean;
  onToggle: () => void;
  testId?: string;
  className?: string;
}

export function TasksRailToggle({
  collapsed,
  onToggle,
  testId = "tasks-toggle-rail",
  className,
}: TasksRailToggleProps) {
  const label = t(collapsed ? "tasks-core.expand_sidebar" : "tasks-core.collapse_sidebar");
  return (
    <button
      type="button"
      data-testid={testId}
      aria-label={label}
      title={label}
      aria-pressed={collapsed}
      onClick={onToggle}
      className={cx("tasks-rail-toggle-btn touch-hit", className)}
    >
      <Icon name="sidebar" size={15} />
    </button>
  );
}

function PaneToggle({ icon, label, folded, onToggle, testId, dot, controls }: {
  icon: IconName;
  label: string;
  folded: boolean;
  onToggle: () => void;
  testId: string;
  dot?: PaneDotState;
  controls?: string;
}) {
  // the dot's state is said with the label, so a screen reader hears what the dot shows
  const spoken = dot ? `${label} · ${stateName(dot)}` : label;
  return (
    // folds or unfolds a Tasks page pane, beside the pane it folds (#30043)
    <button
      type="button"
      data-testid={testId}
      aria-label={spoken}
      title={spoken}
      aria-pressed={folded}
      aria-controls={controls}
      onClick={onToggle}
      className="tasks-rail-toggle-btn tasks-pane-toggle-btn touch-hit"
    >
      <Icon name={icon} size={15} />
      {dot && <span aria-hidden data-testid={`${testId}-dot`} data-state={dot} className="tasks-pane-toggle-dot" />}
    </button>
  );
}

/** At the right end of the detail's header: folds or unfolds the session pane; folded, it carries the Agent's state dot. */
export function TasksSessionToggle({ folded, onToggle, dot, controls }: { folded: boolean; onToggle: () => void; dot?: PaneDotState; controls?: string }) {
  return (
    <PaneToggle
      icon="chat"
      label={t(folded ? "tasks-core.session_pane_show" : "tasks-core.session_pane_hide")}
      folded={folded}
      onToggle={onToggle}
      testId="tasks-toggle-session"
      dot={folded ? dot : undefined}
      controls={controls}
    />
  );
}

/** At the left end of the session pane's header: folds or unfolds the task detail. */
export function TasksDetailToggle({ folded, onToggle, controls }: { folded: boolean; onToggle: () => void; controls?: string }) {
  return (
    <PaneToggle
      icon="file"
      label={t(folded ? "tasks-core.detail_pane_show" : "tasks-core.detail_pane_hide")}
      folded={folded}
      onToggle={onToggle}
      testId="tasks-toggle-detail"
      controls={controls}
    />
  );
}
