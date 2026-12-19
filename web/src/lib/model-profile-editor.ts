// Pure draft state, validation, and payload serialization for editing a ModelProfile
// (server/internal/assistant/models/model_profiles_edit.go). Kept separate from lib/model-profiles.ts
// so only the lazy-loaded editor chunk carries it.
import { t } from "../i18n";
import { agentId } from "./agent-kind";
import { EFFORT_LEVELS } from "./providers";
import { CODEX_EFFORT_IDS, PERMISSION_MODE_IDS } from "./session-actions";
import { validModelId } from "./model-id";
import type { OrchestratorConfig } from "./launcher-models";
import { providerAgent, type ModelBinding, type ModelProvider, type ModelPurpose } from "./model-config";
import { permissionModesForLauncher, permissionModesForProvider } from "./model-config-execution";
import { isOrchestratorModelId, normalizeOrchestratorConfig } from "./orchestrator-models";
import {
  LAUNCHER_MODEL_FIELDS,
  MAX_MODEL_TIERS,
  MAX_PROFILE_DESCRIPTION,
  MAX_PROFILE_NAME,
  MAX_PROFILE_VALUE,
  MAX_TIER_CANDIDATES,
  MAX_TIER_DESCRIPTION,
  PROFILE_CATEGORY_IDS,
  TIER_NAME_RE,
  type LauncherModelField,
  type ModelProfile,
  type ModelProfileLauncherModels,
  type ModelProfileSaveInput,
  type ModelProfileTier,
  type ModelProfileTierCandidate,
} from "./model-profiles";

export interface PurposeDraftEntry {
  included: boolean;
  provider: string;
  model: string;
  effort: string;
  orchestrator?: OrchestratorConfig;
  permission_mode: string;
}

/** Tri-state per launcher field: undefined = leave unchanged on switch; "" = clear to launcher default; non-empty = set. */
export type LauncherDraftEntry = Partial<Record<LauncherModelField, string>>;

export interface CandidateDraftEntry {
  /** Stable React list key so reordering keeps focus and local picker state. */
  key: string;
  /** Original model ID when loaded from the profile, for preserving untouched legacy unlisted model IDs. */
  originalModel?: string;
  launcher: string;
  model: string;
  effort: string;
  orchestrator?: OrchestratorConfig;
  permission_mode: string;
  speed: string;
  /** The four dimensions' runtime and channel (PUT /model-profiles/{id} keeps them beside the launcher alias). */
  runtime?: string;
  channel?: string;
}

export interface TierDraftEntry {
  /** Stable React list key so renaming `name` keeps focus. */
  key: string;
  /** Original tier name when loaded from the profile, for preserving legacy unlisted model IDs unchanged. */
  originalName?: string;
  name: string;
  description: string;
  displayName?: string;
  prompt?: string;
  host?: string;
  candidatePolicy?: string;
  /** Read-only aliases preserved across round-trips. */
  aliases?: string[];
  candidates: CandidateDraftEntry[];
}

export interface ProfileDraft {
  name: string;
  description: string;
  purposes: Record<string, PurposeDraftEntry>;
  launchers: Record<string, LauncherDraftEntry>;
  tiers: TierDraftEntry[];
  /** A historical supervise preset can coexist with the full custom role catalog. */
  hasSavedSuperviseTier: boolean;
  /** Tier names the hub returned with a `candidates` list when this profile was loaded. */
  listedTierNames?: string[];
}

export function categoryIdsForProfile(profile: Pick<ModelProfile, "purposes">, catalogPurposeIds?: readonly string[]): string[] {
  const ordered: string[] = [...PROFILE_CATEGORY_IDS];
  for (const id of catalogPurposeIds ?? []) {
    if ((PROFILE_CATEGORY_IDS as readonly string[]).includes(id) && !ordered.includes(id)) ordered.push(id);
  }
  for (const id of Object.keys(profile.purposes ?? {})) {
    if (!ordered.includes(id)) ordered.push(id);
  }
  return ordered;
}

export function profileToDraft(profile: ModelProfile, catalogPurposeIds?: readonly string[]): ProfileDraft {
  const purposes: Record<string, PurposeDraftEntry> = {};
  for (const id of categoryIdsForProfile(profile, catalogPurposeIds)) {
    const has = !!profile.purposes && Object.prototype.hasOwnProperty.call(profile.purposes, id);
    const b = has ? profile.purposes![id] : undefined;
    purposes[id] = {
      included: has,
      provider: b?.provider ?? "",
      model: b?.model ?? "",
      effort: isOrchestratorModelId(b?.model) ? "" : (b?.effort ?? ""),
      orchestrator: normalizeOrchestratorConfig(b?.orchestrator),
      permission_mode: b?.permission_mode ?? "",
    };
  }
  const launchers: Record<string, LauncherDraftEntry> = {};
  for (const [name, fields] of Object.entries(profile.launchers ?? {})) {
    const entry: LauncherDraftEntry = {};
    for (const field of LAUNCHER_MODEL_FIELDS) {
      if (Object.prototype.hasOwnProperty.call(fields, field) && fields[field] !== undefined) {
        entry[field] = fields[field];
      }
    }
    launchers[name] = entry;
  }
  const listedTierNames: string[] = [];
  const tiers: TierDraftEntry[] = Object.entries(profile.tiers ?? {})
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, tier], index) => {
      const hasListedCandidates = !!tier.candidates && tier.candidates.length > 0;
      if (hasListedCandidates) listedTierNames.push(name);
      const sourceCandidates: ModelProfileTierCandidate[] =
        hasListedCandidates
          ? tier.candidates!
          : [
              {
                launcher: tier.launcher ?? "",
                ...(tier.runtime ? { runtime: tier.runtime } : {}),
                ...(tier.channel ? { channel: tier.channel } : {}),
                model: tier.model,
                effort: tier.effort,
                orchestrator: tier.orchestrator,
                permission_mode: tier.permission_mode,
                speed: tier.speed,
              },
            ];
      return {
        key: `tier-${index}-${name}`,
        originalName: name,
        name,
        description: tier.description ?? "",
        displayName: tier.display_name,
        prompt: tier.prompt,
        host: tier.host,
        candidatePolicy: tier.candidate_policy,
        aliases: tier.aliases?.length ? [...tier.aliases] : undefined,
        candidates: sourceCandidates.map((c, ci) => ({
          key: `tier-${index}-${name}-cand-${ci}`,
          originalModel: c.model ?? "",
          launcher: c.launcher ?? "",
          model: c.model ?? "",
          effort: isOrchestratorModelId(c.model) ? "" : (c.effort ?? ""),
          orchestrator: normalizeOrchestratorConfig(c.orchestrator),
          permission_mode: c.permission_mode ?? "",
          speed: c.speed ?? "",
          ...(c.runtime ? { runtime: c.runtime } : {}),
          ...(c.channel ? { channel: c.channel } : {}),
        })),
      };
    });
  return {
    name: profile.name ?? "",
    description: profile.description ?? "",
    hasSavedSuperviseTier: profile.tiers?.supervise !== undefined,
    purposes,
    launchers,
    tiers,
    listedTierNames,
  };
}

function runeLength(value: string): number {
  return [...value].length;
}

function validProfileValue(value: string): boolean {
  return value === value.trim() && !/[\r\n\t\0]/.test(value) && new TextEncoder().encode(value).length <= MAX_PROFILE_VALUE;
}

const VALID_SPEEDS = new Set(["", "standard", "fast", "ultrafast"]);
const VALID_PERMISSION_MODES = new Set<string>(PERMISSION_MODE_IDS);
const CODEX_PROFILE_EFFORTS = CODEX_EFFORT_IDS;

/** An unlisted custom launcher needs reported metadata to establish its Agent type. */
export function profileLauncherAgent(providerId: string, agent?: string): string | undefined {
  if (agent?.trim()) return agentId(agent);
  const builtin = providerAgent(undefined, providerId);
  return builtin !== "claude" || providerId === "launcher.claude" ? builtin : undefined;
}

export function profileLauncherEfforts(agent?: string, allowTrae = false): readonly string[] {
  return agent === "codex" || (agent === "traex" && allowTrae) ? CODEX_PROFILE_EFFORTS : EFFORT_LEVELS;
}

export function profilePurposeEfforts(kind: ModelPurpose["kind"] | undefined, provider: ModelProvider | undefined, agent?: string): readonly string[] {
  if (provider && (provider.kind !== "launcher" ||
    (kind === "api" && provider.source === "persona" && (!provider.api || provider.api === "messages")))) {
    return EFFORT_LEVELS;
  }
  return profileLauncherEfforts(agent, kind !== "api");
}

function validProfileEffort(effort: string, agent?: string): boolean {
  // Keep a recognized value when launcher metadata is missing. The hub validates the actual Agent on save.
  return profileLauncherEfforts(agent ?? "codex").includes(effort);
}

function providerSupportsPermission(providerId: string, mode: string, providers: ModelProvider[], purpose?: ModelPurpose): boolean {
  // API-only purposes reject this field as launcher-only. A launcher purpose using a Messages API provider remains valid.
  if (purpose?.kind === "api") return false;
  const provider = providers.find((item) => item.id === providerId);
  const agent = providerAgent(provider, providerId);
  // The hub always offers all five modes for Claude, regardless of a narrowed advertised list.
  if (agent === "claude") return permissionModesForLauncher(undefined, agent).some((item) => item.id === mode);
  if (purpose && (purpose.id === "inbox.agent" || agent === "traex")) return permissionModesForProvider(purpose, provider, agent).some((item) => item.id === mode);
  if (provider?.permission_modes?.length) return provider.permission_modes.includes(mode);
  return permissionModesForLauncher(provider, providerAgent(provider, providerId)).some((item) => item.id === mode);
}

export function profileDraftTierCount(draft: ProfileDraft): number {
  const retainsSupervise = draft.hasSavedSuperviseTier && draft.tiers.some((tier) => tier.name.trim() === "supervise");
  return draft.tiers.length - Number(retainsSupervise);
}

/** Client-side checks mirroring server/internal/assistant/models/model_profiles_edit.go so users see clear inline reasons before saving. */
export function profileDraftProblems(
  draft: ProfileDraft,
  launcherKinds?: Readonly<Record<string, "launcher" | "api" | undefined>>,
  providers: ModelProvider[] = [],
  purposes: ModelPurpose[] = [],
  managedAgents?: ReadonlyMap<string, string | undefined>,
): string[] {
  const problems: string[] = [];
  const agentFor = (id: string) => {
    const managed = id.startsWith("launcher.") ? managedAgents?.get(id.slice("launcher.".length)) : undefined;
    return profileLauncherAgent(id, managed ?? providers.find((item) => item.id === id)?.agent);
  };
  const name = draft.name.trim();
  if (!name || runeLength(name) > MAX_PROFILE_NAME || /[\r\n\0]/.test(name)) {
    problems.push(t("settings-modelprofiles.err_name", { max: MAX_PROFILE_NAME }));
  }
  const desc = draft.description.trim();
  if (runeLength(desc) > MAX_PROFILE_DESCRIPTION || desc.includes("\0")) {
    problems.push(t("settings-modelprofiles.err_description", { max: MAX_PROFILE_DESCRIPTION }));
  }
  for (const [id, p] of Object.entries(draft.purposes)) {
    if (!p.included) continue;
    for (const [field, raw] of [["provider", p.provider], ["model", p.model]] as const) {
      const value = raw.trim();
      if (value && !validProfileValue(value)) {
        problems.push(t("settings-modelprofiles.err_value", { where: id, field }));
      }
    }
    const permissionMode = p.permission_mode.trim();
    const purpose = purposes.find((item) => item.id === id);
    const provider = p.provider || purpose?.effective_resolved?.provider || purpose?.effective?.provider || "";
    if (permissionMode && (!validProfileValue(permissionMode) || !VALID_PERMISSION_MODES.has(permissionMode))) {
      problems.push(t("settings-modelprofiles.err_value", { where: id, field: "permission_mode" }));
    } else if (permissionMode && (provider || purpose?.kind === "api") && !providerSupportsPermission(provider, permissionMode, providers, purpose)) {
      problems.push(t("settings-modelprofiles.err_permission_provider", { where: id }));
    }
    const pModel = p.model.trim();
    const pOrch = normalizeOrchestratorConfig(p.orchestrator);
    const effort = p.effort.trim();
    const allowOff = purpose?.kind !== "launcher" || id === "inbox.triage";
    const off = allowOff && (effort === "off" || effort === "none");
    // An empty binding provider can inherit from another binding when the profile is applied.
    const providerId = p.provider.trim();
    const chosen = providers.find((item) => item.id === providerId);
    const allowed = profilePurposeEfforts(purpose?.kind, chosen, agentFor(providerId) ?? "codex");
    if (effort && (isOrchestratorModelId(pModel) || (!off && !allowed.includes(effort)))) {
      problems.push(t("settings-modelprofiles.err_effort", { where: id, effort }));
    }
    if (pOrch) {
      if (pModel && !isOrchestratorModelId(pModel)) {
        problems.push(t("settings-modelprofiles.err_orchestrator_model", { where: id }));
      }
      for (const roleVal of [pOrch.planner, pOrch.executor]) {
        if (!roleVal) continue;
        if (!validProfileValue(roleVal) || roleVal.includes(" ") || !validModelId(roleVal) || isOrchestratorModelId(roleVal)) {
          problems.push(t("settings-modelprofiles.err_orchestrator_role", { where: id, model: roleVal }));
        }
      }
    }
  }
  for (const [launcherName, fields] of Object.entries(draft.launchers)) {
    const isApi = launcherKinds?.[launcherName] === "api";
    for (const field of LAUNCHER_MODEL_FIELDS) {
      const raw = fields[field];
      if (raw === undefined) continue;
      const value = raw.trim();
      if (field === "model" && !value) {
        problems.push(t("settings-modelprofiles.err_launcher_model", { launcher: launcherName }));
        continue;
      }
      if (!validProfileValue(value)) {
        problems.push(t("settings-modelprofiles.err_value", { where: launcherName, field }));
        continue;
      }
      if (field === "effort" && value && !validProfileEffort(value, agentFor(`launcher.${launcherName}`))) {
        problems.push(t("settings-modelprofiles.err_effort", { where: launcherName, effort: value }));
      }
      if (isApi && field !== "model" && value) {
        problems.push(t("settings-modelprofiles.err_launcher_api", { launcher: launcherName, field }));
      }
    }
  }
  if (profileDraftTierCount(draft) > MAX_MODEL_TIERS) {
    problems.push(t("settings-modelprofiles.err_tiers_limit", { max: MAX_MODEL_TIERS }));
  }
  const seenTiers = new Set<string>();
  for (const tier of draft.tiers) {
    const tierName = tier.name.trim();
    const tierLabel = tierName || "?";
    if (!TIER_NAME_RE.test(tierName)) {
      problems.push(t("settings-modelprofiles.err_tier_name", { tier: tierLabel }));
    } else if (seenTiers.has(tierName)) {
      problems.push(t("settings-modelprofiles.err_tier_duplicate", { tier: tierName }));
    } else {
      seenTiers.add(tierName);
    }
    if (tier.candidates.length === 0) {
      problems.push(t("settings-modelprofiles.err_tier_candidates_empty", { tier: tierLabel }));
    } else if (tier.candidates.length > MAX_TIER_CANDIDATES) {
      problems.push(t("settings-modelprofiles.err_tier_candidates_limit", { tier: tierLabel, max: MAX_TIER_CANDIDATES }));
    }
    tier.candidates.forEach((cand, index) => {
      const where = t("settings-modelprofiles.tier_candidate_where", { tier: tierLabel, index: index + 1 });
      const launcher = cand.launcher.trim();
      // a candidate given by its runtime and channel alone gets its launcher alias from the hub on save
      if (!launcher && !cand.runtime?.trim() && !cand.channel?.trim()) {
        problems.push(t("settings-modelprofiles.err_tier_candidate_launcher", { tier: tierLabel, index: index + 1 }));
      } else if (launcher && (!validProfileValue(launcher) || launcher.includes(" "))) {
        problems.push(t("settings-modelprofiles.err_value", { where, field: "launcher" }));
      }
      const model = cand.model.trim();
      if (model) {
        const unchangedLegacy = tier.originalName === tierName && cand.originalModel === model;
        if (!validProfileValue(model) || model.includes(" ") || (!unchangedLegacy && !validModelId(model))) {
          problems.push(t("settings-modelprofiles.err_tier_candidate_model", { tier: tierLabel, index: index + 1, model }));
        }
      }
      const effort = cand.effort.trim();
      if (effort && (isOrchestratorModelId(model) || !validProfileEffort(effort, agentFor(`launcher.${launcher}`)))) {
        problems.push(t("settings-modelprofiles.err_effort", { where, effort }));
      }
      const permissionMode = cand.permission_mode.trim();
      if (permissionMode && (!validProfileValue(permissionMode) || !VALID_PERMISSION_MODES.has(permissionMode))) {
        problems.push(t("settings-modelprofiles.err_value", { where, field: "permission_mode" }));
      } else if (permissionMode && cand.launcher && !providerSupportsPermission(`launcher.${cand.launcher}`, permissionMode, providers)) {
        problems.push(t("settings-modelprofiles.err_permission_provider", { where }));
      }
      const speed = cand.speed.trim();
      if (!VALID_SPEEDS.has(speed)) {
        problems.push(t("settings-modelprofiles.err_tier_candidate_speed", { tier: tierLabel, index: index + 1, speed }));
      }
      const candOrch = normalizeOrchestratorConfig(cand.orchestrator);
      if (candOrch) {
        if (model && !isOrchestratorModelId(model)) {
          problems.push(t("settings-modelprofiles.err_orchestrator_model", { where }));
        }
        for (const roleVal of [candOrch.planner, candOrch.executor]) {
          if (!roleVal) continue;
          if (!validProfileValue(roleVal) || roleVal.includes(" ") || !validModelId(roleVal) || isOrchestratorModelId(roleVal)) {
            problems.push(t("settings-modelprofiles.err_orchestrator_role", { where, model: roleVal }));
          }
        }
      }
    });
    const tierDesc = tier.description.trim();
    if (runeLength(tierDesc) > MAX_TIER_DESCRIPTION || /[\r\n\0]/.test(tierDesc)) {
      problems.push(t("settings-modelprofiles.err_tier_description", { tier: tierLabel, max: MAX_TIER_DESCRIPTION }));
    }
  }
  return problems;
}

/** Converts the editor draft into the PUT /api/v1/model-profiles/{id} body. Never emits credentials or config_dir. */
export function draftToProfileInput(draft: ProfileDraft, revision: number): ModelProfileSaveInput {
  const purposes: Record<string, ModelBinding> = {};
  for (const [id, entry] of Object.entries(draft.purposes)) {
    if (!entry.included) continue;
    const binding: ModelBinding = {};
    const provider = entry.provider.trim();
    const model = entry.model.trim();
    const effort = isOrchestratorModelId(model) ? "" : entry.effort.trim();
    const orchestrator = !model || isOrchestratorModelId(model) ? normalizeOrchestratorConfig(entry.orchestrator) : undefined;
    const permissionMode = entry.permission_mode.trim();
    if (provider) binding.provider = provider;
    if (model) binding.model = model;
    if (effort) binding.effort = effort;
    if (orchestrator) binding.orchestrator = orchestrator;
    if (permissionMode) binding.permission_mode = permissionMode;
    purposes[id] = binding;
  }
  const launchers: Record<string, ModelProfileLauncherModels> = {};
  for (const [name, fields] of Object.entries(draft.launchers)) {
    const out: ModelProfileLauncherModels = {};
    let any = false;
    for (const field of LAUNCHER_MODEL_FIELDS) {
      if (fields[field] === undefined) continue;
      const value = fields[field]!.trim();
      if (field === "model" && !value) continue;
      out[field] = value;
      any = true;
    }
    if (any) launchers[name] = out;
  }
  const listedTiers = new Set(draft.listedTierNames ?? []);
  const tiers: Record<string, ModelProfileTier> = {};
  for (const entry of draft.tiers) {
    const tierName = entry.name.trim();
    if (!tierName) continue;
    const candidates: ModelProfileTierCandidate[] = entry.candidates.map((cand) => {
      const item: ModelProfileTierCandidate = { launcher: cand.launcher.trim() };
      const runtime = cand.runtime?.trim();
      const channel = cand.channel?.trim();
      if (runtime) item.runtime = runtime;
      if (channel) item.channel = channel;
      const model = cand.model.trim();
      const effort = isOrchestratorModelId(model) ? "" : cand.effort.trim();
      const orchestrator = !model || isOrchestratorModelId(model) ? normalizeOrchestratorConfig(cand.orchestrator) : undefined;
      const permissionMode = cand.permission_mode.trim();
      const speed = cand.speed.trim();
      if (model) item.model = model;
      if (effort) item.effort = effort;
      if (orchestrator) item.orchestrator = orchestrator;
      if (permissionMode) item.permission_mode = permissionMode;
      // Omit default/standard speed so older hubs using strict JSON decoding accept saves without newer optional fields.
      if (speed && speed !== "standard") item.speed = speed;
      return item;
    });
    const primary = candidates[0] ?? { launcher: "" };
    const out: ModelProfileTier = { launcher: primary.launcher };
    if (primary.runtime) out.runtime = primary.runtime;
    if (primary.channel) out.channel = primary.channel;
    if (primary.model) out.model = primary.model;
    if (primary.effort) out.effort = primary.effort;
    if (primary.orchestrator) out.orchestrator = primary.orchestrator;
    if (primary.permission_mode) out.permission_mode = primary.permission_mode;
    if (primary.speed) out.speed = primary.speed;
    const description = entry.description.trim();
    if (description) out.description = description;
    if (entry.displayName) out.display_name = entry.displayName;
    if (entry.prompt) out.prompt = entry.prompt;
    if (entry.host !== undefined) out.host = entry.host;
    if (entry.candidatePolicy) out.candidate_policy = entry.candidatePolicy;
    // State `candidates` when there is more than one or the submitted tier name was listed with candidates by the hub,
    // so cutting a tier down to one (including delete-and-recreate or name swaps) sends `[the one]` rather than the
    // flat-only shape that causes the hub to keep stored candidates. Never emit `[]`.
    if (candidates.length > 1 || (candidates.length === 1 && listedTiers.has(tierName))) {
      out.candidates = candidates;
    }
    if (entry.aliases && entry.aliases.length > 0) out.aliases = [...entry.aliases];
    tiers[tierName] = out;
  }
  const out: ModelProfileSaveInput = {
    revision,
    name: draft.name.trim(),
    description: draft.description.trim(),
  };
  if (Object.keys(purposes).length > 0) out.purposes = purposes;
  if (Object.keys(launchers).length > 0) out.launchers = launchers;
  if (Object.keys(tiers).length > 0) out.tiers = tiers;
  return out;
}

export function isProfileDraftDirty(draft: ProfileDraft, original: ProfileDraft): boolean {
  return JSON.stringify(draftToProfileInput(draft, 0)) !== JSON.stringify(draftToProfileInput(original, 0));
}
