import { explicitEffort, modelDisplayName } from './ModelDisplay.ts';
import type { JsonObject } from './Domain';
import { extractDriverDescriptor, resolveDriver } from './DriverDescriptor.ts';

export class ComposerIdentity {
  agent: string = '';
  model: string = '';
  brand: string = '';
  effort: string = '';
  speed: string = '';
}

function word(value: unknown): string {
  return typeof value === 'string' ? value.trim() : '';
}

function hasStringField(session: JsonObject | undefined, key: string): boolean {
  if (!session) return false;
  return Object.prototype.hasOwnProperty.call(session, key) && typeof (session as Record<string, Object>)[key] === 'string';
}

// A requested empty string is an explicit launcher default. Only older Agents lack the field.
export function sessionDisplayModel(session: JsonObject | undefined, optimisticDisplayModel?: string): string | undefined {
  if (!session) {
    const cleanOptimistic = word(optimisticDisplayModel);
    return cleanOptimistic || undefined;
  }
  if (hasStringField(session, 'requested_model')) return word(session.requested_model);
  const reported = word(session.model);
  if (reported) return reported;
  const cleanOptimistic = word(optimisticDisplayModel);
  return cleanOptimistic || undefined;
}

/** Returns true when a pre-transcript model selection already matches `model` or `requested_model` (#25815). */
export function shouldSkipPreTranscriptModelPick(session: JsonObject | undefined, pickedModel: string): boolean {
  const picked = (pickedModel || '').trim().toLowerCase();
  if (!session || !picked) return false;
  const active = sessionDisplayModel(session);
  if (!active) return false;
  return active.toLowerCase() === picked;
}

/** Returns true when the session or launcher row runs under the Pi engine. */
export function isPiSessionRow(session: JsonObject | undefined): boolean {
  if (!session) return false;
  const row = session as Record<string, Object>;
  const agent = word(row['agent']).toLowerCase();
  const agentType = word(row['agent_type']).toLowerCase();
  const launcher = word(row['launcher']).toLowerCase();
  return agent === 'pi' || agentType === 'pi' || launcher === 'pi' || launcher.startsWith('execution:pi:');
}

/** Parses non-empty deduplicated `efforts` string entries from a session or model row. */
export function parseSessionEfforts(session: JsonObject | undefined): string[] {
  if (!session) return [];
  const raw = (session as Record<string, Object>)['efforts'];
  if (!Array.isArray(raw)) return [];
  const out: string[] = [];
  const seen = new Set<string>();
  for (const item of raw) {
    const clean = word(item);
    if (clean && !seen.has(clean)) {
      seen.add(clean);
      out.push(clean);
    }
  }
  return out;
}

/** Checks whether the session advertises `capabilities.models` or `capabilities.model`. */
export function sessionHasModelsCapability(session: JsonObject | undefined): boolean {
  if (!session) return false;
  const caps = (session as Record<string, Object>)['capabilities'];
  if (!caps || typeof caps !== 'object' || Array.isArray(caps)) return false;
  const capsMap = caps as Record<string, Object>;
  if (typeof capsMap['models'] === 'boolean') return Boolean(capsMap['models']);
  if (typeof capsMap['model'] === 'boolean') return Boolean(capsMap['model']);
  return false;
}

/** Permission modes supported by Pi runtimes (`default` always; `bypassPermissions` on pi-web Assistant). */
export function piAllowedPermissionModes(isAssistant: boolean): string[] {
  return isAssistant ? ['default', 'bypassPermissions'] : ['default'];
}

/**
 * Pi only permits live RPC model/effort switching when the session is connected (not offline)
 * and uses `'default'` permission mode (or `'bypassPermissions'` on Assistant sessions).
 */
export function isPiEffortSwitchingAllowed(session: JsonObject | undefined, permissionModeOverride?: string): boolean {
  if (!session || !isPiSessionRow(session)) return false;
  const row = session as Record<string, Object>;
  if (word(row['status']).toLowerCase() === 'offline') return false;
  const mode = permissionModeOverride !== undefined ? word(permissionModeOverride) : word(row['permission_mode']);
  if (!mode || mode === 'default') return true;
  return Boolean(row['assistant']) && mode === 'bypassPermissions';
}

export function sessionComposerIdentity(session: JsonObject | undefined, optimisticDisplayModel?: string): ComposerIdentity {
  const result = new ComposerIdentity();
  if (!session) return result;
  const rawRecord = session as Object as Record<string, Object>;
  const driver = extractDriverDescriptor(rawRecord);
  const rawAgent = word(session.agent);
  const agent = rawAgent || (driver ? '' : 'claude');
  const resolved = resolveDriver({
    agent,
    launcher: word(session.launcher),
    agentLabel: word(session.agent_label),
    sourceKind: word(session.source_kind),
    driver
  });
  result.agent = (resolved.source === 'descriptor' && resolved.descriptor?.display_name)
    ? resolved.descriptor.display_name
    : (word(session.agent_label) || resolved.displayName || agent);
  const resolvedModel = sessionDisplayModel(session, optimisticDisplayModel);
  result.model = modelDisplayName(resolvedModel || '');
  result.brand = resolved.iconKey || resolved.family || agent;
  result.effort = explicitEffort(word(session.effort));
  const tier = word(session.service_tier).toLowerCase();
  if (!tier || tier === 'default' || tier === 'standard') return result;
  if (['priority', 'fast', 'ultrafast'].includes(tier)) result.speed = 'fast';
  else {
    const advertised = Array.isArray(session.service_tiers) ? session.service_tiers.find(row =>
      !!row && typeof row === 'object' && !Array.isArray(row) && (row as JsonObject).id === tier) : undefined;
    const label = word((advertised as JsonObject | undefined)?.name);
    result.speed = /^[\x20-\x7E]+$/.test(label) ? label : tier;
  }
  return result;
}
