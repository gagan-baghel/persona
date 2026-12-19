/**
 * Pure domain logic for Per-Agent Git Worktree lifecycle:
 * `POST /api/v1/machines/{mid}/worktree/{status,add,remove}`.
 *
 * Aligns with `server/internal/node/agentworktree.go`, `server/internal/proto/panes.go`,
 * and `apple/Persona/Views/NewChat/AgentWorktree.swift`.
 * Zero ArkUI or platform dependencies so host `node --test` suites can import directly.
 */

export const AGENT_WORKTREE_PREFIX = 'persona/';
export const AGENT_WORKTREE_MAX_SLUG = 40;
export const AGENT_WORKTREE_REMOVE_TRIES = 6;
export const AGENT_WORKTREE_REMOVE_POLL_MS = 1000;
export const AGENT_WORKTREE_ENGINES: readonly string[] = [
  'herdr', 'herdr-core', 'orca', 'tern', 'rex', 'paseo', 'cindy'
];

export interface AgentWorktreeStatus {
  readonly worktree: boolean;
  readonly ours: boolean;
  readonly path: string;
  readonly branch: string;
  readonly root: string;
  readonly main_branch: string;
  readonly checkouts: string;
  readonly dirty: number;
  readonly unmerged: number;
}

export interface AgentWorktreeAdded {
  readonly path: string;
  readonly branch: string;
  readonly root: string;
  readonly workspace_id: string;
}

export interface AgentWorktreeRemoved {
  readonly removed: boolean;
  readonly branch_deleted: boolean;
}

export interface AgentWorktreeCleanup {
  readonly remove: boolean;
  readonly deleteBranch: boolean;
  readonly confirmed: boolean;
}

export interface AgentWorktreeLoss {
  readonly dirty: number;
  readonly unmerged: number;
}

function asObj(raw: Object | undefined | null): Record<string, Object> {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {};
  return raw as Record<string, Object>;
}

function asStr(obj: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = obj[key];
  return typeof value === 'string' ? value : fallback;
}

function asBool(obj: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = obj[key];
  return typeof value === 'boolean' ? value : fallback;
}

function asInt(obj: Record<string, Object>, key: string, fallback: number = 0): number {
  const value = obj[key];
  return typeof value === 'number' && Number.isFinite(value) ? Math.trunc(value) : fallback;
}

export function worktreeSlug(input: string): string {
  const folded = input
    .normalize('NFKD')
    .replace(/[\u0300-\u036f]/g, '')
    .toLowerCase();
  const slug = folded.replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '');
  if (slug.length <= AGENT_WORKTREE_MAX_SLUG) return slug;
  return slug.slice(0, AGENT_WORKTREE_MAX_SLUG).replace(/-+$/g, '');
}

/**
 * Matches server `agentBranch(nameHint)` and iOS `AgentWorktree.branch(nameHint:)`:
 * `persona/<slug>` where `<slug>` is at most 40 chars, falling back to `persona/agent`.
 */
export function agentWorktreeBranch(nameHint: string): string {
  const slug = worktreeSlug(nameHint);
  return AGENT_WORKTREE_PREFIX + (slug || 'agent');
}

/**
 * Names the agent's branch from its prompt when the prompt yields ASCII slug characters;
 * otherwise falls back to the folder leaf name (matching `AgentWorktree.nameHint`).
 */
export function agentWorktreeNameHint(prompt: string, cwd: string): string {
  const trimmedPrompt = (prompt || '').trim();
  if (worktreeSlug(trimmedPrompt)) return trimmedPrompt;
  const cleanedDir = (cwd || '').trim().replace(/[\\/]+$/, '');
  if (!cleanedDir) return '';
  const sep = Math.max(cleanedDir.lastIndexOf('/'), cleanedDir.lastIndexOf('\\'));
  return sep >= 0 ? cleanedDir.slice(sep + 1) : cleanedDir;
}

/** Computes `<checkouts>/<branch-slug>` matching server/iOS `WorktreeForm.suggestedPath`. */
export function agentWorktreeCheckoutPath(checkoutsBase: string, branch: string): string {
  const base = (checkoutsBase || '').trim().replace(/[\\/]+$/, '');
  if (!base) return '';
  const dirSlug = (branch || '').trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '');
  if (!dirSlug) return '';
  const sep = base.includes('\\') && !base.includes('/') ? '\\' : '/';
  return base + sep + dirSlug;
}

export function worktreeStatusPath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent(machineId) + '/worktree/status';
}

export function worktreeAddPath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent(machineId) + '/worktree/add';
}

export function worktreeRemovePath(machineId: string): string {
  return '/api/v1/machines/' + encodeURIComponent(machineId) + '/worktree/remove';
}

export function buildWorktreeStatusBody(cwd: string, kind: string = ''): Record<string, Object> {
  const body: Record<string, Object> = { cwd };
  if (kind) body['kind'] = kind;
  return body;
}

export function buildWorktreeAddBody(
  cwd: string,
  nameHint: string = '',
  branch: string = '',
  kind: string = '',
  locale: string = ''
): Record<string, Object> {
  const body: Record<string, Object> = { cwd };
  const cleanHint = nameHint.trim();
  const cleanBranch = branch.trim();
  if (cleanHint) body['name_hint'] = cleanHint;
  if (cleanBranch) body['branch'] = cleanBranch;
  if (kind) body['kind'] = kind;
  if (locale) body['locale'] = locale;
  return body;
}

export function buildWorktreeRemoveBody(
  path: string,
  deleteBranch: boolean,
  force: boolean,
  kind: string = ''
): Record<string, Object> {
  const body: Record<string, Object> = { path };
  if (deleteBranch) body['delete_branch'] = true;
  if (force) body['force'] = true;
  if (kind) body['kind'] = kind;
  return body;
}

export function parseWorktreeStatus(raw: Record<string, Object> | undefined | null): AgentWorktreeStatus {
  const obj = asObj(raw);
  return {
    worktree: asBool(obj, 'worktree', false),
    ours: asBool(obj, 'ours', false),
    path: asStr(obj, 'path'),
    branch: asStr(obj, 'branch'),
    root: asStr(obj, 'root'),
    main_branch: asStr(obj, 'main_branch'),
    checkouts: asStr(obj, 'checkouts'),
    dirty: Math.max(0, asInt(obj, 'dirty', 0)),
    unmerged: Math.max(0, asInt(obj, 'unmerged', 0))
  };
}

export function parseWorktreeAdded(raw: Record<string, Object> | undefined | null): AgentWorktreeAdded {
  const obj = asObj(raw);
  return {
    path: asStr(obj, 'path'),
    branch: asStr(obj, 'branch'),
    root: asStr(obj, 'root'),
    workspace_id: asStr(obj, 'workspace_id')
  };
}

export function parseWorktreeRemoved(raw: Record<string, Object> | undefined | null): AgentWorktreeRemoved {
  const obj = asObj(raw);
  return {
    removed: asBool(obj, 'removed', false),
    branch_deleted: asBool(obj, 'branch_deleted', false)
  };
}

export function defaultWorktreeCleanup(): AgentWorktreeCleanup {
  return { remove: false, deleteBranch: false, confirmed: false };
}

export function worktreeCleanupOffered(status: AgentWorktreeStatus | undefined | null): AgentWorktreeStatus | null {
  if (!status || !status.ours || !status.path) return null;
  return status;
}

export function worktreeCleanupLoss(status: AgentWorktreeStatus, deleteBranch: boolean): AgentWorktreeLoss {
  return {
    dirty: Math.max(0, status.dirty),
    unmerged: deleteBranch ? Math.max(0, status.unmerged) : 0
  };
}

export function isWorktreeCleanupLosing(status: AgentWorktreeStatus, cleanup: AgentWorktreeCleanup): boolean {
  if (!cleanup.remove) return false;
  const loss = worktreeCleanupLoss(status, cleanup.deleteBranch);
  return loss.dirty > 0 || loss.unmerged > 0;
}

export function isWorktreeCleanupReady(
  status: AgentWorktreeStatus | undefined | null,
  cleanup: AgentWorktreeCleanup
): boolean {
  if (!status) return true;
  return !isWorktreeCleanupLosing(status, cleanup) || cleanup.confirmed;
}

export function shouldForceWorktreeRemove(status: AgentWorktreeStatus, cleanup: AgentWorktreeCleanup): boolean {
  return isWorktreeCleanupLosing(status, cleanup) && cleanup.confirmed;
}

export function agentWorktreeEngineKind(sessionData: Record<string, Object>): string {
  const host = asStr(sessionData, 'host').trim();
  if (AGENT_WORKTREE_ENGINES.includes(host)) return host;
  const spaceKind = asStr(sessionData, 'space_kind').trim();
  if (AGENT_WORKTREE_ENGINES.includes(spaceKind)) return spaceKind;
  return '';
}

export function isWorktreeInUseCode(code: string): boolean {
  return code === 'worktree_in_use';
}

export function isWorktreeForcePromptCode(code: string): boolean {
  return code === 'worktree_dirty' || code === 'worktree_unmerged';
}

export function worktreeErrorKey(code: string): string {
  switch (code) {
    case 'worktree_in_use': return 'worktree_error_in_use';
    case 'worktree_dirty': return 'worktree_error_dirty';
    case 'worktree_unmerged': return 'worktree_error_unmerged';
    case 'not_our_worktree': return 'worktree_error_not_ours';
    case 'not_a_repository': return 'session_tools_not_repository';
    default: return code || 'failed';
  }
}

/** The manager computes eligibility using ownership, retention and the node's live Git checks. */
export interface WorkspaceStorageItem {
  readonly id: string;
  readonly kind: string;
  readonly title: string;
  readonly path: string;
  readonly eligible: boolean;
  readonly blocker: string;
  readonly previewToken: string;
}

export interface WorkspaceInventory {
  readonly items: WorkspaceStorageItem[];
  readonly partial: boolean;
}

export function parseWorkspaceInventory(raw: Record<string, Object>, machine: string): WorkspaceInventory {
  if (!machine || asStr(raw, 'machine_id') !== machine || asStr(raw, 'unavailable') || !Array.isArray(raw['managed_worktrees'])) {
    throw new Error('project_catalog_unavailable');
  }
  const items: WorkspaceStorageItem[] = [];
  const seen = new Set<string>();
  let partial = asBool(raw, 'partial');
  for (const value of raw['managed_worktrees'] as Object[]) {
    const row = asObj(value), id = asStr(row, 'resource_id'), kind = asStr(row, 'resource_kind');
    if (!id || !kind) { partial = true; continue; }
    if (seen.has(id)) throw new Error('tree_preview_changed');
    seen.add(id);
    const checkout = asStr(row, 'path'), path = checkout || asStr(row, 'workspace_path');
    const blocker = asStr(row, 'skip_reason');
    const known = kind === 'managed_worktree' || kind === 'empty_workspace';
    // workspace_path can be the parent of several checkouts. It is the selected physical path only for an empty workspace.
    const eligible = known && asBool(row, 'can_reclaim') && !blocker && (kind !== 'managed_worktree' || !!checkout) &&
      (row['skip_reason'] === undefined || typeof row['skip_reason'] === 'string') && !!path;
    items.push({ id, kind, path, title: asStr(row, 'task_title') || asStr(row, 'repo_id') || path,
      eligible, blocker, previewToken: eligible ? asStr(row, 'preview_token') : '' });
  }
  return { items, partial };
}

export interface WorkspaceRemoval {
  readonly state: 'removed' | 'removed_unrecorded' | 'skipped';
  readonly blocker: string;
}

/** Removal on the computer and saving its record on the manager are distinct outcomes. */
export function parseWorkspaceRemoval(raw: Record<string, Object>, machine: string, id: string, kind: string): WorkspaceRemoval {
  const items = raw['items'];
  if (asStr(raw, 'machine_id') !== machine || !Array.isArray(items) || items.length !== 1) throw new Error('result_unknown');
  const item = asObj(items[0]);
  if (asStr(item, 'resource_id') !== id || asStr(item, 'resource_kind') !== kind) {
    throw new Error('result_unknown');
  }
  if (item['skip_reason'] !== undefined && typeof item['skip_reason'] !== 'string') throw new Error('result_unknown');
  const blocker = asStr(item, 'skip_reason');
  // The node supplied no execution receipt. This workspace may already be gone.
  if (blocker === 'operation_unknown') throw new Error('result_unknown');
  if (blocker && item['removed'] === false) return { state: 'skipped', blocker };
  if (item['removed'] === true) {
    if (!blocker) return { state: 'removed', blocker: '' };
    if (blocker === 'persistence_failed') return { state: 'removed_unrecorded', blocker: '' };
  }
  throw new Error('result_unknown');
}

export function reclaimBlockerKey(code: string): string {
  switch (code) {
    case 'operation_unknown': return 'w44c_reclaim_unknown';
    case 'retention_pending': return 'w44c_retention_pending';
    case 'task_open': return 'w44c_task_open';
    case 'dirty_files': case 'worktree_dirty': case 'ignored_files': case 'worktree_ignored_files': return 'tree_changed_files';
    case 'worktree_in_use': case 'worktree_terminal_open': case 'worktree_busy_process': case 'busy_process': return 'worktree_error_in_use';
    case 'worktree_unmerged': case 'unpushed_commits': return 'worktree_error_unmerged';
    case 'unknown_ownership': case 'identity_mismatch': return 'w44c_ownership_unverified';
    case 'operation_busy': return 'w44c_reclaim_busy';
    case 'scan_budget': case 'inspection_failed': case 'worktree_process_unobservable': return 'w44c_not_checked';
    case 'resource_changed': case 'preview_required': return 'tree_preview_changed';
    case 'persistence_failed': return 'w44c_cleanup_not_saved';
    default: return 'w44c_retained';
  }
}
