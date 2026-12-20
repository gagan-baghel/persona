import { catalogModelName, modelDisplayName, explicitEffort } from '../core/ModelDisplay';
import { util } from '@kit.ArkTS';
import type { MutationRecord } from './MutationStore';
import type { ClientModel } from './ClientModel';
import type { HubRepository } from './HubRepository';
import { ResourceRow, SessionLauncher, Wire } from './Wire';
import { SessionHeaderPermissions } from './SessionHeaderPermissions';
import { modelIDProblem } from './ModelID';
import type { SpeedOption } from '../core/ModelSpeed';
import {
  buildServiceTierPayload,
  currentServiceTier as readCurrentServiceTier,
  parseServiceTiers,
  speedOptionsForSession,
  speedUnavailableReason
} from '../core/ModelSpeed';
import type { JsonObject } from '../core/Domain';
import type { PendingSwitchInfo } from '../core/EngineSwitch';
import type { UltracodeAsk, UltracodeSwitch } from '../core/Ultracode';
import { ultracodeOffered, ultracodeRefusalKey, ultracodeSwitch } from '../core/Ultracode';
import {
  isPiEffortSwitchingAllowed,
  isPiSessionRow,
  parseSessionEfforts,
  piAllowedPermissionModes,
  sessionDisplayModel as resolvePreTranscriptDisplayModel,
  sessionHasModelsCapability,
  shouldSkipPreTranscriptModelPick as shouldSkipPreTranscriptPick
} from '../core/ComposerIdentity';
import {
  CLAUDE_EFFORT_LEVELS,
  extractDriverDescriptor,
  resolveDriver,
  resolveDriverDisplayTitle
} from '../core/DriverDescriptor';
import type { DriverDescriptorWire } from '../core/DriverDescriptor';

type Fields = Record<string, Object>;
const claudeEfforts: string[] = ['auto'].concat(CLAUDE_EFFORT_LEVELS as string[]);
const ENGINE_SWITCH_FEAT = 'engine_switch';
const LAUNCHER_SWITCH_FEAT = 'launcher_switch';
const ASSISTANT_PICK_FEAT = 'assistant_model_pick';

function assistantPickerActive(features: readonly string[] | undefined): boolean {
  return Array.isArray(features) && features.includes(ASSISTANT_PICK_FEAT);
}

function normalizeEngineKind(raw: string, descriptor?: DriverDescriptorWire): string {
  const resolved = resolveDriver({ agent: raw, driver: descriptor });
  if (resolved.id) return resolved.id.toLowerCase();
  return (raw || '').trim().toLowerCase() || 'claude';
}

function engineTitleForDisplay(raw: string, descriptor?: DriverDescriptorWire): string {
  return resolveDriverDisplayTitle({ agent: raw, driver: descriptor }, 'launcher');
}

function readPendingSwitch(data: Fields): PendingSwitchInfo | undefined {
  if (!Wire.has(data, 'pending_switch')) return undefined;
  const raw = Wire.object(data, 'pending_switch');
  const target = Wire.text(raw, 'launcher').trim();
  if (!target) return undefined;
  return {
    launcher: target,
    model: Wire.text(raw, 'model').trim(),
    effort: Wire.text(raw, 'effort').trim(),
    agent: Wire.text(raw, 'agent').trim(),
    at: Wire.text(raw, 'at').trim()
  };
}

export function composerModelName(id: string): string {
  return modelDisplayName(id);
}

// PersonaWire.ModelID: ASCII IDs, including a gateway's tilde-prefixed latest alias.
export function validComposerModelID(id: string): boolean {
  return !modelIDProblem(id, (key: string): string => key);
}
function liveRow(client: ClientModel): ResourceRow | undefined {
  const selected = client.selected, manager = client.profile.manager, group = client.profile.id;
  if (!selected) return undefined;
  const selectedId = selected.session || selected.id || '';
  const selectedData: Fields = typeof selected.data === 'function' ? selected.data() : Wire.record(null);
  if (selectedId.includes('@') || Wire.bool(selectedData, 'is_subagent') || Wire.text(selectedData, 'source_kind') === 'subagent_transcript') {
    return undefined;
  }
  if (!client.connected || !client.canCompose() || !['session', 'conversation'].includes(selected.kind) ||
    selected.manager && selected.manager !== manager || selected.group && selected.group !== group) return undefined;
  const pool = (client.sessions || []).concat(client.conversations || []);
  return pool.find((s: ResourceRow) => s.manager === manager && (!s.group || s.group === group) && s.machine === selected.machine &&
    (s.session || s.id) === selectedId);
}

function claude(data: Fields): boolean {
  const agent = Wire.text(data, 'agent');
  return (!agent || agent === 'claude') && Wire.text(data, 'launcher') !== 'codex';
}

function modelCapable(data: Fields): boolean {
  const raw = data as Object as JsonObject;
  const caps = Wire.object(data, 'capabilities');
  if (Wire.has(caps, 'models') || Wire.has(caps, 'model')) return sessionHasModelsCapability(raw);
  if (Wire.bool(data, 'assistant')) return true;
  if (isPiSessionRow(raw)) {
    return Wire.text(data, 'status') !== 'offline' && (Wire.bool(caps, 'terminal') || !Wire.text(data, 'source_kind'));
  }
  const terminal = Wire.has(data, 'capabilities') ? Wire.bool(caps, 'terminal') : !Wire.text(data, 'source_kind');
  return terminal && claude(data) && !!Wire.text(data, 'pane_id');
}

function modes(data: Fields): boolean {
  const caps = Wire.object(data, 'capabilities'), assistant = Wire.bool(data, 'assistant');
  return (assistant || Wire.text(data, 'status') !== 'offline') && Wire.bool(caps, 'modes', assistant || claude(data));
}

function effortValues(data: Fields): string[] {
  const raw = data as Object as JsonObject;
  if (isPiSessionRow(raw)) {
    return isPiEffortSwitchingAllowed(raw) ? parseSessionEfforts(raw) : [];
  }
  const values = Wire.strings(data, 'efforts');
  const driver = extractDriverDescriptor(data);
  if (modes(data)) {
    if (values.length) return values;
    if (driver) {
      const resolved = resolveDriver({ agent: Wire.text(data, 'agent'), driver });
      if (resolved.effortLevels.length > 0) {
        const listed: string[] = resolved.effortLevels.slice();
        return resolved.allowAutoEffort ? ['auto'].concat(listed) : listed;
      }
      return [];
    }
    return claudeEfforts;
  }
  return !Wire.bool(data, 'assistant') && !claude(data) && Wire.text(data, 'status') !== 'offline' ? values : [];
}

function catalogEntryMatchesModel(entry: Fields, modelId: string): boolean {
  const id = Wire.text(entry, 'id').trim();
  const clean = (modelId || '').trim();
  if (!id || !clean) return false;
  if (id === clean) return true;
  const provider = Wire.text(entry, 'provider').trim();
  if (provider && (provider + '/' + id) === clean) return true;
  // Live Pi catalogs emit id as "<provider>/<model.id>" while session rows report bare "<model.id>".
  const slash = id.indexOf('/');
  return slash > 0 && !clean.includes('/') && id.slice(slash + 1) === clean;
}

function findCatalogEntry(catalog: Fields[], modelId: string, skipPlaceholderDefault: boolean = true): Fields | undefined {
  const clean = (modelId || '').trim();
  if (!clean) return undefined;
  const eligible = catalog.filter((c: Fields) => !skipPlaceholderDefault || Wire.text(c, 'id').trim() !== 'default');
  const exact = eligible.find((c: Fields) => {
    const id = Wire.text(c, 'id').trim();
    const provider = Wire.text(c, 'provider').trim();
    return id === clean || (!!provider && (provider + '/' + id) === clean);
  });
  if (exact) return exact;
  return eligible.find((c: Fields) => catalogEntryMatchesModel(c, clean));
}

function mapSessionModeSwitchError(err: Fields): string {
  const userMessage = Wire.text(err, 'userMessage');
  if (userMessage) return userMessage;
  if (Wire.bool(err, 'resultUnknown')) return 'result_unknown';
  if (Wire.number(err, 'status') === 403) return 'permission_denied';
  const code = Wire.text(err, 'code').trim().toLowerCase();
  const refusal = ultracodeRefusalKey(code);
  if (refusal) return refusal;
  if (code === 'busy') return 'pi_mode_busy';
  if (code === 'not_running') return 'pi_session_not_running';
  if (code === 'unsupported') return 'pi_mode_unsupported';
  if (code === 'bad_request' || code === 'invalid_model' || code === 'invalid_effort') return 'pi_mode_invalid';
  return 'failed';
}

function modePath(row: ResourceRow): string {
  return '/api/v1/sessions/' + encodeURIComponent(row.machine) + '/' + encodeURIComponent(row.session || row.id) + '/modes';
}

function launcher(row: ResourceRow): string {
  const data = row.data();
  return Wire.text(data, 'launcher') || (claude(data) ? 'claude' : Wire.text(data, 'agent'));
}

@ObservedV2
export class SessionComposerModes {
  @Trace catalog: Fields[] = [];
  @Trace launchers: SessionLauncher[] = [];
  @Trace locked: boolean = false;
  @Trace loading: boolean = false;
  @Trace saving: boolean = false;
  @Trace error: string = '';
  @Trace pending: string = '';
  @Trace stagedSwitch: PendingSwitchInfo | undefined = undefined;
  /** What this device asked of the ultracode switch while its request is out. */
  @Trace ultracodeAsk: UltracodeAsk | undefined = undefined;
  private sequence: number = 0;
  private key: string = '';
  private owner: ClientModel | undefined;
  private repo: HubRepository | undefined;

  private identity(client: ClientModel, row: ResourceRow): string {
    return JSON.stringify([client.scope(), client.connectionGeneration(), client.target(), row.machine, row.session || row.id, launcher(row)]);
  }

  private current(client: ClientModel): ResourceRow | undefined {
    const row = liveRow(client);
    return this.owner === client && row && this.repo === client.repo() && this.key === this.identity(client, row) ? row : undefined;
  }

  clear(): void {
    this.sequence++;
    this.key = '';
    this.owner = undefined;
    this.repo = undefined;
    this.catalog = [];
    this.launchers = [];
    this.loading = false;
    this.saving = false;
    this.error = '';
    this.pending = '';
    this.stagedSwitch = undefined;
    this.locked = false;
  }

  private isMainRow(client: ClientModel, row: ResourceRow): boolean {
    const sid = row.session || row.id;
    return !!client.mainId && (row.id === client.mainId || (!!sid && sid === client.mainId));
  }

  private isAssistantRow(client: ClientModel, row: ResourceRow): boolean {
    return row.kind === 'conversation' || this.isMainRow(client, row) || Wire.bool(row.data(), 'assistant');
  }

  isAssistant(client: ClientModel): boolean {
    const row = liveRow(client);
    return !!row && this.isAssistantRow(client, row);
  }

  usesAssistantPicker(client: ClientModel): boolean {
    return this.isAssistant(client) && assistantPickerActive(client.features);
  }

  private canSwitchSessionRow(client: ClientModel, row: ResourceRow): boolean {
    if (!row || this.isAssistantRow(client, row) || !client.canCompose()) return false;
    const d = row.data();
    if (Wire.bool(d, 'deleted') || Wire.bool(d, 'is_subagent') || (row.session || row.id).includes('@')) return false;
    const feats = client.features || [];
    return feats.includes(LAUNCHER_SWITCH_FEAT) || feats.includes(ENGINE_SWITCH_FEAT);
  }

  visible(client: ClientModel): boolean {
    const row = liveRow(client);
    if (!row) return false;
    const d = row.data();
    if (Wire.bool(d, 'deleted')) return false;
    if (this.isAssistantRow(client, row) && assistantPickerActive(client.features)) {
      return true;
    }
    return !!(this.currentModel(client) || Wire.text(d, 'effort') || parseServiceTiers(d).length > 0 || readPendingSwitch(d) || this.canSwitchSessionRow(client, row));
  }

  data(client: ClientModel): Fields { return liveRow(client)?.data() || {}; }

  /** Claude Code's ultracode switch for the running Agent (core/Ultracode.ts). */
  ultracodeOffered(client: ClientModel): boolean {
    const row = liveRow(client);
    return !!row && !this.isAssistantRow(client, row) && ultracodeOffered(row.data(), client.features || [], modes(row.data()));
  }
  /** This device's ask counts while its request is out and while the node says the change waits for the turn. */
  ultracodeSwitch(client: ClientModel): UltracodeSwitch {
    const d = this.data(client);
    return ultracodeSwitch(d, this.saving || Wire.bool(d, 'ultracode_pending') ? this.ultracodeAsk : undefined);
  }

  pendingSwitch(client: ClientModel): PendingSwitchInfo | undefined {
    return this.stagedSwitch || readPendingSwitch(this.data(client));
  }

  hasPendingSwitch(client: ClientModel): boolean {
    return !!this.pendingSwitch(client);
  }

  currentLauncher(client: ClientModel): string {
    const row = liveRow(client);
    return row ? launcher(row) : '';
  }

  currentEngine(client: ClientModel): string {
    const d = this.data(client);
    return Wire.text(d, 'agent') || Wire.text(d, 'agent_type') || Wire.text(d, 'launcher') || 'claude';
  }

  canSwitchLauncher(client: ClientModel): boolean {
    const row = this.current(client);
    return !!row && this.canSwitchSessionRow(client, row);
  }

  isCrossEngineSwitchTarget(client: ClientModel, target: SessionLauncher): boolean {
    const curDriver = extractDriverDescriptor(this.data(client));
    return normalizeEngineKind(this.currentEngine(client), curDriver) !==
      normalizeEngineKind(target.agent || target.name, target.driver);
  }

  switchableLaunchers(client: ClientModel): SessionLauncher[] {
    if (!this.canSwitchLauncher(client)) return [];
    const feats = client.features || [];
    const allowSameEngine = feats.includes(LAUNCHER_SWITCH_FEAT);
    const allowCrossEngine = feats.includes(ENGINE_SWITCH_FEAT);
    const curLauncher = this.currentLauncher(client);
    return this.launchers.filter((entry: SessionLauncher) => {
      if (entry.name === curLauncher) return true;
      return this.isCrossEngineSwitchTarget(client, entry) ? allowCrossEngine : allowSameEngine;
    });
  }

  engineDisplayName(raw: string, descriptor?: DriverDescriptorWire): string {
    return engineTitleForDisplay(raw, descriptor);
  }

  currentModel(client: ClientModel): string {
    const row = liveRow(client);
    const optimistic = row && typeof client.optimisticLaunchDisplayModel === 'function' &&
      (client.selected?.session || client.selected?.id) === (row.session || row.id)
      ? client.optimisticLaunchDisplayModel(row)
      : '';
    return resolvePreTranscriptDisplayModel(this.data(client) as Object as JsonObject, optimistic) || '';
  }

  usesLauncherDefault(client: ClientModel): boolean {
    return Wire.has(this.data(client), 'requested_model') && !this.currentModel(client);
  }

  modelName(client: ClientModel): string {
    const d = this.data(client);
    const pick = Wire.object(d, 'model_pick');
    const requested = Wire.text(d, 'requested_model').trim();
    const hasPick = Wire.has(pick, 'model') || !!Wire.text(pick, 'launcher');
    const id = this.isAssistant(client) ? (hasPick ? Wire.text(pick, 'model').trim() : requested) : this.currentModel(client);
    if (!id) return '';
    const match = findCatalogEntry(this.catalog, id, true);
    return match ? catalogModelName(id, Wire.text(match, 'name')) : composerModelName(id);
  }

  currentEffort(client: ClientModel): string {
    const d = this.data(client);
    const pick = Wire.object(d, 'model_pick');
    return explicitEffort(Wire.text(pick, 'launcher') ? Wire.text(pick, 'effort') : Wire.text(d, 'effort'));
  }

  pendingEffort(client: ClientModel): string { return explicitEffort(Wire.text(this.data(client), 'pending_effort') || this.pending); }
  efforts(client: ClientModel): string[] { return effortValues(this.data(client)); }
  speedOptions(client: ClientModel): SpeedOption[] { return speedOptionsForSession(this.data(client)); }
  currentServiceTier(client: ClientModel): string { return readCurrentServiceTier(this.data(client)); }
  speedUnavailable(client: ClientModel): string { return speedUnavailableReason(this.data(client)); }

  modeValues(client: ClientModel): string[] {
    const d = this.data(client);
    const listed = Wire.strings(d, 'modes');
    if (isPiSessionRow(d as Object as JsonObject)) {
      if (!modes(d)) return [];
      const allowedPi = piAllowedPermissionModes(Wire.bool(d, 'assistant'));
      if (listed.length) {
        const filtered = listed.filter((m: string) => allowedPi.includes(m));
        return filtered.length ? filtered : allowedPi;
      }
      return allowedPi;
    }
    if (listed.length) return listed;
    if (!modes(d)) return [];
    const driver = extractDriverDescriptor(d);
    if (driver) {
      const resolved = resolveDriver({ agent: Wire.text(d, 'agent'), driver });
      const baseModes: string[] = resolved.chatPermissionModes.length > 0
        ? resolved.chatPermissionModes.slice()
        : resolved.permissionModes.slice();
      if (baseModes.length > 0) {
        const allowBypass = Wire.bool(d, 'assistant') || Wire.bool(d, 'bypass_available');
        return allowBypass ? baseModes : baseModes.filter((m: string) => m !== 'bypassPermissions');
      }
      if (resolved.refusesStartPermissionModes) return [];
    }
    const allowed = ['default', 'acceptEdits', 'plan', 'auto'];
    if (Wire.bool(d, 'assistant') || Wire.bool(d, 'bypass_available')) allowed.push('bypassPermissions');
    return allowed;
  }

  acceptsModel(client: ClientModel): boolean {
    const row = this.current(client);
    if (!row || !modelCapable(row.data()) || this.locked || Wire.bool(row.data(), 'starting')) return false;
    if (['working', 'needs_you', 'offline'].includes(row.state) || Wire.text(row.data(), 'status') === 'offline') return false;
    if (isPiSessionRow(row.data() as Object as JsonObject) && !isPiEffortSwitchingAllowed(row.data() as Object as JsonObject)) return false;
    return true;
  }

  allowsTypedModel(client: ClientModel): boolean {
    const row = this.current(client);
    if (!row || !this.acceptsModel(client)) return false;
    const caps = Wire.object(row.data(), 'capabilities');
    return (!Wire.has(caps, 'model') && !Wire.has(caps, 'models')) || this.catalog.length > 0;
  }

  chosenModel(client: ClientModel): string {
    const id = this.currentModel(client);
    if (!id && Wire.has(this.data(client), 'requested_model')) return 'default';
    const exact = findCatalogEntry(this.catalog, id, false);
    const resolved = this.catalog.find((c: Fields) => Wire.text(c, 'id').trim() !== 'default' && Wire.text(c, 'resolved') === id);
    return Wire.text(exact || resolved || {}, 'id') || id;
  }

  async load(client: ClientModel, retry: boolean = false, models: boolean = true): Promise<void> {
    const row = liveRow(client);
    if (!row) { this.clear(); return; }
    const key = this.identity(client, row);
    if (!retry && this.key === key && this.owner === client) return;
    if (this.saving && this.key === key) return;
    this.clear();
    this.owner = client;
    this.key = key;
    this.repo = client.repo();
    this.stagedSwitch = readPendingSwitch(row.data());
    const needModels = models && modelCapable(row.data()) && !!launcher(row);
    const needLaunchers = this.canSwitchLauncher(client);
    if (!needModels && !needLaunchers) return;
    const seq = this.sequence;
    this.loading = true;
    try {
      const mid = row.machine || client.mainMachineId;
      const modelPromise: Promise<Fields | undefined> = needModels
        ? this.repo.call('/api/v1/machines/' + encodeURIComponent(mid) + '/launchers/' + encodeURIComponent(launcher(row)) + '/models')
        : Promise.resolve(undefined);
      const launcherPromise: Promise<Fields | undefined> = needLaunchers
        ? this.repo.call('/api/v1/machines/' + encodeURIComponent(mid) + '/launchers').catch((): Fields => Wire.payload([], []))
        : Promise.resolve(undefined);
      const modelResult = await modelPromise;
      const launcherResult = await launcherPromise;
      if (seq !== this.sequence || !this.current(client)) return;
      if (modelResult) {
        this.locked = Wire.bool(modelResult, 'locked');
        this.catalog = Wire.rows(modelResult, 'models').filter((m: Fields) => !!Wire.text(m, 'id') && !Wire.bool(m, 'disabled'));
      }
      if (launcherResult) {
        this.launchers = SessionLauncher.choices(Wire.rows(launcherResult, 'launchers'));
      }
    } catch (_) {
      if (this.current(client) && seq === this.sequence) this.error = 'flow_models_offline';
    } finally {
      if (this.current(client) && seq === this.sequence) this.loading = false;
    }
  }

  async stageLauncherSwitch(
    client: ClientModel,
    targetLauncher: SessionLauncher,
    model: string = '',
    effort: string = '',
    permissionMode: string = ''
  ): Promise<boolean> {
    const row = this.current(client), repo = this.repo;
    const targetName = targetLauncher.name.trim();
    if (!row || !repo || this.saving || !this.canSwitchLauncher(client) || !targetName) return false;
    const from = this.currentLauncher(client);
    const isCancel = !!from && targetName === from;
    if (!isCancel) {
      const feats = client.features || [];
      const isCross = this.isCrossEngineSwitchTarget(client, targetLauncher);
      if (isCross && !feats.includes(ENGINE_SWITCH_FEAT)) return false;
      if (!isCross && !feats.includes(LAUNCHER_SWITCH_FEAT)) return false;
    } else if (!this.hasPendingSwitch(client)) {
      return false;
    }

    const seq = this.sequence, op = util.generateRandomUUID(), path = modePath(row);
    const body = Wire.payload(['launcher'], [targetName]);
    if (from) body['from'] = from;
    if (!isCancel && model.trim()) body['model'] = model.trim();
    if (!isCancel && effort.trim()) body['effort'] = effort.trim();
    if (!isCancel && permissionMode.trim()) body['permission_mode'] = permissionMode.trim();

    this.saving = true;
    this.error = '';
    const admit = (): boolean => this.sequence === seq && !!this.current(client);
    try {
      const res = await repo.call(path, 'POST', body, op, admit);
      if (!this.current(client) || this.sequence !== seq) return false;
      const serverPending = readPendingSwitch(res);
      if (isCancel && !serverPending) {
        this.stagedSwitch = undefined;
      } else {
        this.stagedSwitch = serverPending || {
          launcher: targetName,
          model: model.trim(),
          effort: effort.trim(),
          agent: targetLauncher.agent,
          at: new Date().toISOString()
        };
      }
      await client.refresh();
      return !!this.current(client) && this.sequence === seq;
    } catch (e) {
      if (this.current(client) && this.sequence === seq) {
        const err = e as Object as Fields, userMessage = Wire.text(err, 'userMessage');
        this.error = userMessage || (Wire.bool(err, 'resultUnknown') ? 'result_unknown' : Wire.number(err, 'status') === 403 ? 'permission_denied' : 'failed');
      }
      return false;
    } finally {
      if (this.current(client) && seq === this.sequence) this.saving = false;
    }
  }

  async cancelPendingSwitch(client: ClientModel): Promise<boolean> {
    const cur = this.currentLauncher(client);
    if (!cur || !this.hasPendingSwitch(client)) return false;
    const match = this.launchers.find((entry: SessionLauncher) => entry.name === cur);
    const target = match || new SessionLauncher(cur, this.currentEngine(client), cur, true);
    return this.stageLauncherSwitch(client, target);
  }

  private allowed(client: ClientModel, field: string, value: string, ownOp: string = ''): boolean {
    const actual = this.current(client);
    if (!actual || !value || Wire.bool(actual.data(), 'deleted') || client.decision) return false;
    const path = modePath(actual);
    if (!ownOp && client.operationBlocked(path) || this.repo?.mutations?.blocked().some((r: MutationRecord) => r.path === path && r.id !== ownOp)) return false;
    if (field === 'effort') return this.efforts(client).includes(value) && (value !== this.currentEffort(client) || !!this.pendingEffort(client));
    if (field === 'service_tier') return speedOptionsForSession(actual.data()).some((opt: SpeedOption) => opt.id === value) &&
      !speedUnavailableReason(actual.data()) && readCurrentServiceTier(actual.data()) !== value;
    if (field === 'ultracode') return this.ultracodeOffered(client) && (value === 'on') !== ultracodeSwitch(actual.data()).on;
    if (field === 'header_permission') return new SessionHeaderPermissions(actual).permits(value);
    if (field === 'permission_mode') return this.modeValues(client).includes(value) && Wire.text(actual.data(), 'permission_mode') !== value;
    if (field === 'custom_model') return this.allowsTypedModel(client) && validComposerModelID(value) && this.currentModel(client) !== value && this.chosenModel(client) !== value && !shouldSkipPreTranscriptPick(actual.data() as Object as JsonObject, value);
    return field === 'model' && this.acceptsModel(client) && this.chosenModel(client) !== value && !shouldSkipPreTranscriptPick(actual.data() as Object as JsonObject, value) && this.catalog.some((entry: Fields) => catalogEntryMatchesModel(entry, value) || Wire.text(entry, 'id') === value);
  }

  unsupportedEffort(client: ClientModel, value: string): string {
    const target = findCatalogEntry(this.catalog, value, false);
    const effort = this.currentEffort(client);
    return target && Wire.has(target, 'efforts') && !Wire.strings(target, 'efforts').includes(effort) ? effort : '';
  }

  async change(client: ClientModel, field: string, value: string, showing: () => boolean): Promise<boolean> {
    const row = this.current(client), repo = this.repo;
    if (!row || !repo || this.saving || !showing() || !this.allowed(client, field, value)) return false;
    const seq = this.sequence, op = util.generateRandomUUID(), path = modePath(row);
    const target = field === 'model' ? findCatalogEntry(this.catalog, value, false) : undefined;
    const before = this.currentEffort(client);
    const keep = target && before && Wire.strings(target, 'efforts').includes(before) ? before : '';
    const body = field === 'service_tier'
      ? buildServiceTierPayload(value)
      : field === 'ultracode' ? Wire.payload(['ultracode'], [value === 'on'])
      : Wire.payload([field === 'custom_model' ? 'model' : field === 'header_permission' ? 'permission_mode' : field], [value]);
    if (field === 'effort') body['queue_effort'] = true;
    this.saving = true;
    this.error = '';
    if (field === 'ultracode') this.ultracodeAsk = { on: value === 'on' };
    const admit = (): boolean => this.sequence === seq && showing() && this.allowed(client, field, value, op);
    try {
      const result = await repo.call(path, 'POST', body, op, admit);
      if (!this.current(client) || this.sequence !== seq) return false;
      if (field !== 'service_tier') this.pending = Wire.text(result, 'pending_effort');
      const ps = readPendingSwitch(result);
      if (ps) this.stagedSwitch = ps;
      await client.refresh();
      // A live Agent takes separate mode requests. Only restore a level if a confirmed
      // switch actually reset it to this model's default. Never overwrite a newer choice.
      if (target && keep && this.sequence === seq && this.current(client) && showing()) {
        const fallback = explicitEffort(Wire.text(target, 'default_effort'));
        const restore = (own: string): boolean => this.sequence === seq && !!this.current(client) && showing() &&
          this.chosenModel(client) === value && !this.pendingEffort(client) &&
          this.currentEffort(client) === fallback && this.allowed(client, 'effort', keep, own);
        if (restore('')) {
          const request = util.generateRandomUUID();
          const response = await repo.call(path, 'POST', Wire.payload(['effort','queue_effort'], [keep,true]),
            request, (): boolean => restore(request));
          if (this.sequence !== seq || !this.current(client)) return false;
          this.pending = Wire.text(response, 'pending_effort');
          await client.refresh();
        }
      }
      return !!this.current(client) && this.sequence === seq;
    } catch (e) {
      if (this.current(client) && this.sequence === seq) {
        this.error = mapSessionModeSwitchError(e as Object as Fields);
      }
      if (field === 'ultracode') this.ultracodeAsk = undefined;
      return false;
    } finally {
      if (this.current(client) && seq === this.sequence) this.saving = false;
    }
  }
}
