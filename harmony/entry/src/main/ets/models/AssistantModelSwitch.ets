import { explicitEffort } from '../core/ModelDisplay';
import { util } from '@kit.ArkTS';
import type { ClientModel } from './ClientModel';
import type { HubRepository } from './HubRepository';
import { segment } from './HubRepository';
import { ResourceRow, Wire } from './Wire';
import type { JsonObject } from '../core/Domain';
import type { DriverDescriptorWire } from '../core/DriverDescriptor';
import {
  isPiEffortSwitchingAllowed,
  isPiSessionRow,
  parseSessionEfforts
} from '../core/ComposerIdentity';
import type {
  AssistantDefaultRule,
  AssistantEffectiveSetup,
  AssistantLauncherCatalog,
  AssistantLauncherOption,
  AssistantModelOption,
  AssistantPickState,
  AssistantSessionSnapshot,
  SegmentCarryMode
} from '../core/AssistantModelSwitchLogic';
import {
  ASSISTANT_MODEL_PICK_PIN_FEATURE,
  ASSISTANT_SEGMENTS_FEATURE,
  buildModelPickBody,
  buildModelPickPinBody,
  buildNewSegmentRequest,
  buildStrictSwitchRequest,
  classifyNewSegmentHttpFailure,
  defaultRuleForConversation,
  effectiveAssistantSetup,
  isExplicitSwitchHandoffRequired,
  isLauncherPickableUnderSupervision,
  isOtherEngine,
  isSuccessSwitchPhase,
  isTerminalSwitchPhase,
  isUncertainSwitchPhase,
  isValidSegmentCarry,
  launcherEngine,
  launcherSupervisionPolicy,
  mapModelPickError,
  mergeMainCatalog,
  otherEngineName,
  selectedModelForLauncher,
  selectionAliases,
  sessionEngine,
  switchNeeded,
  visibleLauncherModels
} from '../core/AssistantModelSwitchLogic';

interface ExecutionRouteParts {
  channel: string;
  runtime: string;
}

function executionRouteParts(name: string): ExecutionRouteParts {
  const clean = (name || '').trim();
  if (!clean.startsWith('execution:')) return { channel: '', runtime: '' };
  const parts = clean.split(':');
  return {
    channel: (parts[1] || '').trim(),
    runtime: parts.slice(2).join(':').trim()
  };
}

function parseLauncherOption(raw: Record<string, Object>): AssistantLauncherOption {
  const name = Wire.text(raw, 'name').trim();
  const unavailableReason = Wire.text(raw, 'reason', Wire.text(raw, 'error'));
  let runtimeAgent = Wire.text(raw, 'runtime', Wire.text(raw, 'agent_type', Wire.text(raw, 'agent'))).trim();
  if (!runtimeAgent && name.startsWith('execution:')) {
    runtimeAgent = executionRouteParts(name).runtime;
  }
  // Pass the raw descriptor through; the core comparison helpers parse it.
  const driverRaw = Wire.object(raw, 'driver');
  const driver = Object.keys(driverRaw).length > 0 ? driverRaw as Object as DriverDescriptorWire : undefined;
  return {
    name,
    displayName: Wire.text(raw, 'display_name', Wire.text(raw, 'name')).trim(),
    runtimeAgent,
    source: Wire.text(raw, 'source').trim(),
    model: Wire.text(raw, 'model').trim(),
    effort: Wire.text(raw, 'effort').trim(),
    assistant: Wire.bool(raw, 'assistant'),
    supervisionPolicy: Wire.bool(raw, 'supervision_policy'),
    unavailableReason,
    driver
  };
}

function parseLauncherCatalog(raw: Record<string, Object>): AssistantLauncherCatalog {
  const def = Wire.object(raw, 'default');
  const defLauncher = Wire.text(def, 'provider', Wire.text(def, 'launcher')).trim();
  const defModel = Wire.text(def, 'model').trim();
  const defEffort = Wire.text(def, 'effort').trim();
  return {
    launchers: Wire.rows(raw, 'launchers').map(parseLauncherOption).filter((l: AssistantLauncherOption) => !!l.name),
    unavailable: Wire.rows(raw, 'unavailable').map(parseLauncherOption).filter((l: AssistantLauncherOption) => !!l.name),
    defaultConfig: defLauncher ? { launcher: defLauncher, model: defModel, effort: defEffort } : undefined
  };
}

function parseModelOption(raw: Record<string, Object>): AssistantModelOption {
  const id = Wire.text(raw, 'id').trim();
  const unavailObj = Wire.text(raw, 'unavailable_until');
  return {
    id,
    name: Wire.text(raw, 'name', id).trim(),
    description: Wire.text(raw, 'description').trim(),
    resolved: Wire.text(raw, 'resolved').trim(),
    // A concrete ID can be the recommended model. Only the sentinel follows the launcher.
    isDefault: id === 'default',
    launcherDefault: Wire.bool(raw, 'default'),
    disabled: Wire.bool(raw, 'disabled'),
    unavailableUntil: unavailObj,
    efforts: Wire.strings(raw, 'efforts'),
    aliases: Wire.strings(raw, 'aliases'),
    ownedBy: Wire.text(raw, 'owned_by').trim() || undefined
  };
}

function parsePickState(data: Record<string, Object>): AssistantPickState | undefined {
  if (!Wire.has(data, 'model_pick')) return undefined;
  const pick = Wire.object(data, 'model_pick');
  const launcher = Wire.text(pick, 'launcher').trim();
  if (!launcher) return undefined;
  return {
    launcher,
    model: Wire.text(pick, 'model').trim(),
    effort: Wire.text(pick, 'effort').trim(),
    runtime: Wire.text(pick, 'runtime').trim(),
    channel: Wire.text(pick, 'channel').trim(),
    pinned: Wire.bool(pick, 'pinned')
  };
}

export function sessionSnapshotFromRow(row: ResourceRow): AssistantSessionSnapshot {
  const data = row.data();
  const launcher = Wire.text(data, 'launcher').trim();
  const agent = Wire.text(data, 'agent').trim();
  const sourceKind = Wire.text(data, 'source_kind').trim();
  const sourceInstanceId = Wire.text(data, 'source_instance_id').trim();
  const driverRaw = Wire.object(data, 'driver');
  const driver = Object.keys(driverRaw).length > 0 ? driverRaw as Object as DriverDescriptorWire : undefined;
  return {
    launcher,
    model: row.kind === 'conversation' ? '' : Wire.text(data, 'model').trim(),
    requestedModel: typeof data['requested_model'] === 'string' ? Wire.text(data, 'requested_model').trim() : undefined,
    effort: Wire.text(data, 'effort').trim(),
    agent,
    sourceKind,
    sourceInstanceId,
    isCodex: Wire.bool(data, 'codex') || agent === 'codex' || launcher === 'codex' || launcher === 'codex-app',
    pick: parsePickState(data),
    driver
  };
}

function mapAssistantSwitchError(errObj: Record<string, Object>): string {
  const userMessage = Wire.text(errObj, 'userMessage').trim();
  if (userMessage) return userMessage;
  const code = Wire.text(errObj, 'code').trim().toLowerCase();
  if (code === 'busy') return 'pi_mode_busy';
  if (code === 'not_running') return 'pi_session_not_running';
  if (code === 'unsupported') return 'pi_mode_unsupported';
  if (code === 'bad_request' || code === 'invalid_model' || code === 'invalid_effort') return 'pi_mode_invalid';
  return mapModelPickError(Wire.number(errObj, 'status'), Wire.text(errObj, 'code'), userMessage);
}

@ObservedV2
export class AssistantModelSwitchController {
  @Trace loading: boolean = false;
  @Trace saving: boolean = false;
  @Trace error: string = '';
  @Trace notice: string = '';

  @Trace defaultRule: AssistantDefaultRule = 'main';
  @Trace launchers: AssistantLauncherOption[] = [];
  @Trace unavailableLaunchers: AssistantLauncherOption[] = [];
  @Trace effectiveSetup: AssistantEffectiveSetup = {
    launcher: 'claude',
    model: '',
    effort: '',
    source: 'running',
    picked: false
  };

  @Trace sessionEfforts: string[] = [];
  @Trace sessionIsPi: boolean = false;

  @Trace inspectedLauncher: string = '';
  @Trace targetMachineId: string = '';
  @Trace models: AssistantModelOption[] = [];
  @Trace visibleModels: AssistantModelOption[] = [];
  @Trace aliases: Record<string, string> = {};
  @Trace unavailableModelMap: Record<string, string> = {};
  @Trace modelsLocked: boolean = false;
  @Trace modelsLoading: boolean = false;
  @Trace hasModelCatalog: boolean = false;
  @Trace private catalogFresh: boolean = false;
  @Trace launchersFresh: boolean = false;
  @Trace modelsError: string = '';

  @Trace segmentsSupported: boolean = false;
  @Trace segmentsEnabled: boolean = false;
  @Trace segmentEpoch: number = 1;
  @Trace supervisionRequired: boolean = false;
  @Trace pickPinned: boolean = false;
  @Trace activeSwitchOp: string = '';
  @Trace activeSwitchPhase: string = '';
  @Trace activeSwitchError: string = '';
  @Trace switchPending: boolean = false;
  @Trace switchUncertain: boolean = false;
  @Trace missingSavedLauncher: string = '';

  @Trace newSegmentBusy: boolean = false;
  @Trace newSegmentCarry: string = '';
  @Trace newSegmentOpId: string = '';
  @Trace newSegmentPinnedEpoch: number = 0;
  @Trace newSegmentError: string = '';
  @Trace newSegmentDoneRevision: number = 0;
  @Trace newSegmentEpochInvalidated: boolean = false;
  private newSegmentOpSeq: number = 0;
  private newSegmentRefreshSeq: number = 0;
  private pendingNewSegmentOpId: string = '';
  private pendingNewSegmentRow: ResourceRow | undefined = undefined;
  private pendingNewSegmentGen: number = 0;
  private pendingNewSegmentScope: string = '';
  private pendingNewSegmentOpSeq: number = 0;

  @Trace confirmSwitchOpen: boolean = false;
  @Trace pendingSwitchTargetLauncher: string = '';
  @Trace pendingSwitchTargetLabel: string = '';
  @Trace pendingSwitchTargetModel: string = '';
  @Trace pendingSwitchTargetEffort: string = '';
  @Trace pendingSwitchTargetRuntime: string = '';
  @Trace pendingSwitchTargetChannel: string = '';
  @Trace pendingSwitchTargetReason: string = '';

  @Trace private uncertainOperationId: string = '';
  private frozenSwitchPayload: Record<string, Object> | undefined = undefined;
  @Trace private frozenSwitchOpId: string = '';
  private pollTimer: number = -1;
  private sequence: number = 0;
  private targetKey: string = '';
  private ownerScope: string = '';
  private owner: ClientModel | undefined = undefined;
  private generation: number | undefined = undefined;
  private modelRequest: number = 0;
  private liveSession: AssistantSessionSnapshot | undefined = undefined;
  private mainCatalogCache: AssistantLauncherCatalog | undefined = undefined;
  private superviseCatalogCache: AssistantLauncherCatalog | undefined = undefined;

  private invalidateConnection(): void {
    // A disconnect can interrupt a switch between its POST and the final
    // receipt. Keep the frozen operation for an explicit, idempotent retry.
    if ((this.saving || this.switchPending) && this.frozenSwitchPayload && this.frozenSwitchOpId) {
      this.switchUncertain = true;
      this.uncertainOperationId = this.frozenSwitchOpId;
    }
    this.switchPending = false;
    this.sequence++;
    this.generation = undefined;
    this.launchersFresh = false;
    this.catalogFresh = false;
    this.clearPoll();
    this.loading = false;
    this.saving = false;
    this.newSegmentBusy = false;
    this.pendingNewSegmentOpId = '';
    this.pendingNewSegmentRow = undefined;
    this.modelsLoading = false;
    this.confirmSwitchOpen = false;
  }

  private clearModels(): void {
    this.modelRequest++;
    this.modelsLoading = false;
    this.modelsError = '';
    this.hasModelCatalog = false;
    this.catalogFresh = false;
    this.models = [];
    this.visibleModels = [];
    this.aliases = {};
    this.modelsLocked = false;
    this.unavailableModelMap = {};
  }

  dispose(): void {
    this.invalidateConnection();
    this.owner = undefined;
    this.ownerScope = '';
    this.targetKey = '';
    this.clearModels();
    this.liveSession = undefined;
    this.mainCatalogCache = undefined;
    this.superviseCatalogCache = undefined;
    this.launchers = [];
    this.unavailableLaunchers = [];
    this.targetMachineId = '';
    this.inspectedLauncher = '';
    this.missingSavedLauncher = '';
    this.defaultRule = 'main';
    this.effectiveSetup = { launcher: '', model: '', effort: '', source: 'running', picked: false };
    this.sessionEfforts = [];
    this.sessionIsPi = false;
    this.segmentsSupported = false;
    this.segmentsEnabled = false;
    this.segmentEpoch = 1;
    this.supervisionRequired = false;
    this.pickPinned = false;
    this.clearSwitchTarget();
  }

  private clearSwitchTarget(): void {
    this.activeSwitchOp = '';
    this.activeSwitchPhase = '';
    this.activeSwitchError = '';
    this.switchPending = false;
    this.switchUncertain = false;
    this.pendingSwitchTargetLauncher = '';
    this.pendingSwitchTargetLabel = '';
    this.pendingSwitchTargetModel = '';
    this.pendingSwitchTargetEffort = '';
    this.pendingSwitchTargetRuntime = '';
    this.pendingSwitchTargetChannel = '';
    this.pendingSwitchTargetReason = '';
    this.error = '';
    this.notice = '';
    this.frozenSwitchPayload = undefined;
    this.frozenSwitchOpId = '';
    this.uncertainOperationId = '';
    this.resetNewSegmentState();
  }

  resetNewSegmentState(): void {
    this.newSegmentOpSeq++;
    this.newSegmentRefreshSeq++;
    this.newSegmentBusy = false;
    this.newSegmentCarry = '';
    this.newSegmentOpId = '';
    this.newSegmentPinnedEpoch = 0;
    this.newSegmentError = '';
    this.newSegmentEpochInvalidated = false;
    this.pendingNewSegmentOpId = '';
    this.pendingNewSegmentRow = undefined;
    this.pendingNewSegmentGen = 0;
    this.pendingNewSegmentScope = '';
    this.pendingNewSegmentOpSeq = 0;
  }

  private clearNewSegmentRetryAttempt(): void {
    this.newSegmentCarry = '';
    this.newSegmentOpId = '';
    this.newSegmentPinnedEpoch = 0;
    this.pendingNewSegmentOpId = '';
    this.pendingNewSegmentRow = undefined;
    this.pendingNewSegmentGen = 0;
    this.pendingNewSegmentScope = '';
    this.pendingNewSegmentOpSeq = 0;
  }

  private settleNewSegmentSuccess(nextEpoch: number): void {
    const pinned = this.newSegmentPinnedEpoch;
    if (nextEpoch >= 1) this.segmentEpoch = Math.floor(nextEpoch);
    else if (pinned >= 1) this.segmentEpoch = Math.max(this.segmentEpoch, pinned + 1);
    else if (this.segmentEpoch >= 1) this.segmentEpoch = this.segmentEpoch + 1;
    this.switchPending = false;
    this.switchUncertain = false;
    this.uncertainOperationId = '';
    this.frozenSwitchPayload = undefined;
    this.frozenSwitchOpId = '';
    this.resetNewSegmentState();
    this.notice = 'assistant_new_segment_done';
    this.newSegmentDoneRevision++;
  }

  private async syncAfterNewSegmentSuccess(
    client: ClientModel,
    row: ResourceRow,
    seq: number,
    gen: number,
    scope: string
  ): Promise<void> {
    try {
      await client.refresh();
      if (this.current(seq) && client.owns(gen, scope) && this.sameConversation(client, row)) {
        await client.loadChat(row);
      }
    } catch (_) {
      // Refresh/reload errors must never convert a committed segment rotation into a failed mutation.
    }
  }

  async startNewSegment(
    client: ClientModel,
    row: ResourceRow,
    carry: SegmentCarryMode,
    blocked: boolean = false
  ): Promise<boolean> {
    if (!isValidSegmentCarry(carry)) {
      if (!this.newSegmentBusy) this.newSegmentError = 'assistant_new_segment_unavailable';
      return false;
    }
    if ((this.switchUncertain || !!this.uncertainOperationId) &&
      (!this.newSegmentOpId || this.uncertainOperationId !== this.newSegmentOpId)) {
      if (!this.newSegmentBusy) this.newSegmentError = 'assistant_new_segment_busy';
      return false;
    }
    if (blocked || this.newSegmentBusy || this.switchPending || this.saving || this.newSegmentEpochInvalidated) {
      if (!this.newSegmentBusy) this.newSegmentError = 'assistant_new_segment_busy';
      return false;
    }
    if (!this.segmentsEnabled || !Number.isSafeInteger(this.segmentEpoch) || this.segmentEpoch < 1) {
      this.newSegmentError = 'assistant_new_segment_unavailable';
      return false;
    }
    if (this.newSegmentCarry && this.newSegmentCarry !== carry) {
      this.newSegmentError = 'assistant_new_segment_busy';
      return false;
    }
    const cid = this.conversationId(row);
    const machineId = (row.machine || client.mainMachineId || '').trim();
    const seq = this.sequence;
    const gen = client.connectionGeneration();
    const scope = client.scope();
    if (!cid || !machineId || !this.current(seq) || !this.sameConversation(client, row)) {
      this.newSegmentError = 'assistant_new_segment_unavailable';
      return false;
    }
    const epoch = this.newSegmentPinnedEpoch >= 1 ? this.newSegmentPinnedEpoch : this.segmentEpoch;
    const opId = this.newSegmentOpId || util.generateRandomUUID();
    const reqBody = buildNewSegmentRequest({
      machineId,
      operationId: opId,
      expectedEpoch: epoch,
      carry
    });
    if (!reqBody) {
      this.newSegmentError = 'assistant_new_segment_unavailable';
      return false;
    }
    const myOpSeq = ++this.newSegmentOpSeq;
    this.newSegmentBusy = true;
    this.newSegmentError = '';
    this.newSegmentOpId = opId;
    this.newSegmentCarry = carry;
    this.newSegmentPinnedEpoch = epoch;
    let committedSuccess = false;
    try {
      const repo = client.repo();
      const resp = await repo.call(
        '/api/v1/assistant/conversations/' + segment(cid) + '/new-segment',
        'POST',
        reqBody,
        opId
      );
      if (!this.current(seq) || this.newSegmentOpSeq !== myOpSeq || !client.owns(gen, scope) || !this.sameConversation(client, row)) {
        return false;
      }
      const phase = Wire.text(resp, 'phase', 'preparing');
      const rawEpoch = resp['epoch'];
      const nextEpoch = typeof rawEpoch === 'number' && Number.isSafeInteger(rawEpoch) && rawEpoch >= 1 ? rawEpoch : 0;
      if (nextEpoch >= 1) this.segmentEpoch = Math.floor(nextEpoch);
      const returnedOpId = Wire.text(resp, 'operation_id', opId) || opId;
      this.activeSwitchOp = returnedOpId;
      this.activeSwitchPhase = phase;
      this.switchUncertain = isUncertainSwitchPhase(phase);
      if (isSuccessSwitchPhase(phase)) {
        committedSuccess = true;
        this.settleNewSegmentSuccess(nextEpoch);
      } else if (this.switchUncertain) {
        this.newSegmentOpId = returnedOpId;
        this.uncertainOperationId = returnedOpId;
        this.switchPending = false;
        this.pendingNewSegmentOpId = '';
        this.pendingNewSegmentRow = undefined;
        this.newSegmentError = 'assistant_model_switch_uncertain';
        return false;
      } else if (isTerminalSwitchPhase(phase)) {
        this.switchPending = false;
        this.switchUncertain = false;
        if (this.uncertainOperationId === opId || this.uncertainOperationId === returnedOpId) {
          this.uncertainOperationId = '';
        }
        const msg = Wire.text(resp, 'error') || 'failed';
        this.clearNewSegmentRetryAttempt();
        this.newSegmentError = msg;
        return false;
      } else {
        if (this.uncertainOperationId === opId) this.uncertainOperationId = returnedOpId;
        this.newSegmentOpId = returnedOpId;
        this.switchPending = true;
        this.pendingNewSegmentOpId = returnedOpId;
        this.pendingNewSegmentRow = row;
        this.pendingNewSegmentGen = gen;
        this.pendingNewSegmentScope = scope;
        this.pendingNewSegmentOpSeq = myOpSeq;
        this.schedulePoll(repo, cid, machineId, returnedOpId, seq, myOpSeq, gen, scope, row);
        return true;
      }
    } catch (e) {
      if (!this.current(seq) || this.newSegmentOpSeq !== myOpSeq || !client.owns(gen, scope) || !this.sameConversation(client, row)) {
        return false;
      }
      const errObj = e as Object as Record<string, Object>;
      const kind = classifyNewSegmentHttpFailure({
        status: Wire.number(errObj, 'status', 0),
        resultUnknown: Wire.bool(errObj, 'resultUnknown'),
        resultPending: Wire.bool(errObj, 'resultPending')
      });
      this.pendingNewSegmentOpId = '';
      this.pendingNewSegmentRow = undefined;
      this.pendingNewSegmentGen = 0;
      this.pendingNewSegmentScope = '';
      this.pendingNewSegmentOpSeq = 0;
      if (kind === 'definitive' || kind === 'definitive_409') {
        if (this.uncertainOperationId === opId) {
          this.uncertainOperationId = '';
          this.switchUncertain = false;
        }
        this.clearNewSegmentRetryAttempt();
        if (kind === 'definitive_409') {
          this.newSegmentEpochInvalidated = true;
          const rSeq = ++this.newSegmentRefreshSeq;
          void this.loadSegmentsState(client.repo(), cid, machineId, seq, rSeq, myOpSeq);
        }
      } else {
        this.switchUncertain = true;
        this.uncertainOperationId = opId;
        this.activeSwitchOp = opId;
      }
      this.newSegmentError = mapAssistantSwitchError(errObj);
      return false;
    } finally {
      if (seq === this.sequence && this.newSegmentOpSeq === myOpSeq && !this.pendingNewSegmentOpId) {
        this.newSegmentBusy = false;
      }
    }
    if (committedSuccess) {
      await this.syncAfterNewSegmentSuccess(client, row, seq, gen, scope);
      return true;
    }
    return false;
  }

  private clearPoll(): void {
    if (this.pollTimer !== -1) {
      clearTimeout(this.pollTimer);
      this.pollTimer = -1;
    }
  }

  private conversationId(row: ResourceRow): string {
    return row.session || row.id;
  }

  private purposeFor(rule: AssistantDefaultRule): string {
    return rule === 'supervise' ? 'assistant.supervise' : 'assistant';
  }

  private conversationKey(client: ClientModel, row: ResourceRow): string {
    return JSON.stringify([client.scope(), row.group, row.manager, row.kind, row.machine || client.mainMachineId,
      this.conversationId(row)]);
  }

  sameConversation(client: ClientModel, row: ResourceRow): boolean {
    return this.owner === client && this.targetKey === this.conversationKey(client, row);
  }

  private current(seq: number): boolean {
    const client = this.owner;
    return seq === this.sequence && !!client && (client.connected || client.demo) &&
      this.generation === client.connectionGeneration() && this.ownerScope === client.scope();
  }

  canPickFromCatalog(): boolean {
    return this.catalogFresh && !this.loading && !this.modelsLoading && this.current(this.sequence);
  }

  private showSelection(snap: AssistantSessionSnapshot): void {
    this.effectiveSetup = effectiveAssistantSetup(snap, this.mainCatalogCache, this.defaultRule, this.superviseCatalogCache);
    this.pickPinned = snap.pick?.pinned === true;
    const saved = snap.pick?.launcher || '';
    this.missingSavedLauncher = saved && !this.launchers.some((l: AssistantLauncherOption) => l.name === saved) ? saved : '';
  }

  // A roster update can change the actual pick while the catalog stays open.
  // Keep the snapshot identity across unrelated pushes so they cannot undo a local receipt.
  private observeSelection(row: ResourceRow): void {
    const raw = row.data() as Object as JsonObject;
    const efforts = parseSessionEfforts(raw);
    if (efforts.length !== this.sessionEfforts.length ||
      efforts.some((level: string, index: number) => this.sessionEfforts[index] !== level)) this.sessionEfforts = efforts;
    this.sessionIsPi = isPiSessionRow(raw);
    const snap = sessionSnapshotFromRow(row);
    if (this.liveSession && JSON.stringify(this.liveSession) === JSON.stringify(snap)) return;
    this.liveSession = snap;
    this.showSelection(snap);
  }

  async load(
    client: ClientModel,
    row: ResourceRow,
    forceRefresh: boolean = false,
    preferSwitchLauncher: boolean = false
  ): Promise<void> {
    const cid = this.conversationId(row);
    const machineId = row.machine || client.mainMachineId;
    // A live push replaces the row object. Retry only on an explicit refresh, a
    // different connection or a different chat, even if the last read failed.
    if (!this.sameConversation(client, row)) {
      this.dispose();
      this.owner = client;
      this.ownerScope = client.scope();
      this.targetKey = this.conversationKey(client, row);
      this.targetMachineId = machineId;
    }
    if (!cid || !machineId || (!client.connected && !client.demo)) {
      this.invalidateConnection();
      return;
    }
    const generation = client.connectionGeneration();
    if (!forceRefresh && this.generation === generation) {
      this.observeSelection(row);
      return;
    }
    if (this.generation !== undefined && this.generation !== generation) this.invalidateConnection();
    this.generation = generation;
    this.clearPoll();
    const seq = ++this.sequence;
    this.loading = true;
    this.launchersFresh = false;
    this.modelsLoading = false;
    this.catalogFresh = false;
    this.modelsError = '';
    this.error = '';

    const data = row.data();
    const sidebar = Wire.parse(client.sidebarConfig);
    const leaders = Wire.strings(sidebar, 'leaders');
    const bgSupervisor = Wire.text(sidebar, 'background_supervisor');
    const isMain = cid === client.mainId && (!client.mainMachineId || machineId === client.mainMachineId);
    const isSupervisor = (!!bgSupervisor && cid === bgSupervisor) || Wire.bool(data, 'supervisor') || Wire.text(data, 'origin') === 'supervisor';
    const isLeader = leaders.includes(cid);
    const rule = defaultRuleForConversation(isMain, isSupervisor, isLeader, Wire.text(data, 'origin'));
    this.defaultRule = rule;
    this.observeSelection(row);

    const targetMachine = (this.targetMachineId || machineId).trim();
    const refreshSuffix = forceRefresh ? '&refresh=1' : '';
    try {
      const repo = client.repo();
      const sharedPath = '/api/v1/machines/' + segment(targetMachine) + '/launchers?purpose=assistant' + refreshSuffix;
      const ownMainPath = '/api/v1/machines/' + segment(targetMachine) + '/launchers?purpose=assistant.main' + refreshSuffix;
      const requests: Promise<Record<string, Object>>[] = [
        repo.call(sharedPath),
        repo.call(ownMainPath)
      ];
      if (rule === 'supervise') {
        const supPath = '/api/v1/machines/' + segment(targetMachine) + '/launchers?purpose=assistant.supervise' + refreshSuffix;
        requests.push(repo.call(supPath));
      }
      const results = await Promise.all(requests);
      if (!this.current(seq)) return;

      const sharedCat = parseLauncherCatalog(results[0]);
      const mainOwnCat = parseLauncherCatalog(results[1]);
      this.mainCatalogCache = mergeMainCatalog(sharedCat, mainOwnCat);
      this.superviseCatalogCache = results.length > 2 ? parseLauncherCatalog(results[2]) : undefined;

      this.launchers = this.mainCatalogCache.launchers;
      this.unavailableLaunchers = this.mainCatalogCache.unavailable;

      if (this.liveSession) this.showSelection(this.liveSession);

      await this.loadSegmentsState(repo, cid, machineId, seq);
      if (!this.current(seq)) return;

      this.launchersFresh = true;
      const switchCandidate = preferSwitchLauncher
        ? this.launchers.find((l: AssistantLauncherOption) => this.requiresExplicitSwitch(row, l))
        : undefined;
      const initialLauncher = this.inspectedLauncher && this.launchers.some((l: AssistantLauncherOption) => l.name === this.inspectedLauncher)
        ? this.inspectedLauncher
        : (switchCandidate?.name ||
          (this.effectiveSetup.launcher && this.launchers.some((l: AssistantLauncherOption) => l.name === this.effectiveSetup.launcher)
            ? this.effectiveSetup.launcher
            : (this.launchers[0]?.name || this.effectiveSetup.launcher)));
      if (initialLauncher) {
        await this.loadModelsForLauncher(client, row, initialLauncher, forceRefresh, seq);
      } else {
        this.inspectedLauncher = '';
        this.clearModels();
      }
    } catch (e) {
      if (!this.current(seq)) return;
      const errObj = e as Object as Record<string, Object>;
      this.error = mapAssistantSwitchError(errObj);
    } finally {
      if (seq === this.sequence) this.loading = false;
    }
  }

  private async loadSegmentsState(
    repo: HubRepository,
    cid: string,
    machineId: string,
    seq: number,
    refreshSeq: number = -1,
    opSeq: number = -1
  ): Promise<void> {
    const ownedRecovery = (): boolean => refreshSeq < 0 || (refreshSeq === this.newSegmentRefreshSeq && opSeq === this.newSegmentOpSeq);
    try {
      const globalSeg = await repo.call('/api/v1/assistant/segments');
      if (!this.current(seq) || !ownedRecovery()) return;
      this.segmentsSupported = true;
      this.segmentsEnabled = Wire.bool(globalSeg, 'enabled');
    } catch (_) {
      if (!this.current(seq) || !ownedRecovery()) return;
      this.segmentsSupported = false;
      this.segmentsEnabled = false;
    }

    try {
      const chatSeg = await repo.call('/api/v1/assistant/conversations/' + segment(cid) + '/segments?machine_id=' + segment(machineId));
      if (!this.current(seq) || !ownedRecovery()) return;
      this.segmentsEnabled = Wire.bool(chatSeg, 'enabled');
      if (refreshSeq >= 0) {
        const rawEpoch = chatSeg['epoch'];
        if (typeof rawEpoch === 'number' && Number.isSafeInteger(rawEpoch) && rawEpoch >= 1) {
          this.segmentEpoch = rawEpoch;
          this.newSegmentEpochInvalidated = false;
        } else {
          this.newSegmentEpochInvalidated = true;
          this.newSegmentError = 'assistant_new_segment_unavailable';
        }
      } else {
        const epoch = Wire.number(chatSeg, 'epoch', 1);
        this.segmentEpoch = epoch >= 1 ? Math.floor(epoch) : 1;
      }
      this.supervisionRequired = Wire.bool(chatSeg, 'supervision_required');
      const sw = Wire.object(chatSeg, 'switch');
      this.activeSwitchOp = Wire.text(sw, 'operation_id');
      this.activeSwitchPhase = Wire.text(sw, 'phase');
      this.activeSwitchError = Wire.text(sw, 'error');
      this.switchPending = !!this.activeSwitchOp && !isTerminalSwitchPhase(this.activeSwitchPhase);
      const unresolved = !this.activeSwitchOp && this.switchUncertain && !!this.frozenSwitchOpId;
      this.switchUncertain = unresolved || isUncertainSwitchPhase(this.activeSwitchPhase);
      if (this.activeSwitchOp && (this.activeSwitchOp !== this.frozenSwitchOpId ||
        (!this.switchUncertain && !this.switchPending))) {
        this.frozenSwitchPayload = undefined;
        this.frozenSwitchOpId = '';
        this.uncertainOperationId = '';
      }
      if (this.switchUncertain && this.activeSwitchOp) {
        this.uncertainOperationId = this.activeSwitchOp;
      }
      if (this.switchPending && this.activeSwitchOp) {
        this.schedulePoll(repo, cid, machineId, this.activeSwitchOp, seq);
      }
    } catch (_) {
      if (refreshSeq >= 0 && this.current(seq) && ownedRecovery()) {
        this.newSegmentError = 'assistant_new_segment_unavailable';
      }
      // Older hub without per-conversation segments endpoint keeps segments optional.
    }
  }

  async loadModelsForLauncher(
    client: ClientModel,
    row: ResourceRow,
    launcherName: string,
    refresh: boolean = false,
    expectedSeq?: number
  ): Promise<void> {
    const seq = expectedSeq ?? this.sequence;
    if (!this.launchersFresh || !this.current(seq) || !this.sameConversation(client, row)) return;
    const machineId = (this.targetMachineId || row.machine || client.mainMachineId).trim();
    if (!machineId || !launcherName) return;

    if (this.inspectedLauncher !== launcherName) this.clearModels();
    this.inspectedLauncher = launcherName;
    const request = ++this.modelRequest;
    this.catalogFresh = false;
    this.modelsLoading = true;
    this.modelsError = '';
    try {
      const path = '/api/v1/machines/' + segment(machineId) + '/launchers/' + segment(launcherName) +
        '/models?purpose=assistant' + (refresh ? '&refresh=1' : '');
      const result = await client.repo().call(path);
      if (!this.current(seq) || request !== this.modelRequest) return;
      this.modelsLocked = !!Wire.text(result, 'locked');
      const catalogAgent = Wire.text(result, 'agent').trim().toLowerCase();
      const rawRows = Wire.rows(result, 'models');
      const isLivePiCatalog = catalogAgent === 'pi' && launcherName.trim() !== 'pi-web' &&
        rawRows.some((m: Record<string, Object>) => {
          const mid = Wire.text(m, 'id').trim();
          return !!mid && mid !== 'default';
        });
      const rawModels = rawRows.map(parseModelOption)
        .filter((m: AssistantModelOption) => !!m.id);
      this.models = rawModels;
      this.visibleModels = visibleLauncherModels(rawModels, this.modelsLocked);
      this.aliases = selectionAliases(rawModels);
      if (isLivePiCatalog) {
        for (const m of rawModels) {
          const slash = m.id.indexOf('/');
          if (slash > 0) {
            const bare = m.id.slice(slash + 1).toLowerCase();
            if (this.aliases[bare] === undefined) this.aliases[bare] = m.id;
          }
        }
      }
      const unavail: Record<string, string> = {};
      if (Wire.has(result, 'unavailable_models')) {
        const mapObj = Wire.object(result, 'unavailable_models');
        for (const k of Object.keys(mapObj)) {
          const v = mapObj[k];
          unavail[k] = typeof v === 'string' ? v as string : '1';
        }
      }
      this.unavailableModelMap = unavail;
      this.hasModelCatalog = true;
      this.catalogFresh = true;
    } catch (_) {
      if (!this.current(seq) || request !== this.modelRequest) return;
      // Leave the last good rows visible but read-only until a successful retry.
      this.modelsError = 'flow_models_offline';
    } finally {
      if (seq === this.sequence && request === this.modelRequest) this.modelsLoading = false;
    }
  }

  selectedModelIdFor(launcherName: string): string | undefined {
    const id = selectedModelForLauncher(this.effectiveSetup, launcherName, this.aliases);
    if (id === '' && this.modelsLocked && this.visibleModels.length === 1 && !this.visibleModels[0].isDefault) {
      return this.visibleModels[0].id;
    }
    return id;
  }

  private isInspectedLauncherPi(): boolean {
    const opt = this.launchers.find((l: AssistantLauncherOption) => l.name === this.inspectedLauncher);
    if (opt) return launcherEngine(opt) === 'pi';
    const clean = (this.inspectedLauncher || '').trim().toLowerCase();
    if (clean) return clean === 'pi' || clean.startsWith('execution:pi:');
    return this.sessionIsPi;
  }

  private findSelectedModelOption(): AssistantModelOption | undefined {
    const selectedId = this.selectedModelIdFor(this.inspectedLauncher);
    if (selectedId === undefined) {
      return this.models.find((m: AssistantModelOption) => m.isDefault);
    }
    const exact = this.models.find((m: AssistantModelOption) => (m.isDefault ? selectedId === '' : m.id === selectedId));
    if (exact) return exact;
    if (selectedId && !selectedId.includes('/')) {
      return this.models.find((m: AssistantModelOption) => {
        const slash = m.id.indexOf('/');
        return slash > 0 && m.id.slice(slash + 1) === selectedId;
      });
    }
    return undefined;
  }

  activeEffortsForSheet(): string[] {
    const chosen = this.findSelectedModelOption();
    if (chosen && chosen.efforts.length > 0) return chosen.efforts;
    if (this.isInspectedLauncherPi() && this.sessionIsPi) {
      return this.sessionEfforts;
    }
    return [];
  }

  currentEffortForSheet(): string {
    return explicitEffort(this.effectiveSetup.effort);
  }

  effortChoices(): string[] {
    const values = this.activeEffortsForSheet().filter((e: string) => !!explicitEffort(e));
    return values.length ? [''].concat(values) : [];
  }

  carriedEffort(modelId: string, row: ResourceRow): string {
    const current = this.currentEffortForSheet();
    if (!current || !this.canSwitchEffortOnRow(row)) return '';
    const target = this.models.find((item: AssistantModelOption) => item.isDefault ? !modelId : item.id === modelId);
    const supported = target && target.efforts.length ? target.efforts :
      (target && this.sessionIsPi && this.isInspectedLauncherPi() ? this.sessionEfforts : []);
    return supported.includes(current) ? current : '';
  }

  canSwitchEffortOnRow(row: ResourceRow): boolean {
    if (!this.isInspectedLauncherPi() || !this.sessionIsPi) return true;
    const opt = this.launchers.find((l: AssistantLauncherOption) => l.name === this.inspectedLauncher);
    if (opt && this.requiresExplicitSwitch(row, opt)) return true;
    const raw = row.data() as Object as JsonObject;
    return isPiEffortSwitchingAllowed(raw, Wire.text(row.data(), 'permission_mode'));
  }

  async chooseEffort(client: ClientModel, row: ResourceRow, effort: string): Promise<boolean> {
    if (this.saving) return false;
    if (!this.canSwitchEffortOnRow(row)) {
      this.error = 'pi_effort_default_mode_required';
      return false;
    }
    const cleanEffort = (effort || '').trim();
    const activeModel = this.selectedModelIdFor(this.inspectedLauncher) || '';
    return this.chooseModelOrStageSwitch(client, row, this.inspectedLauncher, activeModel, cleanEffort);
  }

  isOtherEngineLauncher(row: ResourceRow, option: AssistantLauncherOption): boolean {
    const snap = sessionSnapshotFromRow(row);
    return isOtherEngine(sessionEngine(snap), launcherEngine(option), snap.driver, option.driver);
  }

  requiresExplicitSwitch(row: ResourceRow, option: AssistantLauncherOption): boolean {
    const snap = sessionSnapshotFromRow(row);
    return switchNeeded(snap, option);
  }

  launcherEligibleForRule(option: AssistantLauncherOption): boolean {
    const supervised = this.supervisionRequired || this.defaultRule === 'supervise';
    if (!supervised) return true;
    return isLauncherPickableUnderSupervision(option, this.effectiveSetup.launcher, true);
  }

  otherEngineDisplay(option: AssistantLauncherOption): string {
    return otherEngineName(launcherEngine(option), option.driver);
  }

  async toggleSegments(client: ClientModel, row: ResourceRow, enabled: boolean): Promise<boolean> {
    if (this.saving || !this.current(this.sequence) || !this.sameConversation(client, row)) return false;
    const seq = this.sequence;
    this.saving = true;
    this.error = '';
    try {
      const resp = await client.repo().call('/api/v1/assistant/segments', 'PUT', Wire.payload(['enabled'], [enabled]), util.generateRandomUUID());
      if (!this.current(seq)) return false;
      this.segmentsEnabled = Wire.bool(resp, 'enabled', enabled);
      this.saving = false;
      await this.load(client, row, true);
      return true;
    } catch (e) {
      if (!this.current(seq)) return false;
      const errObj = e as Object as Record<string, Object>;
      this.error = mapModelPickError(Wire.number(errObj, 'status'), Wire.text(errObj, 'code'), Wire.text(errObj, 'userMessage'));
      return false;
    } finally {
      if (seq === this.sequence) this.saving = false;
    }
  }

  setTargetMachine(machineId: string, client?: ClientModel, row?: ResourceRow): void {
    const clean = (machineId || '').trim();
    if (!clean || clean === this.targetMachineId) return;
    this.targetMachineId = clean;
    this.launchersFresh = false;
    this.inspectedLauncher = '';
    this.clearModels();
    this.launchers = [];
    this.unavailableLaunchers = [];
    this.mainCatalogCache = undefined;
    this.superviseCatalogCache = undefined;
    this.confirmSwitchOpen = false;
    this.clearSwitchTarget();
    if (client && row) {
      void this.load(client, row, true);
    }
  }

  isCrossComputerSwitch(row: ResourceRow, client: ClientModel): boolean {
    const source = (row.machine || client.mainMachineId || '').trim();
    const target = (this.targetMachineId || source).trim();
    return !!source && !!target && source !== target;
  }

  private canOfferExplicitSwitch(client: ClientModel, row: ResourceRow): boolean {
    const segmentsAvailable = this.segmentsEnabled && Array.isArray(client.features) &&
      client.features.includes(ASSISTANT_SEGMENTS_FEATURE);
    return segmentsAvailable || this.isCrossComputerSwitch(row, client);
  }

  private stageSwitchConfirmation(
    client: ClientModel,
    row: ResourceRow,
    launcherName: string,
    modelId: string,
    effort: string,
    runtime: string,
    channel: string,
    option?: AssistantLauncherOption
  ): void {
    const routeParts = executionRouteParts(launcherName);
    const crossComputer = this.isCrossComputerSwitch(row, client);
    this.pendingSwitchTargetLauncher = option ? option.name : launcherName;
    this.pendingSwitchTargetLabel = option ? (option.displayName || option.name) : launcherName;
    this.pendingSwitchTargetModel = modelId;
    this.pendingSwitchTargetEffort = effort;
    this.pendingSwitchTargetRuntime = runtime || routeParts.runtime;
    this.pendingSwitchTargetChannel = channel || routeParts.channel;
    this.pendingSwitchTargetReason = crossComputer
      ? client.machineName(this.targetMachineId)
      : (option && this.isOtherEngineLauncher(row, option))
        ? this.otherEngineDisplay(option)
        : (option ? (option.displayName || option.name) : launcherName);
    this.frozenSwitchPayload = undefined;
    this.frozenSwitchOpId = '';
    this.uncertainOperationId = '';
    this.switchUncertain = false;
    this.error = '';
    this.confirmSwitchOpen = true;
  }

  canPinCurrentPick(client: ClientModel, row: ResourceRow): boolean {
    return this.effectiveSetup.picked &&
      this.sameConversation(client, row) &&
      Array.isArray(client.features) &&
      client.features.includes(ASSISTANT_MODEL_PICK_PIN_FEATURE);
  }

  async setPickPinned(client: ClientModel, row: ResourceRow, pinned: boolean): Promise<boolean> {
    const cid = this.conversationId(row);
    const machineId = row.machine || client.mainMachineId;
    if (!cid || this.saving || !this.canPinCurrentPick(client, row)) return false;
    if (this.pickPinned === pinned) return false;
    const seq = this.sequence, selection = this.liveSession;
    const before = this.pickPinned;
    this.pickPinned = pinned;
    this.saving = true;
    this.error = '';
    try {
      const resp = await client.repo().call(
        '/api/v1/assistant/conversations/' + segment(cid) + '/model',
        'PUT',
        buildModelPickPinBody(pinned, machineId),
        util.generateRandomUUID(),
        (): boolean => this.current(seq) && this.sameConversation(client, row) && selection === this.liveSession
      );
      if (!this.current(seq) || selection !== this.liveSession) return false;
      const pick = Wire.object(resp, 'model_pick');
      this.pickPinned = Wire.has(pick, 'pinned') ? Wire.bool(pick, 'pinned') : pinned;
      if (this.liveSession && this.liveSession.pick) {
        this.liveSession.pick.pinned = this.pickPinned;
      }
      try {
        await client.refresh();
      } catch (_) {
        // The PUT already committed on the server; keep the updated pin state if refresh fails.
      }
      return this.current(seq);
    } catch (e) {
      if (!this.current(seq) || selection !== this.liveSession) return false;
      this.pickPinned = before;
      const errObj = e as Object as Record<string, Object>;
      this.error = mapAssistantSwitchError(errObj);
      return false;
    } finally {
      if (seq === this.sequence) this.saving = false;
    }
  }

  async chooseModelOrStageSwitch(
    client: ClientModel,
    row: ResourceRow,
    launcherName: string,
    modelId: string,
    chosenEffort?: string
  ): Promise<boolean> {
    if (this.saving || !this.canPickFromCatalog() || this.targetKey !== this.conversationKey(client, row)) return false;
    const option = this.launchers.find((l: AssistantLauncherOption) => l.name === launcherName);
    if (option && !this.launcherEligibleForRule(option)) {
      this.error = 'assistant_supervision_unavailable';
      return false;
    }
    // Omission means a model change. An explicit empty effort is a deliberate reset.
    const effort = chosenEffort === undefined ? this.carriedEffort(modelId, row) : explicitEffort(chosenEffort);
    // A locked launcher rejects any explicit override, even its own concrete default ID.
    if (this.modelsLocked && modelId) {
      if (!this.visibleModels.some((item: AssistantModelOption) => item.id === modelId && item.launcherDefault === true)) return false;
      modelId = '';
    }
    const snap = sessionSnapshotFromRow(row);
    const crossComputer = this.isCrossComputerSwitch(row, client);
    if (option && (switchNeeded(snap, option) || crossComputer)) {
      if (this.canOfferExplicitSwitch(client, row)) {
        this.stageSwitchConfirmation(client, row, option.name, modelId, effort, '', '', option);
        return false;
      }
      if (this.isOtherEngineLauncher(row, option)) {
        this.error = 'assistant_pick_409_other_kind';
        return false;
      }
    }
    const routeParts = executionRouteParts(launcherName);
    return this.putModelPick(client, row, launcherName, modelId, effort, routeParts.runtime, routeParts.channel);
  }

  async putModelPick(
    client: ClientModel,
    row: ResourceRow,
    launcherName: string,
    modelId: string,
    effort: string = '',
    runtime: string = '',
    channel: string = ''
  ): Promise<boolean> {
    const cid = this.conversationId(row);
    const machineId = row.machine || client.mainMachineId;
    if (!cid || this.saving || !this.sameConversation(client, row) || !this.canPickFromCatalog()) return false;
    const option = this.launchers.concat(this.unavailableLaunchers).find((l: AssistantLauncherOption) => l.name === launcherName);
    if (option && !this.launcherEligibleForRule(option)) {
      this.error = 'assistant_supervision_unavailable';
      return false;
    }
    const routeParts = executionRouteParts(launcherName);
    const effectiveRuntime = runtime || routeParts.runtime;
    const effectiveChannel = channel || routeParts.channel;
    const seq = this.sequence, selection = this.liveSession;
    this.saving = true;
    this.error = '';
    this.notice = '';
    try {
      const keepPinned = this.pickPinned && this.effectiveSetup.picked ? true : undefined;
      const body = buildModelPickBody(launcherName, modelId, effort, effectiveRuntime, effectiveChannel, machineId, keepPinned);
      const resp = await client.repo().call(
        '/api/v1/assistant/conversations/' + segment(cid) + '/model',
        'PUT',
        body,
        util.generateRandomUUID(),
        (): boolean => this.current(seq) && this.sameConversation(client, row) && selection === this.liveSession && this.canPickFromCatalog()
      );
      if (!this.current(seq) || selection !== this.liveSession) return false;
      const pick = Wire.object(resp, 'model_pick');
      const snap = sessionSnapshotFromRow(row);
      const nextPinned = Wire.has(pick, 'pinned') ? Wire.bool(pick, 'pinned') : (keepPinned === true);
      snap.pick = {
        launcher: Wire.text(pick, 'launcher', launcherName),
        model: Wire.text(pick, 'model', modelId),
        effort: Wire.text(pick, 'effort', effort),
        runtime: Wire.text(pick, 'runtime', effectiveRuntime),
        channel: Wire.text(pick, 'channel', effectiveChannel),
        pinned: nextPinned
      };
      this.pickPinned = nextPinned;
      this.showSelection(snap);
      this.notice = 'assistant_model_picked_notice';
      await client.refresh();
      return this.current(seq);
    } catch (e) {
      if (!this.current(seq) || selection !== this.liveSession) return false;
      const errObj = e as Object as Record<string, Object>;
      const status = Wire.number(errObj, 'status');
      const code = Wire.text(errObj, 'code');
      const fields = Wire.object(errObj, 'fields');
      const reason = Wire.text(errObj, 'reason', Wire.text(fields, 'reason'));
      const delivered = Wire.text(errObj, 'delivered', Wire.text(fields, 'delivered'));
      if (isExplicitSwitchHandoffRequired(status, code, reason, delivered, this.canOfferExplicitSwitch(client, row)) &&
        !this.switchPending && !this.switchUncertain && !this.confirmSwitchOpen) {
        this.stageSwitchConfirmation(client, row, launcherName, modelId, effort, effectiveRuntime, effectiveChannel, option);
        return false;
      }
      this.error = mapAssistantSwitchError(errObj);
      return false;
    } finally {
      if (seq === this.sequence) this.saving = false;
    }
  }

  async clearPick(client: ClientModel, row: ResourceRow): Promise<boolean> {
    const cid = this.conversationId(row);
    if (!cid || this.saving || !this.sameConversation(client, row) || !this.current(this.sequence)) return false;
    const seq = this.sequence, selection = this.liveSession;
    this.saving = true;
    this.error = '';
    this.notice = '';
    try {
      await client.repo().call(
        '/api/v1/assistant/conversations/' + segment(cid) + '/model',
        'DELETE',
        Wire.payload([], []),
        util.generateRandomUUID(),
        (): boolean => this.current(seq) && this.sameConversation(client, row) && selection === this.liveSession,
        false,
        undefined,
        true
      );
      if (!this.current(seq) || selection !== this.liveSession) return false;
      const snap = sessionSnapshotFromRow(row);
      snap.pick = undefined;
      this.pickPinned = false;
      this.showSelection(snap);
      this.notice = 'assistant_model_picked_notice';
      await client.refresh();
      return this.current(seq);
    } catch (e) {
      if (!this.current(seq) || selection !== this.liveSession) return false;
      const errObj = e as Object as Record<string, Object>;
      this.error = mapModelPickError(Wire.number(errObj, 'status'), Wire.text(errObj, 'code'), Wire.text(errObj, 'userMessage'));
      return false;
    } finally {
      if (seq === this.sequence) this.saving = false;
    }
  }

  canRetrySwitch(): boolean {
    // A status read carries the operation ID but not the original destination
    // and options. Never reconstruct a retry from the current picker state.
    return this.switchUncertain && !!this.frozenSwitchPayload && !!this.frozenSwitchOpId &&
      this.uncertainOperationId === this.frozenSwitchOpId &&
      Wire.text(this.frozenSwitchPayload, 'machine_id') === this.targetMachineId;
  }

  async submitSwitch(
    client: ClientModel,
    row: ResourceRow,
    retryExisting: boolean = false,
    allowOfflineSource: boolean = false
  ): Promise<boolean> {
    const cid = this.conversationId(row);
    const sourceMachineId = row.machine || client.mainMachineId;
    const targetMachineId = (this.targetMachineId || sourceMachineId).trim();
    if (retryExisting && !this.canRetrySwitch()) return false;
    const targetLauncher = retryExisting
      ? Wire.text(this.frozenSwitchPayload!, 'launcher')
      : (this.pendingSwitchTargetLauncher || this.inspectedLauncher);
    if (!cid || !sourceMachineId || !targetMachineId || !targetLauncher || this.saving) return false;
    if (!this.current(this.sequence) || !this.sameConversation(client, row)) return false;
    if (!retryExisting) {
      if (!this.canPickFromCatalog()) return false;
      const targetOption = this.launchers.find((l: AssistantLauncherOption) => l.name === targetLauncher);
      if (targetOption && !this.launcherEligibleForRule(targetOption)) {
        this.confirmSwitchOpen = false;
        this.error = 'assistant_model_switch_supervision_blocked';
        return false;
      }
    }

    this.confirmSwitchOpen = false;
    this.saving = true;
    this.error = '';
    this.notice = '';
    let opId: string;
    let expectedEpoch: number;
    let reqBody: Record<string, Object>;
    if (retryExisting) {
      opId = this.frozenSwitchOpId;
      reqBody = this.frozenSwitchPayload!;
      expectedEpoch = Math.max(1, Math.floor(Wire.number(reqBody, 'expected_epoch', 1)));
    } else {
      opId = util.generateRandomUUID();
      expectedEpoch = Math.max(1, this.segmentEpoch || 1);
      // Concrete launcher alias switches omit runtime and channel; the hub derives them from the launcher.
      reqBody = buildStrictSwitchRequest({
        operationId: opId,
        expectedEpoch,
        sourceMachineId,
        machineId: targetMachineId,
        launcher: targetLauncher,
        runtime: this.pendingSwitchTargetRuntime || undefined,
        channel: this.pendingSwitchTargetChannel || undefined,
        model: this.pendingSwitchTargetModel || undefined,
        effort: this.pendingSwitchTargetEffort || undefined,
        allowOfflineSource
      });
      this.frozenSwitchPayload = reqBody;
      this.frozenSwitchOpId = opId;
    }

    const seq = this.sequence;
    try {
      const resp = await client.repo().call(
        '/api/v1/assistant/conversations/' + segment(cid) + '/switch',
        'POST',
        reqBody,
        opId
      );
      if (!this.current(seq)) return false;
      const phase = Wire.text(resp, 'phase', 'preparing');
      const nextEpoch = Wire.number(resp, 'epoch', expectedEpoch);
      if (nextEpoch >= 1) this.segmentEpoch = Math.floor(nextEpoch);
      this.activeSwitchOp = Wire.text(resp, 'operation_id', opId);
      this.activeSwitchPhase = phase;
      this.switchUncertain = isUncertainSwitchPhase(phase);

      if (isSuccessSwitchPhase(phase)) {
        this.switchPending = false;
        this.uncertainOperationId = '';
        this.frozenSwitchPayload = undefined;
        this.frozenSwitchOpId = '';
        this.notice = 'assistant_model_switched_notice';
        await client.refresh();
        if (!this.current(seq)) return false;
        await client.loadChat(row);
        return this.current(seq);
      }

      if (this.switchUncertain) {
        this.uncertainOperationId = this.activeSwitchOp;
        this.switchPending = false;
        this.error = 'assistant_model_switch_uncertain';
        return false;
      }

      if (isTerminalSwitchPhase(phase)) {
        this.switchPending = false;
        this.uncertainOperationId = '';
        this.frozenSwitchPayload = undefined;
        this.frozenSwitchOpId = '';
        this.error = Wire.text(resp, 'error') || 'failed';
        return false;
      }

      this.switchPending = true;
      return await this.pollUntilDone(client, row, this.activeSwitchOp, sourceMachineId, seq);
    } catch (e) {
      if (!this.current(seq)) return false;
      const errObj = e as Object as Record<string, Object>;
      if (Wire.bool(errObj, 'resultUnknown')) {
        this.uncertainOperationId = opId;
        this.switchUncertain = true;
        this.error = 'assistant_model_switch_uncertain';
      } else {
        this.frozenSwitchPayload = undefined;
        this.frozenSwitchOpId = '';
        this.error = mapModelPickError(Wire.number(errObj, 'status'), Wire.text(errObj, 'code'), Wire.text(errObj, 'userMessage'));
      }
      return false;
    } finally {
      if (seq === this.sequence) this.saving = false;
    }
  }

  private schedulePoll(
    repo: HubRepository,
    cid: string,
    machineId: string,
    opId: string,
    seq: number,
    pollOpSeq: number = 0,
    pollGen: number = 0,
    pollScope: string = '',
    pollRow?: ResourceRow,
    mismatchCount: number = 0
  ): void {
    this.clearPoll();
    this.pollTimer = setTimeout(async () => {
      this.pollTimer = -1;
      const isSegPoll = pollOpSeq > 0;
      const ownsPoll = (): boolean => {
        if (!this.current(seq)) return false;
        if (!isSegPoll) return true;
        return this.pendingNewSegmentOpId === opId &&
          this.newSegmentOpSeq === pollOpSeq &&
          !!this.owner &&
          !!pollRow &&
          this.owner.owns(pollGen, pollScope) &&
          this.sameConversation(this.owner, pollRow);
      };
      const clearPendingSegPoll = (): void => {
        if (isSegPoll && this.current(seq) && this.pendingNewSegmentOpId === opId && this.newSegmentOpSeq === pollOpSeq) {
          this.switchPending = false;
          this.pendingNewSegmentOpId = '';
          this.pendingNewSegmentRow = undefined;
          this.pendingNewSegmentGen = 0;
          this.pendingNewSegmentScope = '';
          this.pendingNewSegmentOpSeq = 0;
          this.newSegmentBusy = false;
        }
      };
      if (!ownsPoll()) { clearPendingSegPoll(); return; }
      try {
        const res = await repo.call(
          '/api/v1/assistant/conversations/' + segment(cid) + '/switch/' + segment(opId) + '?machine_id=' + segment(machineId)
        );
        if (!ownsPoll()) { clearPendingSegPoll(); return; }
        const respOpId = Wire.text(res, 'operation_id').trim();
        if (isSegPoll && (!respOpId || respOpId !== opId)) {
          if (mismatchCount < 3) {
            this.schedulePoll(repo, cid, machineId, opId, seq, pollOpSeq, pollGen, pollScope, pollRow, mismatchCount + 1);
            return;
          }
          this.switchUncertain = true;
          this.switchPending = false;
          this.uncertainOperationId = opId;
          this.newSegmentOpId = opId;
          this.error = 'assistant_model_switch_uncertain';
          this.pendingNewSegmentOpId = '';
          this.pendingNewSegmentRow = undefined;
          this.pendingNewSegmentGen = 0;
          this.pendingNewSegmentScope = '';
          this.pendingNewSegmentOpSeq = 0;
          this.newSegmentBusy = false;
          this.newSegmentError = 'assistant_model_switch_uncertain';
          return;
        }
        const phase = Wire.text(res, 'phase');
        this.activeSwitchPhase = phase;
        this.activeSwitchError = Wire.text(res, 'error');
        if (isUncertainSwitchPhase(phase)) {
          this.switchUncertain = true;
          this.switchPending = false;
          this.uncertainOperationId = opId;
          this.error = 'assistant_model_switch_uncertain';
          if (isSegPoll) {
            this.newSegmentOpId = opId;
            this.pendingNewSegmentOpId = '';
            this.pendingNewSegmentRow = undefined;
            this.pendingNewSegmentGen = 0;
            this.pendingNewSegmentScope = '';
            this.pendingNewSegmentOpSeq = 0;
            this.newSegmentBusy = false;
            this.newSegmentError = 'assistant_model_switch_uncertain';
          }
          return;
        }
        if (isTerminalSwitchPhase(phase)) {
          if (isSegPoll) {
            const ownerRef = this.owner;
            if (isSuccessSwitchPhase(phase)) {
              const rawEpoch = res['epoch'];
              const nextEpoch = typeof rawEpoch === 'number' && Number.isSafeInteger(rawEpoch) && rawEpoch >= 1 ? rawEpoch : 0;
              this.settleNewSegmentSuccess(nextEpoch);
              if (ownerRef && pollRow) {
                void this.syncAfterNewSegmentSuccess(ownerRef, pollRow, seq, pollGen, pollScope);
              }
            } else {
              const errMsg = this.activeSwitchError || 'failed';
              this.switchPending = false;
              if (this.uncertainOperationId === opId) {
                this.uncertainOperationId = '';
                this.switchUncertain = false;
              }
              this.clearNewSegmentRetryAttempt();
              this.newSegmentBusy = false;
              this.newSegmentError = errMsg;
            }
            return;
          }
          this.switchPending = false;
          this.uncertainOperationId = '';
          this.frozenSwitchPayload = undefined;
          this.frozenSwitchOpId = '';
          if (isSuccessSwitchPhase(phase)) {
            this.notice = 'assistant_model_switched_notice';
          }
          else if (this.activeSwitchError) this.error = this.activeSwitchError;
          return;
        }
        this.schedulePoll(repo, cid, machineId, opId, seq, pollOpSeq, pollGen, pollScope, pollRow);
      } catch (err) {
        if (!ownsPoll()) { clearPendingSegPoll(); return; }
        this.switchPending = false;
        if (isSegPoll) {
          this.switchUncertain = true;
          this.uncertainOperationId = opId;
          this.newSegmentOpId = opId;
          this.pendingNewSegmentOpId = '';
          this.pendingNewSegmentRow = undefined;
          this.pendingNewSegmentGen = 0;
          this.pendingNewSegmentScope = '';
          this.pendingNewSegmentOpSeq = 0;
          this.newSegmentBusy = false;
          const mapped = err && typeof err === 'object' ? mapAssistantSwitchError(err as Object as Record<string, Object>) : '';
          this.newSegmentError = mapped || 'assistant_model_switch_uncertain';
        }
      }
    }, 1000);
  }

  private async pollUntilDone(
    client: ClientModel,
    row: ResourceRow,
    opId: string,
    machineId: string,
    seq: number
  ): Promise<boolean> {
    const cid = this.conversationId(row);
    for (let attempt = 0; attempt < 120; attempt++) {
      if (!this.current(seq)) return false;
      const res = await client.repo().call(
        '/api/v1/assistant/conversations/' + segment(cid) + '/switch/' + segment(opId) + '?machine_id=' + segment(machineId)
      );
      if (!this.current(seq)) return false;
      const phase = Wire.text(res, 'phase');
      this.activeSwitchPhase = phase;
      this.activeSwitchError = Wire.text(res, 'error');
      if (isSuccessSwitchPhase(phase)) {
        this.switchPending = false;
        this.uncertainOperationId = '';
        this.frozenSwitchPayload = undefined;
        this.frozenSwitchOpId = '';
        this.notice = 'assistant_model_switched_notice';
        await client.refresh();
        if (!this.current(seq)) return false;
        await client.loadChat(row);
        return this.current(seq);
      }
      if (isUncertainSwitchPhase(phase)) {
        this.switchPending = false;
        this.switchUncertain = true;
        this.uncertainOperationId = opId;
        this.error = 'assistant_model_switch_uncertain';
        return false;
      }
      if (isTerminalSwitchPhase(phase)) {
        this.switchPending = false;
        this.uncertainOperationId = '';
        this.frozenSwitchPayload = undefined;
        this.frozenSwitchOpId = '';
        this.error = this.activeSwitchError || 'failed';
        return false;
      }
      const delayMs = attempt < 5 ? 350 : attempt < 20 ? 1000 : attempt < 60 ? 2000 : 3000;
      await new Promise<void>((resolve) => {
        setTimeout(() => resolve(), delayMs);
      });
    }
    if (!this.current(seq)) return false;
    this.switchPending = false;
    this.switchUncertain = true;
    this.uncertainOperationId = opId;
    this.error = 'assistant_model_switch_uncertain';
    return false;
  }
}
