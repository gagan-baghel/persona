import { MANAGER_HEADER } from "./manager-choice";
import { api, ApiError, enc } from "./api";
import type { OrchestratorConfig } from "./launcher-models";
import type { ModelBinding, ResolvedBinding } from "./model-config";
import type { RoleStageContract, RoleStageKind } from "./role-pipeline";

/** The six model categories a profile can bind (server/internal/assistant/models/models.go ModelCategoryIDs). */
export const PROFILE_CATEGORY_IDS = ["assistant", "agent.new", "kb", "inbox.triage", "agent.delegate", "translate"] as const;
export type ProfileCategoryId = (typeof PROFILE_CATEGORY_IDS)[number];

/** The model fields of a managed launcher a profile can set (server/internal/assistant/models/model_profiles.go LauncherModels). */
export const LAUNCHER_MODEL_FIELDS = [
  "model",
  "small_model",
  "subagent_model",
  "opus_model",
  "sonnet_model",
  "haiku_model",
  "fable_model",
  "effort",
] as const;
export type LauncherModelField = (typeof LAUNCHER_MODEL_FIELDS)[number];

/** Optional tier/helper model fields on a managed launcher (every model field other than the main model and effort). */
export const LAUNCHER_EXTRA_MODEL_FIELDS = [
  "small_model",
  "subagent_model",
  "opus_model",
  "sonnet_model",
  "haiku_model",
  "fable_model",
] as const;

export const MAX_MODEL_PROFILES = 20;
export const MAX_MODEL_TIERS = 12;
export const MAX_TIER_CANDIDATES = 6;
export const MODEL_ROLES_FEATURE = "model_roles";
export const MAX_PROFILE_NAME = 40;
export const MAX_PROFILE_DESCRIPTION = 300;
export const MAX_TIER_DESCRIPTION = 500;
export const MAX_ROLE_DISPLAY_NAME = 80;
export const MAX_ROLE_PROMPT = 2_000;
export const MAX_PROFILE_VALUE = 200;
export const PROFILE_ID_RE = /^[a-z0-9][a-z0-9_-]{0,31}$/;
export const TIER_NAME_RE = /^[a-z0-9_-]{1,24}$/;
export const TIER_SPEEDS = ["", "fast", "ultrafast"] as const;

export type ModelProfileLauncherModels = Partial<Record<LauncherModelField, string>>;

export interface ModelProfileTierCandidate {
  launcher: string;
  /** The four dimensions' runtime and channel (lib/execution.ts): given without a launcher, the hub fills in the alias. */
  runtime?: string;
  channel?: string;
  model?: string;
  effort?: string;
  orchestrator?: OrchestratorConfig;
  permission_mode?: string;
  speed?: string;
}

export interface ModelProfileTier {
  launcher: string;
  runtime?: string;
  channel?: string;
  model?: string;
  effort?: string;
  orchestrator?: OrchestratorConfig;
  permission_mode?: string;
  speed?: string;
  description?: string;
  display_name?: string;
  prompt?: string;
  candidates?: ModelProfileTierCandidate[];
  aliases?: string[];
  host?: string;
  candidate_policy?: string;
  /** "always": the assistant hands this role's work to an Agent on it. Omitted means the default "prefer". */
  delegation_mode?: string;
  /** A hard role constraint: every dispatch on it runs read-only and a write request is refused. */
  readonly?: boolean;
  /** Stage defaults a collaboration pipeline reads from this role; omitted keeps inference from the role. "" clears it. */
  pipeline_kind?: RoleStageKind | "";
  /** An isolated worktree for the stage. Server-normalized to false for a read-only or review/verify role. */
  pipeline_worktree?: boolean;
  pipeline_contract?: RoleStageContract;
}

export interface ModelRole extends ModelProfileTier {
  role_kind?: "worker" | "system";
  built_in?: boolean;
  inherited?: boolean;
  effective_resolved?: ResolvedBinding;
}

/** Older hubs mark the reserved role as built in instead of publishing its kind. */
export function modelRoleKind(id: string, role?: ModelRole): "worker" | "system" {
  if (role?.role_kind === "system" || role?.role_kind === "worker") return role.role_kind;
  return role?.built_in || id === "supervise" ? "system" : "worker";
}

export interface ModelRoles {
  revision: number;
  roles: Record<string, ModelRole>;
  default_role?: string;
  /** Present on hubs that support default dispatch, empty if there are no eligible roles. */
  effective_default_role?: string;
}

export interface ModelRoleSaveInput extends ModelProfileTier {
  revision: number;
  previous_id?: string;
  inherit?: boolean;
  default?: boolean;
}

export interface ModelProfileTrial {
  days: number;
  dispatches: number;
  would_switch: number;
}

export interface ModelProfileCandidateHeadroom {
  known: boolean;
  percent?: number;
  stale?: boolean;
  recovers_at?: string;
}

export interface ModelProfileCandidateStats {
  n: number;
  minutes_p50?: number;
  first_pass?: number;
}

export interface ModelProfileCandidateStatus {
  index: number;
  launcher: string;
  model?: string;
  headroom?: ModelProfileCandidateHeadroom;
  stats?: ModelProfileCandidateStats;
}

export interface ModelProfileCandidates {
  days: number;
  tiers: Record<string, ModelProfileCandidateStatus[]>;
}

export interface ModelProfile {
  id: string;
  name: string;
  description?: string;
  purposes?: Record<string, ModelBinding>;
  launchers?: Record<string, ModelProfileLauncherModels>;
  /** The Agent presets (#2225): what agent_start / task_plan's tier and "New agent"'s presets run on, and when to use each. */
  tiers?: Record<string, ModelProfileTier>;
  /** Concrete resolved defaults for purpose/tier display without rewriting empty bindings. */
  purposes_resolved?: Record<string, ResolvedBinding>;
  tiers_resolved?: Record<string, ResolvedBinding>;
  /** Dry-run summary for an inactive profile (absent on older hubs and on the active profile). */
  trial?: ModelProfileTrial;
  active?: boolean;
  changes: string[];
}

export interface ModelProfileRollback {
  id?: string;
  to?: string;
  at?: string;
  changes: string[];
  redo?: boolean;
}

export interface ModelProfiles {
  revision?: number;
  active?: string;
  profiles: ModelProfile[];
  rollback?: ModelProfileRollback;
  rollbacks?: ModelProfileRollback[];
}

export interface ModelProfileSaveInput {
  revision: number;
  name: string;
  description?: string;
  purposes?: Record<string, ModelBinding>;
  launchers?: Record<string, ModelProfileLauncherModels>;
  tiers?: Record<string, ModelProfileTier>;
  capture?: boolean;
  pin_resolved?: boolean;
}

/** Builds a PUT /api/v1/model-profiles/{id} body that captures the live model configuration while pinning resolved defaults and preserving name, description, and existing tiers. */
export function captureProfileInput(
  profile: Pick<ModelProfile, "name" | "description">,
  revision: number,
): ModelProfileSaveInput {
  const input: ModelProfileSaveInput = {
    revision,
    name: profile.name,
    capture: true,
    pin_resolved: true,
  };
  if (profile.description) input.description = profile.description;
  return input;
}

export type ParsedProfileChange =
  | { kind: "purpose"; id: string }
  | { kind: "launcher"; launcher: string; field: LauncherModelField }
  | { kind: "other"; raw: string };

/** Parses a `changes` entry from GET /api/v1/model-profiles into a category ID or a `<launcher>.<field>` override. */
export function parseProfileChange(change: string, knownPurposeIds?: readonly string[]): ParsedProfileChange {
  if (
    (PROFILE_CATEGORY_IDS as readonly string[]).includes(change) ||
    knownPurposeIds?.includes(change)
  ) {
    return { kind: "purpose", id: change };
  }
  const dot = change.lastIndexOf(".");
  if (dot > 0) {
    const field = change.slice(dot + 1);
    if ((LAUNCHER_MODEL_FIELDS as readonly string[]).includes(field)) {
      return { kind: "launcher", launcher: change.slice(0, dot), field: field as LauncherModelField };
    }
  }
  return { kind: "other", raw: change };
}

/** Summarizes live-configuration drift relevant before applying `profile`. */
export function profileApplyDrift(
  profile: Pick<ModelProfile, "id" | "changes">,
  activeProfile?: Pick<ModelProfile, "id" | "changes">,
): {
  targetChanges: string[];
  activeDrift: string[];
  hasDrift: boolean;
  hasActiveDrift: boolean;
  canCaptureActiveFirst: boolean;
} {
  const targetChanges = profile.changes ?? [];
  const switchingFromOther = !!activeProfile && activeProfile.id !== profile.id;
  const activeDrift = switchingFromOther ? (activeProfile.changes ?? []) : [];
  const hasActiveDrift = activeDrift.length > 0;
  return {
    targetChanges,
    activeDrift,
    hasDrift: targetChanges.length > 0 || hasActiveDrift,
    hasActiveDrift,
    canCaptureActiveFirst: switchingFromOther,
  };
}

type RequestContext = { token: string; tokenOwner: string; isAuthContextCurrent: () => boolean; signal?: AbortSignal };

/** A missing route identifies a hub that predates live collaboration roles. */
export async function modelRoles(manager?: string, context?: Partial<RequestContext> & { dedupe?: boolean }): Promise<ModelRoles | null> {
  try {
    return await api<ModelRoles>("/model-roles", {
      ...context,
      headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
    });
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) return null;
    throw error;
  }
}

export const saveModelRole = (id: string, input: ModelRoleSaveInput, manager?: string, context?: RequestContext) =>
  api<ModelRoles>(`/model-roles/${enc(id)}`, {
    ...context,
    method: "PUT",
    json: input,
    headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
  });

export const deleteModelRole = (id: string, revision: number, manager?: string, context?: RequestContext) =>
  api<ModelRoles>(`/model-roles/${enc(id)}`, {
    ...context,
    method: "DELETE",
    query: { revision: String(revision) },
    headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
  });

export const modelProfiles = (manager?: string, context?: RequestContext) =>
  api<ModelProfiles>("/model-profiles", { ...context, headers: manager ? { [MANAGER_HEADER]: manager } : undefined });

export const saveModelProfile = (id: string, input: ModelProfileSaveInput, manager?: string, context?: RequestContext) =>
  api<ModelProfiles>(`/model-profiles/${enc(id)}`, {
    ...context,
    method: "PUT",
    json: input,
    headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
  });

export const switchModelProfile = (id: string, manager?: string, context?: RequestContext) =>
  api<ModelProfiles>(`/model-profiles/${enc(id)}/apply`, { ...context, method: "POST", headers: manager ? { [MANAGER_HEADER]: manager } : undefined });

export const deactivateModelProfile = (manager?: string, context?: RequestContext) =>
  api<ModelProfiles>("/model-profiles/deactivate", { ...context, method: "POST", headers: manager ? { [MANAGER_HEADER]: manager } : undefined });

export const deleteModelProfile = (id: string, revision?: number, manager?: string, context?: RequestContext) => {
  const query = revision === undefined ? "" : `?revision=${enc(String(revision))}`;
  return api<ModelProfiles>(`/model-profiles/${enc(id)}${query}`, {
    ...context,
    method: "DELETE",
    headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
  });
};

export const clearModelProfiles = (revision?: number, manager?: string, context?: RequestContext) => {
  const query = revision === undefined ? "" : `?revision=${enc(String(revision))}`;
  return api<ModelProfiles>(`/model-profiles${query}`, {
    ...context,
    method: "DELETE",
    headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
  });
};

export const rollbackModelProfile = (manager?: string, context?: RequestContext) =>
  api<ModelProfiles>("/model-profiles/rollback", { ...context, method: "POST", headers: manager ? { [MANAGER_HEADER]: manager } : undefined });

/** Per-candidate headroom and recent efficiency stats; returns null on 404 (older hub without the route). */
export async function modelProfileCandidates(
  id: string,
  manager?: string,
  context?: Partial<RequestContext>,
): Promise<ModelProfileCandidates | null> {
  try {
    return await api<ModelProfileCandidates>(`/model-profiles/${enc(id)}/candidates`, {
      ...context,
      headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
    });
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return null;
    throw e;
  }
}
