// Panel-tier React context bridging Core TaskDetailView's sticky top bar breadcrumb and
// Tier-2 external sources with optional `tasks.detail` slot contributors (zero module imports,
// keeps Core unaware of modules, #19908 P4-14b / P4-19c).
import { createContext, useContext } from "react";

import type { MenuItem } from "../../ui/menu-model";
import { RELEASED_TASK_DETAIL_TOOL_IDS, type TasksDetailHeaderActionID } from "./tasks-detail-toolbar-placements";

export type TaskDetailTool = Pick<MenuItem, "label" | "onSelect"> & {
  placementId: (typeof RELEASED_TASK_DETAIL_TOOL_IDS)[number];
  icon: NonNullable<MenuItem["icon"]>;
};

// Core owns the keys and only accepts single actions from the contributor slot.
export function taskDetailHeaderTools(tools: readonly TaskDetailTool[]) {
  const items = new Map<TasksDetailHeaderActionID, MenuItem>();
  for (const { placementId, label, icon, onSelect } of tools) {
    if (!RELEASED_TASK_DETAIL_TOOL_IDS.includes(placementId)) continue;
    items.set(placementId, { key: placementId.slice("core/tasks.".length), label, icon, onSelect });
  }
  return items;
}

export interface TaskDetailBoundRepository {
  id: string;
  label: string;
  providerName?: string;
  url?: string;
}

export interface TaskDetailBreadcrumbData {
  direction?: {
    id: string;
    label: string;
    onOpen?: () => void;
  };
  parent?: {
    id: string;
    title: string;
    onOpen: () => void;
  };
  childProgress?: {
    done: number;
    total: number;
    needsYou?: number;
  };
}

export interface TaskDetailHeaderBridge {
  setTools?: (items: readonly TaskDetailTool[]) => void;
  setBreadcrumb: (data: TaskDetailBreadcrumbData | null) => void;
  setRepositories?: (repositories: readonly TaskDetailBoundRepository[]) => void;
}

export const TaskDetailHeaderContext = createContext<TaskDetailHeaderBridge | null>(null);

export function useTaskDetailHeaderBridge(): TaskDetailHeaderBridge | null {
  return useContext(TaskDetailHeaderContext);
}
