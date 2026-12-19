/**
 * Pure TypeScript workspace sync & hidden terminal render pause helpers (#34416, #34366, #34317).
 * Zero ArkUI dependencies so Node test suites can import directly.
 */

export type PersonaWorkspaceTab = 'tasks' | 'chat' | 'files' | 'terminal' | 'screen';

export const SUBJECT_SCOPED_TABS: readonly PersonaWorkspaceTab[] = ['chat', 'files', 'terminal', 'screen'];

export interface PersonaWorkspaceTabInput {
  readonly isPersonaChat: boolean;
  readonly sidebarShowsTasks: boolean;
  readonly hasActiveWorker: boolean;
  readonly explicitTab?: PersonaWorkspaceTab;
  readonly rememberedTab?: PersonaWorkspaceTab;
}

/**
 * Picks the workspace tab for a Persona chat (#34416):
 * - An explicit tab choice (including Tasks) always survives expanding the sidebar.
 * - When the expanded sidebar already shows tasks and an active worker exists, open the worker's
 *   Chat (or resume its Files stack) instead of repeating Tasks.
 * - Collapsed rails / narrow screens / chats with no worker keep Tasks as the fallback.
 */
export function resolvePersonaWorkspaceTab(input: PersonaWorkspaceTabInput): PersonaWorkspaceTab {
  if (input.explicitTab) return input.explicitTab;
  if (input.isPersonaChat && input.sidebarShowsTasks && input.hasActiveWorker) {
    return input.rememberedTab === 'files' ? 'files' : 'chat';
  }
  if (input.rememberedTab) return input.rememberedTab;
  return 'tasks';
}

export interface WorkerSubjectReconcileResult {
  readonly changed: boolean;
  readonly clearedTabs: PersonaWorkspaceTab[];
  readonly nextStacks: Record<string, string[]>;
}

export interface FoldWorkspaceTarget {
  readonly workbenchTab: 0 | 1;
  readonly toolsTab?: 0 | 1 | 2;
}

/** Maps Persona workspace policy to FoldInspectorPanel's real workbench & tools tab indices (#34416). */
export function resolveFoldWorkspaceTarget(input: PersonaWorkspaceTabInput): FoldWorkspaceTarget {
  const chosen = resolvePersonaWorkspaceTab(input);
  if (chosen === 'files') return { workbenchTab: 1, toolsTab: 0 };
  if (chosen === 'terminal') return { workbenchTab: 1, toolsTab: 2 };
  return { workbenchTab: 0 };
}

/**
 * Clears all subject-scoped stacks (Chat, Files, Terminal, Screen) whenever the followed worker changes
 * after an initial worker is already active, so Files/Git never stay pinned to the previous worker (#34366).
 */
export function reconcileWorkerSubjectChange(
  prevWorkerKey: string,
  nextWorkerKey: string,
  stacks: Record<string, string[]>
): WorkerSubjectReconcileResult {
  const prev = (prevWorkerKey || '').trim();
  const next = (nextWorkerKey || '').trim();
  const copied: Record<string, string[]> = {};
  const keys = Object.keys(stacks);
  for (let i = 0; i < keys.length; i++) {
    const key = keys[i];
    const value = stacks[key];
    if (Array.isArray(value)) copied[key] = value.slice();
  }
  if (prev === next) {
    return { changed: false, clearedTabs: [], nextStacks: copied };
  }
  if (!prev) {
    return { changed: true, clearedTabs: [], nextStacks: copied };
  }
  const cleared: PersonaWorkspaceTab[] = [];
  for (let i = 0; i < SUBJECT_SCOPED_TABS.length; i++) {
    const tab = SUBJECT_SCOPED_TABS[i];
    if (copied[tab] !== undefined) {
      delete copied[tab];
      cleared.push(tab);
    }
  }
  return { changed: true, clearedTabs: cleared, nextStacks: copied };
}

/**
 * Pauses UI publication AND full grid-to-string rendering while the terminal surface is hidden (#34317).
 * Callers can either call `markDirty()` to defer `renderTerminal()` until resume, or `pushFrame(frame)`
 * for already-rendered text snapshots.
 */
export class TerminalRenderPauseController<T> {
  private visible: boolean = true;
  private pinnedFrame: T | undefined = undefined;
  private bufferedFrame: T | undefined = undefined;
  private buffered: boolean = false;
  private dirty: boolean = false;

  constructor(initialVisible: boolean = true) {
    this.visible = initialVisible;
  }

  isVisible(): boolean {
    return this.visible;
  }

  hasBufferedUpdate(): boolean {
    return this.buffered;
  }

  isDirty(): boolean {
    return this.dirty;
  }

  visibleFrame(): T | undefined {
    return this.pinnedFrame;
  }

  /** Marks underlying grid state updated; returns true if visible so caller renders immediately. */
  markDirty(): boolean {
    if (!this.visible) {
      this.dirty = true;
      this.buffered = false;
      this.bufferedFrame = undefined;
      return false;
    }
    this.dirty = false;
    return true;
  }

  /** Returns true when caller should publish `frame` to UI state immediately. */
  pushFrame(frame: T): boolean {
    if (!this.visible) {
      this.bufferedFrame = frame;
      this.buffered = true;
      this.dirty = false;
      return false;
    }
    this.pinnedFrame = frame;
    this.bufferedFrame = undefined;
    this.buffered = false;
    this.dirty = false;
    return true;
  }

  /**
   * Updates visibility. When transitioning from hidden to visible:
   * - If `dirty` is true, returns `{ flushed: false, dirty: true }` so the caller renders once from live state.
   * - Else if a snapshot was buffered, returns `{ flushed: true, dirty: false, frame }`.
   */
  setVisible(shown: boolean): { flushed: boolean; dirty: boolean; frame?: T } {
    if (this.visible === shown) {
      return { flushed: false, dirty: false };
    }
    this.visible = shown;
    if (shown) {
      if (this.dirty) {
        this.dirty = false;
        this.buffered = false;
        this.bufferedFrame = undefined;
        return { flushed: false, dirty: true };
      }
      if (this.buffered) {
        const latest = this.bufferedFrame;
        this.pinnedFrame = latest;
        this.bufferedFrame = undefined;
        this.buffered = false;
        return { flushed: true, dirty: false, frame: latest };
      }
    }
    return { flushed: false, dirty: false };
  }

  reset(): void {
    this.pinnedFrame = undefined;
    this.bufferedFrame = undefined;
    this.buffered = false;
    this.dirty = false;
  }
}
