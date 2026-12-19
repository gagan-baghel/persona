// Wire types, API helpers, error classification, and formatting for authoritative
// Machine Git Storage inventory and per-item preview/reclaim (#25963).
import { t } from "../../i18n";
import { api, ApiError, enc, errorText, pastHub } from "../../lib/api";
import { baseName } from "../../lib/format";
import { bytesBin } from "../../lib/machine-detail";

export const GIT_STORAGE_SELECTION_LIMIT = 24;
export const GIT_STORAGE_INVENTORY_LIMIT = 96;

export type StorageResourceKind =
  | "managed_worktree"
  | "empty_workspace"
  | "private_store"
  | "shared_store"
  | "repo_mirror"
  | "unknown_worktree";

export type StorageTaskStatus = "open" | "closed";
export type StoragePresence = "present" | "absent";
export type GitMirrorReclaimAction = "cache_deleted" | "disabled";

export interface GitMirrorConfig {
  machine_id: string;
  repo_id: string;
  enabled: boolean;
  auto_sync: boolean;
  manual_only?: boolean;
  sync_interval_minutes: number;
  last_synced_at?: string;
  last_head_commit?: string;
  last_default_ref?: string;
  last_error?: string;
  disk_bytes: number;
  consecutive_failures: number;
  next_sync_at?: string;
  updated_at?: string;
}

export interface GitStorageResource {
  resource_id: string;
  resource_kind: StorageResourceKind;
  repo_id?: string;
  physical_identity?: string;
  expected_version?: string;
  expected_head?: string;
  operation_id?: string;
  workspace_path?: string;
  task_id?: string;
  task_title?: string;
  task_status?: StorageTaskStatus;
  task_closed_at?: string;
  path?: string;
  object_store_id?: string;
  estimated_bytes: number;
  size_partial?: boolean;
  can_reclaim: boolean;
  skip_reason?: string;
  preview_token?: string;
  active_worktrees?: number;
  retained_refs?: StoragePresence;
  retained_objects?: StoragePresence;
  mirror_presence?: StoragePresence;
  mirror_default_ref?: string;
  mirror_last_synced_at?: string;
  mirror_config?: GitMirrorConfig;
  mirror_action?: GitMirrorReclaimAction;
}

export interface MachineGitStorageReport {
  machine_id?: string;
  partial: boolean;
  unavailable?: string;
  managed_worktrees: GitStorageResource[];
  workspace_object_stores: GitStorageResource[];
  repo_mirrors: GitStorageResource[];
  checkout_bytes: number;
  object_store_bytes: number;
  mirror_bytes: number;
}

export interface StorageReclaimSelection {
  resource_id: string;
  preview_token: string;
}

export interface GitStorageRemoval {
  resource_id: string;
  resource_kind: StorageResourceKind;
  estimated_bytes: number;
  size_partial?: boolean;
  removed: boolean;
  skip_reason?: string;
  freed_bytes: number | null;
  object_store_presence?: StoragePresence;
  mirror_action?: GitMirrorReclaimAction;
  container_removed?: boolean;
  container_freed_bytes?: number | null;
}

export interface StorageReclaimReport {
  machine_id: string;
  items: GitStorageRemoval[];
}

export type GitStorageErrorKind =
  | "unsupported"
  | "preview_changed"
  | "forbidden"
  | "offline"
  | "deadline"
  | "invalid_selection"
  | "error";

export interface GitStorageError {
  kind: GitStorageErrorKind;
  text: string;
}

export interface FrozenPreviewDroppedItem {
  resource_id: string;
  resource_kind?: StorageResourceKind;
  label: string;
  path?: string;
  skip_reason: string;
}

export interface FrozenGitReclaimPreview {
  machineId: string;
  mirrorAction: GitMirrorReclaimAction;
  readyItems: GitStorageResource[];
  droppedItems: FrozenPreviewDroppedItem[];
  estimatedBytes: number;
  hasPartialSize: boolean;
  hasMirrors: boolean;
  reportPartial: boolean;
}

export interface GitReclaimResultSummary {
  removedCount: number;
  skippedCount: number;
  totalCount: number;
  measuredFreedBytes: number;
  hasAnyMeasured: boolean;
  hasUnmeasuredRemoved: boolean;
  containerRemovedCount: number;
}

function safeBytes(v: unknown): number {
  return typeof v === "number" && Number.isFinite(v) && v >= 0 ? v : 0;
}

export function normalizeGitStorageReport(
  raw: Partial<MachineGitStorageReport> | null | undefined,
  fallbackMachineId: string,
): MachineGitStorageReport {
  return {
    machine_id: raw?.machine_id || fallbackMachineId,
    partial: Boolean(raw?.partial),
    unavailable: typeof raw?.unavailable === "string" && raw.unavailable ? raw.unavailable : undefined,
    managed_worktrees: Array.isArray(raw?.managed_worktrees) ? raw.managed_worktrees : [],
    workspace_object_stores: Array.isArray(raw?.workspace_object_stores) ? raw.workspace_object_stores : [],
    repo_mirrors: Array.isArray(raw?.repo_mirrors) ? raw.repo_mirrors : [],
    checkout_bytes: safeBytes(raw?.checkout_bytes),
    object_store_bytes: safeBytes(raw?.object_store_bytes),
    mirror_bytes: safeBytes(raw?.mirror_bytes),
  };
}

export function allGitStorageResources(report: MachineGitStorageReport | null): GitStorageResource[] {
  if (!report) return [];
  return [
    ...report.managed_worktrees,
    ...report.workspace_object_stores,
    ...report.repo_mirrors,
  ];
}

export function findGitStorageResource(
  report: MachineGitStorageReport | null,
  resourceId: string,
): GitStorageResource | undefined {
  return allGitStorageResources(report).find((item) => item.resource_id === resourceId);
}

/** Strips preview tokens so switching mirror cleanup mode can never reuse tokens from a prior mode. */
export function stripPreviewTokens(report: MachineGitStorageReport): MachineGitStorageReport {
  const clear = (item: GitStorageResource): GitStorageResource =>
    item.preview_token || item.mirror_action
      ? { ...item, preview_token: undefined, mirror_action: undefined }
      : item;
  return {
    ...report,
    managed_worktrees: report.managed_worktrees.map(clear),
    workspace_object_stores: report.workspace_object_stores.map(clear),
    repo_mirrors: report.repo_mirrors.map(clear),
  };
}

export function classifyGitStorageError(e: unknown): GitStorageError {
  if (e instanceof ApiError) {
    const code = typeof e.body?.code === "string" ? e.body.code : "";
    if (e.status === 404 || e.status === 405) {
      return { kind: "unsupported", text: t("machines-storage.git_err_unsupported") };
    }
    if (e.status === 409 && code === "storage_preview_changed") {
      return { kind: "preview_changed", text: t("machines-storage.git_err_preview_changed") };
    }
    if (e.status === 403) {
      return { kind: "forbidden", text: t("machines-storage.err_forbidden") };
    }
    if (e.status === 503 || code === "machine_offline" || code === "assistant_offline") {
      return { kind: "offline", text: t("machines-storage.err_offline") };
    }
    if (e.status === 504 || code === "deadline") {
      return { kind: "deadline", text: t("machines-storage.err_deadline") };
    }
    if (e.status === 400 && code === "invalid_storage_selection") {
      return { kind: "invalid_selection", text: t("machines-storage.git_err_invalid_selection") };
    }
  }
  return { kind: "error", text: errorText(e) };
}

export async function fetchGitStorageInventory(
  machineId: string,
  signal?: AbortSignal,
): Promise<MachineGitStorageReport> {
  const raw = await api<MachineGitStorageReport>(`/machines/${enc(machineId)}/storage/git`, {
    signal,
    timeout: pastHub(30_000),
  });
  return normalizeGitStorageReport(raw, machineId);
}

export async function previewGitStorageReclaim(
  machineId: string,
  mirrorAction: GitMirrorReclaimAction,
  signal?: AbortSignal,
): Promise<MachineGitStorageReport> {
  const raw = await api<MachineGitStorageReport>(`/machines/${enc(machineId)}/storage/reclaim`, {
    method: "POST",
    json: { dry_run: true, mirror_action: mirrorAction },
    signal,
    timeout: pastHub(30_000),
  });
  return normalizeGitStorageReport(raw, machineId);
}

export async function confirmGitStorageReclaim(
  machineId: string,
  selections: readonly StorageReclaimSelection[],
  signal?: AbortSignal,
): Promise<StorageReclaimReport> {
  const raw = await api<StorageReclaimReport>(`/machines/${enc(machineId)}/storage/reclaim`, {
    method: "POST",
    json: {
      confirm: true,
      selections: selections.map((s) => ({
        resource_id: s.resource_id,
        preview_token: s.preview_token,
      })),
    },
    signal,
    timeout: pastHub(120_000),
  });
  return {
    machine_id: raw?.machine_id || machineId,
    items: Array.isArray(raw?.items) ? raw.items : [],
  };
}

/** Builds a frozen confirmation snapshot from the selected IDs and a freshly fetched dry-run preview report. */
export function buildFrozenPreviewSnapshot(
  machineId: string,
  selectedIds: ReadonlySet<string>,
  previousReport: MachineGitStorageReport | null,
  freshPreview: MachineGitStorageReport,
  mirrorAction: GitMirrorReclaimAction,
): FrozenGitReclaimPreview {
  const freshById = new Map<string, GitStorageResource>();
  for (const item of allGitStorageResources(freshPreview)) {
    freshById.set(item.resource_id, item);
  }
  const prevById = new Map<string, GitStorageResource>();
  for (const item of allGitStorageResources(previousReport)) {
    prevById.set(item.resource_id, item);
  }

  const readyItems: GitStorageResource[] = [];
  const droppedItems: FrozenPreviewDroppedItem[] = [];

  // Preserve the fresh inventory's canonical group ordering for ready items.
  for (const item of allGitStorageResources(freshPreview)) {
    if (!selectedIds.has(item.resource_id)) continue;
    if (
      item.can_reclaim &&
      Boolean(item.preview_token) &&
      readyItems.length < GIT_STORAGE_SELECTION_LIMIT
    ) {
      readyItems.push(item);
    } else {
      droppedItems.push({
        resource_id: item.resource_id,
        resource_kind: item.resource_kind,
        label: formatResourceTitle(item),
        path: item.path,
        skip_reason: item.skip_reason || "resource_changed",
      });
    }
  }

  // Account for any selected item that vanished between inventory and preview.
  for (const id of selectedIds) {
    if (freshById.has(id)) continue;
    const prev = prevById.get(id);
    droppedItems.push({
      resource_id: id,
      resource_kind: prev?.resource_kind,
      label: prev ? formatResourceTitle(prev) : id.slice(0, 12),
      path: prev?.path,
      skip_reason: "missing",
    });
  }

  const estimatedBytes = readyItems.reduce((sum, item) => sum + safeBytes(item.estimated_bytes), 0);
  const hasPartialSize = readyItems.some((item) => Boolean(item.size_partial));
  const hasMirrors = readyItems.some((item) => item.resource_kind === "repo_mirror");

  return {
    machineId,
    mirrorAction,
    readyItems,
    droppedItems,
    estimatedBytes,
    hasPartialSize,
    hasMirrors,
    reportPartial: freshPreview.partial,
  };
}

export function summarizeReclaimOutcome(items: readonly GitStorageRemoval[]): GitReclaimResultSummary {
  let removedCount = 0;
  let skippedCount = 0;
  let measuredFreedBytes = 0;
  let hasAnyMeasured = false;
  let hasUnmeasuredRemoved = false;
  let containerRemovedCount = 0;

  for (const item of items) {
    if (item.removed) {
      removedCount++;
      if (typeof item.freed_bytes === "number" && Number.isFinite(item.freed_bytes)) {
        measuredFreedBytes += Math.max(0, item.freed_bytes);
        hasAnyMeasured = true;
      } else {
        hasUnmeasuredRemoved = true;
      }
      if (item.container_removed) {
        containerRemovedCount++;
        if (typeof item.container_freed_bytes === "number" && Number.isFinite(item.container_freed_bytes)) {
          measuredFreedBytes += Math.max(0, item.container_freed_bytes);
          hasAnyMeasured = true;
        }
      }
    } else {
      skippedCount++;
    }
  }

  return {
    removedCount,
    skippedCount,
    totalCount: items.length,
    measuredFreedBytes,
    hasAnyMeasured,
    hasUnmeasuredRemoved,
    containerRemovedCount,
  };
}

export function formatMirrorRef(ref?: string): string {
  const trimmed = ref?.trim() ?? "";
  if (!trimmed) return "";
  if (trimmed.startsWith("refs/heads/")) return trimmed.slice("refs/heads/".length);
  if (trimmed.startsWith("refs/remotes/origin/")) return trimmed.slice("refs/remotes/origin/".length);
  return trimmed;
}

export function mirrorPolicyLabel(config?: GitMirrorConfig): string | null {
  if (!config) return null;
  if (!config.enabled) return t("machines-storage.git_mirror_policy_disabled");
  if (config.auto_sync) return t("machines-storage.git_mirror_policy_auto_sync");
  if (config.manual_only) return t("machines-storage.git_mirror_policy_manual_only");
  return t("machines-storage.git_mirror_policy_on_demand");
}

export function formatResourceKindLabel(kind: StorageResourceKind): string {
  switch (kind) {
    case "managed_worktree":
      return t("machines-storage.git_kind_managed_worktree");
    case "empty_workspace":
      return t("machines-storage.git_kind_empty_workspace");
    case "unknown_worktree":
      return t("machines-storage.git_kind_unknown_worktree");
    case "shared_store":
      return t("machines-storage.git_kind_shared_store");
    case "private_store":
      return t("machines-storage.git_kind_private_store");
    case "repo_mirror":
      return t("machines-storage.git_kind_repo_mirror");
  }
}

export function formatResourceTitle(item: GitStorageResource): string {
  const taskTitle = item.task_title?.trim();
  const repoId = item.repo_id?.trim();
  const leaf = baseName(item.path);
  switch (item.resource_kind) {
    case "managed_worktree":
      return taskTitle || repoId || leaf || item.resource_id.slice(0, 12);
    case "empty_workspace":
      return taskTitle
        ? t("machines-storage.git_empty_workspace_for", { task: taskTitle })
        : leaf || t("machines-storage.git_kind_empty_workspace");
    case "unknown_worktree":
      return leaf || repoId || t("machines-storage.git_kind_unknown_worktree");
    case "shared_store":
    case "private_store":
    case "repo_mirror":
      return repoId || leaf || item.resource_id.slice(0, 12);
  }
}

export function formatEstimatedBytes(value: number, partial?: boolean): string {
  const formatted = bytesBin(value);
  return partial ? t("machines-storage.git_size_at_least", { size: formatted }) : formatted;
}

const KNOWN_SKIP_REASON_KEYS: Readonly<Record<string, string>> = {
  unknown_ownership: "machines-storage.git_skip_unknown_ownership",
  task_open: "machines-storage.git_skip_task_open",
  retention_pending: "machines-storage.git_skip_retention_pending",
  worktree_in_use: "machines-storage.git_skip_worktree_in_use",
  worktree_terminal_open: "machines-storage.git_skip_worktree_terminal_open",
  busy_process: "machines-storage.git_skip_busy_process",
  worktree_busy_process: "machines-storage.git_skip_busy_process",
  worktree_process_unobservable: "machines-storage.git_skip_process_unobservable",
  operation_busy: "machines-storage.git_skip_operation_busy",
  busy: "machines-storage.git_skip_operation_busy",
  workspace_retained: "machines-storage.git_skip_workspace_retained",
  not_ready: "machines-storage.git_skip_not_ready",
  dirty_files: "machines-storage.git_skip_dirty_files",
  worktree_dirty: "machines-storage.git_skip_dirty_files",
  ignored_files: "machines-storage.git_skip_ignored_files",
  worktree_ignored_files: "machines-storage.git_skip_ignored_files",
  unpushed_commits: "machines-storage.git_skip_unpushed_commits",
  worktree_unmerged: "machines-storage.git_skip_unpushed_commits",
  worktree_locked: "machines-storage.git_skip_worktree_locked",
  git_operation_in_progress: "machines-storage.git_skip_git_operation_in_progress",
  worktree_index_unverified: "machines-storage.git_skip_worktree_index_unverified",
  upstream_unverified: "machines-storage.git_skip_upstream_unverified",
  upstream_unavailable: "machines-storage.git_skip_upstream_unavailable",
  workspace_drift: "machines-storage.git_skip_workspace_drift",
  identity_mismatch: "machines-storage.git_skip_identity_mismatch",
  registered_worktrees: "machines-storage.git_skip_registered_worktrees",
  retained_refs: "machines-storage.git_skip_retained_refs",
  retained_objects: "machines-storage.git_skip_retained_objects",
  retained_files: "machines-storage.git_skip_retained_files",
  not_on_disk: "machines-storage.git_skip_not_on_disk",
  missing: "machines-storage.git_skip_missing",
  resource_changed: "machines-storage.git_skip_resource_changed",
  revision_conflict: "machines-storage.git_skip_revision_conflict",
  scan_budget: "machines-storage.git_skip_scan_budget",
  execution_budget: "machines-storage.git_skip_execution_budget",
  node_unavailable: "machines-storage.git_skip_node_unavailable",
  store_unavailable: "machines-storage.git_skip_store_unavailable",
  store: "machines-storage.git_skip_store_unavailable",
  unsupported: "machines-storage.git_skip_unsupported",
  inspection_failed: "machines-storage.git_skip_inspection_failed",
  operation_unknown: "machines-storage.git_skip_operation_unknown",
  cleanup_failed: "machines-storage.git_skip_cleanup_failed",
  cleanup_retained: "machines-storage.git_skip_cleanup_retained",
  remove_failed: "machines-storage.git_skip_remove_failed",
  persistence_failed: "machines-storage.git_skip_persistence_failed",
  reclaim_cancelled: "machines-storage.git_skip_reclaim_cancelled",
  invalid_input: "machines-storage.git_skip_invalid_input",
};

export function formatSkipReason(code?: string): string {
  const trimmed = code?.trim() ?? "";
  if (!trimmed) return "";
  const key = KNOWN_SKIP_REASON_KEYS[trimmed];
  if (key) return t(key);
  return t("machines-storage.git_skip_unknown", { code: trimmed });
}
