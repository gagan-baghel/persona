/**
 * Pure TypeScript Model Profiles logic aligned with
 * `apple/Shared/ModelProfiles.swift`, `apple/Persona/Views/Settings/ModelProfilesModel.swift`,
 * and `server/internal/assistant/models/model_profiles.go`.
 * Zero ArkUI dependencies and zero `any`/`unknown` types so host Node tests and ArkTS both compile cleanly.
 */

export const MAX_PROFILES = 20;
export const MAX_TIERS = 12;
export const MAX_PROFILE_ID = 32;
export const MAX_PROFILE_NAME = 40;
export const MAX_PROFILE_DESCRIPTION = 300;
export const MAX_TIER_NAME = 24;
export const MAX_TIER_DESCRIPTION = 100;
export const MAX_VALUE_BYTES = 200;

export const MODEL_CATEGORY_IDS: readonly string[] = [
  'assistant',
  'agent.new',
  'kb',
  'inbox.triage',
  'agent.delegate',
  'translate'
];

export const LAUNCHER_MODEL_FIELDS: readonly string[] = [
  'model',
  'small_model',
  'subagent_model',
  'opus_model',
  'sonnet_model',
  'haiku_model',
  'fable_model',
  'effort'
];

export const EFFORT_LEVELS: readonly string[] = ['low', 'medium', 'high', 'xhigh', 'max'];
const CODEX_EFFORT_LEVELS: readonly string[] = ['minimal'].concat(EFFORT_LEVELS.slice()).concat('ultra');
export const TIER_SPEEDS: readonly string[] = ['', 'fast', 'ultrafast'];
export const VALID_SPEEDS: readonly string[] = ['', 'standard', 'fast', 'ultrafast'];
export const CANDIDATE_POLICIES: readonly string[] = ['pace', 'ordered'];
export const DELEGATION_MODES: readonly string[] = ['prefer', 'always'];
export const PERMISSION_MODES: readonly string[] = [
  'default',
  'acceptEdits',
  'plan',
  'auto',
  'bypassPermissions'
];

export const RESERVED_PROFILE_IDS: readonly string[] = ['rollback'];
export const AUTO_AVOID_PROFILE_IDS: readonly string[] = ['rollback', 'deactivate'];

export const FORBIDDEN_CREDENTIAL_KEYS: readonly string[] = [
  'api_key',
  'key',
  'key_sealed',
  'headers',
  'headers_sealed',
  'env',
  'env_sealed',
  'base_url',
  'token',
  'secret',
  'password'
];

export interface ModelProfileOrchestratorConfig {
  readonly planner?: string;
  readonly executor?: string;
}

export interface ModelProfileBinding {
  readonly provider?: string;
  readonly model?: string;
  readonly effort?: string;
  readonly runtime?: string;
  readonly permission_mode?: string;
  readonly orchestrator?: ModelProfileOrchestratorConfig;
}

export interface ModelProfileResolvedBinding {
  readonly provider?: string;
  readonly provider_name?: string;
  readonly model?: string;
  readonly effort?: string;
  readonly origin_label?: string;
  readonly warning?: string;
  readonly orchestrator?: ModelProfileOrchestratorConfig;
}

export interface ModelProfileLauncherModels {
  readonly model?: string;
  readonly small_model?: string;
  readonly subagent_model?: string;
  readonly opus_model?: string;
  readonly sonnet_model?: string;
  readonly haiku_model?: string;
  readonly fable_model?: string;
  readonly effort?: string;
}

export interface ModelProfileTierCandidate {
  readonly launcher: string;
  readonly model?: string;
  readonly effort?: string;
  readonly speed?: string;
  readonly permission_mode?: string;
  readonly runtime?: string;
  readonly channel?: string;
  readonly orchestrator?: ModelProfileOrchestratorConfig;
}

export interface ModelProfileTier {
  readonly launcher: string;
  readonly model?: string;
  readonly effort?: string;
  readonly speed?: string;
  readonly permission_mode?: string;
  readonly candidate_policy?: string;
  // "always" means the assistant hands this role's work to an Agent on it; absent means the default "prefer".
  readonly delegation_mode?: string;
  // A hard role constraint: every dispatch on this role runs read-only; a write request is refused.
  readonly readonly?: boolean;
  readonly host?: string;
  readonly description?: string;
  readonly candidates?: readonly ModelProfileTierCandidate[];
  readonly aliases?: readonly string[];
  readonly runtime?: string;
  readonly channel?: string;
  readonly orchestrator?: ModelProfileOrchestratorConfig;
}

export interface ModelProfileActor {
  readonly kind: string;
  readonly name?: string;
}

export interface ModelProfileEvent {
  readonly at?: string;
  readonly action: string;
  readonly from?: string;
  readonly to?: string;
  readonly by?: ModelProfileActor;
  readonly changed?: readonly string[];
}

export interface ModelProfile {
  readonly id: string;
  readonly name: string;
  readonly description?: string;
  readonly purposes: Record<string, ModelProfileBinding>;
  readonly launchers: Record<string, ModelProfileLauncherModels>;
  readonly tiers: Record<string, ModelProfileTier>;
  readonly purposes_resolved: Record<string, ModelProfileResolvedBinding>;
  readonly tiers_resolved: Record<string, ModelProfileResolvedBinding>;
  readonly updated_at?: string;
  readonly active: boolean;
  readonly changes: readonly string[];
}

export interface ModelProfileUndo {
  readonly id?: string;
  readonly to?: string;
  readonly at?: string;
  readonly changes: readonly string[];
  readonly redo?: boolean;
}

export interface ModelProfilesCatalog {
  readonly revision: number;
  readonly active: string;
  readonly at?: string;
  readonly by?: ModelProfileActor;
  readonly rollback?: ModelProfileUndo;
  readonly rollbacks: readonly ModelProfileUndo[];
  readonly profiles: readonly ModelProfile[];
  readonly events: readonly ModelProfileEvent[];
}

export interface ModelProfilePurposeDraft {
  included: boolean;
  provider: string;
  model: string;
  effort: string;
  permissionMode: string;
  orchestrator?: ModelProfileOrchestratorConfig;
}

export interface ModelProfileTierDraft {
  id: string;
  originalName?: string;
  originalModel?: string;
  name: string;
  launcher: string;
  model: string;
  effort: string;
  permissionMode: string;
  speed: string;
  description: string;
  orchestrator?: ModelProfileOrchestratorConfig;
}

export interface ModelProfileDraft {
  name: string;
  description: string;
  purposeOrder: string[];
  purposes: Record<string, ModelProfilePurposeDraft>;
  launchers: Record<string, ModelProfileLauncherModels>;
  tiers: ModelProfileTierDraft[];
}

export interface ProfileDraftPatch {
  readonly name?: string;
  readonly description?: string;
  readonly purposeOrder?: string[];
  readonly purposes?: Record<string, ModelProfilePurposeDraft>;
  readonly launchers?: Record<string, ModelProfileLauncherModels>;
  readonly tiers?: ModelProfileTierDraft[];
}

export function cloneProfileDraft(draft: ModelProfileDraft, patch: ProfileDraftPatch = {}): ModelProfileDraft {
  return {
    name: patch.name !== undefined ? patch.name : draft.name,
    description: patch.description !== undefined ? patch.description : draft.description,
    purposeOrder: patch.purposeOrder !== undefined ? patch.purposeOrder.slice() : draft.purposeOrder.slice(),
    purposes: patch.purposes !== undefined ? patch.purposes : draft.purposes,
    launchers: patch.launchers !== undefined ? patch.launchers : draft.launchers,
    tiers: patch.tiers !== undefined ? patch.tiers : draft.tiers
  };
}

export interface ProfileApplyDrift {
  readonly targetChanges: readonly string[];
  readonly activeDrift: readonly string[];
  readonly hasDrift: boolean;
  readonly hasActiveDrift: boolean;
  readonly canCaptureActiveFirst: boolean;
}

export interface DescribedProfileChange {
  readonly id: string;
  readonly label: string;
  readonly target?: string;
}

export interface ParsedProfileChange {
  readonly kind: 'purpose' | 'launcher' | 'other';
  readonly id?: string;
  readonly launcher?: string;
  readonly field?: string;
  readonly raw: string;
}

export interface NewProfileValidation {
  readonly ok: boolean;
  readonly id: string;
  readonly name: string;
  readonly description: string;
  readonly nameError?: string;
  readonly idError?: string;
  readonly descriptionError?: string;
}

export interface ModelPurposeInfo {
  readonly id: string;
  readonly name: string;
  readonly kind?: string;
  readonly fields?: readonly string[];
  readonly provider_ids?: readonly string[];
  readonly effective?: ModelProfileBinding;
}

export interface ModelProviderInfo {
  readonly id: string;
  readonly name: string;
  readonly kind?: string;
  readonly agent?: string;
  readonly source?: string;
  readonly api?: string;
  readonly model?: string;
  readonly hidden?: boolean;
}

function profilePurposeKind(id: string, purpose?: ModelPurposeInfo): string | undefined {
  if (purpose?.kind) return purpose.kind;
  switch (id) {
    case 'assistant':
    case 'agent.new': return 'launcher';
    case 'kb':
    case 'inbox.triage':
    case 'agent.delegate':
    case 'translate': return 'api';
    default: return undefined;
  }
}

function profileEffortAgent(providerId: string, providers: readonly ModelProviderInfo[], purposeKind?: string): string | undefined {
  const provider = providers.find((p: ModelProviderInfo): boolean => p.id === providerId);
  if (provider?.kind && provider.kind !== 'launcher') return provider.kind;
  if (providerId.startsWith('api.') || (purposeKind === 'api' && provider?.source === 'persona' && (!provider.api || provider.api === 'messages'))) {
    return 'api';
  }
  if (!providerId.startsWith('launcher.')) return undefined;
  if (provider?.agent) return provider.agent;
  const launcher = providerId.slice('launcher.'.length);
  return ['claude', 'codex', 'agy', 'omp', 'traex', 'pi', 'cursor'].includes(launcher) ? launcher : undefined;
}

function supportsCodexEfforts(agent: string | undefined, purposeKind?: string): boolean {
  return agent === 'codex' || (agent === 'traex' && purposeKind === 'launcher');
}

function acceptsProfileEffort(effort: string, agent: string | undefined, purposeKind?: string): boolean {
  if (purposeKind === 'api' && (effort === 'off' || effort === 'none')) return true;
  return (agent === undefined || supportsCodexEfforts(agent, purposeKind) ? CODEX_EFFORT_LEVELS : EFFORT_LEVELS).includes(effort);
}

export function profileEffortOptions(
  providerId: string,
  providers: readonly ModelProviderInfo[],
  currentEffort: string,
  purposeKind?: string
): string[] {
  const agent = profileEffortAgent(providerId.trim(), providers, purposeKind);
  const current = currentEffort.trim();
  const levels = supportsCodexEfforts(agent, purposeKind) ? CODEX_EFFORT_LEVELS : EFFORT_LEVELS;
  if (current && !levels.includes(current) && acceptsProfileEffort(current, agent, purposeKind)) {
    return levels.concat(current);
  }
  return levels.slice();
}

export function profilePurposeEffortOptions(
  id: string,
  entry: ModelProfilePurposeDraft,
  purpose: ModelPurposeInfo | undefined,
  providers: readonly ModelProviderInfo[]
): string[] {
  return profileEffortOptions(entry.provider.trim() || purpose?.effective?.provider || '', providers, entry.effort, profilePurposeKind(id, purpose));
}

const PROFILE_ID_REGEX = /^[a-z0-9][a-z0-9_-]{0,31}$/;
const TIER_NAME_REGEX = /^[a-z][a-z0-9_-]{0,23}$/;

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function hasOwn(rec: Record<string, Object>, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(rec, key);
}

function strVal(rec: Record<string, Object>, key: string): string {
  const v = rec[key];
  return typeof v === 'string' ? v : '';
}

function optStr(rec: Record<string, Object>, key: string): string | undefined {
  const v = rec[key];
  return typeof v === 'string' ? v : undefined;
}

function boolVal(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const v = rec[key];
  return typeof v === 'boolean' ? v : fallback;
}

function numVal(rec: Record<string, Object>, key: string, fallback: number = 0): number {
  const v = rec[key];
  return typeof v === 'number' && Number.isFinite(v) ? v : fallback;
}

function strArray(rec: Record<string, Object>, key: string): string[] {
  const v = rec[key];
  if (!Array.isArray(v)) return [];
  const out: string[] = [];
  for (const item of v as Object[]) {
    if (typeof item === 'string') out.push(item);
  }
  return out;
}

export function trimOrUndefined(value: string | undefined | null): string | undefined {
  if (typeof value !== 'string') return undefined;
  const trimmed = value.trim();
  return trimmed.length > 0 ? trimmed : undefined;
}

export function utf8ByteLength(value: string): number {
  let bytes = 0;
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code < 0x80) {
      bytes += 1;
    } else if (code < 0x800) {
      bytes += 2;
    } else if (code >= 0xd800 && code <= 0xdbff && i + 1 < value.length) {
      const next = value.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) {
        bytes += 4;
        i += 1;
      } else {
        bytes += 3;
      }
    } else {
      bytes += 3;
    }
  }
  return bytes;
}

export function unicodeScalarCount(value: string): number {
  let count = 0;
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code >= 0xd800 && code <= 0xdbff && i + 1 < value.length) {
      const next = value.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) {
        i += 1;
      }
    }
    count += 1;
  }
  return count;
}

function hasControlChars(value: string, allowNewlinesAndTabs: boolean = false): boolean {
  for (let i = 0; i < value.length; i++) {
    const c = value.charCodeAt(i);
    if (c === 0 || c === 127) return true;
    if (c < 32) {
      if (allowNewlinesAndTabs && (c === 9 || c === 10 || c === 13)) continue;
      return true;
    }
  }
  return false;
}

export function isValidProfileId(id: string): boolean {
  if (!id || RESERVED_PROFILE_IDS.includes(id)) return false;
  return PROFILE_ID_REGEX.test(id);
}

export function isValidTierName(name: string): boolean {
  if (!name) return false;
  return TIER_NAME_REGEX.test(name);
}

export function isValidProfileValue(value: string): boolean {
  if (value !== value.trim()) return false;
  if (hasControlChars(value, false)) return false;
  return utf8ByteLength(value) <= MAX_VALUE_BYTES;
}

export function isValidModelId(id: string): boolean {
  if (!id || id.length > 256) return false;
  for (let i = 0; i < id.length; i++) {
    const ch = id.charAt(i);
    if (/[a-zA-Z0-9]/.test(ch)) continue;
    if (i === 0 && ch === '~' && id.length > 1 && /[a-zA-Z0-9]/.test(id.charAt(1))) continue;
    if (i > 0 && '._-/:@[]'.includes(ch)) continue;
    return false;
  }
  return true;
}

export function isOrchestratorModelId(modelId: string | undefined | null): boolean {
  if (!modelId) return false;
  const trimmed = modelId.trim().toLowerCase();
  return trimmed === 'orchestrator' || trimmed.endsWith('/orchestrator');
}

export function normalizeOrchestrator(
  config: ModelProfileOrchestratorConfig | undefined | null
): ModelProfileOrchestratorConfig | undefined {
  if (!config) return undefined;
  const planner = trimOrUndefined(config.planner);
  const executor = trimOrUndefined(config.executor);
  if (!planner && !executor) return undefined;
  const out: ModelProfileOrchestratorConfig = {
    planner: planner,
    executor: executor
  };
  return out;
}

export function profileDisplayName(profile: ModelProfile): string {
  const trimmed = profile.name.trim();
  return trimmed.length > 0 ? trimmed : profile.id;
}

export function suggestProfileId(name: string, existingIds: readonly string[]): string {
  const taken = new Set<string>(existingIds);
  for (const reserved of AUTO_AVOID_PROFILE_IDS) taken.add(reserved);

  const lower = name.trim().toLowerCase();
  let cleaned = '';
  let prevHyphen = false;
  for (let i = 0; i < lower.length; i++) {
    const ch = lower.charAt(i);
    const code = lower.charCodeAt(i);
    const isLowerAlpha = code >= 0x61 && code <= 0x7a;
    const isDigit = code >= 0x30 && code <= 0x39;
    const isUnderscore = code === 0x5f;
    if (isLowerAlpha || isDigit || isUnderscore) {
      cleaned += ch;
      prevHyphen = false;
    } else if (!prevHyphen && cleaned.length > 0) {
      cleaned += '-';
      prevHyphen = true;
    }
  }
  while (cleaned.endsWith('-') || cleaned.endsWith('_')) {
    cleaned = cleaned.slice(0, -1);
  }
  const base = cleaned.slice(0, MAX_PROFILE_ID);
  if (base.length > 0 && isValidProfileId(base) && !taken.has(base)) {
    return base;
  }
  const stem = base.length === 0 ? 'profile' : base;
  const start = base.length === 0 ? 1 : 2;
  for (let index = start; index < 1000; index++) {
    const suffix = `-${index}`;
    const prefixLen = Math.max(1, MAX_PROFILE_ID - suffix.length);
    const candidate = `${stem.slice(0, prefixLen)}${suffix}`;
    if (isValidProfileId(candidate) && !taken.has(candidate)) {
      return candidate;
    }
  }
  return 'profile-new';
}

export function validateNewProfile(
  rawName: string,
  rawId: string,
  rawDescription: string,
  existingIds: readonly string[]
): NewProfileValidation {
  const name = rawName.trim();
  const id = rawId.trim();
  const description = rawDescription.trim();

  let nameError: string | undefined;
  let idError: string | undefined;
  let descriptionError: string | undefined;

  if (!name || unicodeScalarCount(name) > MAX_PROFILE_NAME || hasControlChars(name, false)) {
    nameError = `Scheme name is required and must be at most ${MAX_PROFILE_NAME} characters.`;
  }
  if (!isValidProfileId(id)) {
    idError = 'ID must start with a lowercase letter or digit and use only a-z, 0-9, _ or - (max 32 chars).';
  } else if (existingIds.includes(id)) {
    idError = `A scheme with ID "${id}" already exists.`;
  }
  if (unicodeScalarCount(description) > MAX_PROFILE_DESCRIPTION || description.includes('\0')) {
    descriptionError = `Description must be at most ${MAX_PROFILE_DESCRIPTION} characters.`;
  }

  return {
    ok: nameError === undefined && idError === undefined && descriptionError === undefined,
    id: id,
    name: name,
    description: description,
    nameError: nameError,
    idError: idError,
    descriptionError: descriptionError
  };
}

export function validateProfileDraft(
  draft: ModelProfileDraft,
  providers: readonly ModelProviderInfo[] = [],
  purposes: readonly ModelPurposeInfo[] = []
): string[] {
  const problems: string[] = [];
  const isAgyProvider = (providerId: string): boolean => {
    const found = providers.find((p: ModelProviderInfo) => p.id === providerId);
    if (found) {
      return found.kind === 'launcher' && (found.agent === 'agy' || found.id === 'launcher.agy');
    }
    return providerId.startsWith('launcher.agy');
  };

  const name = draft.name.trim();
  if (!name || unicodeScalarCount(name) > MAX_PROFILE_NAME || hasControlChars(name, false)) {
    problems.push(`Profile name is required and must be at most ${MAX_PROFILE_NAME} single-line characters.`);
  }
  const desc = draft.description.trim();
  if (unicodeScalarCount(desc) > MAX_PROFILE_DESCRIPTION || desc.includes('\0')) {
    problems.push(`Description must be at most ${MAX_PROFILE_DESCRIPTION} characters.`);
  }

  for (const id of draft.purposeOrder) {
    const entry = draft.purposes[id];
    if (!entry || !entry.included) continue;
    const providerVal = entry.provider.trim();
    const modelVal = entry.model.trim();
    if (providerVal && !isValidProfileValue(providerVal)) {
      problems.push(`${id} provider is invalid or too long.`);
    }
    if (modelVal && !isValidProfileValue(modelVal)) {
      problems.push(`${id} model is invalid or too long.`);
    }
    const effort = entry.effort.trim();
    if (effort) {
      const kind = profilePurposeKind(id, purposes.find((p: ModelPurposeInfo): boolean => p.id === id));
      if (isOrchestratorModelId(modelVal) || !acceptsProfileEffort(effort, profileEffortAgent(providerVal, providers, kind), kind)) {
        problems.push(`${id} thinking effort "${effort}" is not supported.`);
      }
    }
    const orch = normalizeOrchestrator(entry.orchestrator);
    if (orch) {
      if ((providerVal && !isAgyProvider(providerVal)) || (modelVal && !isOrchestratorModelId(modelVal))) {
        problems.push('Planner and Executor roles require an Orchestrator model.');
      }
    }
    const mode = entry.permissionMode.trim();
    if (mode && (!isValidProfileValue(mode) || !PERMISSION_MODES.includes(mode))) {
      problems.push(`${id} permission mode is invalid.`);
    }
  }

  if (draft.tiers.length > MAX_TIERS) {
    problems.push(`At most ${MAX_TIERS} Agent presets are allowed.`);
  }

  const seenTiers = new Set<string>();
  for (const tier of draft.tiers) {
    const tierName = tier.name.trim();
    const label = tierName || '?';
    if (!isValidTierName(tierName)) {
      problems.push(
        `Preset name "${label}" must start with a lowercase letter and use only a-z, 0-9, _ or - (max 24 chars).`
      );
    } else if (seenTiers.has(tierName)) {
      problems.push(`Duplicate preset name "${tierName}".`);
    } else {
      seenTiers.add(tierName);
    }

    const launcher = tier.launcher.trim();
    if (!launcher) {
      problems.push(`Preset "${label}" needs a launcher.`);
    } else if (!isValidProfileValue(launcher) || launcher.includes(' ')) {
      problems.push(`${label} launcher is invalid or too long.`);
    }

    const model = tier.model.trim();
    if (model) {
      const unchangedLegacy = tier.originalName === tierName && tier.originalModel === model;
      if (!isValidProfileValue(model) || model.includes(' ') || (!unchangedLegacy && !isValidModelId(model))) {
        problems.push(`Preset "${label}" has an invalid model ID "${model}".`);
      }
    }

    const effort = tier.effort.trim();
    if (effort) {
      if (isOrchestratorModelId(model) || !acceptsProfileEffort(effort, profileEffortAgent(`launcher.${launcher}`, providers))) {
        problems.push(`${label} thinking effort "${effort}" is not supported.`);
      }
    }

    const orch = normalizeOrchestrator(tier.orchestrator);
    if (orch) {
      if ((launcher && !isAgyProvider(`launcher.${launcher}`)) || (model && !isOrchestratorModelId(model))) {
        problems.push('Planner and Executor roles require an Orchestrator model.');
      }
    }

    const mode = tier.permissionMode.trim();
    if (mode && (!isValidProfileValue(mode) || !PERMISSION_MODES.includes(mode))) {
      problems.push(`${label} permission mode is invalid.`);
    }

    const speed = tier.speed.trim();
    if (!VALID_SPEEDS.includes(speed)) {
      problems.push(`Preset "${label}" has an unsupported speed "${speed}".`);
    }

    const tierDesc = tier.description.trim();
    if (unicodeScalarCount(tierDesc) > MAX_TIER_DESCRIPTION || hasControlChars(tierDesc, false)) {
      problems.push(`Preset "${label}" description must be one line of at most ${MAX_TIER_DESCRIPTION} characters.`);
    }
  }

  return problems;
}

function parseOrchestrator(raw: Object | undefined): ModelProfileOrchestratorConfig | undefined {
  const rec = asRecord(raw);
  if (Object.keys(rec).length === 0) return undefined;
  return normalizeOrchestrator({
    planner: optStr(rec, 'planner'),
    executor: optStr(rec, 'executor')
  });
}

function parseBinding(raw: Object | undefined): ModelProfileBinding {
  const rec = asRecord(raw);
  return {
    provider: optStr(rec, 'provider'),
    model: optStr(rec, 'model'),
    effort: optStr(rec, 'effort'),
    runtime: optStr(rec, 'runtime'),
    permission_mode: optStr(rec, 'permission_mode'),
    orchestrator: parseOrchestrator(rec['orchestrator'])
  };
}

function parseResolvedBinding(raw: Object | undefined): ModelProfileResolvedBinding {
  const rec = asRecord(raw);
  return {
    provider: optStr(rec, 'provider'),
    provider_name: optStr(rec, 'provider_name'),
    model: optStr(rec, 'model'),
    effort: optStr(rec, 'effort'),
    origin_label: optStr(rec, 'origin_label'),
    warning: optStr(rec, 'warning'),
    orchestrator: parseOrchestrator(rec['orchestrator'])
  };
}

function parseLauncherModels(raw: Object | undefined): ModelProfileLauncherModels {
  const rec = asRecord(raw);
  return {
    model: optStr(rec, 'model'),
    small_model: optStr(rec, 'small_model'),
    subagent_model: optStr(rec, 'subagent_model'),
    opus_model: optStr(rec, 'opus_model'),
    sonnet_model: optStr(rec, 'sonnet_model'),
    haiku_model: optStr(rec, 'haiku_model'),
    fable_model: optStr(rec, 'fable_model'),
    effort: optStr(rec, 'effort')
  };
}

function parseTierCandidate(raw: Object | undefined): ModelProfileTierCandidate {
  const rec = asRecord(raw);
  return {
    launcher: strVal(rec, 'launcher'),
    model: optStr(rec, 'model'),
    effort: optStr(rec, 'effort'),
    speed: optStr(rec, 'speed'),
    permission_mode: optStr(rec, 'permission_mode'),
    runtime: optStr(rec, 'runtime'),
    channel: optStr(rec, 'channel'),
    orchestrator: parseOrchestrator(rec['orchestrator'])
  };
}

export function parseTier(raw: Object | undefined): ModelProfileTier {
  const rec = asRecord(raw);
  const rawCandidates = rec['candidates'];
  const candidates: ModelProfileTierCandidate[] = [];
  if (Array.isArray(rawCandidates)) {
    for (const item of rawCandidates as Object[]) {
      candidates.push(parseTierCandidate(item));
    }
  }
  const aliases = strArray(rec, 'aliases');
  return {
    launcher: strVal(rec, 'launcher'),
    model: optStr(rec, 'model'),
    effort: optStr(rec, 'effort'),
    speed: optStr(rec, 'speed'),
    permission_mode: optStr(rec, 'permission_mode'),
    candidate_policy: optStr(rec, 'candidate_policy'),
    delegation_mode: optStr(rec, 'delegation_mode'),
    readonly: rec['readonly'] === true ? true : undefined,
    host: optStr(rec, 'host'),
    description: optStr(rec, 'description'),
    candidates: candidates.length > 0 ? candidates : undefined,
    aliases: aliases.length > 0 ? aliases : undefined,
    runtime: optStr(rec, 'runtime'),
    channel: optStr(rec, 'channel'),
    orchestrator: parseOrchestrator(rec['orchestrator'])
  };
}

function parseActor(raw: Object | undefined): ModelProfileActor | undefined {
  const rec = asRecord(raw);
  if (Object.keys(rec).length === 0) return undefined;
  return {
    kind: strVal(rec, 'kind'),
    name: optStr(rec, 'name')
  };
}

function parseUndo(raw: Object | undefined): ModelProfileUndo | undefined {
  const rec = asRecord(raw);
  if (Object.keys(rec).length === 0) return undefined;
  let id: string | undefined;
  const rawId = rec['id'];
  if (typeof rawId === 'string') id = rawId;
  else if (typeof rawId === 'number' && Number.isFinite(rawId)) id = String(rawId);
  return {
    id: id,
    to: optStr(rec, 'to'),
    at: optStr(rec, 'at'),
    changes: strArray(rec, 'changes'),
    redo: hasOwn(rec, 'redo') && typeof rec['redo'] === 'boolean' ? (rec['redo'] as boolean) : undefined
  };
}

function parseEvent(raw: Object | undefined): ModelProfileEvent {
  const rec = asRecord(raw);
  const changed = strArray(rec, 'changed');
  return {
    at: optStr(rec, 'at'),
    action: strVal(rec, 'action'),
    from: optStr(rec, 'from'),
    to: optStr(rec, 'to'),
    by: parseActor(rec['by']),
    changed: changed.length > 0 ? changed : undefined
  };
}

function parseProfile(raw: Object | undefined): ModelProfile | undefined {
  const rec = asRecord(raw);
  const id = strVal(rec, 'id');
  if (!id) return undefined;

  const purposesRec = asRecord(rec['purposes']);
  const purposes: Record<string, ModelProfileBinding> = {};
  for (const key of Object.keys(purposesRec)) {
    purposes[key] = parseBinding(purposesRec[key]);
  }

  const launchersRec = asRecord(rec['launchers']);
  const launchers: Record<string, ModelProfileLauncherModels> = {};
  for (const key of Object.keys(launchersRec)) {
    launchers[key] = parseLauncherModels(launchersRec[key]);
  }

  const tiersRec = asRecord(rec['tiers']);
  const tiers: Record<string, ModelProfileTier> = {};
  for (const key of Object.keys(tiersRec)) {
    tiers[key] = parseTier(tiersRec[key]);
  }

  const purposesResolvedRec = asRecord(rec['purposes_resolved']);
  const purposesResolved: Record<string, ModelProfileResolvedBinding> = {};
  for (const key of Object.keys(purposesResolvedRec)) {
    purposesResolved[key] = parseResolvedBinding(purposesResolvedRec[key]);
  }

  const tiersResolvedRec = asRecord(rec['tiers_resolved']);
  const tiersResolved: Record<string, ModelProfileResolvedBinding> = {};
  for (const key of Object.keys(tiersResolvedRec)) {
    tiersResolved[key] = parseResolvedBinding(tiersResolvedRec[key]);
  }

  return {
    id: id,
    name: strVal(rec, 'name'),
    description: optStr(rec, 'description'),
    purposes: purposes,
    launchers: launchers,
    tiers: tiers,
    purposes_resolved: purposesResolved,
    tiers_resolved: tiersResolved,
    updated_at: optStr(rec, 'updated_at'),
    active: boolVal(rec, 'active', false),
    changes: strArray(rec, 'changes')
  };
}

export function parseModelProfilesCatalog(raw: Object | undefined | null): ModelProfilesCatalog | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const rec = asRecord(raw);
  const active = strVal(rec, 'active');

  const rawProfiles = rec['profiles'];
  const profiles: ModelProfile[] = [];
  if (Array.isArray(rawProfiles)) {
    for (const item of rawProfiles as Object[]) {
      const parsed = parseProfile(item);
      if (parsed) {
        const isActive = parsed.active || (!!active && parsed.id === active);
        if (isActive !== parsed.active) {
          profiles.push({
            id: parsed.id,
            name: parsed.name,
            description: parsed.description,
            purposes: parsed.purposes,
            launchers: parsed.launchers,
            tiers: parsed.tiers,
            purposes_resolved: parsed.purposes_resolved,
            tiers_resolved: parsed.tiers_resolved,
            updated_at: parsed.updated_at,
            active: isActive,
            changes: parsed.changes
          });
        } else {
          profiles.push(parsed);
        }
      }
    }
  }

  const rawRollbacks = rec['rollbacks'];
  const rollbacks: ModelProfileUndo[] = [];
  if (Array.isArray(rawRollbacks)) {
    for (const item of rawRollbacks as Object[]) {
      const undo = parseUndo(item);
      if (undo) rollbacks.push(undo);
    }
  }

  const rawEvents = rec['events'];
  const events: ModelProfileEvent[] = [];
  if (Array.isArray(rawEvents)) {
    for (const item of rawEvents as Object[]) {
      events.push(parseEvent(item));
    }
  }

  return {
    revision: numVal(rec, 'revision', 0),
    active: active,
    at: optStr(rec, 'at'),
    by: parseActor(rec['by']),
    rollback: parseUndo(rec['rollback']),
    rollbacks: rollbacks,
    profiles: profiles,
    events: events
  };
}

export function computeApplyDrift(target: ModelProfile, active?: ModelProfile): ProfileApplyDrift {
  const targetChanges = target.changes.slice();
  const switchingFromOther = active !== undefined && active.id !== target.id;
  const activeDrift = switchingFromOther ? active.changes.slice() : [];
  const hasActiveDrift = activeDrift.length > 0;
  return {
    targetChanges: targetChanges,
    activeDrift: activeDrift,
    hasDrift: targetChanges.length > 0 || hasActiveDrift,
    hasActiveDrift: hasActiveDrift,
    canCaptureActiveFirst: switchingFromOther
  };
}

export function shouldConfirmApply(target: ModelProfile, active?: ModelProfile): boolean {
  return computeApplyDrift(target, active).hasDrift;
}

export function categoryIdsForProfile(
  profile: ModelProfile,
  catalogPurposeIds: readonly string[] = []
): string[] {
  const ordered = MODEL_CATEGORY_IDS.slice();
  for (const id of catalogPurposeIds) {
    if (MODEL_CATEGORY_IDS.includes(id) && !ordered.includes(id)) {
      ordered.push(id);
    }
  }
  const extraKeys = Object.keys(profile.purposes).sort();
  for (const id of extraKeys) {
    if (!ordered.includes(id)) ordered.push(id);
  }
  return ordered;
}

export interface SortedPurposeEntry {
  readonly id: string;
  readonly binding: ModelProfileBinding;
}

export function sortedPurposesOfProfile(profile: ModelProfile): SortedPurposeEntry[] {
  const keys = Object.keys(profile.purposes).sort((a: string, b: string): number => {
    const ia = MODEL_CATEGORY_IDS.indexOf(a);
    const ib = MODEL_CATEGORY_IDS.indexOf(b);
    const rankA = ia >= 0 ? ia : Number.MAX_SAFE_INTEGER;
    const rankB = ib >= 0 ? ib : Number.MAX_SAFE_INTEGER;
    if (rankA !== rankB) return rankA - rankB;
    return a < b ? -1 : a > b ? 1 : 0;
  });
  return keys.map((id: string): SortedPurposeEntry => ({ id: id, binding: profile.purposes[id] }));
}

export function profileToDraft(
  profile: ModelProfile,
  catalogPurposeIds: readonly string[] = []
): ModelProfileDraft {
  const order = categoryIdsForProfile(profile, catalogPurposeIds);
  const purposes: Record<string, ModelProfilePurposeDraft> = {};
  for (const id of order) {
    if (Object.prototype.hasOwnProperty.call(profile.purposes, id)) {
      const binding = profile.purposes[id];
      purposes[id] = {
        included: true,
        provider: binding.provider || '',
        model: binding.model || '',
        effort: binding.effort || '',
        permissionMode: binding.permission_mode || '',
        orchestrator: normalizeOrchestrator(binding.orchestrator)
      };
    } else {
      purposes[id] = {
        included: false,
        provider: '',
        model: '',
        effort: '',
        permissionMode: '',
        orchestrator: undefined
      };
    }
  }

  const launchers: Record<string, ModelProfileLauncherModels> = {};
  for (const key of Object.keys(profile.launchers)) {
    const src = profile.launchers[key];
    launchers[key] = {
      model: src.model,
      small_model: src.small_model,
      subagent_model: src.subagent_model,
      opus_model: src.opus_model,
      sonnet_model: src.sonnet_model,
      haiku_model: src.haiku_model,
      fable_model: src.fable_model,
      effort: src.effort
    };
  }

  const tierNames = Object.keys(profile.tiers).sort();
  const tiers: ModelProfileTierDraft[] = tierNames.map((tierName: string, index: number): ModelProfileTierDraft => {
    const tier = profile.tiers[tierName];
    return {
      id: `tier-${index}-${tierName}`,
      originalName: tierName,
      originalModel: tier.model || '',
      name: tierName,
      launcher: tier.launcher || '',
      model: tier.model || '',
      effort: tier.effort || '',
      permissionMode: tier.permission_mode || '',
      speed: tier.speed === 'standard' ? '' : (tier.speed || ''),
      description: tier.description || '',
      orchestrator: normalizeOrchestrator(tier.orchestrator)
    };
  });

  return {
    name: profile.name,
    description: profile.description || '',
    purposeOrder: order,
    purposes: purposes,
    launchers: launchers,
    tiers: tiers
  };
}

export interface LauncherFieldEntry {
  readonly field: string;
  readonly value: string;
}

export function launcherModelsEntries(m: ModelProfileLauncherModels): LauncherFieldEntry[] {
  const entries: LauncherFieldEntry[] = [];
  if (m.model !== undefined) entries.push({ field: 'model', value: m.model });
  if (m.small_model !== undefined) entries.push({ field: 'small_model', value: m.small_model });
  if (m.subagent_model !== undefined) entries.push({ field: 'subagent_model', value: m.subagent_model });
  if (m.opus_model !== undefined) entries.push({ field: 'opus_model', value: m.opus_model });
  if (m.sonnet_model !== undefined) entries.push({ field: 'sonnet_model', value: m.sonnet_model });
  if (m.haiku_model !== undefined) entries.push({ field: 'haiku_model', value: m.haiku_model });
  if (m.fable_model !== undefined) entries.push({ field: 'fable_model', value: m.fable_model });
  if (m.effort !== undefined) entries.push({ field: 'effort', value: m.effort });
  return entries;
}

export function launcherModelsValue(m: ModelProfileLauncherModels, field: string): string | undefined {
  switch (field) {
    case 'model': return m.model;
    case 'small_model': return m.small_model;
    case 'subagent_model': return m.subagent_model;
    case 'opus_model': return m.opus_model;
    case 'sonnet_model': return m.sonnet_model;
    case 'haiku_model': return m.haiku_model;
    case 'fable_model': return m.fable_model;
    case 'effort': return m.effort;
    default: return undefined;
  }
}

function encodeLauncherModels(m: ModelProfileLauncherModels): Record<string, Object> | undefined {
  const out: Record<string, Object> = {};
  let hasAny = false;
  for (const entry of launcherModelsEntries(m)) {
    if (FORBIDDEN_CREDENTIAL_KEYS.includes(entry.field)) continue;
    out[entry.field] = entry.value;
    hasAny = true;
  }
  return hasAny ? out : undefined;
}

function sanitizeNoCredentials(obj: Record<string, Object>): Record<string, Object> {
  const clean: Record<string, Object> = {};
  for (const key of Object.keys(obj)) {
    if (FORBIDDEN_CREDENTIAL_KEYS.includes(key)) continue;
    const val = obj[key];
    if (val !== null && typeof val === 'object' && !Array.isArray(val)) {
      clean[key] = sanitizeNoCredentials(val as Record<string, Object>);
    } else {
      clean[key] = val;
    }
  }
  return clean;
}

export function draftToSaveInput(draft: ModelProfileDraft, revision: number): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['revision'] = revision;
  payload['name'] = draft.name.trim();
  const trimmedDesc = draft.description.trim();
  if (trimmedDesc.length > 0) {
    payload['description'] = trimmedDesc;
  }

  const purposesOut: Record<string, Object> = {};
  let hasPurposes = false;
  for (const id of draft.purposeOrder) {
    const entry = draft.purposes[id];
    if (!entry || !entry.included) continue;
    const bindingOut: Record<string, Object> = {};
    const provider = trimOrUndefined(entry.provider);
    const modelId = trimOrUndefined(entry.model);
    const isOrch = isOrchestratorModelId(modelId);
    const effort = isOrch ? undefined : trimOrUndefined(entry.effort);
    const permissionMode = trimOrUndefined(entry.permissionMode);
    const orch = isOrch || modelId === undefined ? normalizeOrchestrator(entry.orchestrator) : undefined;
    if (provider !== undefined) bindingOut['provider'] = provider;
    if (modelId !== undefined) bindingOut['model'] = modelId;
    if (effort !== undefined) bindingOut['effort'] = effort;
    if (orch !== undefined) {
      const orchObj: Record<string, Object> = {};
      if (orch.planner !== undefined) orchObj['planner'] = orch.planner;
      if (orch.executor !== undefined) orchObj['executor'] = orch.executor;
      bindingOut['orchestrator'] = orchObj;
    }
    if (permissionMode !== undefined) bindingOut['permission_mode'] = permissionMode;
    purposesOut[id] = bindingOut;
    hasPurposes = true;
  }
  if (hasPurposes) {
    payload['purposes'] = purposesOut;
  }

  const launchersOut: Record<string, Object> = {};
  let hasLaunchers = false;
  for (const name of Object.keys(draft.launchers).sort()) {
    const encoded = encodeLauncherModels(draft.launchers[name]);
    if (encoded) {
      launchersOut[name] = encoded;
      hasLaunchers = true;
    }
  }
  if (hasLaunchers) {
    payload['launchers'] = launchersOut;
  }

  const tiersOut: Record<string, Object> = {};
  let hasTiers = false;
  for (const entry of draft.tiers) {
    const tierName = trimOrUndefined(entry.name);
    if (!tierName) continue;
    const tierObj: Record<string, Object> = {};
    tierObj['launcher'] = entry.launcher.trim();
    const tierModel = trimOrUndefined(entry.model);
    const tierIsOrch = isOrchestratorModelId(tierModel);
    const tierEffort = tierIsOrch ? undefined : trimOrUndefined(entry.effort);
    const tierSpeed = trimOrUndefined(entry.speed);
    const tierMode = trimOrUndefined(entry.permissionMode);
    const tierDesc = trimOrUndefined(entry.description);
    const tierOrch = tierIsOrch || tierModel === undefined ? normalizeOrchestrator(entry.orchestrator) : undefined;
    if (tierModel !== undefined) tierObj['model'] = tierModel;
    if (tierEffort !== undefined) tierObj['effort'] = tierEffort;
    if (tierOrch !== undefined) {
      const orchObj: Record<string, Object> = {};
      if (tierOrch.planner !== undefined) orchObj['planner'] = tierOrch.planner;
      if (tierOrch.executor !== undefined) orchObj['executor'] = tierOrch.executor;
      tierObj['orchestrator'] = orchObj;
    }
    if (tierSpeed !== undefined && tierSpeed !== 'standard') {
      tierObj['speed'] = tierSpeed;
    }
    if (tierMode !== undefined) tierObj['permission_mode'] = tierMode;
    if (tierDesc !== undefined) tierObj['description'] = tierDesc;
    tiersOut[tierName] = tierObj;
    hasTiers = true;
  }
  if (hasTiers) {
    payload['tiers'] = tiersOut;
  }

  return sanitizeNoCredentials(payload);
}

export function isDraftDirty(draft: ModelProfileDraft, original: ModelProfileDraft): boolean {
  return JSON.stringify(draftToSaveInput(draft, 0)) !== JSON.stringify(draftToSaveInput(original, 0));
}

export function buildCaptureInput(
  revision: number,
  name: string,
  description?: string
): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['revision'] = revision;
  payload['name'] = name.trim();
  const trimmedDesc = trimOrUndefined(description);
  if (trimmedDesc !== undefined) {
    payload['description'] = trimmedDesc;
  }
  payload['capture'] = true;
  payload['pin_resolved'] = true;
  return sanitizeNoCredentials(payload);
}

export function parseProfileChange(
  change: string,
  knownPurposeIds: readonly string[] = []
): ParsedProfileChange {
  if (MODEL_CATEGORY_IDS.includes(change) || knownPurposeIds.includes(change)) {
    return { kind: 'purpose', id: change, raw: change };
  }
  const dot = change.lastIndexOf('.');
  if (dot > 0) {
    const field = change.slice(dot + 1);
    if (LAUNCHER_MODEL_FIELDS.includes(field)) {
      return {
        kind: 'launcher',
        launcher: change.slice(0, dot),
        field: field,
        raw: change
      };
    }
  }
  return { kind: 'other', raw: change };
}

export function hubSupportsPermissionMode(purposes: readonly ModelPurposeInfo[]): boolean {
  const launcherPurposes = purposes.filter((p: ModelPurposeInfo) => p.kind === 'launcher' && p.fields !== undefined);
  if (launcherPurposes.length === 0) return true;
  return launcherPurposes.some((p: ModelPurposeInfo) => (p.fields || []).includes('permission_mode'));
}

export function showsPurposePermissionMode(
  purposeId: string,
  currentValue: string,
  catalogPurpose: ModelPurposeInfo | undefined,
  supportsPermissionMode: boolean
): boolean {
  const isLauncher = catalogPurpose?.kind === 'launcher' || purposeId === 'assistant' || purposeId === 'agent.new';
  if (!isLauncher) return false;
  if (currentValue.trim().length > 0) return true;
  if (catalogPurpose && catalogPurpose.fields !== undefined) {
    return catalogPurpose.fields.includes('permission_mode');
  }
  return supportsPermissionMode;
}

export function showsTierPermissionMode(
  currentValue: string,
  supportsPermissionMode: boolean
): boolean {
  return supportsPermissionMode || currentValue.trim().length > 0;
}

export function purposeLabel(id: string, purposes: readonly ModelPurposeInfo[] = []): string {
  const found = purposes.find((p: ModelPurposeInfo) => p.id === id);
  const name = trimOrUndefined(found?.name);
  if (name) return name;
  switch (id) {
    case 'assistant': return 'Main Chat';
    case 'agent.new': return 'Agents';
    case 'kb': return 'Information Processing';
    case 'inbox.triage': return 'Inbox Screening';
    case 'agent.delegate': return "Answering Agents' Questions";
    case 'translate': return 'Translation';
    default: return id;
  }
}

export function launcherFieldLabel(field: string): string {
  switch (field) {
    case 'model': return 'Default Model';
    case 'small_model': return 'Small Model';
    case 'subagent_model': return 'Subagent Model';
    case 'opus_model': return 'Opus Alias';
    case 'sonnet_model': return 'Sonnet Alias';
    case 'haiku_model': return 'Haiku Alias';
    case 'fable_model': return 'Fable Alias';
    case 'effort': return 'Thinking Effort';
    default: return field;
  }
}

export function providerDisplayName(providerId: string, providers: readonly ModelProviderInfo[] = []): string {
  const found = providers.find((p: ModelProviderInfo) => p.id === providerId);
  return found && found.name ? found.name : providerId;
}

export function launcherDisplayName(launcher: string, providers: readonly ModelProviderInfo[] = []): string {
  const found = providers.find((p: ModelProviderInfo) => p.id === `launcher.${launcher}`);
  return found && found.name ? found.name : launcher;
}

export function purposeSummary(
  binding: ModelProfileBinding,
  providers: readonly ModelProviderInfo[] = [],
  resolved?: ModelProfileResolvedBinding
): string {
  const resolvedProvider = trimOrUndefined(resolved?.provider_name) ||
    (trimOrUndefined(resolved?.provider) ? providerDisplayName(resolved!.provider!, providers) : undefined);
  const rawModel = trimOrUndefined(binding.model) || trimOrUndefined(resolved?.model);
  const isOrch = isOrchestratorModelId(rawModel);
  const resolvedModel = trimOrUndefined(resolved?.model);
  const resolvedEffort = isOrch ? undefined : trimOrUndefined(resolved?.effort);
  const resolvedDetail = [resolvedProvider, resolvedModel, resolvedEffort]
    .filter((v: string | undefined): boolean => !!v)
    .join(' · ');

  const pid = trimOrUndefined(binding.provider);
  if (pid) {
    return [
      providerDisplayName(pid, providers),
      trimOrUndefined(binding.model) || resolvedModel,
      isOrch ? undefined : (trimOrUndefined(binding.effort) || resolvedEffort),
      trimOrUndefined(binding.permission_mode)
    ].filter((v: string | undefined): boolean => !!v).join(' · ');
  }

  const followLabel = resolvedDetail ? `Follow default (${resolvedDetail})` : 'Follow default';
  return [
    followLabel,
    trimOrUndefined(binding.model),
    isOrch ? undefined : trimOrUndefined(binding.effort),
    trimOrUndefined(binding.permission_mode)
  ].filter((v: string | undefined): boolean => !!v).join(' · ');
}

export function tierRunsSummary(
  tier: ModelProfileTier,
  providers: readonly ModelProviderInfo[] = [],
  resolved?: ModelProfileResolvedBinding
): string {
  const speed = trimOrUndefined(tier.speed);
  const speedLabel = speed === 'fast' ? 'Fast' : speed === 'ultrafast' ? 'Ultra Fast' : undefined;
  const rawModel = trimOrUndefined(tier.model) || trimOrUndefined(resolved?.model);
  const isOrch = isOrchestratorModelId(rawModel);
  return [
    trimOrUndefined(tier.launcher) ? launcherDisplayName(tier.launcher.trim(), providers) : undefined,
    trimOrUndefined(tier.model) || trimOrUndefined(resolved?.model),
    isOrch ? undefined : (trimOrUndefined(tier.effort) || trimOrUndefined(resolved?.effort)),
    trimOrUndefined(tier.permission_mode),
    speedLabel
  ].filter((v: string | undefined): boolean => !!v).join(' · ');
}

/** Non-default role policies a settings row marks, using stable tokens the UI localizes. */
export function tierPolicyTags(tier: ModelProfileTier): string[] {
  const tags: string[] = [];
  if (tier.readonly === true) tags.push('readonly');
  if (tier.delegation_mode === 'always') tags.push('always');
  if (tier.candidate_policy === 'ordered' && (tier.candidates?.length ?? 0) > 1) tags.push('ordered');
  return tags;
}

export function describeProfileChange(
  change: string,
  profile?: ModelProfile,
  purposes: readonly ModelPurposeInfo[] = [],
  providers: readonly ModelProviderInfo[] = []
): DescribedProfileChange {
  const knownIds = purposes.map((p: ModelPurposeInfo) => p.id);
  const parsed = parseProfileChange(change, knownIds);
  if (parsed.kind === 'purpose' && parsed.id) {
    const label = purposeLabel(parsed.id, purposes);
    const binding = profile ? profile.purposes[parsed.id] : undefined;
    const target = binding ? purposeSummary(binding, providers) : undefined;
    return { id: change, label: label, target: target };
  }
  if (parsed.kind === 'launcher' && parsed.launcher && parsed.field) {
    const label = `${launcherDisplayName(parsed.launcher, providers)} · ${launcherFieldLabel(parsed.field)}`;
    const launcherObj = profile ? profile.launchers[parsed.launcher] : undefined;
    const raw = launcherObj ? launcherModelsValue(launcherObj, parsed.field) : undefined;
    let target: string | undefined;
    if (raw !== undefined) {
      target = raw === '' ? 'Clear (use default)' : raw;
    }
    return { id: change, label: label, target: target };
  }
  return { id: change, label: parsed.raw, target: undefined };
}

export function candidateProvidersForPurpose(
  purposeId: string,
  purposes: readonly ModelPurposeInfo[],
  providers: readonly ModelProviderInfo[],
  currentProvider: string
): ModelProviderInfo[] {
  const purpose = purposes.find((p: ModelPurposeInfo) => p.id === purposeId);
  return providers.filter((provider: ModelProviderInfo): boolean => {
    if (provider.hidden === true && provider.id !== currentProvider) return false;
    if (purpose && purpose.provider_ids) {
      return purpose.provider_ids.includes(provider.id) || provider.id === currentProvider;
    }
    if (purpose && purpose.kind) {
      return provider.kind === purpose.kind || provider.id === currentProvider;
    }
    return true;
  });
}
