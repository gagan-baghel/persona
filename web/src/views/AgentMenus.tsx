// The Agents list's menus (iOS AgentRowMenu / SpaceMenuItems): a row's ⋯ or right click, a space's ⋯ on its header,
// and the confirmation of "Mark all as seen". What they do is in lib/agent-actions.ts.
import type { Session } from "../lib/types";
import type { NodeActionDeps } from "../lib/node-actions";
import type { MenuItem } from "../ui/atoms";
import type { MenuAt } from "../ui/menu-model";
import type { NodeMenuProps } from "./NodeMenu";
import { preloadSessionDialogs } from "./chat/SessionDialogs";
import { lazy, Suspense, useEffect, type ComponentType } from "react";
import type { SpaceMenuProps } from "./SpaceMenu";
import { lazyDialog } from "./LazyOverlay";
import { lazyPage } from "../lib/lazy-page";
import { onDemand } from "../lib/on-demand";

/** Active WebSpatial session marker synced by SpatialBridge (or `?spatial=1` preview) with zero extra startup chunks. */
export function isSpatialUi(): boolean {
  return typeof document !== "undefined" && (
    document.documentElement.dataset.spatial === "true" ||
    document.documentElement.classList.contains("is-spatial")
  );
}

/** Opens an Agent session in a dedicated spatial window while keeping `lib/spatial` and the WebSpatial SDK lazy. */
export function openAgentSpatial(machineId: string, sessionId: string): Promise<Window | null> {
  return import("../lib/spatial").then((m) => m.openAgentSpatialWindow(machineId, sessionId));
}

export type NoticeTone = "ok" | "error" | "info";
export interface ArchiveCloseActions {
  onArchive?: (s: Session) => void | Promise<void>;
  onCloseAgent?: (s: Session) => void;
  onNotice?: (message: string, tone: NoticeTone) => void;
}
export interface AgentRowMenuActions extends ArchiveCloseActions {
  readSource?: () => Session | undefined;
  onInterrupt?: (s: Session) => void | Promise<void>;
  onMarkSeen?: (s: Session) => void | Promise<void>;
  onPromoteUnread?: (s: Session) => void | Promise<void>;
  onAttach?: (s: Session) => void | Promise<void>;
  onTogglePin?: (s: Session) => void | Promise<void>;
  onToggleMute?: (s: Session) => void | Promise<void>;
  onHandToPersona?: (s: Session, machineName?: string) => void | Promise<void>;
  onUnlinkTodo?: (s: Session, todoId: string) => void | Promise<void>;
  onCopy?: (text: string) => void | Promise<void>;
}
export interface AgentRowMenuItemsOptions extends AgentRowMenuActions {
  pinned: boolean; muted: boolean; onRename: (s: Session) => void; onDelete: (s: Session) => void;
  onLinkTodo?: (s: Session) => void; onMoveToDirection?: (s: Session) => void; canMoveToDirection?: boolean;
  features?: readonly string[]; machineName?: string;
}
export interface AgentRowMenuProps extends AgentRowMenuActions {
  s: Session; anchor: HTMLElement; at?: MenuAt; onClose: () => void; onRename: (s: Session) => void; onDelete: (s: Session) => void;
  onLinkTodo?: (s: Session) => void; onMoveToDirection?: (s: Session) => void; canMoveToDirection?: boolean;
  pinned?: boolean; muted?: boolean; features?: readonly string[]; online?: boolean;
  machineName?: string; nodeDeps?: NodeActionDeps; nodeItems?: MenuItem[]; preloadDialogs?: boolean;
}
export interface MarkSeenDialogProps {
  list: Session[] | null; release?: Session[]; onClose: () => void; onDone?: () => void;
  onMarkSeen?: (sessions: Session[]) => void | Promise<void>; onNotice?: (message: string, tone: NoticeTone) => void;
}

/** How a single Agent's menu is laid out (views/agent-menu-layout.ts): loaded when the chat's ⋯ first opens, so it is
 *  not on every first screen (#18057); the chat's ⋯ opens once it is in. A row's menu lays itself out in NodeMenu's chunk. */
export const agentMenuLayout = onDemand(() => import("./agent-menu-layout"));

const LazyMarkSeenDialog = lazyDialog((): Promise<ComponentType<MarkSeenDialogProps & { open: boolean }>> => import("./MarkSeenDialog").then((m) => m.MarkSeenDialogBody));

// The menu of a computer, folder or Agent opens on a click: its code comes in a chunk of its own on the first one, as
// SpaceMenu's below does, so it is not on every first screen (Sidebar, AgentRowMenu).
const LazyNodeMenu = lazy(() => import("./NodeMenu").then((module) => ({ default: module.NodeMenu })));
export function NodeMenu(props: NodeMenuProps) {
  return <Suspense fallback={null}><LazyNodeMenu {...props} /></Suspense>;
}

// Sidebar and Highlights only need the row's menu after the reader opens it.
const LazyAgentRowMenu = lazyPage(() => import("./AgentRowMenu").then((m) => m.AgentRowMenu));
export function AgentRowMenu(props: AgentRowMenuProps) {
  return <Suspense fallback={null}><LazyAgentRowMenu {...props} /></Suspense>;
}

const LazySpaceMenu = lazy(() => import("./SpaceMenu").then((module) => ({ default: module.SpaceMenu })));
export function SpaceMenu({ preloadDialogs = true, ...props }: SpaceMenuProps & { preloadDialogs?: boolean }) {
  useEffect(() => { if (preloadDialogs) preloadSessionDialogs(); }, [preloadDialogs]); // its Rename… opens a dialog from a chunk of its own (#10382)
  return <Suspense fallback={null}><LazySpaceMenu {...props} /></Suspense>;
}

/** "Mark all as seen", asked first: it changes what the other devices show too. `release`: every row in the scope
 *  whose held-seen place also leaves when confirmed (defaults to `list`). Nothing until its first open, then the dialog
 *  from its own chunk (views/MarkSeenDialog.tsx), kept mounted for its exit. */
export function MarkSeenDialog(props: MarkSeenDialogProps) {
  return <LazyMarkSeenDialog {...props} open={Boolean(props.list)} />;
}
