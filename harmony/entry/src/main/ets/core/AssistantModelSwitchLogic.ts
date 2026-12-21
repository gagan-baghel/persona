// Pure logic for Assistant /model picker & logical connection /switch (#21027).
// Ported from apple/Persona/Views/Chat/AssistantModelSheet.swift and web/src/lib/conversation-switch.ts.
// Strict ArkTS compatible and host-testable.

import { legacyProduct } from './WireCompatibility.ts';
import {
  driverProviderAgent,
  foldKnownDriverId,
  resolveDriver,
  resolveDriverDisplayTitle
} from './DriverDescriptor.ts';
import type { DriverDescriptorWire } from './DriverDescriptor.ts';

export const ASSISTANT_MODEL_PICK_FEATURE: string = 'assistant_model_pick';
export const ASSISTANT_MODEL_PICK_PIN_FEATURE: string = 'assistant_model_pick_pin';
export const ASSISTANT_SEGMENTS_FEATURE: string = 'assistant_segments';
export const ASSISTANT_NEW_SEGMENT_FEATURE: string = 'assistant_new_segment';

export type SegmentCarryMode = 'summary' | 'none';

export interface NewSegmentEligibilityInput {
  readonly supportsNewSegment: boolean;
  readonly demo?: boolean;
  readonly isAssistantConversation: boolean;
  readonly isMainChat: boolean;
  readonly isBackgroundSupervisor: boolean;
  readonly archived: boolean;
  readonly guest: boolean;
  readonly paneId: string;
  readonly isSubagent: boolean;
  readonly viewerRole: string;
}

export interface NewSegmentBusyInput {
  readonly starting: boolean;
  readonly status: string;
  readonly compactionRunning: boolean;
  readonly switchPending: boolean;
}

export interface NewSegmentRequestInput {
  readonly machineId: string;
  readonly operationId: string;
  readonly expectedEpoch: number;
  readonly carry: string;
}

export type AssistantChoiceSource = 'pick' | 'default' | 'own' | 'running';
export type AssistantDefaultRule = 'main' | 'supervise' | 'own';

export interface AssistantPickState {
  launcher: string;
  model: string;
  effort: string;
  runtime: string;
  channel: string;
  pinned?: boolean;
}

export interface AssistantSessionSnapshot {
  requestedModel?: string;
  launcher: string;
  model: string;
  effort: string;
  agent: string;
  sourceKind: string;
  sourceInstanceId: string;
  isCodex: boolean;
  pick?: AssistantPickState;
  driver?: DriverDescriptorWire;
}

export interface LauncherDefaultConfig {
  launcher: string;
  model: string;
  effort: string;
}

export interface AssistantLauncherOption {
  name: string;
  displayName: string;
  runtimeAgent: string;
  source: string;
  model: string;
  effort: string;
  assistant: boolean;
  supervisionPolicy: boolean;
  unavailableReason: string;
  driver?: DriverDescriptorWire;
}

export interface AssistantLauncherCatalog {
  launchers: AssistantLauncherOption[];
  unavailable: AssistantLauncherOption[];
  defaultConfig?: LauncherDefaultConfig;
}

export interface AssistantModelOption {
  id: string;
  name: string;
  description: string;
  resolved: string;
  isDefault: boolean;
  launcherDefault?: boolean;
  disabled: boolean;
  unavailableUntil: string;
  efforts: string[];
  aliases: string[];
  ownedBy?: string;
}

export interface AssistantEffectiveSetup {
  launcher: string;
  model: string;
  effort: string;
  source: AssistantChoiceSource;
  picked: boolean;
}

export interface ConfiguredModelFallback {
  id: string;
  sendsDefault: boolean;
}

export interface AssistantSwitchRequestInput {
  operationId: string;
  expectedEpoch: number;
  sourceMachineId: string;
  machineId: string;
  launcher: string;
  runtime?: string;
  channel?: string;
  model?: string;
  effort?: string;
  permissionMode?: string;
  configDir?: string;
  allowOfflineSource?: boolean;
}

export function normalizeAgentID(raw: string, descriptor?: DriverDescriptorWire): string {
  if (descriptor) {
    const resolved = resolveDriver({ agent: raw, driver: descriptor });
    if (resolved.id) return resolved.id.toLowerCase();
  }
  const known = foldKnownDriverId(raw);
  if (known) return known;
  return (raw || '').trim().toLowerCase() || 'claude';
}

export function knownEngineOrEmpty(
  raw: string,
  emptyIsClaude: boolean = false,
  descriptor?: DriverDescriptorWire
): string {
  if (descriptor) {
    const resolved = resolveDriver({ agent: raw, driver: descriptor });
    if (resolved.id) return resolved.id.toLowerCase();
  }
  if (!raw || !raw.trim()) return emptyIsClaude ? 'claude' : '';
  return foldKnownDriverId(raw);
}

function providerAgent(raw: string, provider: string): string {
  return driverProviderAgent(raw, provider);
}

export function defaultRuleForConversation(
  isMain: boolean,
  supervisor: boolean,
  leader: boolean,
  origin: string
): AssistantDefaultRule {
  if (supervisor) return 'supervise';
  if (isMain || leader || (origin || '').trim() === 'task') return 'main';
  return 'own';
}

export function pickerAvailable(assistant: boolean, features: readonly string[] | undefined): boolean {
  return assistant && Array.isArray(features) && features.includes(ASSISTANT_MODEL_PICK_FEATURE);
}

/** Whether a conversation is a Persona Assistant conversation by Main chat identity or session `assistant` flag (#25881). */
export function isAssistantSession(isMain: boolean, sessionAssistant: boolean): boolean {
  return isMain || sessionAssistant;
}

/** Whether a chat screen hosts an Assistant conversation regardless of whether opened from Assistant or Agents (#25881). */
export function isAssistantConversation(pageIsAssistant: boolean, isMain: boolean, sessionAssistant: boolean): boolean {
  return pageIsAssistant || isAssistantSession(isMain, sessionAssistant);
}

/** Passthrough execution routes (`execution:<channel>:<runtime>`) attest supervision only on `claude` / `codex` (#25856). */
export function routeSupervisionPolicy(runtime: string | undefined | null): boolean {
  const clean = (runtime || '').trim().toLowerCase();
  return clean === 'claude' || clean === 'codex';
}

/** Keeps the currently running launcher/route pickable under supervision while locking other non-attesting targets (#25856). */
export function isLauncherPickableUnderSupervision(
  target: AssistantLauncherOption,
  runningLauncher: string,
  supervisionRequired: boolean
): boolean {
  if (!supervisionRequired) return true;
  const active = (runningLauncher || '').trim();
  if (active && target.name.trim() === active) return true;
  if (target.name.trim().startsWith('execution:')) return routeSupervisionPolicy(target.runtimeAgent);
  return launcherSupervisionPolicy(target);
}

export function sessionEngine(session: AssistantSessionSnapshot | undefined): string {
  if (!session) return '';
  if (session.isCodex) return 'codex';
  if (!session.agent.trim() && session.sourceKind === 'runtime') {
    return session.launcher.trim() || session.sourceInstanceId.trim();
  }
  return providerAgent(session.agent, session.launcher);
}

export function launcherEngine(target: AssistantLauncherOption): string {
  return providerAgent(target.runtimeAgent, target.name);
}

export function sessionActualLauncher(session: AssistantSessionSnapshot): string {
  if (session.launcher.trim()) return session.launcher.trim();
  if (session.sourceKind === 'runtime' && session.sourceInstanceId.trim()) return session.sourceInstanceId.trim();
  if (session.isCodex) return 'codex';
  const kind = knownEngineOrEmpty(sessionEngine(session));
  if (kind && kind !== 'claude') return kind;
  return '';
}

export function isOtherEngine(
  sessionAgent: string,
  targetAgent: string,
  sessionDriver?: DriverDescriptorWire,
  targetDriver?: DriverDescriptorWire
): boolean {
  const s = knownEngineOrEmpty(sessionAgent, false, sessionDriver);
  const t = knownEngineOrEmpty(targetAgent, true, targetDriver);
  if (!s || !t) return false;
  return s !== t;
}

export function switchNeeded(session: AssistantSessionSnapshot, target: AssistantLauncherOption): boolean {
  if (session.launcher && session.launcher === target.name) return false;
  if (normalizeAgentID(sessionEngine(session)) !== normalizeAgentID(launcherEngine(target), target.driver)) return true;
  if (session.launcher.startsWith('persona_ext_') || target.name.startsWith('persona_ext_')) return true;
  const src = target.source || '';
  const runtimeTarget = !['', 'persona', legacyProduct, 'zshrc', 'path', 'builtin'].includes(src);
  if (session.sourceKind === 'runtime') {
    return !runtimeTarget || session.sourceInstanceId !== src;
  }
  return runtimeTarget;
}

export function launcherSupervisionPolicy(target: AssistantLauncherOption): boolean {
  if (!target.name.trim() || target.name.startsWith('persona_ext_')) return false;
  const src = target.source || '';
  const isNative = !src || ['zshrc', 'path', 'builtin', 'persona', legacyProduct].includes(src);
  const rawAgent = target.runtimeAgent.trim();
  if (isNative) {
    if (!rawAgent) return true;
    const kind = normalizeAgentID(rawAgent);
    return kind === 'claude' || kind === 'codex';
  }
  return target.assistant && target.supervisionPolicy;
}

export function otherEngineName(runtimeAgent: string, descriptor?: DriverDescriptorWire): string {
  return resolveDriverDisplayTitle({ agent: runtimeAgent, driver: descriptor }, 'launcher');
}

export function mergeMainCatalog(
  shared: AssistantLauncherCatalog,
  own: AssistantLauncherCatalog | undefined
): AssistantLauncherCatalog {
  return {
    launchers: shared.launchers,
    unavailable: shared.unavailable,
    defaultConfig: own?.defaultConfig ?? shared.defaultConfig
  };
}

function defaultConflictsWithRunningSession(
  session: AssistantSessionSnapshot,
  defaultLauncher: string,
  catalog: AssistantLauncherCatalog | undefined
): boolean {
  const actual = sessionActualLauncher(session);
  if (actual && actual === defaultLauncher) return false;
  const target = catalog?.launchers.find((l: AssistantLauncherOption) => l.name === defaultLauncher);
  if (target) return switchNeeded(session, target);
  const unavailable = catalog?.unavailable.find((l: AssistantLauncherOption) => l.name === defaultLauncher);
  if (unavailable) {
    const targetAgent = providerAgent(unavailable.runtimeAgent, unavailable.name) || unavailable.name;
    return isOtherEngine(sessionEngine(session), targetAgent);
  }
  const kind = knownEngineOrEmpty(defaultLauncher, false);
  if (kind) return isOtherEngine(sessionEngine(session), kind);
  return false;
}

export function effectiveAssistantSetup(
  session: AssistantSessionSnapshot | undefined,
  mainCatalog: AssistantLauncherCatalog | undefined,
  rule: AssistantDefaultRule = 'main',
  superviseCatalog?: AssistantLauncherCatalog
): AssistantEffectiveSetup {
  if (session && session.pick && session.pick.launcher.trim()) {
    return {
      launcher: session.pick.launcher.trim(),
      model: session.pick.model.trim(),
      effort: session.pick.effort.trim(),
      source: 'pick',
      picked: true
    };
  }
  if (session && session.requestedModel !== undefined) {
    return { launcher: sessionActualLauncher(session) || 'claude', model: session.requestedModel, effort: session.effort,
      source: 'running', picked: false };
  }
  if (session && rule !== 'own') {
    const def = rule === 'supervise'
      ? (superviseCatalog ? superviseCatalog.defaultConfig : mainCatalog?.defaultConfig)
      : mainCatalog?.defaultConfig;
    const defLauncher = def?.launcher.trim() || '';
    if (defLauncher && defaultConflictsWithRunningSession(session, defLauncher, mainCatalog)) {
      return {
        launcher: sessionActualLauncher(session) || 'claude',
        model: session.model.trim(),
        effort: session.effort.trim(),
        source: 'own',
        picked: false
      };
    }
  }
  if (rule === 'own') {
    return {
      launcher: (session?.launcher || '').trim() || 'claude',
      model: (session?.model || '').trim(),
      effort: (session?.effort || '').trim(),
      source: 'own',
      picked: false
    };
  }
  const def = rule === 'supervise'
    ? (superviseCatalog ? superviseCatalog.defaultConfig : mainCatalog?.defaultConfig)
    : mainCatalog?.defaultConfig;
  const provider = (def?.launcher || '').trim() || (session?.launcher || '').trim() || 'claude';
  const defaultModel = (def?.model || '').trim() || (session && session.launcher === provider ? session.model.trim() : '');
  const effort = (def?.effort || '').trim() || (session?.effort || '').trim();
  const hasAnswer = rule === 'supervise' ? (superviseCatalog !== undefined || mainCatalog !== undefined) : mainCatalog !== undefined;
  return {
    launcher: provider,
    model: defaultModel,
    effort,
    source: hasAnswer ? 'default' : 'running',
    picked: false
  };
}

export function selectionAliases(models: readonly AssistantModelOption[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const model of models) {
    const rowId = model.isDefault ? '' : model.id;
    const idKey = model.id.toLowerCase();
    if (out[idKey] === undefined || !model.isDefault) out[idKey] = rowId;
    if (model.resolved) {
      const resKey = model.resolved.toLowerCase();
      if (out[resKey] === undefined || !model.isDefault) out[resKey] = rowId;
    }
  }
  for (const model of models) {
    const rowId = model.isDefault ? '' : model.id;
    for (const alias of model.aliases) {
      const aliasKey = alias.toLowerCase();
      if (out[aliasKey] === undefined) out[aliasKey] = rowId;
    }
  }
  return out;
}

export function selectedModelForLauncher(
  setup: AssistantEffectiveSetup,
  launcherName: string,
  aliases: Record<string, string>
): string | undefined {
  if (setup.launcher !== launcherName) return undefined;
  const model = setup.model.trim();
  if (!model) return '';
  const mapped = aliases[model.toLowerCase()];
  return mapped !== undefined ? mapped : model;
}

export function visibleLauncherModels(models: readonly AssistantModelOption[], locked: boolean): AssistantModelOption[] {
  const enabled = models.filter((item: AssistantModelOption) => !item.disabled);
  if (!locked) return enabled;
  const placeholder = enabled.find((item: AssistantModelOption) => item.isDefault);
  if (placeholder) return [placeholder];
  return enabled.filter((item: AssistantModelOption) => item.launcherDefault === true);
}

export function configuredFallback(
  launcher: AssistantLauncherOption,
  visibleModels: readonly AssistantModelOption[],
  locked: boolean
): ConfiguredModelFallback | undefined {
  if (visibleModels.length > 0) return undefined;
  const id = launcher.model.trim();
  if (!id || id === '默认') return undefined; // i18n-ignore: legacy wire value, never displayed
  return { id, sendsDefault: locked };
}

export function buildModelPickBody(
  launcher: string,
  model: string,
  effort: string,
  runtime: string = '',
  channel: string = '',
  machineId: string = '',
  pinned?: boolean
): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['launcher'] = launcher.trim();
  if (model.trim()) body['model'] = model.trim();
  if (effort.trim()) body['effort'] = effort.trim();
  if (runtime.trim()) body['runtime'] = runtime.trim();
  if (channel.trim()) body['channel'] = channel.trim();
  if (machineId.trim()) body['machine_id'] = machineId.trim();
  if (pinned === true) body['pinned'] = true;
  return body;
}

/** Body for pinning or unpinning a conversation's own model pick (`PUT .../model`). */
export function buildModelPickPinBody(pinned: boolean, machineId: string = ''): Record<string, Object> {
  const body: Record<string, Object> = { pinned: pinned === true };
  if (machineId.trim()) body['machine_id'] = machineId.trim();
  return body;
}

/**
 * Classifies a `PUT .../model` refusal requesting an explicit connection switch with handoff (#33942).
 * Only a switch-capable conversation where the hub delivered nothing (`delivered === "none"`) qualifies.
 */
export function isExplicitSwitchHandoffRequired(
  status: number,
  _code: string,
  reason: string,
  delivered: string,
  canSwitch: boolean
): boolean {
  if (!canSwitch || status !== 409) return false;
  const r = (reason || '').trim().toLowerCase();
  const d = (delivered || '').trim().toLowerCase();
  return r === 'explicit_switch_required' && d === 'none';
}

/** Strict payload builder matching server's `DisallowUnknownFields` switch contract (`logical_switch.go`). */
export function buildStrictSwitchRequest(input: AssistantSwitchRequestInput): Record<string, Object> {
  const opId = input.operationId.trim().slice(0, 128);
  const epoch = Math.max(1, Math.floor(input.expectedEpoch));
  const body: Record<string, Object> = {};
  body['operation_id'] = opId;
  body['expected_epoch'] = epoch;
  body['source_machine_id'] = input.sourceMachineId.trim();
  body['machine_id'] = input.machineId.trim();
  body['launcher'] = input.launcher.trim();
  if (input.runtime && input.runtime.trim()) body['runtime'] = input.runtime.trim();
  if (input.channel && input.channel.trim()) body['channel'] = input.channel.trim();
  if (input.model && input.model.trim()) body['model'] = input.model.trim();
  if (input.effort && input.effort.trim()) body['effort'] = input.effort.trim();
  if (input.permissionMode && input.permissionMode.trim()) body['permission_mode'] = input.permissionMode.trim();
  if (input.configDir && input.configDir.trim()) body['config_dir'] = input.configDir.trim();
  if (input.allowOfflineSource === true) body['allow_offline_source'] = true;
  return body;
}

export function isTerminalSwitchPhase(phase: string): boolean {
  const p = (phase || '').trim().toLowerCase();
  return p === 'active' || p === 'done' || p === 'completed' || p === 'applied' ||
    p === 'rejected' || p === 'failed' || p === 'error' || p === 'cancelled' || p === 'canceled' ||
    p === 'expired' || p === 'in_doubt';
}

export function isSuccessSwitchPhase(phase: string): boolean {
  const p = (phase || '').trim().toLowerCase();
  return p === 'active' || p === 'done' || p === 'completed' || p === 'applied';
}

export function isUncertainSwitchPhase(phase: string): boolean {
  return (phase || '').trim().toLowerCase() === 'in_doubt';
}

export function mapModelPickError(status: number, code: string, userMessage: string): string {
  const normalized = (code || '').trim().toLowerCase();
  if (normalized === 'launcher_other_kind') return 'assistant_pick_409_other_kind';
  if (normalized === 'launcher_out_of_scope') return 'assistant_pick_409_out_of_scope';
  if (normalized === 'launcher_own_service') return 'assistant_pick_409_own_service';
  if (normalized === 'launcher_missing') return 'assistant_pick_409_missing';
  if (normalized === 'assistant_offline') return 'assistant_offline';
  if (status === 403) return 'permission_denied';
  if (userMessage && userMessage.trim()) return userMessage.trim();
  return 'failed';
}

const SEGMENT_OPERATION_ID_RE = /^[A-Za-z0-9._:-]{1,128}$/;

export function isValidSegmentCarry(value: string): boolean {
  return value === 'summary' || value === 'none';
}

export function canStartNewSegment(input: NewSegmentEligibilityInput): boolean {
  if (!input.supportsNewSegment && input.demo !== true) return false;
  if (!input.isAssistantConversation) return false;
  if (input.isMainChat || input.isBackgroundSupervisor) return false;
  if (input.archived || input.guest || input.isSubagent) return false;
  if ((input.paneId || '').trim().length > 0) return false;
  return input.viewerRole === 'full';
}

export function isNewSegmentBusy(input: NewSegmentBusyInput): boolean {
  const status = (input.status || '').trim().toLowerCase();
  return input.starting || status === 'working' || status === 'blocked' ||
    input.compactionRunning || input.switchPending;
}

export type NewSegmentHttpFailureKind = 'uncertain' | 'definitive_409' | 'definitive';

export interface NewSegmentHttpFailureInput {
  readonly status?: number;
  readonly resultUnknown?: boolean;
  readonly resultPending?: boolean;
}

/** Classify HTTP failures for new-segment mutation before dropping pinned idempotency state. */
export function classifyNewSegmentHttpFailure(input: NewSegmentHttpFailureInput): NewSegmentHttpFailureKind {
  if (input.resultPending === true || input.resultUnknown === true) return 'uncertain';
  const status = typeof input.status === 'number' && Number.isFinite(input.status) ? Math.floor(input.status) : 0;
  if (status <= 0 || status === 408 || status === 429 || status >= 500) return 'uncertain';
  if (status === 409) return 'definitive_409';
  if (status >= 400 && status < 500) return 'definitive';
  return 'uncertain';
}

/** Strict payload builder for `POST /api/v1/assistant/conversations/{id}/new-segment`. Fail-closed on carry/epoch/opId. */
export function buildNewSegmentRequest(input: NewSegmentRequestInput): Record<string, Object> | undefined {
  const machineId = (input.machineId || '').trim();
  const operationId = (input.operationId || '').trim();
  const carry = (input.carry || '').trim();
  if (!machineId || !SEGMENT_OPERATION_ID_RE.test(operationId)) return undefined;
  if (!Number.isSafeInteger(input.expectedEpoch) || input.expectedEpoch < 1) return undefined;
  if (!isValidSegmentCarry(carry)) return undefined;
  const body: Record<string, Object> = {};
  body['machine_id'] = machineId;
  body['operation_id'] = operationId;
  body['expected_epoch'] = input.expectedEpoch;
  body['carry'] = carry;
  return body;
}
