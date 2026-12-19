// Context and lightweight module-scoped bridge linking TaskWorkspaceBoard's right-pane dual-mode
// canvas with TaskWorkspaceDetailContext rendered inside Core TaskDetailView (#19908 P4-14b / P4-16b).
// Supporting both React context (for nested/standalone mounts) and a module store bridge lets Core
// keep TaskDetailView mounted as a sibling across Workspace <-> List view switches without losing
// scroll position or re-fetching, while still keeping direction breadcrumbs clickable.
import { createContext, useContext, useEffect, useSyncExternalStore } from "react";

export interface WorkspaceScopeContextValue {
  activeDirectionId: string;
  openWorkspaceScope: (directionId: string) => void;
}

export const WorkspaceScopeContext = createContext<WorkspaceScopeContextValue | null>(null);

let activeBridge: WorkspaceScopeContextValue | null = null;
const listeners = new Set<() => void>();

function notifyBridge(): void {
  for (const listener of listeners) listener();
}

function subscribeBridge(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function readBridge(): WorkspaceScopeContextValue | null {
  return activeBridge;
}

/** Registers the mounted TaskWorkspaceBoard's scope handlers for sibling TaskDetailView slots. */
export function usePublishWorkspaceScope(value: WorkspaceScopeContextValue | null): void {
  useEffect(() => {
    activeBridge = value;
    notifyBridge();
    return () => {
      if (activeBridge === value) {
        activeBridge = null;
        notifyBridge();
      }
    };
  }, [value]);
}

export function useWorkspaceScope(): WorkspaceScopeContextValue | null {
  const fromContext = useContext(WorkspaceScopeContext);
  const fromBridge = useSyncExternalStore(subscribeBridge, readBridge, () => null);
  return fromContext ?? fromBridge;
}
