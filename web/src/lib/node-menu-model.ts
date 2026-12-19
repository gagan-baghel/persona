// Pure descriptions of a node in a tree of machines. Kept apart from node-actions.ts so drawing the sidebar does not
// load the localized actions that only run after its menu opens.
import { copyableSessionId } from "./format";
import type { HostAbilities } from "./host-abilities";
import type { TermPane, TermSpace, TermTab } from "./terminals";
import type { Machine, Session } from "./types";

export type NodeKind = "machine" | "workspace" | "tab" | "pane";

export interface MenuNode {
  kind: NodeKind;
  /** Session rows describe the conversation, never operations on its terminal pane. */
  sessionOnly?: boolean;
  mid: string;
  /** The machine is online; a node of one that is away is only copied from. */
  online?: boolean;
  /** The kind of terminal host the node is on ("herdr"); "" or unset: herdr, the one most machines have. */
  host?: string;
  /** What the node's host can do here (the panes list's abilities, lib/host-abilities.ts); unset: what the computer last
   *  reported for that host, else the fallback for its kind. */
  abilities?: HostAbilities;
  /** What the node is called: a workspace's or tab's name is what "Rename" starts from. */
  label?: string;
  workspaceId?: string;
  tabId?: string;
  /** The pane the node is (kind "pane"), or one of a tab's or workspace's panes: the one a split or a git command is about. */
  paneId?: string;
  /** The agent session in the pane. */
  sessionId?: string;
  copySessionId?: string;
  /** The agent running in the pane ("claude", "codex"…); "" a plain shell; unset when the tree does not say. */
  agent?: string;
  /** An agent session in the tab: a tab with one is renamed through it (what "Rename…" already does). */
  tabSessionId?: string;
  cwd?: string;
  branch?: string;
  /** The workspace's terminal host can make a Git worktree of its repository ("New worktree…", #2431). */
  canWorktree?: boolean;
  /** The node's fold: the row it hangs under folds and opens (the sidebar's and the terminal page's `fold:` keys). */
  fold?: { folded: boolean; toggle: () => void };
  /** "New terminal" in this workspace, or on this computer when it has no workspace yet (the terminal page). */
  onOpenShell?: () => void;
  /** Read the list again (the terminal page). */
  onRefresh?: () => void;
}

/** A machine's header. */
export function machineNode(m: Machine, extra: Partial<MenuNode> = {}): MenuNode {
  return { kind: "machine", mid: m.id, online: m.online, label: m.name, ...extra };
}

/** The pane an agent session runs in (the sidebar's agent rows). */
export function sessionNode(s: Session, online: boolean, extra: Partial<MenuNode> = {}): MenuNode {
  return {
    kind: "pane",
    sessionOnly: true,
    mid: s.machine_id,
    online,
    host: s.space_kind,
    workspaceId: s.workspace_id ?? s.space_id,
    tabId: s.tab_id ?? s.slot_id,
    paneId: s.pane_id,
    sessionId: s.session_id,
    copySessionId: copyableSessionId(s),
    agent: s.agent || "claude",
    cwd: s.cwd,
    label: s.slot_name,
    ...extra,
  };
}

/** A workspace of the "Terminal" page. A computer's home space (My terminals) is not renamed: the node knows it by its
 *  name (docs/integrations/terminal.md §19), and the name shown is the client's own. */
export function termSpaceNode(mid: string, sp: TermSpace, online: boolean, extra: Partial<MenuNode> = {}): MenuNode {
  const abilities = sp.home && sp.abilities ? { ...sp.abilities, rename: false } : sp.abilities;
  return { kind: "workspace", mid, online, host: sp.host, abilities, label: sp.label, workspaceId: sp.id, cwd: sp.cwd, branch: sp.branch, canWorktree: sp.canWorktree, ...extra };
}

/** A tab of the "Terminal" page; a tab with one pane is that pane too (its agent or shell, its session). */
export function termTabNode(mid: string, sp: TermSpace, tab: TermTab, online: boolean, extra: Partial<MenuNode> = {}): MenuNode {
  const lone = tab.panes.length === 1 ? tab.panes[0] : undefined;
  const first = tab.panes[0];
  return {
    kind: "tab",
    mid,
    online,
    host: sp.host,
    abilities: sp.abilities,
    label: tab.label,
    workspaceId: sp.id,
    tabId: tab.id,
    paneId: first?.pane,
    cwd: lone?.cwd || sp.cwd,
    branch: sp.branch,
    ...(lone ? { sessionId: lone.sessionId, copySessionId: lone.copySessionId, agent: lone.agent } : {}),
    ...extra,
  };
}

/** One pane of a tab with several, on the "Terminal" page. */
export function termPaneNode(mid: string, sp: TermSpace, tab: TermTab, pane: TermPane, online: boolean, extra: Partial<MenuNode> = {}): MenuNode {
  return {
    kind: "pane",
    mid,
    online,
    host: sp.host,
    abilities: sp.abilities,
    workspaceId: sp.id,
    tabId: tab.id,
    paneId: pane.pane,
    sessionId: pane.sessionId,
    copySessionId: pane.copySessionId,
    agent: pane.agent,
    cwd: pane.cwd || sp.cwd,
    branch: sp.branch,
    ...extra,
  };
}
