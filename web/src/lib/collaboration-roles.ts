// What the collaboration-role settings use: a role's delegation mode and fallback policy, the stage defaults it
// projects, and whether a fallback chain shares one point of failure. What the chat shows of a role is in
// lib/collaboration-role-reads.ts, which the first screen loads and this file re-exports.
import type { ModelProfileTier, ModelProfileTierCandidate } from "./model-profiles";
import type { RoleStageKind } from "./role-pipeline";

export {
  collaborationReceipt,
  normalizeRoleHandle,
  resolveCollaborationRole,
  roleMention,
  type RoleIdentity,
} from "./collaboration-role-reads";

export type RoleDelegationMode = "prefer" | "always";

/** The role's delegation mode; an absent or unknown stored value is the default "prefer". */
export function roleDelegationMode(role?: Pick<ModelProfileTier, "delegation_mode">): RoleDelegationMode {
  return role?.delegation_mode === "always" ? "always" : "prefer";
}

/** The fallback policy the role editor should show; an absent value is the default quota-aware "pace". */
export function roleFallbackPolicy(role?: Pick<ModelProfileTier, "candidate_policy">): "pace" | "ordered" {
  return role?.candidate_policy === "ordered" ? "ordered" : "pace";
}

const ROLE_STAGE_KINDS: readonly RoleStageKind[] = ["investigate", "design", "implement", "verify", "review", "custom"];
const INFERRED_ROLE_KINDS: Record<string, RoleStageKind> = {
  codeinsight: "investigate", review: "review", qa: "verify", verify: "verify", architect: "design", design: "design",
};

/**
 * The stage defaults a collaboration role projects, mirroring the server's rolepipeline.FromTier: an explicit
 * pipeline_kind wins; otherwise the handle and read-only constraint name the kind (codeinsight investigates, review
 * reviews, qa/verify verify, architect/design design, another read-only role investigates, another writable role
 * implements in a worktree). An explicit pipeline_worktree overrides the implement default; a read-only, review or
 * verify role never uses one.
 */
export function rolePipelineDefaults(
  id: string,
  role: Pick<ModelProfileTier, "pipeline_kind" | "pipeline_worktree" | "readonly">,
): { kind: RoleStageKind; readonly: boolean; worktree: boolean } {
  const handle = id.trim().replace(/^@/, "").toLowerCase();
  let readonly = Boolean(role.readonly);
  let kind: RoleStageKind;
  if (role.pipeline_kind && (ROLE_STAGE_KINDS as readonly string[]).includes(role.pipeline_kind)) {
    kind = role.pipeline_kind;
  } else {
    const inferred = INFERRED_ROLE_KINDS[handle];
    if (inferred) {
      kind = inferred;
      readonly = true;
    } else {
      kind = readonly ? "investigate" : "implement";
    }
  }
  let worktree = kind === "implement" && !readonly;
  if (role.pipeline_worktree !== undefined) worktree = role.pipeline_worktree;
  if (readonly || kind === "review" || kind === "verify") worktree = false;
  return { kind, readonly, worktree };
}

/**
 * Whether a fallback chain shares one point of failure: every candidate on the same source, or every named model
 * identical. It is advisory only: a shared-source chain can still be saved.
 */
export function fallbackDiversityIssue(
  candidates: Pick<ModelProfileTierCandidate, "launcher" | "model">[],
): "source" | "model" | undefined {
  const filled = candidates.filter((candidate) => Boolean(candidate.launcher || candidate.model));
  if (filled.length < 2) return;
  const launchers = new Set(filled.map((candidate) => candidate.launcher).filter(Boolean));
  if (launchers.size === 1) return "source";
  const models = filled.map((candidate) => candidate.model?.trim()).filter(Boolean);
  if (models.length === filled.length && new Set(models).size === 1) return "model";
  return;
}
