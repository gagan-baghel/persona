// Fixed-slot SegmentedTrack view switcher shared by Core `/tasks` and the Task Workspace header
// (#19908 P4-16b). Keeping identical labels, sizing, and padding guarantees the switcher, Refresh,
// and "+ New task" stay at pixel-identical coordinates when toggling between Workspace and List.
import { useEffect } from "react";
import { t } from "../../i18n";
import { onSegmentKey, SegmentedTrack } from "../../ui/Segmented";
import "./tasks-core.css";

export type TasksViewMode = "workspace" | "basic";

export interface TasksViewSwitcherProps {
  mode: TasksViewMode;
  onChange: (next: TasksViewMode) => void;
}

const MODES: readonly TasksViewMode[] = ["workspace", "basic"];
// A choice made with the keyboard swaps the page, and this switcher with it: the new page's switcher takes the focus.
let keyboardChoice = false;

/** Which view of the tasks the page shows: a value picked in a radio group (Segmented), not a tab bar (#24539). */
export function TasksViewSwitcher({ mode, onChange }: TasksViewSwitcherProps) {
  useEffect(() => {
    if (!keyboardChoice) return;
    keyboardChoice = false;
    document.querySelector<HTMLElement>('[data-testid="tasks-view-switcher"] [aria-checked="true"]')?.focus();
  }, []);
  const choose = (next: TasksViewMode) => {
    if (next !== mode) onChange(next);
  };
  const key = (e: React.KeyboardEvent<HTMLElement>, i: number) =>
    onSegmentKey(e, i, MODES.length, (j) => {
      keyboardChoice = MODES[j] !== mode;
      choose(MODES[j]!);
    });
  return (
    <SegmentedTrack
      role="radiogroup"
      label={t("tasks-core.view_mode_label")}
      data-testid="tasks-view-switcher"
      className="tasks-view-switcher"
      thumbClassName="tasks-view-switcher-thumb"
    >
      {/* module-owned Task Workspace view mode toggle (pending in task-workspace module) */}
      <button
        type="button"
        role="radio"
        aria-checked={mode === "workspace"}
        tabIndex={mode === "workspace" ? 0 : -1}
        data-selected={mode === "workspace" ? "true" : "false"}
        data-testid="tasks-switch-workspace"
        onClick={() => choose("workspace")}
        onKeyDown={(e) => key(e, 0)}
        className="tasks-view-switcher-btn"
      >
        {t("tasks-core.view_workspace")}
      </button>
      {/* switches back to the Core flat task list */}
      <button
        type="button"
        role="radio"
        aria-checked={mode === "basic"}
        tabIndex={mode === "basic" ? 0 : -1}
        data-selected={mode === "basic" ? "true" : "false"}
        data-testid="tw-switch-basic"
        onClick={() => choose("basic")}
        onKeyDown={(e) => key(e, 1)}
        className="tasks-view-switcher-btn"
      >
        {t("tasks-core.view_list")}
      </button>
    </SegmentedTrack>
  );
}
