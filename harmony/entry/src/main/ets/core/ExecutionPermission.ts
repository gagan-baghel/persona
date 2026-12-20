/**
 * Shared pure-TypeScript execution permission logic for HarmonyOS.
 * Matches server/internal/assistantwire/plan_permissions.go and TodoViewWire.ets.
 */

export const TASK_PLAN_PERMISSION_PREVIEW_FEATURE = 'permissions.task-plan-preview';
export const STANDARD_AGENT_PERMISSION_MODES: string[] = ['default', 'auto', 'bypassPermissions'];
export const SUPERVISION_SCOPES: string[] = ['main_only', 'supervised', 'all', 'off'];

export interface TaskPermissionPreview {
  requested: string;
  effective: string;
  source: string;
  reason: string;
  revision: string;
  allowedModes: string[];
  machine: string;
  roleHandle: string;
  roleLabel: string;
  workspace: string;
  launcher: string;
  host: string;
  agent: string;
  model: string;
}

export interface PlanPermissionReview {
  permissions: TaskPermissionPreview[];
  readyCount: number;
  blockedCount: number;
}

export interface ExecutionPermissionOffer {
  revision: string;
  roleHandle: string;
  roleLabel: string;
  machine: string;
  agent: string;
  launcher: string;
  host: string;
  mode: string;
  source: string;
  allowedModes: string[];
  reason: string;
  workspace: string;
}

export interface ExecutionPermissionChoice {
  effectiveMode: string;
  selectedMode: string;
  source: string;
  roleLabel: string;
  runtimeLine: string;
  workspace: string;
  allowedModes: string[];
  reason: string;
  revision: string;
  canFallbackToDefault: boolean;
  isBlocked: boolean;
  isAdjusted: boolean;
  canAdjust: boolean;
}

function asRecord(raw: Object | null | undefined): Record<string, Object> | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw as Record<string, Object>;
}

function str(obj: Record<string, Object> | null, key: string): string {
  if (!obj) return '';
  const value = obj[key];
  return typeof value === 'string' ? value : '';
}

function strList(obj: Record<string, Object> | null, key: string): string[] {
  if (!obj) return [];
  const value = obj[key];
  if (!Array.isArray(value)) return [];
  const out: string[] = [];
  for (const item of value as Object[]) {
    if (typeof item === 'string' && item.trim()) out.push(item.trim());
  }
  return out;
}

function num(obj: Record<string, Object> | null, key: string): number {
  if (!obj) return 0;
  const value = obj[key];
  return typeof value === 'number' && Number.isFinite(value) ? value : 0;
}

export function parseTaskPermissionPreview(raw: Object | null | undefined): TaskPermissionPreview {
  const obj = asRecord(raw);
  return {
    requested: str(obj, 'requested'),
    effective: str(obj, 'effective'),
    source: str(obj, 'source'),
    reason: str(obj, 'reason'),
    revision: str(obj, 'revision'),
    allowedModes: strList(obj, 'allowed_modes'),
    machine: str(obj, 'machine'),
    roleHandle: str(obj, 'role_id'),
    roleLabel: str(obj, 'role'),
    workspace: str(obj, 'workspace'),
    launcher: str(obj, 'launcher'),
    host: str(obj, 'host'),
    agent: str(obj, 'agent'),
    model: str(obj, 'model')
  };
}

export function parsePlanPermissionReview(raw: Object | null | undefined): PlanPermissionReview {
  const obj = asRecord(raw);
  const rawList = obj ? obj['permissions'] : undefined;
  const permissions: TaskPermissionPreview[] = [];
  if (Array.isArray(rawList)) {
    for (const item of rawList as Object[]) {
      permissions.push(parseTaskPermissionPreview(item));
    }
  }
  return {
    permissions,
    readyCount: num(obj, 'ready_count'),
    blockedCount: num(obj, 'blocked_count')
  };
}

export function parseExecutionPermission(raw: Object | null | undefined): ExecutionPermissionOffer | null {
  const obj = asRecord(raw);
  if (!obj) return null;
  const mode = str(obj, 'mode');
  const revision = str(obj, 'revision');
  const reason = str(obj, 'reason');
  if (!mode && !revision && !reason) return null;
  return {
    revision,
    roleHandle: str(obj, 'role_handle'),
    roleLabel: str(obj, 'role_label'),
    machine: str(obj, 'machine'),
    agent: str(obj, 'agent'),
    launcher: str(obj, 'launcher'),
    host: str(obj, 'host'),
    mode,
    source: str(obj, 'source'),
    allowedModes: strList(obj, 'allowed_modes'),
    reason,
    workspace: str(obj, 'workspace')
  };
}

export function formatRuntimeLine(machineName: string, host: string, agent: string, launcher: string): string {
  const parts: string[] = [];
  const candidates = [machineName, host, agent || launcher];
  for (const raw of candidates) {
    const clean = (raw || '').trim();
    if (clean && !parts.includes(clean)) parts.push(clean);
  }
  return parts.join(' · ');
}

export function resolveExecutionChoice(
  offer: ExecutionPermissionOffer,
  machineName: string,
  overrideMode: string = ''
): ExecutionPermissionChoice {
  const cleanOverride = (overrideMode || '').trim();
  const effective = (offer.mode || '').trim() || 'default';
  const selected = cleanOverride || effective;
  const uniqueAllowed: string[] = [];
  for (const m of offer.allowedModes) {
    if (m && !uniqueAllowed.includes(m)) uniqueAllowed.push(m);
  }
  const canFallback = offer.reason === 'unsupported' && uniqueAllowed.length === 1 && uniqueAllowed[0] === 'default';
  const isBlocked = Boolean(offer.reason) && !(canFallback && cleanOverride === 'default');
  return {
    effectiveMode: effective,
    selectedMode: selected,
    source: offer.source,
    roleLabel: (offer.roleLabel || '').trim() || (offer.roleHandle || '').trim(),
    runtimeLine: formatRuntimeLine(machineName, offer.host, offer.agent, offer.launcher),
    workspace: (offer.workspace || '').trim(),
    allowedModes: uniqueAllowed,
    reason: offer.reason,
    revision: offer.revision,
    canFallbackToDefault: canFallback,
    isBlocked,
    isAdjusted: Boolean(cleanOverride) && cleanOverride !== effective,
    canAdjust: uniqueAllowed.length > 1
  };
}

export function previewToOffer(preview: TaskPermissionPreview): ExecutionPermissionOffer {
  return {
    revision: preview.revision,
    roleHandle: preview.roleHandle,
    roleLabel: preview.roleLabel,
    machine: preview.machine,
    agent: preview.agent,
    launcher: preview.launcher,
    host: preview.host,
    mode: preview.effective,
    source: preview.source,
    allowedModes: preview.allowedModes,
    reason: preview.reason,
    workspace: preview.workspace
  };
}

export function planTaskIsDeferred(task: Object | null | undefined): boolean {
  const obj = asRecord(task);
  if (!obj) return false;
  return obj['permission_deferred'] === true && !str(obj, 'todo_id').trim();
}

export function planHasDeferredTasks(plan: Object | null | undefined): boolean {
  const obj = asRecord(plan);
  if (!obj || str(obj, 'state') !== 'started') return false;
  const tasks = obj['tasks'];
  if (!Array.isArray(tasks)) return false;
  for (const task of tasks as Object[]) {
    if (planTaskIsDeferred(task)) return true;
  }
  return false;
}

export function planIsPendingStart(plan: Object | null | undefined): boolean {
  const obj = asRecord(plan);
  if (!obj) return false;
  return str(obj, 'state') === 'open' || planHasDeferredTasks(obj);
}

export function planPendingTaskCount(plan: Object | null | undefined): number {
  const obj = asRecord(plan);
  if (!obj) return 0;
  const tasks = obj['tasks'];
  if (!Array.isArray(tasks)) return 0;
  if (str(obj, 'state') === 'open') return tasks.length;
  let count = 0;
  for (const task of tasks as Object[]) {
    if (planTaskIsDeferred(task)) count++;
  }
  return count;
}

export function askHasExecutionOffer(ask: Object | null | undefined): boolean {
  const obj = asRecord(ask);
  if (!obj) return false;
  const options = obj['options'];
  if (!Array.isArray(options)) return false;
  for (const item of options as Object[]) {
    const opt = asRecord(item);
    if (opt && parseExecutionPermission(opt['execution_permission']) !== null) return true;
  }
  return false;
}

export function stripReadOnlyPlanTaskFields(task: Record<string, Object>): Record<string, Object> {
  const out: Record<string, Object> = {};
  const keys = Object.keys(task);
  for (const key of keys) {
    if (key === 'permission_deferred' || key === 'permission_confirmation' || key === 'native_permission') continue;
    out[key] = task[key];
  }
  return out;
}

export function permissionStrictnessRank(mode: string): number {
  switch ((mode || '').trim()) {
    case 'plan': return 0;
    case '':
    case 'default': return 1;
    case 'acceptEdits': return 2;
    case 'auto': return 3;
    case 'bypassPermissions': return 4;
    default: return 1;
  }
}

export function isStricterThanDefault(roleMode: string, defaultMode: string): boolean {
  const clean = (roleMode || '').trim();
  if (!clean) return false;
  return permissionStrictnessRank(clean) < permissionStrictnessRank(defaultMode);
}

export function permissionModeKey(mode: string): string {
  switch ((mode || '').trim()) {
    case '':
    case 'default': return 'perm_mode_default';
    case 'auto': return 'perm_mode_auto';
    case 'bypassPermissions': return 'perm_mode_bypass';
    case 'acceptEdits': return 'perm_mode_accept_edits';
    case 'plan': return 'perm_mode_plan';
    default: return '';
  }
}

export function permissionDescriptionKey(mode: string): string {
  switch ((mode || '').trim()) {
    case '':
    case 'default': return 'perm_desc_default';
    case 'auto': return 'perm_desc_auto';
    case 'bypassPermissions': return 'perm_desc_bypass';
    case 'acceptEdits': return 'perm_desc_accept_edits';
    case 'plan': return 'perm_desc_plan';
    default: return '';
  }
}

export function permissionSourceKey(source: string): string {
  switch ((source || '').trim()) {
    case 'agent':
    case 'agent.new':
    case 'agent_default':
    case 'global_default': return 'perm_source_agent_default';
    case 'role': return 'perm_source_role';
    case 'task':
    case 'explicit': return 'perm_source_task';
    case 'model_config':
    case 'parent': return 'perm_source_model_config';
    case 'safety_boundary': return 'perm_source_safety_boundary';
    case 'launcher_default':
    case 'implicit_fallback': return 'perm_source_launcher_default';
    default: return '';
  }
}

export function permissionBlockedReasonKey(reason: string): string {
  switch ((reason || '').trim()) {
    case 'readonly': return 'perm_reason_readonly';
    case 'unsupported': return 'perm_reason_unsupported';
    case 'blocked_dependency': return 'perm_reason_blocked_dependency';
    default: return '';
  }
}

export function supervisionScopeOf(config: Object | null | undefined): string {
  const obj = asRecord(config);
  if (!obj) return '';
  const explicit = str(obj, 'agent_card_supervision').trim();
  if (explicit) return explicit;
  if (typeof obj['agent_cards_to_owner'] === 'boolean') {
    return obj['agent_cards_to_owner'] === true ? 'off' : 'main_only';
  }
  return '';
}

export function supervisionScopeKey(scope: string): string {
  switch ((scope || '').trim()) {
    case 'supervised': return 'perm_supervision_supervised';
    case 'all': return 'perm_supervision_all';
    case 'off': return 'perm_supervision_off';
    default: return 'perm_supervision_main_only';
  }
}

export function isExecutionPermissionChangedError(code: string, status: number): boolean {
  return status === 409 && code === 'execution_permission_changed';
}

export function isPermissionPreviewChangedError(code: string, status: number): boolean {
  return status === 409 && code === 'permission_preview_changed';
}

export function previewToWireObject(preview: TaskPermissionPreview): Record<string, Object> {
  const out: Record<string, Object> = {
    'requested': preview.requested,
    'effective': preview.effective,
    'source': preview.source,
    'revision': preview.revision,
    'allowed_modes': preview.allowedModes.slice(),
    'machine': preview.machine,
    'workspace': preview.workspace,
    'launcher': preview.launcher,
    'agent': preview.agent
  };
  if (preview.reason) out['reason'] = preview.reason;
  if (preview.roleHandle) out['role_id'] = preview.roleHandle;
  if (preview.roleLabel) out['role'] = preview.roleLabel;
  if (preview.host) out['host'] = preview.host;
  if (preview.model) out['model'] = preview.model;
  return out;
}
