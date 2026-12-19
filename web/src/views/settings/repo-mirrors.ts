import { api, ApiError, pastHub } from "../../lib/api";
import {
  InvalidRepositoryReply,
  repositoryRequestOptions,
  type RepositoryRequestContext,
} from "../../lib/task-repositories";
import { isMeaningfulTime } from "../../lib/times";
import type { Machine } from "../../lib/types";
import type { PillTone } from "../../ui/atoms";

/** Global default enrollment mode for newly activated repository mirrors on a Manager. */
export type RepoMirrorDefaultMode = "off" | "on_demand" | "auto_sync";

export interface RepoMirrorDefaultPolicy {
  mode: RepoMirrorDefaultMode;
  sync_interval_minutes: number;
}

/** Persisted per-(machine, repo_id) mirror record returned by the Manager API. */
export interface RepoMirrorRecord {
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

/** Live bare mirror observation returned by the Node when queried with `?live=1` or after `/sync`. */
export interface RepoMirrorLiveInfo {
  repo_id: string;
  path?: string;
  exists: boolean;
  clone_url?: string;
  default_ref?: string;
  head_commit?: string;
  last_synced_at?: string;
  disk_bytes: number;
  fetched?: boolean;
  coalesced?: boolean;
  skipped_reason?: string;
  error?: string;
}

/** Request payload for `PUT /api/v1/assistant/repositories/{id}/mirrors/{machine_id}`. */
export interface RepoMirrorConfigInput {
  enabled: boolean;
  auto_sync: boolean;
  manual_only?: boolean;
  sync_interval_minutes?: number;
}

export type RepoMirrorRemovalOutcome = "cache_deleted" | "disabled" | "forgotten";

export interface RepoMirrorDeleteResult {
  manager: string;
  outcome: RepoMirrorRemovalOutcome;
  removed: boolean;
  freed_bytes: number;
}

export interface RepoMirrorSingleResult {
  manager: string;
  mirror: RepoMirrorRecord;
  configured: boolean;
  live?: RepoMirrorLiveInfo;
}

export interface RepoMirrorSyncResult {
  manager: string;
  mirror: RepoMirrorRecord;
  live?: RepoMirrorLiveInfo;
}

/** Concrete per-machine mirror modes accepted by `PUT .../mirrors/{machine_id}`. */
export type PerMachineMirrorMode = "auto_sync" | "on_demand" | "manual_only" | "disabled";

export type RepoMirrorStatusKind =
  | "syncing"
  | "error"
  | "synced"
  | "pending"
  | "offline"
  | "disabled"
  | "not_enabled";

export interface RepoMirrorStatusSummary {
  kind: RepoMirrorStatusKind;
  tone?: PillTone;
  errorText?: string;
  /** True when the computer is offline while the mirror itself is explicitly disabled. */
  alsoOffline?: boolean;
}

export const DEFAULT_MIRROR_SYNC_INTERVAL_MINUTES = 30;
export const MIN_MIRROR_SYNC_INTERVAL_MINUTES = 15;
export const MAX_MIRROR_SYNC_INTERVAL_MINUTES = 1440;
export const MIRROR_SYNC_INTERVAL_PRESETS = [15, 30, 60, 360, 1440] as const;

export const REPO_MIRROR_DEFAULT_MODES: readonly RepoMirrorDefaultMode[] = [
  "off",
  "on_demand",
  "auto_sync",
] as const;

export const PER_MACHINE_MIRROR_MODES: readonly PerMachineMirrorMode[] = [
  "auto_sync",
  "on_demand",
  "manual_only",
  "disabled",
] as const;

const MIRRORS_BASE = "/assistant/repositories";

export function isValidMirrorDefaultMode(value: unknown): value is RepoMirrorDefaultMode {
  return value === "off" || value === "on_demand" || value === "auto_sync";
}

export function isValidMirrorInterval(value: unknown): value is number {
  return (
    typeof value === "number" &&
    Number.isInteger(value) &&
    value >= MIN_MIRROR_SYNC_INTERVAL_MINUTES &&
    value <= MAX_MIRROR_SYNC_INTERVAL_MINUTES
  );
}

export function isPresetMirrorInterval(minutes: number): boolean {
  return (MIRROR_SYNC_INTERVAL_PRESETS as readonly number[]).includes(minutes);
}

export function normalizeMirrorInterval(minutes: unknown): number {
  return isValidMirrorInterval(minutes) ? minutes : DEFAULT_MIRROR_SYNC_INTERVAL_MINUTES;
}

export function mirrorModeOf(record: RepoMirrorRecord | undefined): PerMachineMirrorMode | "unconfigured" {
  if (!record) return "unconfigured";
  if (!record.enabled) return "disabled";
  if (record.auto_sync) return "auto_sync";
  if (record.manual_only) return "manual_only";
  return "on_demand";
}

export function configInputForMode(
  mode: PerMachineMirrorMode,
  intervalMinutes: number,
): RepoMirrorConfigInput {
  const sync_interval_minutes = normalizeMirrorInterval(intervalMinutes);
  switch (mode) {
    case "auto_sync":
      return { enabled: true, auto_sync: true, manual_only: false, sync_interval_minutes };
    case "on_demand":
      return { enabled: true, auto_sync: false, manual_only: false, sync_interval_minutes };
    case "manual_only":
      return { enabled: true, auto_sync: false, manual_only: true, sync_interval_minutes };
    case "disabled":
      return { enabled: false, auto_sync: false, manual_only: false, sync_interval_minutes };
  }
}

export function shortCommitOID(oid?: string): string {
  const trimmed = oid?.trim() ?? "";
  return trimmed ? trimmed.slice(0, 7) : "";
}

export function formatDefaultRef(ref?: string): string {
  const trimmed = ref?.trim() ?? "";
  if (!trimmed) return "";
  if (trimmed.startsWith("refs/heads/")) return trimmed.slice("refs/heads/".length);
  if (trimmed.startsWith("refs/remotes/origin/")) return trimmed.slice("refs/remotes/origin/".length);
  return trimmed;
}

export function effectiveMirrorError(
  record: RepoMirrorRecord | undefined,
  live: RepoMirrorLiveInfo | undefined,
): string | undefined {
  const err = (live?.error || record?.last_error || "").trim();
  return err || undefined;
}

export function effectiveMirrorSyncTime(
  record: RepoMirrorRecord | undefined,
  live: RepoMirrorLiveInfo | undefined,
): string | undefined {
  if (live?.last_synced_at && isMeaningfulTime(live.last_synced_at)) return live.last_synced_at;
  if (record?.last_synced_at && isMeaningfulTime(record.last_synced_at)) return record.last_synced_at;
  return undefined;
}

export function effectiveMirrorDiskBytes(
  record: RepoMirrorRecord | undefined,
  live: RepoMirrorLiveInfo | undefined,
): number | undefined {
  if (live) {
    if (live.exists && Number.isFinite(live.disk_bytes) && live.disk_bytes >= 0) return live.disk_bytes;
    if (!live.exists) return 0;
  }
  if (record && Number.isFinite(record.disk_bytes) && record.disk_bytes > 0) return record.disk_bytes;
  return undefined;
}

export function deriveMirrorStatus({
  record,
  live,
  online,
  syncing,
}: {
  record?: RepoMirrorRecord;
  live?: RepoMirrorLiveInfo;
  online: boolean;
  syncing: boolean;
}): RepoMirrorStatusSummary {
  const errorText = effectiveMirrorError(record, live);
  if (syncing) {
    return { kind: "syncing", tone: "orange", errorText };
  }
  if (record && !record.enabled) {
    return { kind: "disabled", alsoOffline: !online, errorText };
  }
  if (!online) {
    return { kind: "offline", errorText };
  }
  if (!record) {
    return { kind: "not_enabled" };
  }
  if (errorText) {
    return { kind: "error", tone: "red", errorText };
  }
  const hasSynced =
    Boolean(live?.exists) ||
    Boolean(effectiveMirrorSyncTime(record, live)) ||
    Boolean(live?.head_commit?.trim() || record.last_head_commit?.trim());
  if (hasSynced) {
    return { kind: "synced", tone: "green" };
  }
  return { kind: "pending", tone: "accent" };
}

export interface MirrorMachineEntry {
  id: string;
  name: string;
  online: boolean;
  record?: RepoMirrorRecord;
}

/**
 * Builds the sorted per-computer list for one repository:
 * - all machines belonging to this Manager, plus
 * - any `machine_id` that already has a persisted mirror record for this repository
 *   (so stale records for offline/removed computers remain visible and removable).
 */
export function buildMirrorMachineEntries(
  machines: readonly Machine[],
  records: readonly RepoMirrorRecord[],
  manager: string,
  defaultManager: string,
): MirrorMachineEntry[] {
  const byId = new Map<string, MirrorMachineEntry>();
  const ownsUnscoped = !defaultManager || manager === defaultManager;

  for (const m of machines) {
    const belongs = m.manager ? m.manager === manager : ownsUnscoped;
    if (!belongs) continue;
    byId.set(m.id, {
      id: m.id,
      name: m.name || m.id,
      online: m.online === true,
    });
  }

  for (const record of records) {
    const existing = byId.get(record.machine_id);
    if (existing) {
      existing.record = record;
    } else {
      const known = machines.find((m) => m.id === record.machine_id);
      byId.set(record.machine_id, {
        id: record.machine_id,
        name: known?.name || record.machine_id,
        online: known?.online === true,
        record,
      });
    }
  }

  return [...byId.values()].sort((a, b) => {
    if (a.online !== b.online) return a.online ? -1 : 1;
    const aHas = Boolean(a.record);
    const bHas = Boolean(b.record);
    if (aHas !== bHas) return aHas ? -1 : 1;
    return a.name.localeCompare(b.name) || a.id.localeCompare(b.id);
  });
}

function validMirrorPolicy(value: unknown): value is RepoMirrorDefaultPolicy {
  if (!value || typeof value !== "object") return false;
  const candidate = value as Partial<RepoMirrorDefaultPolicy>;
  return (
    isValidMirrorDefaultMode(candidate.mode) &&
    isValidMirrorInterval(candidate.sync_interval_minutes)
  );
}

function validMirrorRecord(value: unknown): value is RepoMirrorRecord {
  if (!value || typeof value !== "object") return false;
  const rec = value as Partial<RepoMirrorRecord>;
  return (
    typeof rec.machine_id === "string" &&
    !!rec.machine_id &&
    typeof rec.repo_id === "string" &&
    !!rec.repo_id &&
    typeof rec.enabled === "boolean" &&
    typeof rec.auto_sync === "boolean" &&
    typeof rec.sync_interval_minutes === "number" &&
    Number.isFinite(rec.sync_interval_minutes) &&
    typeof rec.disk_bytes === "number" &&
    Number.isFinite(rec.disk_bytes) &&
    typeof rec.consecutive_failures === "number" &&
    Number.isFinite(rec.consecutive_failures)
  );
}

function isUnsupportedStatus(error: unknown): boolean {
  return error instanceof ApiError && (error.status === 404 || error.status === 405);
}

function replyMatchesManager(context: RepositoryRequestContext, reply: { manager?: string } | null): boolean {
  return context.isCurrent() && reply?.manager === context.manager;
}

/** Reads the Manager's default repository mirror policy. Returns `null` on older Managers without the endpoint. */
export async function loadRepoMirrorDefaults(
  context: RepositoryRequestContext,
): Promise<RepoMirrorDefaultPolicy | null> {
  let result: { manager?: string; policy?: RepoMirrorDefaultPolicy };
  try {
    result = await api<typeof result>(
      `${MIRRORS_BASE}/mirrors/defaults`,
      repositoryRequestOptions(context),
    );
  } catch (error) {
    if (isUnsupportedStatus(error) && context.isCurrent()) return null;
    throw error;
  }
  if (!replyMatchesManager(context, result) || !validMirrorPolicy(result.policy)) {
    throw new InvalidRepositoryReply("Invalid repository mirror defaults response");
  }
  return result.policy;
}

/** Updates the Manager's default repository mirror policy and verifies the confirmed echo. */
export async function saveRepoMirrorDefaults(
  context: RepositoryRequestContext,
  policy: RepoMirrorDefaultPolicy,
): Promise<RepoMirrorDefaultPolicy> {
  const payload: RepoMirrorDefaultPolicy = {
    mode: policy.mode,
    sync_interval_minutes: normalizeMirrorInterval(policy.sync_interval_minutes),
  };
  const result = await api<{ manager?: string; policy?: RepoMirrorDefaultPolicy }>(
    `${MIRRORS_BASE}/mirrors/defaults`,
    {
      ...repositoryRequestOptions(context),
      method: "PUT",
      json: payload,
      timeout: pastHub(8_000),
    },
  );
  if (
    !replyMatchesManager(context, result) ||
    !validMirrorPolicy(result.policy) ||
    result.policy.mode !== payload.mode ||
    result.policy.sync_interval_minutes !== payload.sync_interval_minutes
  ) {
    throw new InvalidRepositoryReply("Unconfirmed repository mirror defaults response");
  }
  return result.policy;
}

/** Lists persisted mirror records for the current Manager. Returns `null` on older Managers without the endpoint. */
export async function loadRepoMirrors(
  context: RepositoryRequestContext,
  filter?: { repoId?: string; machineId?: string },
): Promise<RepoMirrorRecord[] | null> {
  const params = new URLSearchParams();
  if (filter?.repoId) params.set("repo_id", filter.repoId);
  if (filter?.machineId) params.set("machine_id", filter.machineId);
  const query = params.toString() ? `?${params.toString()}` : "";
  let result: { manager?: string; mirrors?: RepoMirrorRecord[] | null };
  try {
    result = await api<typeof result>(
      `${MIRRORS_BASE}/mirrors${query}`,
      repositoryRequestOptions(context),
    );
  } catch (error) {
    if (isUnsupportedStatus(error) && context.isCurrent()) return null;
    throw error;
  }
  if (!replyMatchesManager(context, result)) {
    throw new InvalidRepositoryReply("Invalid repository mirrors response");
  }
  const mirrors = result.mirrors ?? [];
  if (!Array.isArray(mirrors) || !mirrors.every(validMirrorRecord)) {
    throw new InvalidRepositoryReply("Invalid repository mirrors response");
  }
  return mirrors;
}

/** Reads one `(repo_id, machine_id)` mirror record, optionally querying live status from the Node (`?live=1`). */
export async function loadRepoMirrorStatus(
  context: RepositoryRequestContext,
  repoId: string,
  machineId: string,
  live = true,
): Promise<RepoMirrorSingleResult> {
  const path = `${MIRRORS_BASE}/${encodeURIComponent(repoId)}/mirrors/${encodeURIComponent(machineId)}${live ? "?live=1" : ""}`;
  const result = await api<{
    manager?: string;
    mirror?: RepoMirrorRecord;
    configured?: boolean;
    live?: RepoMirrorLiveInfo;
  }>(path, {
    ...repositoryRequestOptions(context),
    timeout: pastHub(live ? 20_000 : 8_000),
  });
  if (
    !replyMatchesManager(context, result) ||
    !validMirrorRecord(result.mirror) ||
    typeof result.configured !== "boolean"
  ) {
    throw new InvalidRepositoryReply("Invalid repository mirror status response");
  }
  return {
    manager: result.manager!,
    mirror: result.mirror,
    configured: result.configured,
    live: result.live,
  };
}

/** Saves per-machine mirror configuration for one repository and verifies the echoed record. */
export async function saveRepoMirrorConfig(
  context: RepositoryRequestContext,
  repoId: string,
  machineId: string,
  input: RepoMirrorConfigInput,
): Promise<RepoMirrorRecord> {
  const path = `${MIRRORS_BASE}/${encodeURIComponent(repoId)}/mirrors/${encodeURIComponent(machineId)}`;
  const payload: RepoMirrorConfigInput = {
    enabled: input.enabled,
    auto_sync: input.auto_sync,
    ...(input.manual_only ? { manual_only: true } : {}),
    ...(input.sync_interval_minutes !== undefined
      ? { sync_interval_minutes: normalizeMirrorInterval(input.sync_interval_minutes) }
      : {}),
  };
  const result = await api<{ manager?: string; mirror?: RepoMirrorRecord }>(path, {
    ...repositoryRequestOptions(context),
    method: "PUT",
    json: payload,
    timeout: pastHub(8_000),
  });
  if (
    !replyMatchesManager(context, result) ||
    !validMirrorRecord(result.mirror) ||
    result.mirror.repo_id !== repoId ||
    result.mirror.machine_id !== machineId ||
    result.mirror.enabled !== payload.enabled ||
    result.mirror.auto_sync !== payload.auto_sync ||
    Boolean(result.mirror.manual_only) !== Boolean(payload.manual_only) ||
    (payload.sync_interval_minutes !== undefined &&
      result.mirror.sync_interval_minutes !== payload.sync_interval_minutes)
  ) {
    throw new InvalidRepositoryReply("Unconfirmed repository mirror config response");
  }
  return result.mirror;
}

/** Triggers an immediate manual sync / pre-warm on a computer. */
export async function syncRepoMirror(
  context: RepositoryRequestContext,
  repoId: string,
  machineId: string,
  opts?: { force?: boolean; ttl_seconds?: number },
): Promise<RepoMirrorSyncResult> {
  const path = `${MIRRORS_BASE}/${encodeURIComponent(repoId)}/mirrors/${encodeURIComponent(machineId)}/sync`;
  const body: { force?: boolean; ttl_seconds?: number } = {
    ...(opts?.force ? { force: true } : {}),
    ...(opts?.ttl_seconds ? { ttl_seconds: opts.ttl_seconds } : {}),
  };
  const result = await api<{
    manager?: string;
    mirror?: RepoMirrorRecord;
    live?: RepoMirrorLiveInfo;
  }>(path, {
    ...repositoryRequestOptions(context),
    method: "POST",
    json: body,
    timeout: pastHub(120_000),
  });
  if (!replyMatchesManager(context, result) || !validMirrorRecord(result.mirror)) {
    throw new InvalidRepositoryReply("Invalid repository mirror sync response");
  }
  return {
    manager: result.manager!,
    mirror: result.mirror,
    live: result.live,
  };
}

/** Removes a mirror cache (`cache`), removes and disables it (`disable`), or forgets an offline Manager record (`force`). */
export async function deleteRepoMirror(
  context: RepositoryRequestContext,
  repoId: string,
  machineId: string,
  mode: "cache" | "disable" | "force",
): Promise<RepoMirrorDeleteResult> {
  const query = mode === "disable" ? "?disable=1" : mode === "force" ? "?force=1" : "";
  const path = `${MIRRORS_BASE}/${encodeURIComponent(repoId)}/mirrors/${encodeURIComponent(machineId)}${query}`;
  const result = await api<Partial<RepoMirrorDeleteResult>>(path, {
    ...repositoryRequestOptions(context),
    method: "DELETE",
    timeout: pastHub(35_000),
  });
  const validOutcome =
    result.outcome === "cache_deleted" ||
    result.outcome === "disabled" ||
    result.outcome === "forgotten";
  if (
    !replyMatchesManager(context, result) ||
    !validOutcome ||
    typeof result.removed !== "boolean" ||
    typeof result.freed_bytes !== "number"
  ) {
    throw new InvalidRepositoryReply("Unconfirmed repository mirror removal response");
  }
  return {
    manager: result.manager!,
    outcome: result.outcome!,
    removed: result.removed,
    freed_bytes: result.freed_bytes,
  };
}
