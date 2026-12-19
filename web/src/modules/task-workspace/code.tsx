// Lazy module code entry for `task-workspace` (#19908 P4-6/P4-8).
import type { ModuleCode } from "../../core/module-host";
import { TaskWorkspaceBoard } from "./TaskWorkspaceBoard";
import { TaskWorkspaceDetailContext } from "./TaskWorkspaceDetailContext";
import { TaskWorkspaceSettings } from "./TaskWorkspaceSettings";
import "./task-workspace.css";

export const code: ModuleCode = {
  tasks: {
    "tasks.page": TaskWorkspaceBoard,
    "tasks.detail": TaskWorkspaceDetailContext,
  },
  settings: {
    "task-workspace": TaskWorkspaceSettings,
  },
};
