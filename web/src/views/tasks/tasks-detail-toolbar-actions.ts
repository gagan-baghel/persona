// Actions shared by the task panel's ⋯ menu and the task detail toolbar. Each key is the registered
// core/tasks.detail-toolbar placement, so a host only picks the action the layout projects.
import { t } from "../../i18n";
import type { MenuItem } from "../../ui/atoms";
import { TASKS_ROLE_PIPELINE } from "./tasks-detail-toolbar-placements";

/** Labs: upgrade an open single-Agent task to a collaboration-role pipeline. Hidden until chosen. */
export class TaskPipelineUpgradeItem implements MenuItem {
  readonly key = TASKS_ROLE_PIPELINE;
  readonly label = t("assistant-taskpanel.start_role_pipeline");
  readonly icon = "workflow";
  readonly onSelect: () => void;

  constructor(onSelect: () => void) {
    this.onSelect = onSelect;
  }
}
