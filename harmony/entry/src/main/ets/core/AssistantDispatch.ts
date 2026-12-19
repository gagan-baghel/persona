import { knownEngineOrEmpty, otherEngineName } from './AssistantModelSwitchLogic.ts';
import { collaborationRoleLabel } from './CollaborationRoles.ts';
import type { CollaborationRoleCatalog } from './CollaborationRoles.ts';

export interface DispatchBinding {
  readonly preset: string;
  readonly presetDisplayName: string;
  readonly agent: string;
  readonly launcher: string;
}

export interface DirectStartReceipt {
  readonly todoId: string;
  readonly binding: DispatchBinding;
}

export interface DispatchLink {
  readonly machineId: string;
  readonly sessionId: string;
  readonly agent: string;
}

function record(value: Object | undefined): Record<string, Object> | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    ? value as Record<string, Object> : undefined;
}

function text(row: Record<string, Object> | undefined, key: string): string {
  const value = row?.[key];
  return typeof value === 'string' ? value.trim() : '';
}

/** Modern direct starts carry the resolved launch on the feed row written before the node is called. */
export function decodeDirectStartReceipt(item: Record<string, Object>): DirectStartReceipt | undefined {
  const todoId = text(item, 'ref');
  const body = record(item['body']);
  if (text(item, 'kind') !== 'task' || !todoId || !body ||
    text(item, 'reason') || text(body, 'reason') || text(item, 'wake') || text(body, 'wake')) return undefined;
  const binding: DispatchBinding = {
    preset: text(body, 'preset'),
    presetDisplayName: text(body, 'preset_display_name'),
    agent: text(body, 'agent') || text(body, 'runtime'),
    launcher: text(body, 'launcher')
  };
  if (!binding.preset && !binding.agent && !binding.launcher) return undefined;
  return { todoId, binding };
}

/** A started plan already presents its tasks; a later continuation is a separate dispatch. */
export function directStartFeedIds(items: readonly Record<string, Object>[],
  planFor: (item: Record<string, Object>) => Record<string, Object> | undefined): Set<string> {
  const covered = new Set<string>();
  for (const item of items) {
    if (text(item, 'kind') !== 'plan') continue;
    const plan = planFor(item);
    const tasks = plan?.['tasks'];
    if (text(plan, 'state') !== 'started' || !Array.isArray(tasks)) continue;
    for (const raw of tasks as Object[]) {
      const task = record(raw);
      const id = text(task, 'todo_id');
      if (id && task?.['skipped'] !== true && !text(task, 'continues')) covered.add(id);
    }
  }
  const shown = new Set<string>();
  for (const item of items) {
    const receipt = decodeDirectStartReceipt(item);
    const id = text(item, 'id');
    if (!receipt || !id || covered.has(receipt.todoId)) continue;
    covered.add(receipt.todoId);
    shown.add(id);
  }
  return shown;
}

/** The resolved preset alone says which role matched. A requested role can have been bypassed. */
export function decodePlanDispatchBinding(task: Record<string, Object>): DispatchBinding {
  const resolved = record(task['resolved']);
  const dispatch = record(task['dispatch']);
  return {
    preset: resolved ? text(resolved, 'preset') : text(dispatch, 'tier'),
    presetDisplayName: text(resolved, 'preset_display_name'),
    agent: text(resolved, 'agent') || text(resolved, 'runtime'),
    launcher: text(resolved, 'legacy_launcher') || text(dispatch, 'launcher') || text(task, 'launcher')
  };
}

/** Keep the first linked Agent for this receipt, including after its task is continued by another Agent. */
export function receiptDispatchLink(todo: Record<string, Object>, at: string): DispatchLink | undefined {
  const rawLinks = todo['agents'];
  if (!Array.isArray(rawLinks)) return undefined;
  const anchor = Date.parse(at);
  let selected: DispatchLink | undefined;
  let first = Infinity;
  for (const raw of rawLinks as Object[]) {
    const link = record(raw);
    const machineId = text(link, 'machine_id');
    const sessionId = text(link, 'session_id');
    if (!machineId || !sessionId || text(link, 'start_error')) continue;
    const linked = Date.parse(text(link, 'linked_at'));
    if (Number.isFinite(anchor) && (!Number.isFinite(linked) || linked < anchor)) continue;
    const order = Number.isFinite(linked) ? linked : 0;
    if (order >= first) continue;
    first = order;
    selected = { machineId, sessionId, agent: text(link, 'agent') };
  }
  return selected;
}

function reportedAgent(value: string): string {
  return value.toLowerCase() === 'unknown' ? '' : value;
}

/** Display the live session's reported Agent first, then the recorded link, then the pending launch. */
export function dispatchBindingLabel(binding: DispatchBinding, rolesEnabled: boolean,
  link?: DispatchLink, session?: Record<string, Object>, catalog?: CollaborationRoleCatalog | null): string {
  const source = text(session, 'source_kind');
  const liveKind = ['codex_app_server', 'codex_history'].includes(source) ? 'codex' : reportedAgent(text(session, 'agent'));
  const liveLabel = text(session, 'agent_label');
  const linkedKind = reportedAgent(link?.agent ?? '');
  const launchKind = reportedAgent(binding.agent);
  const kind = liveKind || linkedKind || launchKind || knownEngineOrEmpty(binding.launcher);
  const launcher = liveKind ? text(session, 'launcher') || binding.launcher : binding.launcher;
  const displayLabel = knownEngineOrEmpty(liveKind) ? '' : liveLabel;
  const name = kind.toLowerCase() === 'paseo' ? launcher : kind;
  const agent = displayLabel || (name ? otherEngineName(name) : '');
  return dispatchBindingText(binding, rolesEnabled, agent, catalog);
}

function dispatchBindingText(binding: DispatchBinding, rolesEnabled: boolean, agent: string,
  catalog?: CollaborationRoleCatalog | null): string {
  const label = rolesEnabled && binding.preset
    ? collaborationRoleLabel(binding.preset, binding.presetDisplayName, catalog ?? null) : '';
  const role = label ? (label.startsWith('@') ? label : '@' + label) : '';
  return [role, agent].filter(value => !!value).join(' · ');
}
