import { common } from '@kit.AbilityKit';
import { Colors } from '../design/Colors';
import { ButtonStyles, SelectStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import {
  ANTHROPIC_OFFICIAL_URL,
  AssistantReadiness,
  buildLauncherSavePayload,
  buildPresetSavePayload,
  buildProbePayload,
  choosableScopeMachines,
  cloneScopeState,
  defaultProviderScopeState,
  deriveProxyMode,
  extractUrlHost,
  formatAssignSummary,
  isHttpUrl,
  LauncherAdded,
  launcherNameProblem,
  LauncherPreset,
  LauncherPresetModel,
  LauncherProbeResult,
  LauncherView,
  parseAssistantReadiness,
  parseLauncherAdded,
  parseLauncherPreset,
  parseLauncherProbeResult,
  parseProviderModel,
  PRESETS_FEATURE,
  presetDefaultModel,
  presetIsTestable,
  presetRunsClaude,
  presetTitle,
  ProviderKind,
  ProviderModel,
  ProviderScopeState,
  ProxyMode,
  resolveEnvValue,
  resolveHeadersValue,
  SCOPE_FEATURE,
  ScopeMachineInfo,
  scopeStateFromLauncher,
  SECRET_REFERENCES_FEATURE,
  toggleScopeMachine,
  validateProxyServer,
  WizardStep
} from '../core/ProviderWizard';
import { EFFORT_LEVELS } from '../core/ModelProfiles';
import { AdminWorkspace } from '../models/AdminWorkspace';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

const AUTHS: string[] = ['api_key', 'bearer'];
const PROXY_MODES: ProxyMode[] = ['follow', 'direct', 'manual'];
const SCOPE_SHARES: ('all' | 'selected' | 'none')[] = ['all', 'selected', 'none'];
const KEY_DEBOUNCE_MS = 700;

@ComponentV2
export struct ProviderWizardSheet {
  @Require @Param model: ClientModel;
  @Require @Param workspace: AdminWorkspace;
  @Param existing: LauncherView | undefined = undefined;
  @Param initialStep: WizardStep = 'pick';
  @Event onSaved: () => void = () => {};
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private step: WizardStep = 'pick';
  @Local private startStep: WizardStep = 'pick';
  @Local private keyFrom: WizardStep = 'pick';

  // Presets flow
  @Local private presets: LauncherPreset[] = [];
  @Local private selectedPresetId: string = '';
  @Local private presetKey: string = '';
  @Local private presetKeyByRef: boolean = false;
  @Local private presetName: string = '';
  @Local private presetDisplayName: string = '';
  @Local private presetModel: string = '';
  @Local private showPresetMore: boolean = false;
  @Local private assignChoice: boolean | undefined = undefined;
  @Local private keyTesting: boolean = false;
  @Local private keyTestResult: LauncherProbeResult | undefined = undefined;
  @Local private addedResult: LauncherAdded | undefined = undefined;
  @Local private addedAsked: boolean = false;

  // Custom / Edit flow
  @Local private kind: ProviderKind = 'custom';
  @Local private name: string = '';
  @Local private baseUrl: string = '';
  @Local private auth: string = 'api_key';
  @Local private apiKey: string = '';
  @Local private apiKeyByRef: boolean = false;
  @Local private pickedModels: ProviderModel[] = [];
  @Local private discoveredModels: ProviderModel[] = [];
  @Local private defaultModel: string = '';
  @Local private newModelInput: string = '';
  @Local private testing: boolean = false;
  @Local private testResult: LauncherProbeResult | undefined = undefined;
  @Local private discovering: boolean = false;
  @Local private discoveredOnce: boolean = false;
  @Local private discoverError: string = '';

  // Advanced
  @Local private showAdvanced: boolean = false;
  @Local private opusModel: string = '';
  @Local private sonnetModel: string = '';
  @Local private haikuModel: string = '';
  @Local private fableModel: string = '';
  @Local private smallModel: string = '';
  @Local private subagentModel: string = '';
  @Local private subagentForce: boolean = false;
  @Local private effort: string = '';
  @Local private proxyMode: ProxyMode = 'follow';
  @Local private proxyServer: string = '';
  @Local private noProxy: string = '';
  @Local private timeoutMs: string = '';
  @Local private compactWindow: string = '';
  @Local private maxContext: string = '';
  @Local private customHeaders: string = '';
  @Local private clearHeaders: boolean = false;
  @Local private customEnv: string = '';
  @Local private clearEnv: boolean = false;
  @Local private scopeState: ProviderScopeState = defaultProviderScopeState();
  @Local private fallbackMachines: ScopeMachineInfo[] = [];
  @Local private viaMachine: string = '';

  // Import step
  @Local private importMachineId: string = '';
  @Local private importLoading: boolean = false;
  @Local private importError: string = '';
  @Local private importDone: boolean = false;
  @Local private importSummary: string = '';

  // Claude readiness step
  @Local private claudeTrying: boolean = false;
  @Local private claudeResult: AssistantReadiness | undefined = undefined;
  @Local private claudeUnsupported: boolean = false;
  @Local private claudeError: string = '';

  @Local private saving: boolean = false;
  @Local private saveError: string = '';

  private debounceTimer: number = -1;
  private keyProbeSerial: number = 0;

  aboutToAppear(): void {
    this.initFromParams();
  }

  aboutToDisappear(): void {
    this.clearDebounceTimer();
    this.keyProbeSerial++;
  }

  private clearDebounceTimer(): void {
    if (this.debounceTimer >= 0) {
      clearTimeout(this.debounceTimer);
      this.debounceTimer = -1;
    }
  }

  private initFromParams(): void {
    this.presets = this.workspace.presets
      .map((row: Record<string, Object>): LauncherPreset | undefined => parseLauncherPreset(row))
      .filter((p: LauncherPreset | undefined): boolean => p !== undefined) as LauncherPreset[];
    const firstStep: WizardStep = this.existing ? 'connect' : this.initialStep;
    this.startStep = firstStep;
    this.step = firstStep;
    this.saveError = '';

    if (this.existing) {
      const e = this.existing;
      this.name = e.name;
      this.viaMachine = e.via_machine || '';
      const rawUrl = (e.base_url || '').trim().replace(/\/+$/, '');
      this.kind = rawUrl === ANTHROPIC_OFFICIAL_URL ? 'anthropic' : 'custom';
      this.baseUrl = this.kind === 'custom' ? (e.base_url || '') : '';
      this.auth = e.auth === 'bearer' ? 'bearer' : 'api_key';
      this.apiKey = '';
      this.apiKeyByRef = !!e.key_reference;
      this.pickedModels = (e.models || []).slice();
      this.defaultModel = e.model || '';
      if (this.defaultModel && !this.pickedModels.some((m: ProviderModel): boolean => m.id === this.defaultModel)) {
        this.pickedModels.unshift({ id: this.defaultModel });
      }
      this.opusModel = e.opus_model || '';
      this.sonnetModel = e.sonnet_model || '';
      this.haikuModel = e.haiku_model || '';
      this.fableModel = e.fable_model || '';
      this.smallModel = e.small_model || '';
      this.subagentModel = e.subagent_model || '';
      this.subagentForce = e.subagent_force === true;
      this.effort = e.effort || '';
      this.proxyServer = e.proxy || '';
      this.noProxy = e.no_proxy || '';
      const gwHost = extractUrlHost(this.effectiveAddress());
      this.proxyMode = deriveProxyMode(this.proxyServer, this.noProxy, gwHost);
      if (this.proxyMode === 'direct') this.noProxy = '';
      this.timeoutMs = e.timeout_ms && e.timeout_ms > 0 ? String(e.timeout_ms) : '';
      this.compactWindow = e.compact_window && e.compact_window > 0 ? String(e.compact_window) : '';
      this.maxContext = e.max_context && e.max_context > 0 ? String(e.max_context) : '';
      const parsedScope = scopeStateFromLauncher(e);
      this.scopeState = parsedScope || defaultProviderScopeState();
    } else {
      this.importMachineId = this.workspace.selectedMachine || this.machineInfos()[0]?.id || '';
    }
    if (this.workspace.machineRows.length === 0 && this.model.machines.length === 0 && (this.model.connected || this.model.demo)) {
      this.loadFallbackMachines().catch(() => undefined);
    }
  }

  private async loadFallbackMachines(): Promise<void> {
    try {
      const res = await this.model.repo().call('/api/v1/machines');
      this.fallbackMachines = Wire.rows(res, 'machines').map((item: Record<string, Object>): ScopeMachineInfo => ({
        id: Wire.text(item, 'id'),
        name: Wire.text(item, 'name', Wire.text(item, 'id')),
        trust: Wire.text(item, 'trust'),
        pending: Wire.bool(item, 'pending') || Wire.bool(item, 'pending_confirm') || Wire.text(item, 'trust') === 'pending'
      })).filter((m: ScopeMachineInfo): boolean => !!m.id);
    } catch (_) { /* Fallback machine list stays empty if offline/unavailable. */ }
  }

  private isNew(): boolean {
    return !this.existing;
  }

  private presetsFlow(): boolean {
    return this.isNew() && this.model.features.includes(PRESETS_FEATURE) && this.presets.length > 0;
  }

  private keyReferencesSupported(): boolean {
    return this.model.features.includes(SECRET_REFERENCES_FEATURE);
  }

  private scopeShown(): boolean {
    if (this.existing) return !!this.existing.share;
    return this.model.features.includes(SCOPE_FEATURE);
  }

  private machineInfos(): ScopeMachineInfo[] {
    const sourceRows = this.workspace.machineRows.length > 0 ? this.workspace.machineRows : this.model.machines;
    if (sourceRows.length > 0) {
      return sourceRows.map((row: ResourceRow): ScopeMachineInfo => {
        const data = row.data();
        const trust = Wire.text(data, 'trust');
        const pending = Wire.bool(data, 'pending') || Wire.bool(data, 'pending_confirm') || trust === 'pending';
        return {
          id: row.id,
          name: row.title || row.id,
          trust: trust,
          pending: pending
        };
      });
    }
    return this.fallbackMachines;
  }

  private choosableMachines(): ScopeMachineInfo[] {
    return choosableScopeMachines(this.machineInfos(), this.scopeState.machines);
  }

  private selectedPreset(): LauncherPreset | undefined {
    return this.presets.find((p: LauncherPreset): boolean => p.id === this.selectedPresetId);
  }

  private signupPresets(): LauncherPreset[] {
    return this.presets.filter((p: LauncherPreset): boolean =>
      p.plugin === 'builtin' && presetRunsClaude(p) && isHttpUrl(p.signup_url)
    );
  }

  private effectiveAddress(): string {
    return this.kind === 'anthropic' ? ANTHROPIC_OFFICIAL_URL : this.baseUrl.trim();
  }

  private effectiveAuth(): string {
    return this.kind === 'anthropic' ? 'api_key' : this.auth;
  }

  private nameProblem(): string {
    return launcherNameProblem(this.name);
  }

  private presetNameProblem(): string {
    return launcherNameProblem(this.presetName);
  }

  private connectionReady(): boolean {
    const trimmedName = this.name.trim();
    if (!trimmedName || this.nameProblem() !== '') return false;
    if (!extractUrlHost(this.effectiveAddress())) return false;
    const hasStoredKey = this.existing?.has_key === true;
    return this.apiKey.trim().length > 0 || hasStoredKey;
  }

  private testModelId(): string {
    if (this.defaultModel.trim()) return this.defaultModel.trim();
    if (this.pickedModels.length > 0) return this.pickedModels[0].id;
    if (this.discoveredModels.length > 0) return this.discoveredModels[0].id;
    return '';
  }

  private canTestCustom(): boolean {
    const refPending = this.apiKeyByRef && this.apiKey.trim().length > 0;
    return this.connectionReady() && this.testModelId() !== '' && !this.testing && !refPending;
  }

  private scopeProblem(): string {
    if (!this.scopeShown()) return '';
    if (this.scopeState.share === 'selected' && this.scopeState.machines.length === 0) {
      return 'Choose at least one computer.';
    }
    return '';
  }

  private canSaveCustom(): boolean {
    const proxyCheck = validateProxyServer(this.proxyServer, this.proxyMode);
    return this.connectionReady() &&
      this.pickedModels.some((m: ProviderModel): boolean => m.id === this.defaultModel) &&
      proxyCheck.valid &&
      this.scopeProblem() === '' &&
      !this.saving;
  }

  private regionBlocked(): boolean {
    return !!this.keyTestResult && !this.keyTestResult.ok && this.keyTestResult.code === 'region_blocked';
  }

  private effectiveAssign(): boolean {
    if (this.assignChoice !== undefined) return this.assignChoice;
    return !this.regionBlocked();
  }

  private canSavePreset(): boolean {
    return !!this.selectedPreset() &&
      this.presetKey.trim().length > 0 &&
      this.presetNameProblem() === '' &&
      this.scopeProblem() === '' &&
      !this.keyTesting &&
      !this.saving;
  }

  private allModelChoices(): ProviderModel[] {
    const pickedIds = new Set<string>(this.pickedModels.map((m: ProviderModel): string => m.id));
    return this.pickedModels.concat(
      this.discoveredModels.filter((d: ProviderModel): boolean => !pickedIds.has(d.id))
    );
  }

  private pickPreset(id: string, from: WizardStep): void {
    if (this.selectedPresetId !== id) {
      this.showPresetMore = false;
    }
    this.selectedPresetId = id;
    const p = this.presets.find((item: LauncherPreset): boolean => item.id === id);
    this.presetKey = '';
    this.presetKeyByRef = false;
    this.presetName = '';
    this.presetDisplayName = '';
    this.presetModel = p ? presetDefaultModel(p) : '';
    this.keyTestResult = undefined;
    this.saveError = '';
    this.clearDebounceTimer();
    this.keyProbeSerial++;
    this.keyFrom = from;
    this.step = 'key';
  }

  private scheduleKeyAutoTest(): void {
    this.clearDebounceTimer();
    this.keyTestResult = undefined;
    const p = this.selectedPreset();
    const trimmed = this.presetKey.trim();
    if (!p || !presetIsTestable(p) || this.presetKeyByRef || trimmed.length < 8) return;
    const serial = ++this.keyProbeSerial;
    this.debounceTimer = setTimeout(() => {
      this.debounceTimer = -1;
      if (serial === this.keyProbeSerial && this.step === 'key') {
        this.runPresetKeyTest().catch(() => undefined);
      }
    }, KEY_DEBOUNCE_MS);
  }

  private async runPresetKeyTest(): Promise<void> {
    const p = this.selectedPreset();
    const trimmed = this.presetKey.trim();
    if (!p || !presetIsTestable(p) || this.presetKeyByRef || trimmed.length < 8) return;
    const serial = ++this.keyProbeSerial;
    const model = this.presetModel.trim();
    const defModel = presetDefaultModel(p);
    const probe = buildProbePayload({
      preset: p.id,
      auth: p.auth || 'api_key',
      apiKey: trimmed,
      model: model && model !== defModel ? model : undefined
    });
    this.keyTesting = true;
    try {
      const raw = await this.workspace.testLauncherProbe(this.workspace.capture(), probe);
      if (serial !== this.keyProbeSerial || !raw) return;
      this.keyTestResult = parseLauncherProbeResult(raw);
    } finally {
      if (serial === this.keyProbeSerial) this.keyTesting = false;
    }
  }

  private async runCustomTest(): Promise<void> {
    if (!this.canTestCustom()) return;
    this.testing = true;
    try {
      const probe = buildProbePayload({
        name: this.existing?.name,
        baseUrl: this.effectiveAddress(),
        auth: this.effectiveAuth(),
        apiKey: this.apiKey,
        apiKeyByReference: this.apiKeyByRef,
        headers: resolveHeadersValue(this.customHeaders, this.clearHeaders),
        model: this.testModelId(),
        viaMachine: this.existing?.kind === 'api' ? this.viaMachine : undefined
      });
      const raw = await this.workspace.testLauncherProbe(this.workspace.capture(), probe);
      if (raw) {
        this.testResult = parseLauncherProbeResult(raw);
      }
    } finally {
      this.testing = false;
    }
  }

  private async runDiscoverModels(): Promise<void> {
    const refPending = this.apiKeyByRef && this.apiKey.trim().length > 0;
    if (!this.connectionReady() || refPending || this.discovering) return;
    this.discovering = true;
    this.discoverError = '';
    try {
      const probe = buildProbePayload({
        name: this.existing?.name,
        baseUrl: this.effectiveAddress(),
        auth: this.effectiveAuth(),
        apiKey: this.apiKey,
        apiKeyByReference: this.apiKeyByRef,
        headers: resolveHeadersValue(this.customHeaders, this.clearHeaders),
        model: this.testModelId() || undefined,
        viaMachine: this.existing?.kind === 'api' ? this.viaMachine : undefined
      });
      const raw = await this.workspace.discoverLauncherModels(this.workspace.capture(), probe);
      if (!raw) return;
      const errMsg = Wire.text(raw, 'error');
      const models = Wire.rows(raw, 'models')
        .map((m: Record<string, Object>): ProviderModel | undefined => parseProviderModel(m))
        .filter((m: ProviderModel | undefined): boolean => m !== undefined) as ProviderModel[];
      this.discoveredModels = models;
      this.discoverError = errMsg;
    } finally {
      this.discovering = false;
      this.discoveredOnce = true;
    }
  }

  private toggleModel(m: ProviderModel): void {
    const idx = this.pickedModels.findIndex((item: ProviderModel): boolean => item.id === m.id);
    if (idx >= 0) {
      this.pickedModels = this.pickedModels.filter((item: ProviderModel): boolean => item.id !== m.id);
      if (this.defaultModel === m.id) {
        this.defaultModel = this.pickedModels[0]?.id || '';
      }
    } else {
      this.pickedModels = this.pickedModels.concat([m]);
      if (!this.defaultModel) {
        this.defaultModel = m.id;
      }
    }
  }

  private addCustomModelId(): void {
    const id = this.newModelInput.trim();
    if (!id) return;
    if (this.pickedModels.some((m: ProviderModel): boolean => m.id === id)) {
      this.newModelInput = '';
      return;
    }
    const found = this.discoveredModels.find((d: ProviderModel): boolean => d.id === id);
    this.toggleModel(found || { id: id });
    this.newModelInput = '';
  }

  private async savePreset(): Promise<void> {
    const p = this.selectedPreset();
    if (!p || !this.canSavePreset()) return;
    this.saving = true;
    this.saveError = '';
    try {
      const assign = this.effectiveAssign();
      const payload = buildPresetSavePayload({
        preset: p,
        key: this.presetKey,
        keyByReference: this.presetKeyByRef,
        name: this.presetName,
        displayName: this.presetDisplayName,
        model: this.presetModel,
        assign: assign,
        scopeShown: this.scopeShown(),
        scope: this.scopeState,
        machines: this.machineInfos()
      });
      const snapshot = this.workspace.capture('/api/v1/launchers');
      const result = await this.workspace.saveLauncherWizard(snapshot, payload, true);
      if (result) {
        this.addedResult = parseLauncherAdded(result);
        this.addedAsked = presetRunsClaude(p) && assign;
        this.presetKey = '';
        Haptics.success();
        this.onSaved();
        this.step = 'done';
      } else {
        this.saveError = tr(this.workspace.error || 'failed');
        Haptics.error();
      }
    } finally {
      this.saving = false;
    }
  }

  private async saveCustom(): Promise<void> {
    if (!this.canSaveCustom()) return;
    this.saving = true;
    this.saveError = '';
    try {
      const payload = buildLauncherSavePayload({
        existing: this.existing,
        name: this.name,
        kind: this.kind,
        baseUrl: this.baseUrl,
        auth: this.auth,
        apiKey: this.apiKey,
        apiKeyByReference: this.apiKeyByRef,
        models: this.pickedModels,
        defaultModel: this.defaultModel,
        smallModel: this.smallModel,
        subagentModel: this.subagentModel,
        subagentForce: this.subagentForce,
        opusModel: this.opusModel,
        sonnetModel: this.sonnetModel,
        haikuModel: this.haikuModel,
        fableModel: this.fableModel,
        effort: this.effort,
        headers: this.customHeaders,
        clearHeaders: this.clearHeaders,
        env: this.customEnv,
        clearEnv: this.clearEnv,
        proxyMode: this.proxyMode,
        proxy: this.proxyServer,
        noProxy: this.noProxy,
        timeoutMs: this.timeoutMs,
        compactWindow: this.compactWindow,
        maxContext: this.maxContext,
        providerKind: this.existing?.kind || 'launcher',
        providerAgent: this.existing?.agent,
        viaMachine: this.viaMachine,
        scopeShown: this.scopeShown(),
        scope: this.scopeState,
        scopeMachinesAll: this.machineInfos()
      });
      const isNew = this.isNew();
      const targetName = this.existing?.name || '';
      const path = isNew ? '/api/v1/launchers' : '/api/v1/launchers/' + encodeURIComponent(targetName);
      const result = await this.workspace.saveLauncherWizard(this.workspace.capture(path), payload, isNew, targetName);
      if (result) {
        this.apiKey = '';
        this.customHeaders = '';
        this.customEnv = '';
        Haptics.success();
        toastCenter.success(tr('pw_done'));
        this.onSaved();
        this.onClose();
      } else {
        this.saveError = tr(this.workspace.error || 'failed');
        Haptics.error();
      }
    } finally {
      this.saving = false;
    }
  }

  private async runClaudeTry(): Promise<void> {
    if (this.claudeTrying) return;
    this.claudeTrying = true;
    this.claudeError = '';
    this.claudeUnsupported = false;
    try {
      const raw = await this.workspace.checkAssistantReadiness(this.workspace.capture(), true);
      if (!raw) return;
      if (Wire.bool(raw, 'unsupported')) {
        this.claudeUnsupported = true;
        this.claudeResult = undefined;
      } else if (Wire.text(raw, 'error') && !Wire.has(raw, 'steps') && !Wire.has(raw, 'probe')) {
        this.claudeError = Wire.text(raw, 'error');
        this.claudeResult = undefined;
      } else {
        this.claudeResult = parseAssistantReadiness(raw);
      }
    } finally {
      this.claudeTrying = false;
    }
  }

  private async loadZshrcPreview(): Promise<void> {
    if (!this.importMachineId || this.importLoading) return;
    this.importLoading = true;
    this.importError = '';
    try {
      this.workspace.selectMachine(this.importMachineId);
      const path = '/api/v1/launchers/import?machine=' + encodeURIComponent(this.importMachineId);
      await this.workspace.loadImporter(this.workspace.capture(path), this.importMachineId);
      if (this.workspace.error) this.importError = tr(this.workspace.error);
    } finally {
      this.importLoading = false;
    }
  }

  private async commitZshrcImport(): Promise<void> {
    if (!this.importMachineId || this.workspace.importerSelection.length === 0 || this.saving) return;
    this.saving = true;
    this.importError = '';
    try {
      const providers = this.workspace.importerSelection.slice();
      const snapshot = this.workspace.capture('/api/v1/launchers/import');
      const ok = await this.workspace.importLaunchers(snapshot, this.importMachineId, providers);
      if (ok) {
        this.importDone = true;
        this.importSummary = String(providers.length) + ' ' + tr('pw_import_done');
        Haptics.success();
        this.onSaved();
      } else {
        this.importError = tr(this.workspace.error || 'failed');
        Haptics.error();
      }
    } finally {
      this.saving = false;
    }
  }

  private openExternalUrl(url: string): void {
    const context = this.getUIContext().getHostContext() as common.UIAbilityContext;
    if (context && isHttpUrl(url)) {
      context.openLink(url).catch(() => undefined);
    }
  }

  private isFinished(): boolean {
    if (this.step === 'done') return true;
    if (this.step === 'claude' && this.claudeResult?.probe?.ok === true) return true;
    if (this.step === 'import' && this.importDone) return true;
    return false;
  }

  private showsBack(): boolean {
    return this.step !== this.startStep && this.step !== 'done';
  }

  private goBack(): void {
    this.saveError = '';
    if (this.step === 'models') {
      this.step = 'connect';
    } else if (this.step === 'key') {
      this.step = this.keyFrom;
    } else {
      this.step = 'pick';
    }
  }

  private stepHeaderLabel(): string {
    switch (this.step) {
      case 'pick': return this.isNew() ? 'Step 1 of 3 · ' + tr('pw_step_pick') : tr('pw_step_pick');
      case 'key': return 'Step 2 of 3 · ' + tr('pw_step_key');
      case 'done': return 'Step 3 of 3 · ' + tr('pw_step_done');
      case 'connect': return this.isNew() ? 'Step 2 of 3 · ' + tr('pw_step_connect') : tr('pw_step_connect');
      case 'models': return this.isNew() ? 'Step 3 of 3 · ' + tr('pw_step_models') : tr('pw_step_models');
      case 'import': return tr('pw_step_import');
      case 'claude': return tr('pw_step_claude');
      case 'getModel': return tr('pw_step_get');
    }
  }

  private selectOptions(values: string[]): SelectOption[] {
    return values.map((v: string): SelectOption => ({ value: v }));
  }

  private addedTitleText(): string {
    if (this.addedResult?.launcher) {
      return this.addedResult.launcher.display_name || this.addedResult.launcher.name;
    }
    const typedDisplay = this.presetDisplayName.trim();
    if (typedDisplay) return typedDisplay;
    const typedName = this.presetName.trim();
    if (typedName) return typedName;
    const p = this.selectedPreset();
    return p ? presetTitle(p) : '';
  }

  @Builder private pickRowItem(title: string, detail: string, identity: string, badge: string, onTap: () => void) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.spaceM }) {
        Column({ space: 2 }) {
          Row({ space: Tokens.spaceS }) {
            Text(title)
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .maxLines(1)
            if (badge) {
              PersonaStatusPill({ tone: 'neutral', label: badge })
            }
          }.width('100%')
          Text(detail)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .maxLines(2)
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)

        SymbolGlyph(Symbols.expand).fontSize('14vp').fontColor([Colors.secondary])
      }.width('100%').padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
    }
    .buttonStyle(ButtonStyleMode.TEXTUAL)
    .backgroundColor(Color.Transparent)
    .width('100%')
    .onClick(() => { Haptics.tap(); onTap(); })
    .id(identity)
  }

  @Builder private pickStepBody() {
    Column({ space: Tokens.spaceM }) {
      Column({ space: 0 }) {
        if (this.presetsFlow()) {
          ForEach(this.presets, (p: LauncherPreset) => {
            this.pickRowItem(
              presetTitle(p),
              p.description || extractUrlHost(p.base_url),
              'wizard.preset.' + p.id,
              p.plugin === 'builtin' ? '' : p.plugin,
              () => { this.pickPreset(p.id, 'pick'); }
            )
            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
          }, (p: LauncherPreset) => p.id)
        } else {
          this.pickRowItem(
            tr('pw_anthropic_official'),
            tr('pw_anthropic_detail'),
            'wizard.kind.anthropic',
            '',
            () => {
              this.kind = 'anthropic';
              this.step = 'connect';
            }
          )
          Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
        }
        this.pickRowItem(
          tr('pw_custom_gateway'),
          tr('pw_custom_gateway_detail'),
          'wizard.kind.custom',
          '',
          () => {
            this.kind = 'custom';
            this.step = 'connect';
          }
        )
      }
      .width('100%').backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius).clip(true)

      Column({ space: 0 }) {
        if (this.presetsFlow()) {
          this.pickRowItem(
            tr('pw_step_claude'),
            tr('pw_claude_detail'),
            'wizard.path.claude',
            '',
            () => { this.step = 'claude'; }
          )
          Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
          if (this.signupPresets().length > 0) {
            this.pickRowItem(
              tr('pw_step_get'),
              tr('pw_get_model_detail'),
              'wizard.path.get',
              '',
              () => { this.step = 'getModel'; }
            )
            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
          }
        }
        this.pickRowItem(
          tr('pw_step_import'),
          tr('pw_import_zshrc_detail'),
          'wizard.kind.import',
          '',
          () => { this.step = 'import'; }
        )
      }
      .width('100%').backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius).clip(true)
    }.width('100%')
  }

  @Builder private scopeSelectorSection() {
    Column({ space: Tokens.spaceS }) {
      Text(tr('pw_scope_share'))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.secondary)
      Select(SCOPE_SHARES.map((s: 'all' | 'selected' | 'none'): SelectOption => ({
        value: s === 'all' ? tr('pw_scope_all') : s === 'selected' ? tr('pw_scope_selected') : tr('pw_scope_none')
      })))
        .attributeModifier(SelectStyles.inline)
        .value(this.scopeState.share === 'all' ? tr('pw_scope_all') : this.scopeState.share === 'selected' ? tr('pw_scope_selected') : tr('pw_scope_none'))
        .onSelect((idx: number) => {
          const nextShare = SCOPE_SHARES[idx] || 'all';
          this.scopeState = cloneScopeState(this.scopeState, {
            share: nextShare,
            machines: nextShare === 'selected' ? this.scopeState.machines : []
          });
        })
        .id('wizard.scope.share')

      if (this.scopeState.share === 'selected') {
        ForEach(this.choosableMachines(), (m: ScopeMachineInfo) => {
          Row({ space: Tokens.spaceS }) {
            Toggle({
              type: ToggleType.Checkbox,
              isOn: this.scopeState.machines.includes(m.id)
            })
              .onChange((checked: boolean) => {
                Haptics.selection();
                const isSelected = this.scopeState.machines.includes(m.id);
                if (checked !== isSelected) {
                  this.scopeState = toggleScopeMachine(this.scopeState, m.id);
                }
              })
              .id('wizard.scope.machine.' + m.id)
            Text(m.name)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .layoutWeight(1)
          }.width('100%').constraintSize({ minHeight: Tokens.touch })
        }, (m: ScopeMachineInfo) => m.id)

        if (this.scopeProblem()) {
          Text(this.scopeProblem())
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .id('wizard.scope.problem')
        }
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder private probeResultCard(result: LauncherProbeResult) {
    Column({ space: 4 }) {
      Text(result.ok ? tr('pw_connected') : tr('pw_connection_failed'))
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontWeight(FontWeight.Medium)
        .fontColor(result.ok ? Colors.positive : Colors.danger)
      if (result.error) {
        Text(result.error)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
      }
    }.width('100%').alignItems(HorizontalAlign.Start).id('wizard.testResult')
  }

  @Builder private keyStepBody() {
    if (this.selectedPreset()) {
      Column({ space: Tokens.spaceM }) {
        Column({ space: Tokens.spaceS }) {
          Text(presetTitle(this.selectedPreset()!))
            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
          Text(extractUrlHost(this.selectedPreset()!.base_url))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)

          if (this.keyReferencesSupported()) {
            Row({ space: Tokens.spaceS }) {
              Text(tr('pw_key_ref_toggle'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              Toggle({ type: ToggleType.Switch, isOn: this.presetKeyByRef })
                .selectedColor(Colors.action)
                .onChange((checked: boolean) => {
                  this.presetKeyByRef = checked;
                  this.keyTestResult = undefined;
                })
            }.width('100%')
          }

          TextInput({ text: this.presetKey, placeholder: tr('pw_paste_key_label') })
            .type(this.presetKeyByRef ? InputType.Normal : InputType.Password)
            .showPasswordIcon(false)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusControl)
            .constraintSize({ minHeight: Tokens.controlTouch })
            .onChange((v: string) => {
              this.presetKey = v;
              this.scheduleKeyAutoTest();
            })
            .id('wizard.preset.key')

          Text(this.presetKeyByRef ? tr('pw_key_ref_hint') : (this.selectedPreset()!.key_hint || tr('pw_key_encrypted_hint')))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)

          if (isHttpUrl(this.selectedPreset()!.signup_url)) {
            Button(tr('pw_signup'), { buttonStyle: ButtonStyleMode.TEXTUAL })
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .onClick(() => {
                Haptics.tap();
                this.openExternalUrl(this.selectedPreset()!.signup_url!);
              })
          }
        }
        .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

        // Auto-test result
        if (!this.presetKeyByRef) {
          PersonaSectionLabel({ text: tr('pw_test_section') })
          Column({ space: Tokens.spaceS }) {
            if (this.keyTesting) {
              Row({ space: Tokens.spaceS }) {
                LoadingProgress().width(20).height(20)
                Text(tr('pw_testing_key'))
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.secondary)
              }
            } else if (this.keyTestResult) {
              this.probeResultCard(this.keyTestResult)

              if (this.regionBlocked()) {
                Button(tr('pw_use_other_provider'), { type: ButtonType.Capsule })
                  .attributeModifier(ButtonStyles.secondary)
                  .width('100%')
                  .onClick(() => {
                    Haptics.tap();
                    this.step = 'pick';
                  })
                  .id('wizard.preset.other')
              } else if (!this.keyTestResult.ok) {
                Button(tr('pw_test_retest'), { type: ButtonType.Capsule })
                  .attributeModifier(ButtonStyles.secondary)
                  .width('100%')
                  .onClick(() => {
                    Haptics.tap();
                    this.runPresetKeyTest().catch(() => undefined);
                  })
                  .id('wizard.preset.retest')
              }
            } else {
              Text(tr('pw_test_idle_hint'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
            }
          }
          .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
          .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        }

        if (presetRunsClaude(this.selectedPreset()!)) {
          Column({ space: Tokens.spaceXs }) {
            Row({ space: Tokens.spaceS }) {
              Text(tr('pw_assign_label'))
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              Toggle({ type: ToggleType.Switch, isOn: this.effectiveAssign() })
                .selectedColor(Colors.action)
                .onChange((checked: boolean) => {
                  Haptics.selection();
                  this.assignChoice = checked;
                })
                .id('wizard.assign')
            }.width('100%')
            Text(tr('pw_assign_hint'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
          }
          .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
          .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        }

        if (this.scopeShown()) {
          Column({ space: Tokens.spaceS }) {
            this.scopeSelectorSection()
          }
          .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
          .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        }

        Column({ space: Tokens.spaceS }) {
          Button(tr('pw_more_options'), { buttonStyle: ButtonStyleMode.TEXTUAL })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .width('100%')
            .onClick(() => {
              Haptics.tap();
              this.showPresetMore = !this.showPresetMore;
            })
            .id('wizard.preset.more')

          if (this.showPresetMore) {
            TextInput({ text: this.presetName, placeholder: tr('pw_preset_name') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontFamily('monospace')
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
              .constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.presetName = v; })
            if (this.presetNameProblem()) {
              Text(this.presetNameProblem())
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.danger)
            }
            TextInput({ text: this.presetDisplayName, placeholder: tr('pw_preset_display_name') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
              .constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.presetDisplayName = v; })

            if ((this.selectedPreset()!.models || []).length > 0) {
              Select((this.selectedPreset()!.models || []).map((m: LauncherPresetModel): SelectOption => ({ value: m.name || m.id })))
                .attributeModifier(SelectStyles.inline)
                .value(this.presetModel || presetDefaultModel(this.selectedPreset()!))
                .onSelect((idx: number) => {
                  const list = this.selectedPreset()!.models || [];
                  if (idx >= 0 && idx < list.length) {
                    this.presetModel = list[idx].id;
                    this.scheduleKeyAutoTest();
                  }
                })
            } else {
              TextInput({ text: this.presetModel, placeholder: tr('pw_default_model') })
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontFamily('monospace')
                .backgroundColor(Colors.control)
                .borderRadius(Tokens.radiusControl)
                .constraintSize({ minHeight: Tokens.controlTouch })
                .onChange((v: string) => {
                  this.presetModel = v;
                  this.scheduleKeyAutoTest();
                })
            }
          }
        }
        .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

        if (this.saveError) {
          Text(this.saveError)
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.danger)
        }
      }.width('100%')
    }
  }

  @Builder private doneStepBody() {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceS }) {
        SymbolGlyph($r('sys.symbol.checkmark_circle_fill'))
          .fontSize('40vp')
          .fontColor([Colors.positive])
        Text(this.addedTitleText() + ' · ' + tr('pw_connected'))
          .fontSize(Tokens.typeSize('pageTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('pageTitle'))
          .maxFontScale(Tokens.typeMaxScale('pageTitle'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .textAlign(TextAlign.Center)
        if (formatAssignSummary(this.addedResult, this.addedAsked).assigned) {
          Text(formatAssignSummary(this.addedResult, this.addedAsked).assigned)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.ink)
            .textAlign(TextAlign.Center)
        }
        ForEach(formatAssignSummary(this.addedResult, this.addedAsked).kept.slice(), (line: string) => {
          Text(line)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)
        }, (line: string) => line)
      }
      .width('100%')
      .alignItems(HorizontalAlign.Center)
      .padding(Tokens.spaceL)
      .backgroundColor(Colors.surface)
      .borderRadius(PhoneStyle.cardRadius)
      .id('wizard.doneResult')
    }.width('100%')
  }

  @Builder private connectStepBody() {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceS }) {
        TextInput({ text: this.name, placeholder: tr('pw_name_placeholder') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontFamily('monospace')
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .constraintSize({ minHeight: Tokens.controlTouch })
          .enabled(this.isNew())
          .onChange((v: string) => { this.name = v; })
          .id('wizard.name')
        if (this.nameProblem()) {
          Text(this.nameProblem())
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
        }

        if (this.kind === 'anthropic') {
          Text('api.anthropic.com')
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.secondary)
            .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
        } else {
          TextInput({ text: this.baseUrl, placeholder: tr('pw_url_placeholder') })
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusControl)
            .constraintSize({ minHeight: Tokens.controlTouch })
            .onChange((v: string) => { this.baseUrl = v; })
            .id('wizard.url')

          Select(AUTHS.map((a: string): SelectOption => ({ value: a === 'bearer' ? 'Bearer' : 'x-api-key' })))
            .attributeModifier(SelectStyles.inline)
            .value(this.auth === 'bearer' ? 'Bearer' : 'x-api-key')
            .onSelect((idx: number) => {
              this.auth = AUTHS[idx] || 'api_key';
            })
        }

        if (this.keyReferencesSupported()) {
          Row({ space: Tokens.spaceS }) {
            Text(tr('pw_key_ref_toggle'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.ink)
              .layoutWeight(1)
            Toggle({ type: ToggleType.Switch, isOn: this.apiKeyByRef })
              .selectedColor(Colors.action)
              .onChange((checked: boolean) => { this.apiKeyByRef = checked; })
          }.width('100%')
        }

        TextInput({
          text: this.apiKey,
          placeholder: this.existing?.has_key ? tr('pw_api_key_keep') : tr('pw_api_key')
        })
          .type(this.apiKeyByRef ? InputType.Normal : InputType.Password)
          .showPasswordIcon(false)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((v: string) => { this.apiKey = v; })
          .id('wizard.key')
      }
      .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
      .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

      Column({ space: Tokens.spaceS }) {
        Button(this.testing ? '...' : tr('pw_test_connection'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.secondary)
          .width('100%')
          .enabled(this.canTestCustom())
          .onClick(() => {
            Haptics.tap();
            this.runCustomTest().catch(() => undefined);
          })
          .id('wizard.test')

        if (this.testResult) {
          this.probeResultCard(this.testResult)
        }

        Button(this.discovering ? '...' : tr('pw_discover_models'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.secondary)
          .width('100%')
          .enabled(this.connectionReady() && !this.discovering && !(this.apiKeyByRef && !!this.apiKey.trim()))
          .onClick(() => {
            Haptics.tap();
            this.runDiscoverModels().catch(() => undefined);
          })
          .id('wizard.discover')

        if (this.discoverError) {
          Text(this.discoverError)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
        }
      }
      .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
      .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
    }.width('100%')
  }

  @Builder private modelsStepBody() {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceS }) {
        ForEach(this.allModelChoices(), (m: ProviderModel) => {
          Row({ space: Tokens.spaceS }) {
            Toggle({
              type: ToggleType.Checkbox,
              isOn: this.pickedModels.some((item: ProviderModel): boolean => item.id === m.id)
            })
              .onChange(() => {
                Haptics.selection();
                this.toggleModel(m);
              })
              .id('wizard.model.' + m.id)

            Column({ space: 2 }) {
              Text(m.name || m.id)
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
              Text(m.id + (m.context_window ? ' · ' + String(Math.round(m.context_window / 1000)) + 'K' : ''))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
            }.alignItems(HorizontalAlign.Start).layoutWeight(1)
          }.width('100%').constraintSize({ minHeight: Tokens.touch })
        }, (m: ProviderModel) => m.id)

        Row({ space: Tokens.spaceS }) {
          TextInput({ text: this.newModelInput, placeholder: tr('pw_add_model_placeholder') })
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontFamily('monospace')
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusControl)
            .constraintSize({ minHeight: Tokens.controlTouch })
            .layoutWeight(1)
            .onChange((v: string) => { this.newModelInput = v; })
          Button(tr('pw_add'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.secondary)
            .enabled(this.newModelInput.trim().length > 0)
            .onClick(() => {
              Haptics.tap();
              this.addCustomModelId();
            })
        }.width('100%')
      }
      .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
      .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

      if (this.pickedModels.length > 0) {
        Column({ space: Tokens.spaceXs }) {
          Text(tr('pw_default_model'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
          Select(this.pickedModels.map((m: ProviderModel): SelectOption => ({ value: m.name || m.id })))
            .attributeModifier(SelectStyles.inline)
            .value(this.pickedModels.find((m: ProviderModel): boolean => m.id === this.defaultModel)?.name || this.defaultModel)
            .onSelect((idx: number) => {
              if (idx >= 0 && idx < this.pickedModels.length) {
                this.defaultModel = this.pickedModels[idx].id;
              }
            })
            .id('wizard.default')
        }
        .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
      }

      // Advanced disclosure
      Column({ space: Tokens.spaceS }) {
        Button(tr('pw_advanced'), { buttonStyle: ButtonStyleMode.TEXTUAL })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .width('100%')
          .onClick(() => {
            Haptics.tap();
            this.showAdvanced = !this.showAdvanced;
          })
          .id('wizard.advanced')

        if (this.showAdvanced) {
          Column({ space: Tokens.spaceS }) {
            TextInput({ text: this.opusModel, placeholder: tr('pw_opus_tier') })
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontFamily('monospace')
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.opusModel = v; })
            TextInput({ text: this.sonnetModel, placeholder: tr('pw_sonnet_tier') })
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontFamily('monospace')
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.sonnetModel = v; })
            TextInput({ text: this.haikuModel, placeholder: tr('pw_haiku_tier') })
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontFamily('monospace')
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.haikuModel = v; })
            TextInput({ text: this.fableModel, placeholder: tr('pw_fable_tier') })
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontFamily('monospace')
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.fableModel = v; })
            TextInput({ text: this.smallModel, placeholder: tr('pw_small_model') })
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontFamily('monospace')
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.smallModel = v; })
            TextInput({ text: this.subagentModel, placeholder: tr('pw_subagent_model') })
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontFamily('monospace')
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.subagentModel = v; })

            Row({ space: Tokens.spaceS }) {
              Text(tr('pw_subagent_force'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontColor(Colors.ink).layoutWeight(1)
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
              Toggle({ type: ToggleType.Switch, isOn: this.subagentForce })
                .selectedColor(Colors.action)
                .onChange((checked: boolean) => { this.subagentForce = checked; })
            }.width('100%')

            Select(this.selectOptions([tr('mp_follow_default')].concat(EFFORT_LEVELS.slice())))
              .attributeModifier(SelectStyles.inline)
              .value(this.effort || tr('mp_follow_default'))
              .onSelect((idx: number) => { this.effort = idx <= 0 ? '' : (EFFORT_LEVELS[idx - 1] || ''); })

            // Proxy settings
            Text(tr('pw_proxy_mode')).fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.secondary)
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            Select(PROXY_MODES.map((m: ProxyMode): SelectOption => ({
              value: m === 'follow' ? tr('pw_proxy_follow') : m === 'direct' ? tr('pw_proxy_direct') : tr('pw_proxy_manual')
            })))
              .attributeModifier(SelectStyles.inline)
              .value(this.proxyMode === 'follow' ? tr('pw_proxy_follow') : this.proxyMode === 'direct' ? tr('pw_proxy_direct') : tr('pw_proxy_manual'))
              .onSelect((idx: number) => { this.proxyMode = PROXY_MODES[idx] || 'follow'; })

            if (this.proxyMode === 'manual') {
              TextInput({ text: this.proxyServer, placeholder: tr('pw_proxy_server') })
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontFamily('monospace')
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
                .onChange((v: string) => { this.proxyServer = v; })
              if (!validateProxyServer(this.proxyServer, this.proxyMode).valid) {
                Text(validateProxyServer(this.proxyServer, this.proxyMode).problem)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.danger)
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
              }
            }
            if (this.proxyMode !== 'direct') {
              TextInput({ text: this.noProxy, placeholder: tr('pw_no_proxy') })
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontFamily('monospace')
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
                .onChange((v: string) => { this.noProxy = v; })
            }

            TextInput({ text: this.timeoutMs, placeholder: tr('pw_timeout_ms') })
              .type(InputType.Number)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.timeoutMs = v.replace(/[^0-9]/g, ''); })
            TextInput({ text: this.compactWindow, placeholder: tr('pw_compact_window') })
              .type(InputType.Number)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.compactWindow = v.replace(/[^0-9]/g, ''); })
            TextInput({ text: this.maxContext, placeholder: tr('pw_max_context') })
              .type(InputType.Number)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.maxContext = v.replace(/[^0-9]/g, ''); })

            if (this.scopeShown()) {
              this.scopeSelectorSection()
            }

            // Sealed credentials (Password input, never persisted locally or logged)
            TextInput({ text: this.customHeaders, placeholder: tr('pw_headers') })
              .type(InputType.Password).showPasswordIcon(false)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.customHeaders = v; })
            if (this.existing?.has_headers && !this.clearHeaders) {
              Button(tr('pw_clear_headers'), { buttonStyle: ButtonStyleMode.TEXTUAL })
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.danger)
                .onClick(() => { this.clearHeaders = true; })
            }

            TextInput({ text: this.customEnv, placeholder: tr('pw_env') })
              .type(InputType.Password).showPasswordIcon(false)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((v: string) => { this.customEnv = v; })
            if (this.existing?.has_env && !this.clearEnv) {
              Button(tr('pw_clear_env'), { buttonStyle: ButtonStyleMode.TEXTUAL })
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.danger)
                .onClick(() => { this.clearEnv = true; })
            }
          }.width('100%').alignItems(HorizontalAlign.Start)
        }
      }
      .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
      .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

      if (this.saveError) {
        Text(this.saveError).fontSize(Tokens.typeSize('label', this.env.isCompactSlab)).fontColor(Colors.danger)
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
      }
    }.width('100%')
  }

  @Builder private importStepBody() {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceS }) {
        if (this.machineInfos().length > 0) {
          Select(this.machineInfos().map((m: ScopeMachineInfo): SelectOption => ({ value: m.name })))
            .attributeModifier(SelectStyles.inline)
            .value(this.machineInfos().find((m: ScopeMachineInfo): boolean => m.id === this.importMachineId)?.name || this.importMachineId)
            .onSelect((idx: number) => {
              const chosen = this.machineInfos()[idx];
              if (chosen) this.importMachineId = chosen.id;
            })
        }
        Button(this.importLoading ? '...' : tr('pw_import_load'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.secondary)
          .width('100%')
          .enabled(!!this.importMachineId && !this.importLoading)
          .onClick(() => {
            Haptics.tap();
            this.loadZshrcPreview().catch(() => undefined);
          })

        ForEach(Wire.rows(this.workspace.importer, 'providers'), (item: Record<string, Object>) => {
          Row({ space: Tokens.spaceS }) {
            Toggle({ type: ToggleType.Checkbox, isOn: this.workspace.importerSelection.includes(Wire.text(item, 'name')) })
              .onChange((checked: boolean) => {
                Haptics.selection();
                this.workspace.selectImport(Wire.text(item, 'name'), checked);
              })
            Text(Wire.text(item, 'name') + (Wire.text(item, 'model') ? ' · ' + Wire.text(item, 'model') : ''))
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .layoutWeight(1)
          }.width('100%').constraintSize({ minHeight: Tokens.touch })
        }, (item: Record<string, Object>) => Wire.text(item, 'name'))

        if (this.workspace.importerSelection.length > 0 && !this.importDone) {
          Button(this.saving ? '...' : tr('pw_import_commit'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.primary)
            .width('100%')
            .enabled(!this.saving)
            .onClick(() => {
              Haptics.tap();
              this.commitZshrcImport().catch(() => undefined);
            })
        }
        if (this.importDone) {
          Text(this.importSummary)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.positive)
        }
        if (this.importError) {
          Text(this.importError)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
        }
      }
      .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
      .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
    }.width('100%')
  }

  @Builder private claudeStepBody() {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceS }) {
        Button(this.claudeTrying ? '...' : (this.claudeResult || this.claudeError ? tr('pw_claude_try_again') : tr('pw_claude_try')), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.primary)
          .width('100%')
          .enabled(!this.claudeTrying)
          .onClick(() => {
            Haptics.tap();
            this.runClaudeTry().catch(() => undefined);
          })
          .id('wizard.claude.try')

        if (this.claudeResult || this.claudeUnsupported || this.claudeError) {
          Column({ space: 4 }) {
            Text(
              this.claudeResult?.probe?.ok
                ? tr('pw_claude_works')
                : tr('pw_claude_failed')
            )
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontWeight(FontWeight.Medium)
              .fontColor(this.claudeResult?.probe?.ok ? Colors.positive : Colors.danger)
            if (this.claudeResult?.probe?.model || this.claudeResult?.probe?.answer) {
              Text([this.claudeResult?.probe?.model || '', this.claudeResult?.probe?.answer || ''].filter((s: string): boolean => !!s).join(' · '))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
            }
            if (this.claudeResult?.probe?.error || this.claudeError) {
              Text(this.claudeResult?.probe?.error || this.claudeError)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.danger)
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
          .id('wizard.claude.result')

          if (!this.claudeResult?.probe?.ok) {
            Button(tr('pw_claude_use_key'), { buttonStyle: ButtonStyleMode.TEXTUAL })
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .onClick(() => {
                Haptics.tap();
                this.step = 'pick';
              })
          }
        }
      }
      .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
      .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
    }.width('100%')
  }

  @Builder private getModelStepBody() {
    Column({ space: Tokens.spaceM }) {
      Column({ space: 0 }) {
        ForEach(this.signupPresets(), (p: LauncherPreset, idx: number) => {
          Row({ space: Tokens.spaceM }) {
            Column({ space: 2 }) {
              Text(presetTitle(p))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
              if (p.description) {
                Text(p.description)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              }
            }.alignItems(HorizontalAlign.Start).layoutWeight(1)

            Button(tr('pw_signup'), { type: ButtonType.Capsule })
              .attributeModifier(ButtonStyles.secondary)
              .onClick(() => {
                Haptics.tap();
                if (p.signup_url) this.openExternalUrl(p.signup_url);
                this.pickPreset(p.id, 'getModel');
              })
          }
          .width('100%')
          .padding(Tokens.spaceL)
          if (idx < this.signupPresets().length - 1) {
            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
          }
        }, (p: LauncherPreset) => p.id)
      }
      .width('100%').backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius).clip(true)
    }.width('100%')
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: this.isNew() ? tr('pw_add_provider') : tr('pw_edit_provider'),
        subtitle: this.stepHeaderLabel(),
        leadingMark: this.showsBack() ? 'navigationBack' : 'navigationClose',
        closeIdentity: this.isFinished() ? 'wizard.done' : (this.showsBack() ? 'wizard.back' : 'wizard.close'),
        trailingLabel: this.step === 'connect'
          ? tr('pw_next')
          : (this.step === 'key' || this.step === 'models')
            ? tr('pw_save')
            : '',
        trailingIdentity: this.step === 'connect' ? 'wizard.next' : 'wizard.save',
        showDivider: true,
        onClose: () => {
          if (this.saving) return;
          if (this.showsBack() && !this.isFinished()) {
            this.goBack();
          } else {
            this.onClose();
          }
        },
        onTrailing: () => {
          if (this.step === 'connect') {
            if (!this.connectionReady() || this.discovering) return;
            if (!this.discoveredOnce && this.allModelChoices().length === 0) {
              this.runDiscoverModels().then(() => { this.step = 'models'; }).catch(() => { this.step = 'models'; });
            } else {
              this.step = 'models';
            }
          } else if (this.step === 'key') {
            this.savePreset().catch(() => undefined);
          } else if (this.step === 'models') {
            this.saveCustom().catch(() => undefined);
          }
        }
      })

      Text(this.stepHeaderLabel())
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.secondary)
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS })
        .width('100%')
        .id('wizard.step')

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          if (this.step === 'pick') this.pickStepBody()
          else if (this.step === 'key') this.keyStepBody()
          else if (this.step === 'done') this.doneStepBody()
          else if (this.step === 'connect') this.connectStepBody()
          else if (this.step === 'models') this.modelsStepBody()
          else if (this.step === 'import') this.importStepBody()
          else if (this.step === 'claude') this.claudeStepBody()
          else if (this.step === 'getModel') this.getModelStepBody()
        }.width('100%').padding(Tokens.spaceL)
      }.layoutWeight(1).width('100%')
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
  }
}
