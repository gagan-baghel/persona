import {
  isValidTierName,
  MAX_TIERS,
  MAX_TIER_DESCRIPTION,
  parseTier,
  trimOrUndefined,
  unicodeScalarCount
} from './ModelProfiles.ts';
import type { ModelProfileTier, ModelProfileTierCandidate } from './ModelProfiles.ts';

export const SUPERVISE_ROLE = 'supervise';
export const MAX_ROLE_CANDIDATES = 6;

const ROLE_PATH = '/api/v1/model-roles';
const MAX_DISPLAY_NAME = 80;
const MAX_PROMPT = 2000;

export type CollaborationRoleKind = 'worker' | 'system' | 'unknown';

export interface CollaborationRole extends ModelProfileTier {
  readonly id: string;
  readonly displayName: string;
  readonly kind: CollaborationRoleKind;
  readonly builtIn: boolean;
  readonly inherited: boolean;
  readonly prompt: string;
  readonly resolvedProviderId: string;
  readonly resolvedProvider: string;
  readonly resolvedModel: string;
  readonly resolvedEffort: string;
}

export interface CollaborationRoleCatalog {
  readonly revision: number;
  readonly roles: CollaborationRole[];
  readonly defaultRole?: string;
  // An empty string still announces support. Older hubs omit the field.
  readonly effectiveDefaultRole?: string;
}

export interface CollaborationRoleDraft {
  readonly handle: string;
  readonly displayName: string;
  readonly description: string;
  readonly prompt: string;
  readonly inherit: boolean;
  readonly candidates: ModelProfileTierCandidate[];
  readonly candidatePolicy: string;
  readonly delegationMode: string;
  readonly readonly: boolean;
}

export interface CollaborationRoleInput {
  readonly revision: number;
  readonly previousId: string;
  readonly makeDefault?: boolean;
  readonly displayName: string;
  readonly description: string;
  readonly prompt: string;
  readonly inherit: boolean;
  readonly candidates: ModelProfileTierCandidate[];
  readonly candidatePolicy: string;
  readonly delegationMode: string;
  readonly readonly: boolean;
  readonly system: boolean;
}

export type RoleDelegationMode = 'prefer' | 'always';
export type RoleFallbackPolicy = 'pace' | 'ordered';
export type FallbackDiversityIssue = 'source' | 'model';

export type CollaborationRoleTransport = (
  path: string, method: string, body?: Record<string, Object>, manager?: string
) => Promise<Record<string, Object>>;

function record(value: Object | undefined): Record<string, Object> | null {
  return value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, Object> : null;
}

function field(row: Record<string, Object> | null, key: string): string {
  const value = row?.[key];
  return typeof value === 'string' ? value : '';
}

export function parseCollaborationRoleCatalog(raw: Record<string, Object>): CollaborationRoleCatalog | null {
  const revision = raw['revision'];
  const rows = record(raw['roles']);
  if (typeof revision !== 'number' || !Number.isSafeInteger(revision) || revision < 0 || !rows) return null;
  const roles: CollaborationRole[] = [];
  for (const id of Object.keys(rows).sort()) {
    const row = record(rows[id]);
    if (!row || !isValidTierName(id)) continue;
    const tier = parseTier(row);
    const resolved = record(row['effective_resolved']);
    const builtIn = id === SUPERVISE_ROLE || row['built_in'] === true;
    const rawKind = row['role_kind'];
    // Older hubs identify the reserved role with built_in or its stable handle.
    const kind: CollaborationRoleKind = rawKind === undefined || rawKind === null
      ? (builtIn ? 'system' : 'worker')
      : rawKind === 'worker' ? 'worker' : rawKind === 'system' ? 'system' : 'unknown';
    roles.push({
      id: id,
      launcher: tier.launcher,
      model: tier.model,
      effort: tier.effort,
      speed: tier.speed,
      permission_mode: tier.permission_mode,
      candidate_policy: tier.candidate_policy,
      delegation_mode: tier.delegation_mode,
      readonly: tier.readonly,
      host: tier.host,
      description: tier.description,
      candidates: tier.candidates,
      aliases: tier.aliases,
      runtime: tier.runtime,
      channel: tier.channel,
      orchestrator: tier.orchestrator,
      displayName: field(row, 'display_name').trim(),
      kind: kind,
      builtIn: builtIn,
      inherited: row['inherited'] === true,
      prompt: field(row, 'prompt'),
      resolvedProviderId: field(resolved, 'provider'),
      resolvedProvider: field(resolved, 'provider_name'),
      resolvedModel: field(resolved, 'model_name') || field(resolved, 'model'),
      resolvedEffort: field(resolved, 'effort')
    });
  }
  const configured = raw['default_role'];
  const effective = raw['effective_default_role'];
  return {
    revision: revision,
    roles: roles.sort((a: CollaborationRole, b: CollaborationRole): number => Number(b.builtIn) - Number(a.builtIn)),
    defaultRole: typeof configured === 'string' && isValidTierName(configured) ? configured : undefined,
    effectiveDefaultRole: typeof effective === 'string' && (effective === '' || isValidTierName(effective))
      ? effective : undefined
  };
}

export function collaborationRoleDispatchSupported(
  labsEnabled: boolean, catalog: CollaborationRoleCatalog | null
): boolean {
  return labsEnabled && catalog?.effectiveDefaultRole !== undefined;
}

export function modelRoleSummary(role: CollaborationRole): string {
  return [role.resolvedProvider || role.launcher || role.runtime, role.resolvedModel || role.model]
    .filter((value: string | undefined): boolean => Boolean(value)).join(' · ');
}

/** The role's delegation mode; an absent or unknown stored value is the default "prefer". */
export function roleDelegationMode(role?: Pick<ModelProfileTier, 'delegation_mode'>): RoleDelegationMode {
  return role?.delegation_mode === 'always' ? 'always' : 'prefer';
}

/** The fallback policy the editor should show; an absent value is the default quota-aware "pace". */
export function roleFallbackPolicy(role?: Pick<ModelProfileTier, 'candidate_policy'>): RoleFallbackPolicy {
  return role?.candidate_policy === 'ordered' ? 'ordered' : 'pace';
}

/**
 * Whether a fallback chain shares one point of failure: every candidate on the same source, or every named model
 * identical. It is advisory only: a shared-source chain can still be saved.
 */
export function fallbackDiversityIssue(
  candidates: readonly Pick<ModelProfileTierCandidate, 'launcher' | 'model'>[]
): FallbackDiversityIssue | undefined {
  const filled = candidates.filter((candidate: Pick<ModelProfileTierCandidate, 'launcher' | 'model'>): boolean =>
    Boolean(candidate.launcher || candidate.model));
  if (filled.length < 2) return undefined;
  const launchers = new Set<string>(filled.map((candidate: Pick<ModelProfileTierCandidate, 'launcher' | 'model'>): string =>
    candidate.launcher).filter((launcher: string): boolean => Boolean(launcher)));
  if (launchers.size === 1) return 'source';
  const models = filled.map((candidate: Pick<ModelProfileTierCandidate, 'launcher' | 'model'>): string =>
    (candidate.model || '').trim()).filter((model: string): boolean => Boolean(model));
  if (models.length === filled.length && new Set<string>(models).size === 1) return 'model';
  return undefined;
}

export function findCollaborationRole(
  handle: string, catalog: CollaborationRoleCatalog | null
): CollaborationRole | undefined {
  const name = handle.trim().replace(/^@/, '').toLowerCase();
  if (!name || !catalog) return undefined;
  return catalog.roles.find((role: CollaborationRole): boolean => role.id.toLowerCase() === name ||
    Boolean(role.aliases?.some((alias: string): boolean => alias.replace(/^@/, '').toLowerCase() === name)));
}

/**
 * The label a role card shows: the recorded display name, then the owning Assistant's catalog, then the handle.
 * An empty string means the attempt carried no role identity and keeps the generic collaborator label.
 */
export function collaborationRoleLabel(
  handle: string, presetDisplayName: string, catalog: CollaborationRoleCatalog | null, builtInName: string = ''
): string {
  const recorded = presetDisplayName.trim();
  if (recorded) return recorded;
  const role = findCollaborationRole(handle, catalog);
  if (role?.displayName) return role.displayName;
  if (builtInName.trim()) return builtInName.trim();
  const name = handle.trim().replace(/^@/, '');
  return name ? '@' + name : '';
}

export function canAddCollaborationRole(catalog: CollaborationRoleCatalog): boolean {
  return catalog.roles.filter((role: CollaborationRole): boolean => isDispatchRole(role)).length < MAX_TIERS;
}

export function isDispatchRole(role: CollaborationRole): boolean {
  return role.kind === 'worker' && role.id !== SUPERVISE_ROLE;
}

export function canDeleteCollaborationRole(role: CollaborationRole): boolean {
  return isDispatchRole(role) && !role.builtIn;
}

export function roleHandle(text: string): string {
  return text.trim().replace(/^@/, '');
}

export function collaborationRoleDraft(role?: CollaborationRole): CollaborationRoleDraft {
  const primary: ModelProfileTierCandidate = {
    launcher: role?.launcher || '',
    model: role?.model,
    effort: role?.effort,
    speed: role?.speed,
    permission_mode: role?.permission_mode,
    runtime: role?.runtime,
    channel: role?.channel,
    orchestrator: role?.orchestrator
  };
  return {
    handle: role?.id || '',
    displayName: role?.displayName || '',
    description: role?.description || '',
    prompt: role?.prompt || '',
    inherit: role?.inherited === true,
    candidates: role?.candidates?.length ? role.candidates.slice() : [primary],
    candidatePolicy: roleFallbackPolicy(role),
    delegationMode: roleDelegationMode(role),
    readonly: role?.readonly === true
  };
}

export function collaborationRoleProblem(
  draft: CollaborationRoleDraft, catalog: CollaborationRoleCatalog, previousId: string
): string {
  const id = roleHandle(draft.handle);
  if (!isValidTierName(id)) return 'collaboration_role_handle_invalid';
  const previous = catalog.roles.find((role: CollaborationRole): boolean => role.id === previousId);
  if (id !== previousId && (id === SUPERVISE_ROLE || (previous && !canDeleteCollaborationRole(previous)) ||
    catalog.roles.some((role: CollaborationRole): boolean => role.id === id || Boolean(role.aliases?.includes(id))))) {
    return 'collaboration_role_handle_taken';
  }
  if (!previousId && !canAddCollaborationRole(catalog)) return 'collaboration_role_limit';
  const displayName = draft.displayName.trim();
  if (unicodeScalarCount(displayName) > MAX_DISPLAY_NAME || /[\r\n\t\x00]/.test(displayName)) {
    return 'collaboration_role_display_name_invalid';
  }
  const description = draft.description.trim();
  if (unicodeScalarCount(description) > MAX_TIER_DESCRIPTION || /[\r\n\x00]/.test(description)) {
    return 'collaboration_role_description_invalid';
  }
  const prompt = draft.prompt.trim();
  if (unicodeScalarCount(prompt) > MAX_PROMPT || prompt.includes('\x00')) return 'collaboration_role_prompt_invalid';
  if (draft.inherit && id === SUPERVISE_ROLE) return '';
  if (!draft.candidates.length || draft.candidates.some((candidate: ModelProfileTierCandidate): boolean =>
    !candidate.launcher && !candidate.runtime && !candidate.channel)) return 'collaboration_role_choose_runtime';
  if (draft.candidates.length > MAX_ROLE_CANDIDATES) return 'collaboration_role_candidate_limit';
  // A read-only role is a hard boundary: a write permission would be refused by the hub, so say so before saving.
  if (draft.readonly && draft.candidates.some((candidate: ModelProfileTierCandidate): boolean => {
    const mode = (candidate.permission_mode || '').trim();
    return !!mode && mode !== 'plan' && mode !== 'readonly';
  })) return 'collaboration_role_readonly_permission';
  return '';
}

function candidateBody(candidate: ModelProfileTierCandidate): Record<string, Object> {
  const body: Record<string, Object> = { launcher: candidate.launcher };
  const fields: string[] = ['model', 'effort', 'speed', 'permission_mode', 'runtime', 'channel'];
  const values: (string | undefined)[] = [
    trimOrUndefined(candidate.model), candidate.effort,
    candidate.speed === 'standard' ? undefined : candidate.speed,
    candidate.permission_mode, candidate.runtime, candidate.channel
  ];
  values.forEach((value: string | undefined, index: number): void => {
    if (value) body[fields[index]] = value;
  });
  if (candidate.orchestrator) body['orchestrator'] = candidate.orchestrator;
  return body;
}

function requireCatalog(raw: Record<string, Object>): CollaborationRoleCatalog {
  const catalog = parseCollaborationRoleCatalog(raw);
  if (!catalog) throw new Error('collaboration_role_invalid_response');
  return catalog;
}

export async function readCollaborationRoles(
  transport: CollaborationRoleTransport, manager: string
): Promise<CollaborationRoleCatalog> {
  return requireCatalog(await transport(ROLE_PATH, 'GET', undefined, manager));
}

/**
 * A read-only role: the primary setup runs with Plan, and a fallback keeps only a read-only permission. A hidden
 * write mode never reaches the hub where it would be refused.
 */
export function readonlyCandidates(candidates: ModelProfileTierCandidate[]): ModelProfileTierCandidate[] {
  return candidates.map((candidate: ModelProfileTierCandidate, index: number): ModelProfileTierCandidate => {
    const mode = (candidate.permission_mode || '').trim();
    return {
      launcher: candidate.launcher,
      model: candidate.model,
      effort: candidate.effort,
      speed: candidate.speed,
      permission_mode: index === 0 ? (mode === 'readonly' ? 'readonly' : 'plan') :
        (mode === 'plan' || mode === 'readonly' ? mode : undefined),
      runtime: candidate.runtime,
      channel: candidate.channel,
      orchestrator: candidate.orchestrator
    };
  });
}

export async function saveCollaborationRole(
  transport: CollaborationRoleTransport, manager: string, id: string, input: CollaborationRoleInput
): Promise<CollaborationRoleCatalog> {
  const inherited = id === SUPERVISE_ROLE && input.inherit;
  const candidates = input.readonly ? readonlyCandidates(input.candidates) : input.candidates;
  const primary = candidates[0];
  if (!inherited && !primary) throw new Error('collaboration_role_choose_runtime');
  const body: Record<string, Object> = inherited ? { launcher: '', inherit: true } : candidateBody(primary);
  body['revision'] = input.revision;
  if (id !== SUPERVISE_ROLE && input.makeDefault !== undefined) body['default'] = input.makeDefault;
  body['display_name'] = input.displayName.trim();
  body['description'] = input.description.trim();
  body['prompt'] = input.prompt.trim();
  if (input.previousId && input.previousId !== id) body['previous_id'] = input.previousId;
  // System roles (supervise) never carry a delegation or read-only policy; the hub refuses both.
  const policy = !inherited && !input.system && id !== SUPERVISE_ROLE;
  if (policy) {
    body['delegation_mode'] = input.delegationMode === 'always' ? 'always' : '';
    body['readonly'] = input.readonly === true;
    if (candidates.length > 1) {
      body['candidate_policy'] = input.candidatePolicy === 'ordered' ? 'ordered' : 'pace';
    }
  }
  if (!inherited && candidates.length > 1) {
    body['candidates'] = candidates.map((candidate: ModelProfileTierCandidate): Record<string, Object> =>
      candidateBody(candidate));
  }
  return requireCatalog(await transport(ROLE_PATH + '/' + encodeURIComponent(id), 'PUT', body, manager));
}

export async function deleteCollaborationRole(
  transport: CollaborationRoleTransport, manager: string, id: string, revision: number
): Promise<CollaborationRoleCatalog> {
  if (id === SUPERVISE_ROLE) throw new Error('collaboration_role_builtin');
  const path = ROLE_PATH + '/' + encodeURIComponent(id) + '?revision=' + String(revision);
  return requireCatalog(await transport(path, 'DELETE', undefined, manager));
}
