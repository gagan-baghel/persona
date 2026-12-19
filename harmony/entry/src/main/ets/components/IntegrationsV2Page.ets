import { i18n } from '@kit.LocalizationKit';
import { LengthMetrics } from '@kit.ArkUI';
import { supportedInterfaceLocale } from '../core/ClientLocale';
import type { ExtensionClientSupportPresentation } from '../core/ExtensionSchedulesClients';
import {
  DEFAULT_HARMONY_EXTENSION_PLATFORM,
  presentExtensionClientSupport,
  readExtensionClientsField
} from '../core/ExtensionSchedulesClients';
import type {
  HarmonyCapabilityCatalog,
  HarmonyCapabilityContribution,
  HarmonyCapabilityDetail,
  HarmonyCapabilityItem,
  HarmonyCapabilityModuleLifecycle,
  HarmonyCapabilityPartition,
  HarmonyCapabilitySection,
  HarmonyCapabilitySourceCounts,
  HarmonyCapabilitySourceFilter,
  HarmonyCategoryMeta,
  HarmonyIntegrationCapability,
  HarmonyIntegrationCatalog,
  HarmonyIntegrationDetail,
  HarmonyIntegrationFilterKey,
  HarmonyIntegrationItem,
  HarmonyIntegrationSection,
  HarmonyIntegrationSourceStatus,
  LegacyHubConnector
} from '../core/IntegrationsV2';
import {
  assistantModulesPath,
  buildModuleSwitchPutBody,
  builtinModuleDescKey,
  builtinModuleIdForItem,
  builtinModuleTitleKey,
  capabilitiesCatalogPath,
  capabilitiesDetailPath,
  capabilityContributionLabelKey,
  capabilityLegacyTargetForRef,
  capabilitySectionLabelKey,
  capabilityStateLabelKey,
  connectorsHostedByExtension,
  countDeduplicatedIntegrations,
  countForIntegrationFilter,
  countHarmonyCapabilitySources,
  deduplicateCatalogWithHostedConnectors,
  degradedHarmonyIntegrationSources,
  deriveModuleToggleOutcome,
  filterHarmonyCapabilityItems,
  filterHarmonyIntegrationItems,
  formatCapabilitySlugLabel,
  HARMONY_CAPABILITY_SOURCE_FILTERS,
  HARMONY_INTEGRATION_FILTERS,
  INTEGRATIONS_MANAGER_HEADER,
  integrationsCatalogPath,
  integrationsDetailPath,
  integrationLegacyTargetForRef,
  integrationSectionLabelKey,
  integrationStateLabelKey,
  isCapabilityContributionInactive,
  isHarmonyBuiltinCapability,
  isHarmonyInstalledCapability,
  managerRestartErrorKey,
  managerRestartPath,
  parseHarmonyAssistantModulesView,
  parseHarmonyCapabilityCatalog,
  parseHarmonyCapabilityDetail,
  parseHarmonyIntegrationCatalog,
  parseHarmonyIntegrationDetail,
  parseHubConnectorsResponse,
  partitionHarmonyCapabilityItems,
  resolveHarmonyCategoryIconToken,
  shouldCollapseAdvancedBuiltins,
  visibleCapabilityCategories
} from '../core/IntegrationsV2';
import type { HarmonyCodeIntelProviderMeta } from '../core/CodeIntelligence';
import { extractCodeIntelligenceProviders } from '../core/CodeIntelligence';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaStatusPill, PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { HttpFailure } from '../platform/HubTransport';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { PersonaEmptyState } from './PersonaEmptyState';

@ComponentV2
export struct IntegrationsV2Page {
  @Require @Param model: ClientModel;
  @Param active: boolean = true;
  @Event onOpenLegacyTarget: (page: string, id: string, title: string) => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private loading: boolean = false;
  @Local private loadError: string = '';

  // Legacy projection state (older Managers without `capabilities_catalog_v1`).
  @Local private catalog: HarmonyIntegrationCatalog | undefined = undefined;
  @Local private filter: HarmonyIntegrationFilterKey = 'all';
  @Local private selectedItem: HarmonyIntegrationItem | undefined = undefined;
  @Local private detail: HarmonyIntegrationDetail | undefined = undefined;

  // Capabilities catalog v1 state (`/api/v1/assistant/capabilities`).
  @Local private usingCapabilities: boolean = false;
  @Local private capabilityCatalog: HarmonyCapabilityCatalog | undefined = undefined;
  @Local private sourceFilter: HarmonyCapabilitySourceFilter = 'all';
  @Local private selectedCategoryId: string = '';
  @Local private advancedExpanded: boolean = false;
  @Local private selectedCapability: HarmonyCapabilityItem | undefined = undefined;
  @Local private capabilityDetail: HarmonyCapabilityDetail | undefined = undefined;
  @Local private contributionsExpanded: boolean = false;

  // Built-in module lifecycle write & restart state (scoped to the opened target Manager).
  @Local private moduleSaving: boolean = false;
  @Local private moduleSaveError: string = '';
  @Local private moduleConflictNotice: string = '';
  @Local private overrideModuleId: string = '';
  @Local private overrideEnabled: boolean = false;
  @Local private overrideLoaded: boolean = false;
  @Local private overrideRestartRequired: boolean = false;
  @Local private hasLifecycleOverride: boolean = false;
  @Local private restartConfirmOpen: boolean = false;
  @Local private restartingManager: boolean = false;
  @Local private restartDone: boolean = false;
  @Local private restartError: string = '';

  // Shared search, detail & enrichment state.
  @Local private query: string = '';
  @Local private codeIntelProviders: HarmonyCodeIntelProviderMeta[] = [];
  @Local private extensionClientsById: Record<string, string[]> = {};
  @Local private extensionDeclaredConnectors: Record<string, string[]> = {};
  @Local private installedExtensionIds: string[] = [];
  @Local private hubConnectors: LegacyHubConnector[] = [];
  @Local private detailLoading: boolean = false;
  @Local private detailError: string = '';

  private mounted: boolean = false;
  private listSeq: number = 0;
  private detailSeq: number = 0;
  private loadedScope: string = '';
  private loadedGeneration: number = -1;
  private loadedManager: string = '';
  private loadedCapabilitiesMode: boolean = false;
  private focusedInputCount: number = 0;

  private updateTextFocus(focused: boolean): void {
    if (focused) {
      this.focusedInputCount++;
      nativeEnvironment.enterTextInput();
    } else if (this.focusedInputCount > 0) {
      this.focusedInputCount--;
      nativeEnvironment.leaveTextInput();
    }
  }

  private releaseTextFocus(): void {
    while (this.focusedInputCount > 0) {
      this.focusedInputCount--;
      nativeEnvironment.leaveTextInput();
    }
  }

  aboutToAppear(): void {
    this.mounted = true;
    void this.loadCatalog();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.listSeq++;
    this.detailSeq++;
    this.releaseTextFocus();
  }

  private effectiveManager(owner: ClientModel): string {
    return (owner.profile.manager || owner.rosterDefaultId || '').trim();
  }

  private resetLifecycleUi(): void {
    this.moduleSaving = false;
    this.moduleSaveError = '';
    this.moduleConflictNotice = '';
    this.overrideModuleId = '';
    this.overrideEnabled = false;
    this.overrideLoaded = false;
    this.overrideRestartRequired = false;
    this.hasLifecycleOverride = false;
    this.restartConfirmOpen = false;
    this.restartingManager = false;
    this.restartDone = false;
    this.restartError = '';
  }

  private resetForOwnerChange(): void {
    this.releaseTextFocus();
    this.listSeq++;
    this.detailSeq++;
    this.catalog = undefined;
    this.capabilityCatalog = undefined;
    this.usingCapabilities = false;
    this.codeIntelProviders = [];
    this.extensionClientsById = {};
    this.extensionDeclaredConnectors = {};
    this.installedExtensionIds = [];
    this.hubConnectors = [];
    this.selectedItem = undefined;
    this.selectedCapability = undefined;
    this.detail = undefined;
    this.capabilityDetail = undefined;
    this.detailError = '';
    this.detailLoading = false;
    this.loadError = '';
    this.loading = false;
    this.filter = 'all';
    this.sourceFilter = 'all';
    this.selectedCategoryId = '';
    this.advancedExpanded = false;
    this.contributionsExpanded = false;
    this.query = '';
    this.resetLifecycleUi();
  }

  @Monitor('active', 'model.connected', 'model.profile', 'model.assistantSettingsRevision', 'model.managers')
  onScopeChanged(): void {
    const scope = this.model.scope();
    const generation = this.model.connectionGeneration();
    const manager = this.effectiveManager(this.model);
    const nextCapMode = this.model.managerSupportsCapabilitiesCatalog(manager);
    const ownerChanged = scope !== this.loadedScope || generation !== this.loadedGeneration || manager !== this.loadedManager;
    if (ownerChanged) {
      this.resetForOwnerChange();
    }
    if (!this.mounted || !this.active) return;
    if (!ownerChanged && nextCapMode !== this.loadedCapabilitiesMode) {
      this.selectedItem = undefined;
      this.selectedCapability = undefined;
      this.detail = undefined;
      this.capabilityDetail = undefined;
      this.detailError = '';
      this.detailLoading = false;
      this.resetLifecycleUi();
    }
    void this.loadCatalog();
    if (!ownerChanged && nextCapMode === this.loadedCapabilitiesMode && this.selectedCapability) {
      void this.openCapabilityDetail(this.selectedCapability, true);
    }
  }

  private integrationUiLocaleTag(): string {
    if (this.model.language && this.model.language !== 'default') return this.model.language;
    try {
      return i18n.System.getSystemLanguage() || 'en';
    } catch (_) {
      return 'en';
    }
  }

  private requestLangTag(): string {
    return supportedInterfaceLocale(this.integrationUiLocaleTag());
  }

  private managerHeaders(owner: ClientModel): Record<string, string> | undefined {
    const manager = this.effectiveManager(owner);
    const lang = this.requestLangTag();
    if (!manager && !lang) return undefined;
    const headers: Record<string, string> = {};
    if (manager) headers[INTEGRATIONS_MANAGER_HEADER] = manager;
    if (lang) headers['Accept-Language'] = lang;
    return headers;
  }

  private extensionClientSupportFor(kind: string, id: string): ExtensionClientSupportPresentation {
    if (kind !== 'extension') {
      return { platforms: [], isSupported: true, badgeText: '', unsupportedNotice: '', hasContent: false };
    }
    const clients = this.extensionClientsById[id] || [];
    return presentExtensionClientSupport(
      clients,
      tr,
      DEFAULT_HARMONY_EXTENSION_PLATFORM,
      this.integrationUiLocaleTag()
    );
  }

  private integrationClientSupport(item: HarmonyIntegrationItem | undefined): ExtensionClientSupportPresentation {
    if (!item) {
      return { platforms: [], isSupported: true, badgeText: '', unsupportedNotice: '', hasContent: false };
    }
    return this.extensionClientSupportFor(item.ref.kind, item.ref.id);
  }

  private capabilityDisplayTitle(item: HarmonyCapabilityItem): string {
    const modId = builtinModuleIdForItem(item);
    const titleKey = builtinModuleTitleKey(modId);
    if (titleKey) {
      const translated = tr(titleKey);
      if (translated && translated !== titleKey) return translated;
    }
    return item.name.trim() || item.ref.id;
  }

  private capabilityDisplayDesc(item: HarmonyCapabilityItem): string {
    const modId = builtinModuleIdForItem(item);
    const descKey = builtinModuleDescKey(modId);
    if (descKey) {
      const translated = tr(descKey);
      if (translated && translated !== descKey) return translated;
    }
    return item.description;
  }

  private capabilitySubtitle(item: HarmonyCapabilityItem): string {
    if (item.module_lifecycle && item.module_lifecycle.compiled && item.module_lifecycle.restart_required) {
      return tr('capabilities_restart_pending_hint');
    }
    if (item.module_lifecycle && item.module_lifecycle.reason) {
      return item.module_lifecycle.reason;
    }
    return this.capabilityDisplayDesc(item);
  }

  private categorySymbol(icon: string): Resource {
    switch (resolveHarmonyCategoryIconToken(icon)) {
      case 'channels': return $r('sys.symbol.message');
      case 'archive': return $r('sys.symbol.archivebox');
      case 'apps': return $r('sys.symbol.square_grid_2x2');
      case 'skills': return $r('sys.symbol.wand_and_stars');
      case 'recording': return $r('sys.symbol.mic');
      case 'model': return $r('sys.symbol.slider_horizontal_2');
      case 'appearance': return $r('sys.symbol.paintpalette');
      case 'machine': return $r('sys.symbol.computer');
      case 'diagnostics': return $r('sys.symbol.gauge_with_dots_needle_33percent');
      default: return $r('sys.symbol.label');
    }
  }

  private sectionLabel(kind: string): string {
    const key = capabilitySectionLabelKey(kind);
    if (key) return tr(key);
    return formatCapabilitySlugLabel(kind);
  }

  private contributionLabel(point: string): string {
    const key = capabilityContributionLabelKey(point);
    if (key) return tr(key);
    return formatCapabilitySlugLabel(point);
  }

  private formatHttpError(err: Object): string {
    if (err instanceof HttpFailure) {
      if (err.userMessage) return err.userMessage;
      if (err.code) return trError(err.code);
      return tr('failed');
    }
    if (err instanceof Error) return trError(err.message);
    return tr('failed');
  }

  private async loadCatalog(): Promise<void> {
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const manager = this.effectiveManager(owner);
    const useCaps = owner.managerSupportsCapabilitiesCatalog(manager);
    const ownerChanged = scope !== this.loadedScope || generation !== this.loadedGeneration || manager !== this.loadedManager;
    if (ownerChanged) {
      this.catalog = undefined;
      this.capabilityCatalog = undefined;
      this.codeIntelProviders = [];
    }
    this.loadedScope = scope;
    this.loadedGeneration = generation;
    this.loadedManager = manager;
    this.loadedCapabilitiesMode = useCaps;
    this.usingCapabilities = useCaps;

    const seq = ++this.listSeq;
    if (!owner.connected && !owner.demo) {
      this.loading = false;
      this.loadError = tr('offline');
      return;
    }
    const fresh = (): boolean => this.mounted && seq === this.listSeq && owner === this.model && owner.owns(generation, scope);
    this.loading = true;
    this.loadError = '';
    try {
      if (useCaps) {
        const raw = await owner.repo().call(
          capabilitiesCatalogPath(this.requestLangTag()),
          'GET',
          {},
          '',
          undefined,
          false,
          undefined,
          false,
          undefined,
          this.managerHeaders(owner)
        );
        if (!fresh()) return;
        const parsed = parseHarmonyCapabilityCatalog(raw, manager);
        if (!parsed) {
          // Foreign-manager or invalid payload: surface error explicitly without cross-manager fallback.
          this.capabilityCatalog = undefined;
          this.codeIntelProviders = [];
          this.loadError = tr('failed');
          return;
        }
        this.capabilityCatalog = parsed;
        this.catalog = undefined;
        this.loadError = '';
        if (this.selectedCategoryId) {
          const stillPresent = visibleCapabilityCategories(parsed.categories)
            .some((c: HarmonyCategoryMeta) => c.id === this.selectedCategoryId);
          if (!stillPresent) this.selectedCategoryId = '';
        }
        void this.loadCodeIntelExtensionMetadata(owner, generation, scope, seq);
      } else {
        const raw = await owner.repo().call(
          integrationsCatalogPath(),
          'GET',
          {},
          '',
          undefined,
          false,
          undefined,
          false,
          undefined,
          this.managerHeaders(owner)
        );
        if (!fresh()) return;
        const parsed = parseHarmonyIntegrationCatalog(raw, manager);
        if (!parsed) {
          this.catalog = undefined;
          this.codeIntelProviders = [];
          this.loadError = tr('failed');
          return;
        }
        this.catalog = parsed;
        this.capabilityCatalog = undefined;
        this.loadError = '';
        void this.loadCodeIntelExtensionMetadata(owner, generation, scope, seq);
      }
    } catch (err) {
      if (!fresh()) return;
      this.codeIntelProviders = [];
      // Preserve explicit 403/404/503/network errors; never silently fall back across managers or endpoints.
      this.loadError = this.formatHttpError(err as Object);
    } finally {
      if (fresh()) this.loading = false;
    }
  }

  private async loadCodeIntelExtensionMetadata(
    owner: ClientModel,
    generation: number,
    scope: string,
    seq: number
  ): Promise<void> {
    try {
      const raw = await owner.repo().call(
        '/api/v1/extensions',
        'GET',
        {},
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        this.managerHeaders(owner)
      );
      if (!this.mounted || seq !== this.listSeq || owner !== this.model || !owner.owns(generation, scope)) return;
      const rows = Wire.rows(raw, 'extensions');
      const fallback = rows.length > 0 ? rows : Wire.rows(raw, 'plugins');
      this.codeIntelProviders = extractCodeIntelligenceProviders(fallback);
      const clientMap: Record<string, string[]> = {};
      const declaredMap: Record<string, string[]> = {};
      const installedIds: string[] = [];
      for (const row of fallback) {
        const id = Wire.text(row, 'id');
        if (!id) continue;
        installedIds.push(id);
        const clients = readExtensionClientsField(row);
        if (clients.length > 0) clientMap[id] = clients;
        const contributes = Wire.object(row, 'contributes');
        const declared = Wire.strings(contributes, 'connectors');
        if (declared.length > 0) declaredMap[id] = declared;
      }
      this.extensionClientsById = clientMap;
      this.extensionDeclaredConnectors = declaredMap;
      this.installedExtensionIds = installedIds;
      try {
        const connectorsRaw = await owner.repo().call(
          '/api/v1/connectors?all=1',
          'GET',
          {},
          '',
          undefined,
          false,
          undefined,
          false,
          undefined,
          this.managerHeaders(owner)
        );
        if (!this.mounted || seq !== this.listSeq || owner !== this.model || !owner.owns(generation, scope)) return;
        this.hubConnectors = parseHubConnectorsResponse(connectorsRaw, this.effectiveManager(owner));
      } catch (_) {
        // Optional connectors enrichment; primary catalog remains authoritative.
      }
    } catch (_) {
      // Optional extension metadata enrichment; primary catalog stays authoritative.
    }
  }

  private async openDetail(item: HarmonyIntegrationItem): Promise<void> {
    this.releaseTextFocus();
    Haptics.selection();
    this.selectedItem = item;
    this.detail = undefined;
    this.detailError = '';
    const owner = this.model;
    const seq = ++this.detailSeq;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const manager = this.effectiveManager(owner);
    const fresh = (): boolean => this.mounted && seq === this.detailSeq && owner === this.model && owner.owns(generation, scope);
    this.detailLoading = true;
    try {
      const raw = await owner.repo().call(
        integrationsDetailPath(item.ref.kind, item.ref.id),
        'GET',
        {},
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        this.managerHeaders(owner)
      );
      if (!fresh()) return;
      const parsed = parseHarmonyIntegrationDetail(raw, manager, item.ref.kind, item.ref.id);
      if (!parsed) {
        this.detailError = tr('failed');
        return;
      }
      this.detail = parsed;
    } catch (err) {
      if (!fresh()) return;
      this.detailError = this.formatHttpError(err as Object);
    } finally {
      if (fresh()) this.detailLoading = false;
    }
  }

  private async openCapabilityDetail(item: HarmonyCapabilityItem, silent: boolean = false): Promise<void> {
    if (!silent) {
      this.releaseTextFocus();
      Haptics.selection();
      this.selectedCapability = item;
      this.capabilityDetail = undefined;
      this.contributionsExpanded = false;
      this.resetLifecycleUi();
    }
    this.detailError = '';
    const owner = this.model;
    const seq = ++this.detailSeq;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const manager = this.effectiveManager(owner);
    const fresh = (): boolean => this.mounted && seq === this.detailSeq && owner === this.model && owner.owns(generation, scope);
    this.detailLoading = !silent;
    try {
      const raw = await owner.repo().call(
        capabilitiesDetailPath(item.ref.kind, item.ref.id, this.requestLangTag()),
        'GET',
        {},
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        this.managerHeaders(owner)
      );
      if (!fresh()) return;
      const parsed = parseHarmonyCapabilityDetail(raw, manager, item.ref.kind, item.ref.id);
      if (!parsed) {
        this.detailError = tr('failed');
        return;
      }
      this.capabilityDetail = parsed;
      this.selectedCapability = parsed.item;
      this.hasLifecycleOverride = false;
    } catch (err) {
      if (!fresh()) return;
      this.detailError = this.formatHttpError(err as Object);
    } finally {
      if (fresh()) this.detailLoading = false;
    }
  }

  private closeDetail(): void {
    Haptics.selection();
    this.detailSeq++;
    this.selectedItem = undefined;
    this.selectedCapability = undefined;
    this.detail = undefined;
    this.capabilityDetail = undefined;
    this.detailError = '';
    this.detailLoading = false;
    this.contributionsExpanded = false;
    this.resetLifecycleUi();
  }

  private activeCapabilityItem(): HarmonyCapabilityItem | undefined {
    return this.capabilityDetail?.item || this.selectedCapability;
  }

  private effectiveLifecycle(base: HarmonyCapabilityModuleLifecycle): HarmonyCapabilityModuleLifecycle {
    const useOverride = this.hasLifecycleOverride && this.overrideModuleId === base.module_id;
    const enabled = useOverride ? this.overrideEnabled : base.enabled;
    const loaded = useOverride ? this.overrideLoaded : base.loaded;
    const restartRequired = base.compiled
      ? (useOverride ? this.overrideRestartRequired : base.restart_required)
      : false;
    return {
      module_id: base.module_id,
      enabled,
      loaded,
      compiled: base.compiled,
      restart_required: restartRequired,
      hot_reload: base.hot_reload,
      reason: base.reason
    };
  }

  private async toggleBuiltInModule(base: HarmonyCapabilityModuleLifecycle, nextOn: boolean): Promise<void> {
    if (!base.compiled || this.moduleSaving || this.restartingManager) return;
    const current = this.effectiveLifecycle(base);
    if (current.enabled === nextOn) return;

    const owner = this.model;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const manager = this.effectiveManager(owner);
    const targetItem = this.activeCapabilityItem();

    this.moduleSaving = true;
    this.moduleSaveError = '';
    this.moduleConflictNotice = '';
    this.restartDone = false;
    this.overrideModuleId = base.module_id;
    this.overrideEnabled = nextOn;
    this.overrideLoaded = base.loaded;
    this.overrideRestartRequired = base.compiled && !base.hot_reload && nextOn !== base.loaded;
    this.hasLifecycleOverride = true;

    try {
      const raw = await owner.repo().call(
        assistantModulesPath(),
        'PUT',
        buildModuleSwitchPutBody(base.module_id, nextOn),
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        this.managerHeaders(owner)
      );
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      const receipt = parseHarmonyAssistantModulesView(raw);
      const outcome = deriveModuleToggleOutcome(base, nextOn, receipt);
      this.overrideModuleId = base.module_id;
      this.overrideEnabled = outcome.enabled;
      this.overrideLoaded = outcome.loaded;
      this.overrideRestartRequired = outcome.restartRequired;
      this.hasLifecycleOverride = true;
      if (outcome.appliedLive) {
        toastCenter.success(tr(nextOn ? 'capabilities_module_hot_enabled' : 'capabilities_module_hot_disabled'));
      }
      await owner.refreshManagerRoster();
      void this.loadCatalog();
      if (targetItem) {
        void this.openCapabilityDetail(targetItem, true);
      }
    } catch (err) {
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      this.hasLifecycleOverride = false;
      if (err instanceof HttpFailure && err.status === 409) {
        this.moduleConflictNotice = tr('capabilities_module_conflict_refreshed');
        if (targetItem) void this.openCapabilityDetail(targetItem, true);
        void this.loadCatalog();
      } else {
        const msg = this.formatHttpError(err as Object);
        this.moduleSaveError = msg;
        toastCenter.error(msg);
      }
    } finally {
      if (this.mounted && owner === this.model && owner.owns(generation, scope)) {
        this.moduleSaving = false;
      }
    }
  }

  private async restartTargetManager(): Promise<void> {
    if (this.restartingManager) return;
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const manager = this.effectiveManager(owner);
    if (!manager) return;
    const targetItem = this.activeCapabilityItem();

    this.restartingManager = true;
    this.restartError = '';
    this.restartDone = false;
    this.restartConfirmOpen = false;
    try {
      const raw = await owner.repo().call(
        managerRestartPath(manager),
        'POST',
        {},
        '',
        undefined,
        false,
        undefined,
        true
      );
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      if (!Wire.bool(raw, 'ok')) {
        this.restartError = tr('capabilities_restart_err_restart_unsupported');
        return;
      }
      this.hasLifecycleOverride = false;
      this.restartDone = true;
      await owner.refreshManagerRoster();
      void this.loadCatalog();
      if (targetItem) {
        void this.openCapabilityDetail(targetItem, true);
      }
    } catch (err) {
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      if (err instanceof HttpFailure) {
        const mappedKey = managerRestartErrorKey(err.status, err.code);
        this.restartError = mappedKey ? tr(mappedKey) : this.formatHttpError(err);
      } else {
        this.restartError = this.formatHttpError(err as Object);
      }
    } finally {
      if (this.mounted && owner === this.model && owner.owns(generation, scope)) {
        this.restartingManager = false;
      }
    }
  }

  private isCodeIntelExtensionRef(kind: string, id: string): boolean {
    if (kind !== 'extension') return false;
    return this.codeIntelProviders.some((p: HarmonyCodeIntelProviderMeta) => p.extensionId === id);
  }

  private stateTone(state: string): PersonaStatusTone {
    if (state === 'available') return 'unread';
    if (state === 'needs_setup') return 'working';
    if (state === 'unavailable') return 'danger';
    return 'neutral';
  }

  private filterLabel(key: HarmonyIntegrationFilterKey): string {
    const base = tr('integrations_v2_filter_' + key);
    if (!this.catalog) return base;
    const deduped = deduplicateCatalogWithHostedConnectors(this.catalog.items, this.installedExtensionIds);
    const count = this.installedExtensionIds.length > 0 || deduped.length !== this.catalog.items.length
      ? countDeduplicatedIntegrations(deduped, key)
      : countForIntegrationFilter(this.catalog.counts, key);
    return base + ' (' + String(count) + ')';
  }

  @Computed get visibleItems(): HarmonyIntegrationItem[] {
    if (!this.catalog) return [];
    const deduped = deduplicateCatalogWithHostedConnectors(this.catalog.items, this.installedExtensionIds);
    return filterHarmonyIntegrationItems(deduped, this.filter, this.query);
  }

  @Computed get capabilityCategories(): HarmonyCategoryMeta[] {
    if (!this.capabilityCatalog) return [];
    return visibleCapabilityCategories(this.capabilityCatalog.categories);
  }

  @Computed get categoryLabelMap(): Record<string, string> {
    const map: Record<string, string> = {};
    if (!this.capabilityCatalog) return map;
    for (const cat of this.capabilityCatalog.categories) {
      map[cat.id] = cat.label;
    }
    return map;
  }

  @Computed get capabilitySourceCounts(): HarmonyCapabilitySourceCounts {
    if (!this.capabilityCatalog) return { all: 0, installed: 0, builtin: 0, attention: 0 };
    return countHarmonyCapabilitySources(this.capabilityCatalog.items);
  }

  @Computed get visibleSourceFilters(): HarmonyCapabilitySourceFilter[] {
    const out: HarmonyCapabilitySourceFilter[] = [];
    for (const source of HARMONY_CAPABILITY_SOURCE_FILTERS) {
      if (source !== 'attention' || this.capabilitySourceCounts.attention > 0 || this.sourceFilter === 'attention') {
        out.push(source);
      }
    }
    return out;
  }

  @Computed get filteredCapabilities(): HarmonyCapabilityItem[] {
    if (!this.capabilityCatalog) return [];
    return filterHarmonyCapabilityItems(
      this.capabilityCatalog.items,
      this.sourceFilter,
      this.selectedCategoryId,
      this.query,
      this.categoryLabelMap,
      (item: HarmonyCapabilityItem) => this.capabilityDisplayTitle(item),
      (item: HarmonyCapabilityItem) => this.capabilityDisplayDesc(item)
    );
  }

  @Computed get capabilityPartition(): HarmonyCapabilityPartition {
    const collapse = shouldCollapseAdvancedBuiltins(this.sourceFilter, this.selectedCategoryId, this.query);
    return partitionHarmonyCapabilityItems(this.filteredCapabilities, collapse);
  }

  private sourceFilterLabel(source: HarmonyCapabilitySourceFilter): string {
    const counts = this.capabilitySourceCounts;
    let count = counts.all;
    if (source === 'installed') count = counts.installed;
    else if (source === 'builtin') count = counts.builtin;
    else if (source === 'attention') count = counts.attention;
    return tr('capabilities_source_' + source) + ' (' + String(count) + ')';
  }

  private hostedConnectorsForRef(kind: string, id: string): LegacyHubConnector[] {
    if (kind !== 'extension') return [];
    const declaredIds = this.extensionDeclaredConnectors[id] || [];
    return connectorsHostedByExtension(this.hubConnectors, id, declaredIds);
  }

  @Computed get degradedSources(): HarmonyIntegrationSourceStatus[] {
    if (!this.catalog) return [];
    return degradedHarmonyIntegrationSources(this.catalog.availability);
  }

  private totalContributionItems(contributions: readonly HarmonyCapabilityContribution[]): number {
    let total = 0;
    for (const c of contributions) total += c.count;
    return total;
  }

  private resetCapabilityFilters(): void {
    Haptics.selection();
    this.sourceFilter = 'all';
    this.selectedCategoryId = '';
    this.query = '';
  }

  @Builder availabilityBanner(entries: HarmonyIntegrationSourceStatus[]) {
    Column({ space: Tokens.spaceXs }) {
      ForEach(entries, (entry: HarmonyIntegrationSourceStatus) => {
        Row({ space: Tokens.spaceS }) {
          SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
            .fontSize('16vp')
            .fontColor([Colors.working])
            .accessibilityLevel('no')
          Text(
            tr('integrations_v2_source_degraded')
              .replace('{source}', entry.source)
              .replace('{state}', tr(integrationStateLabelKey(entry.availability.state)))
          )
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.ink)
            .layoutWeight(1)
        }
        .width('100%')
        .padding(Tokens.spaceM)
        .backgroundColor($r('app.color.todo_review_caution_fill'))
        .borderRadius(Tokens.radiusControl)
        .id('integrations.v2.degraded.' + entry.source)
      }, (entry: HarmonyIntegrationSourceStatus) => entry.source + ':' + entry.availability.state + ':' + entry.availability.reason)
    }
    .width('100%')
  }

  @Builder hostedConnectorsCard(kind: string, id: string) {
    Column({ space: Tokens.spaceS }) {
      PersonaSectionLabel({ text: tr('integrations_hosted_connectors') })
      ForEach(this.hostedConnectorsForRef(kind, id), (conn: LegacyHubConnector) => {
        Button({ type: ButtonType.Normal }) {
          Row({ space: Tokens.spaceS }) {
            Column({ space: 2 }) {
              Text(conn.name || conn.id)
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
              if (conn.description) {
                Text(conn.description)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .maxLines(2)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
            }.layoutWeight(1).alignItems(HorizontalAlign.Start)
            PersonaStatusPill({
              label: tr(conn.connected ? 'integrations_v2_state_available' : 'offline'),
              tone: conn.connected ? 'unread' : 'neutral'
            })
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
        }
        .width('100%')
        .padding(0)
        .backgroundColor(Color.Transparent)
        .onClick(() => {
          Haptics.tap();
          this.onOpenLegacyTarget('connector_detail', conn.id, conn.name || conn.id);
        })
        .id('integrations.v2.hosted_connector.' + conn.id)
      }, (conn: LegacyHubConnector) => conn.id + ':' + (conn.connected ? '1' : '0'))
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
  }

  @Builder moduleLifecycleCard(base: HarmonyCapabilityModuleLifecycle) {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        Column({ space: Tokens.spaceXxs }) {
          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
            Text(tr('capabilities_builtin_control'))
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(600)
              .fontColor(Colors.ink)
            if (!base.compiled) {
              PersonaStatusPill({ label: tr('capabilities_module_uncompiled_badge'), tone: 'neutral' })
            } else if (this.effectiveLifecycle(base).restart_required) {
              PersonaStatusPill({ label: tr('capabilities_restart_pending_badge'), tone: 'working' })
            } else if (this.effectiveLifecycle(base).loaded) {
              PersonaStatusPill({ label: tr('capabilities_module_status_active'), tone: 'unread' })
            } else {
              PersonaStatusPill({ label: tr('capabilities_module_status_off'), tone: 'neutral' })
            }
            if (base.compiled && base.hot_reload) {
              PersonaStatusPill({ label: tr('capabilities_module_hot_badge'), tone: 'teal' })
            }
          }

          Text(this.moduleLifecycleHintText(base))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .width('100%')
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        if (base.compiled) {
          Row({ space: Tokens.spaceXs }) {
            if (this.moduleSaving) {
              LoadingProgress().width(18).height(18)
            }
            Toggle({ type: ToggleType.Switch, isOn: this.effectiveLifecycle(base).enabled })
              .enabled(!this.moduleSaving && !this.restartingManager)
              .onChange((isOn: boolean) => {
                if (isOn !== this.effectiveLifecycle(base).enabled) {
                  Haptics.selection();
                  void this.toggleBuiltInModule(base, isOn);
                }
              })
              .id('capabilities.module.toggle.' + base.module_id)
          }
          .alignItems(VerticalAlign.Center)
        }
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)

      if (base.module_id === 'office') {
        Text(tr('capabilities_office_cli_note'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
      }

      if (this.moduleConflictNotice) {
        Text(this.moduleConflictNotice)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.working)
          .width('100%')
      }

      if (this.moduleSaveError) {
        Text(this.moduleSaveError)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
          .width('100%')
      }

      if (base.compiled && (this.effectiveLifecycle(base).restart_required || this.restartingManager || this.restartDone || !!this.restartError)) {
        Column({ space: Tokens.spaceS }) {
          Row({ space: Tokens.spaceS }) {
            Text(tr('capabilities_restart_title').replace('{name}', this.model.managerDisplayName(this.effectiveManager(this.model))))
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .layoutWeight(1)
            if (this.restartingManager) {
              PersonaStatusPill({ label: tr('capabilities_restart_restarting_badge'), tone: 'working' })
            } else if (this.restartDone && !this.effectiveLifecycle(base).restart_required) {
              PersonaStatusPill({ label: tr('capabilities_restart_done_badge'), tone: 'unread' })
            } else {
              PersonaStatusPill({ label: tr('capabilities_restart_pending_badge'), tone: 'working' })
            }
          }
          .width('100%')

          Text(this.restartStripHintText(base))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .width('100%')

          if (this.effectiveLifecycle(base).restart_required || this.restartingManager || !!this.restartError) {
            Row({ space: Tokens.spaceS }) {
              if (this.restartConfirmOpen) {
                Button(tr('cancel'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(Colors.control)
                  .fontColor(Colors.ink)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .enabled(!this.restartingManager)
                  .onClick(() => { this.restartConfirmOpen = false; })
                  .id('capabilities.module.restart.cancel')

                Button(tr('capabilities_restart_confirm'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(Colors.danger)
                  .fontColor(Colors.onAction)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .enabled(!this.restartingManager)
                  .onClick(() => {
                    Haptics.tap();
                    void this.restartTargetManager();
                  })
                  .id('capabilities.module.restart.confirm')
              } else {
                Button({ type: ButtonType.Capsule }) {
                  Row({ space: Tokens.spaceXs }) {
                    SymbolGlyph(Symbols.refresh).fontSize('14vp').fontColor([Colors.onAction]).accessibilityLevel('no')
                    Text(tr('capabilities_restart_action'))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.onAction)
                  }
                }
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .backgroundColor(Colors.action)
                .enabled(!this.restartingManager)
                .onClick(() => {
                  Haptics.selection();
                  this.restartError = '';
                  this.restartConfirmOpen = true;
                })
                .id('capabilities.module.restart.button')
              }
            }
            .width('100%')
          }

          if (this.restartError) {
            Text(this.restartError)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .width('100%')
              .id('capabilities.module.restart.error')
          }
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
        .padding(Tokens.spaceM)
        .backgroundColor(this.restartDone && !this.effectiveLifecycle(base).restart_required ? Colors.unreadWash : Colors.workingWash)
        .borderRadius(Tokens.radiusControl)
        .id('capabilities.module.restart.banner')
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
    .id('capabilities.module.lifecycle.' + base.module_id)
  }

  private moduleLifecycleHintText(base: HarmonyCapabilityModuleLifecycle): string {
    const eff = this.effectiveLifecycle(base);
    const managerName = this.model.managerDisplayName(this.effectiveManager(this.model));
    if (!eff.compiled) {
      return eff.reason || tr('capabilities_module_uncompiled_hint');
    }
    if (eff.restart_required) {
      return tr(eff.enabled ? 'capabilities_module_enable_restart_hint' : 'capabilities_module_disable_restart_hint')
        .replace('{name}', managerName);
    }
    if (!eff.enabled && !eff.loaded) {
      return tr(eff.hot_reload ? 'capabilities_module_off_hot_notice' : 'capabilities_module_off_cold_notice');
    }
    if (eff.reason) return eff.reason;
    return tr(eff.hot_reload ? 'capabilities_module_hot_reload_hint' : 'capabilities_module_cold_reload_hint');
  }

  private restartStripHintText(base: HarmonyCapabilityModuleLifecycle): string {
    const eff = this.effectiveLifecycle(base);
    const managerName = this.model.managerDisplayName(this.effectiveManager(this.model));
    if (this.restartConfirmOpen) {
      return tr('capabilities_restart_confirm_hint').replace('{name}', managerName);
    }
    if (this.restartingManager) {
      return tr('capabilities_restart_waiting_hint').replace('{name}', managerName);
    }
    if (this.restartDone && !eff.restart_required) {
      return tr('capabilities_restart_done_hint').replace('{name}', managerName);
    }
    return tr(eff.enabled && !eff.loaded ? 'capabilities_module_enable_restart_hint' : 'capabilities_module_disable_restart_hint')
      .replace('{name}', managerName);
  }

  @Builder contributionsCard(item: HarmonyCapabilityItem) {
    Column({ space: 0 }) {
      Button({ type: ButtonType.Normal }) {
        Row({ space: Tokens.spaceS }) {
          SymbolGlyph($r('sys.symbol.square_stack_3d'))
            .fontSize('16vp')
            .fontColor([Colors.secondary])
            .accessibilityLevel('no')
          Column({ space: 2 }) {
            Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              Text(tr('capabilities_contributions_title'))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontWeight(600)
                .fontColor(Colors.ink)
              PersonaStatusPill({
                label: tr(isCapabilityContributionInactive(item)
                  ? 'capabilities_contributions_declared_inactive_badge'
                  : 'capabilities_contributions_declared_badge'),
                tone: isCapabilityContributionInactive(item) ? 'neutral' : 'needs'
              })
            }
            Text(
              tr('capabilities_contributions_summary')
                .replace('{points}', String(item.contributions.length))
                .replace('{count}', String(this.totalContributionItems(item.contributions)))
            )
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          SymbolGlyph(this.contributionsExpanded ? Symbols.down : Symbols.expand)
            .fontSize('14vp')
            .fontColor([Colors.secondary])
            .accessibilityLevel('no')
        }
        .width('100%')
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding(Tokens.spaceL)
      }
      .width('100%')
      .padding(0)
      .backgroundColor(Color.Transparent)
      .onClick(() => {
        Haptics.selection();
        this.contributionsExpanded = !this.contributionsExpanded;
      })
      .id('capabilities.contributions.toggle')

      if (this.contributionsExpanded) {
        Column({ space: Tokens.spaceS }) {
          Divider().strokeWidth(Tokens.divider).color(Colors.divider)
          Text(tr(isCapabilityContributionInactive(item)
            ? 'capabilities_contributions_inactive_hint'
            : 'capabilities_contributions_declared_hint'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .width('100%')

          ForEach(item.contributions, (entry: HarmonyCapabilityContribution) => {
            Column({ space: Tokens.spaceXs }) {
              Row({ space: Tokens.spaceS }) {
                Text(this.contributionLabel(entry.point))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
                PersonaStatusPill({ label: String(entry.count), tone: 'neutral' })
              }
              .width('100%')

              if (entry.names.length > 0) {
                Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                  ForEach(entry.names, (name: string) => {
                    Text(name)
                      .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('badge'))
                      .maxFontScale(Tokens.typeMaxScale('badge'))
                      .fontFamily('monospace')
                      .fontColor(Colors.secondary)
                      .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 2, bottom: 2 })
                      .backgroundColor(Colors.control)
                      .borderRadius(Tokens.radiusControl)
                  }, (name: string) => entry.point + ':' + name)
                }
              }
            }
            .width('100%')
            .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .id('capabilities.contribution.' + entry.point)
          }, (entry: HarmonyCapabilityContribution) => entry.point + ':' + String(entry.count))
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceL })
        .id('capabilities.contributions.list')
      }
    }
    .width('100%')
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
    .id('capabilities.contributions.card')
  }

  @Builder capabilityDetailView() {
    List({ space: Tokens.spaceM }) {
      ListItem() {
        Row({ space: Tokens.spaceS }) {
          Button({ type: ButtonType.Capsule }) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph($r('sys.symbol.chevron_left')).fontSize('14vp').fontColor([Colors.link]).accessibilityLevel('no')
              Text(tr('integrations_v2_back_to_list'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.link)
            }
          }
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(Colors.control)
          .onClick(() => this.closeDetail())
          .id('integrations.v2.detail.back')

          Blank()

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.refresh).fontSize('16vp').fontColor([Colors.ink]).accessibilityLevel('no')
          }
          .attributeModifier(ButtonStyles.icon)
          .width(Tokens.touch)
          .height(Tokens.touch)
          .accessibilityText(tr('retry'))
          .enabled(!this.detailLoading)
          .onClick(() => {
            if (this.selectedCapability) void this.openCapabilityDetail(this.selectedCapability);
          })
          .id('integrations.v2.detail.refresh')
        }
        .width('100%')
      }

      if (this.activeCapabilityItem()) {
        ListItem() {
          Column({ space: Tokens.spaceS }) {
            Row({ space: Tokens.spaceS }) {
              Text(this.capabilityDisplayTitle(this.activeCapabilityItem()!))
                .fontSize(Tokens.typeSize('pageTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('pageTitle'))
                .maxFontScale(Tokens.typeMaxScale('pageTitle'))
                .fontWeight(FontWeight.Bold)
                .fontColor(Colors.ink)
                .layoutWeight(1)
              PersonaStatusPill({
                label: tr(capabilityStateLabelKey(this.activeCapabilityItem()!.availability.state)),
                tone: this.stateTone(this.activeCapabilityItem()!.availability.state)
              })
            }
            .width('100%')

            if (this.capabilityDisplayDesc(this.activeCapabilityItem()!)) {
              Text(this.capabilityDisplayDesc(this.activeCapabilityItem()!))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
                .width('100%')
            }

            Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              if (isHarmonyInstalledCapability(this.activeCapabilityItem()!)) {
                PersonaStatusPill({ label: tr('capabilities_origin_extension'), tone: 'needs' })
              } else if (isHarmonyBuiltinCapability(this.activeCapabilityItem()!)) {
                PersonaStatusPill({ label: tr('capabilities_origin_builtin'), tone: 'neutral' })
              }
              ForEach(this.activeCapabilityItem()!.categories, (catId: string) => {
                PersonaStatusPill({
                  label: this.categoryLabelMap[catId] || formatCapabilitySlugLabel(catId),
                  tone: 'neutral'
                })
              }, (catId: string) => catId)
              if (this.isCodeIntelExtensionRef(this.activeCapabilityItem()!.ref.kind, this.activeCapabilityItem()!.ref.id)) {
                PersonaStatusPill({ label: tr('code_intel_badge'), tone: 'ai' })
              }
              if (this.extensionClientSupportFor(this.activeCapabilityItem()!.ref.kind, this.activeCapabilityItem()!.ref.id).badgeText) {
                PersonaStatusPill({
                  label: this.extensionClientSupportFor(this.activeCapabilityItem()!.ref.kind, this.activeCapabilityItem()!.ref.id).badgeText,
                  tone: 'neutral'
                })
              }
            }

            if (this.extensionClientSupportFor(this.activeCapabilityItem()!.ref.kind, this.activeCapabilityItem()!.ref.id).unsupportedNotice) {
              Text(this.extensionClientSupportFor(this.activeCapabilityItem()!.ref.kind, this.activeCapabilityItem()!.ref.id).unsupportedNotice)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
                .width('100%')
                .id('integrations.v2.detail.clients_notice')
            }

            if (capabilityLegacyTargetForRef(this.activeCapabilityItem()!.ref).page) {
              Button(tr('integrations_v2_open_settings'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
                .backgroundColor(Colors.action)
                .fontColor(Colors.onAction)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .onClick(() => {
                  const targetItem = this.activeCapabilityItem();
                  if (!targetItem) return;
                  const target = capabilityLegacyTargetForRef(targetItem.ref);
                  if (target.page) {
                    Haptics.tap();
                    this.onOpenLegacyTarget(target.page, target.id, this.capabilityDisplayTitle(targetItem));
                  }
                })
                .id('integrations.v2.detail.open_settings')
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        }

        if (this.activeCapabilityItem()!.module_lifecycle) {
          ListItem() {
            this.moduleLifecycleCard(this.activeCapabilityItem()!.module_lifecycle!)
          }
        }
      }

      if (this.detailLoading) {
        ListItem() {
          Row() { LoadingProgress().width(28).height(28) }.width('100%').justifyContent(FlexAlign.Center).padding(Tokens.spaceL)
        }
      } else if (this.detailError) {
        ListItem() {
          Row({ space: Tokens.spaceS }) {
            Text(this.detailError)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.danger)
              .layoutWeight(1)
            Button(tr('retry'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.control)
              .fontColor(Colors.link)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .onClick(() => {
                if (this.selectedCapability) void this.openCapabilityDetail(this.selectedCapability);
              })
          }
          .width('100%')
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
        }
      } else if (this.capabilityDetail) {
        ForEach(this.capabilityDetail.sections, (section: HarmonyCapabilitySection, index: number) => {
          ListItem() {
            Column({ space: Tokens.spaceS }) {
              Row({ space: Tokens.spaceS }) {
                Text(this.sectionLabel(section.kind))
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .fontWeight(600)
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
                PersonaStatusPill({
                  label: tr(section.edit === 'settings' ? 'integrations_v2_edit_settings' : 'integrations_v2_edit_read_only'),
                  tone: section.edit === 'settings' ? 'needs' : 'neutral'
                })
                PersonaStatusPill({
                  label: tr(capabilityStateLabelKey(section.availability.state)),
                  tone: this.stateTone(section.availability.state)
                })
              }
              .width('100%')

              if (section.credentials_edit === 'read_only') {
                Row({ space: Tokens.spaceXs }) {
                  SymbolGlyph($r('sys.symbol.lock')).fontSize('14vp').fontColor([Colors.secondary]).accessibilityLevel('no')
                  Text(tr('integrations_v2_credentials_read_only'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                    .layoutWeight(1)
                }
                .width('100%')
              }

              if (section.edit === 'settings' && capabilityLegacyTargetForRef(section.ref).page) {
                Button(tr('integrations_v2_open_settings'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(Colors.control)
                  .fontColor(Colors.link)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .onClick(() => {
                    const target = capabilityLegacyTargetForRef(section.ref);
                    if (target.page) {
                      Haptics.tap();
                      const ownerItem = this.activeCapabilityItem();
                      this.onOpenLegacyTarget(target.page, target.id, ownerItem ? this.capabilityDisplayTitle(ownerItem) : section.ref.id);
                    }
                  })
                  .id('integrations.v2.section.open.' + section.kind + '.' + String(index))
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .padding(Tokens.spaceL)
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          }
          .id('integrations.v2.section.' + section.kind + '.' + String(index))
        }, (section: HarmonyCapabilitySection, index: number) => section.kind + ':' + section.ref.kind + ':' + section.ref.id + ':' + String(index))
      }

      if (this.activeCapabilityItem() && this.hostedConnectorsForRef(this.activeCapabilityItem()!.ref.kind, this.activeCapabilityItem()!.ref.id).length > 0) {
        ListItem() {
          this.hostedConnectorsCard(this.activeCapabilityItem()!.ref.kind, this.activeCapabilityItem()!.ref.id)
        }
      }

      if (this.activeCapabilityItem() && this.activeCapabilityItem()!.contributions.length > 0) {
        ListItem() {
          this.contributionsCard(this.activeCapabilityItem()!)
        }
      }
    }
    .cachedCount(5)
    .width('100%')
    .height('100%')
    .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.spaceXl })
    .backgroundColor(Colors.grouped)
    .id('integrations.v2.detail')
  }

  @Builder legacyDetailView() {
    List({ space: Tokens.spaceM }) {
      ListItem() {
        Row({ space: Tokens.spaceS }) {
          Button({ type: ButtonType.Capsule }) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph($r('sys.symbol.chevron_left')).fontSize('14vp').fontColor([Colors.link]).accessibilityLevel('no')
              Text(tr('integrations_v2_back_to_list'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.link)
            }
          }
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(Colors.control)
          .onClick(() => this.closeDetail())
          .id('integrations.v2.detail.back')

          Blank()

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.refresh).fontSize('16vp').fontColor([Colors.ink]).accessibilityLevel('no')
          }
          .attributeModifier(ButtonStyles.icon)
          .width(Tokens.touch)
          .height(Tokens.touch)
          .accessibilityText(tr('retry'))
          .enabled(!this.detailLoading)
          .onClick(() => {
            if (this.selectedItem) void this.openDetail(this.selectedItem);
          })
          .id('integrations.v2.detail.refresh')
        }
        .width('100%')
      }

      if (this.selectedItem) {
        ListItem() {
          Column({ space: Tokens.spaceS }) {
            Row({ space: Tokens.spaceS }) {
              Text(this.detail?.item.name || this.selectedItem.name)
                .fontSize(Tokens.typeSize('pageTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('pageTitle'))
                .maxFontScale(Tokens.typeMaxScale('pageTitle'))
                .fontWeight(FontWeight.Bold)
                .fontColor(Colors.ink)
                .layoutWeight(1)
              PersonaStatusPill({
                label: tr(integrationStateLabelKey((this.detail?.item || this.selectedItem).availability.state)),
                tone: this.stateTone((this.detail?.item || this.selectedItem).availability.state)
              })
            }
            .width('100%')

            Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              ForEach((this.detail?.item || this.selectedItem).capabilities, (cap: HarmonyIntegrationCapability) => {
                PersonaStatusPill({
                  label: tr('integrations_v2_filter_' + cap),
                  tone: 'neutral'
                })
              }, (cap: HarmonyIntegrationCapability) => cap)
              if (this.isCodeIntelExtensionRef((this.detail?.item || this.selectedItem).ref.kind, (this.detail?.item || this.selectedItem).ref.id)) {
                PersonaStatusPill({
                  label: tr('code_intel_badge'),
                  tone: 'ai'
                })
              }
              if (this.integrationClientSupport(this.detail?.item || this.selectedItem).badgeText) {
                PersonaStatusPill({
                  label: this.integrationClientSupport(this.detail?.item || this.selectedItem).badgeText,
                  tone: 'neutral'
                })
              }
            }
            if (this.integrationClientSupport(this.detail?.item || this.selectedItem).unsupportedNotice) {
              Text(this.integrationClientSupport(this.detail?.item || this.selectedItem).unsupportedNotice)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
                .width('100%')
                .id('integrations.v2.detail.clients_notice')
            }

            if (integrationLegacyTargetForRef((this.detail?.item || this.selectedItem).ref).page) {
              Button(tr('integrations_v2_open_settings'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
                .backgroundColor(Colors.action)
                .fontColor(Colors.onAction)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .onClick(() => {
                  const targetItem = this.detail?.item || this.selectedItem;
                  if (!targetItem) return;
                  const target = integrationLegacyTargetForRef(targetItem.ref);
                  if (target.page) {
                    Haptics.tap();
                    this.onOpenLegacyTarget(target.page, target.id, targetItem.name);
                  }
                })
                .id('integrations.v2.detail.open_settings')
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        }
      }

      if (this.detailLoading) {
        ListItem() {
          Row() { LoadingProgress().width(28).height(28) }.width('100%').justifyContent(FlexAlign.Center).padding(Tokens.spaceL)
        }
      } else if (this.detailError) {
        ListItem() {
          Row({ space: Tokens.spaceS }) {
            Text(this.detailError)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.danger)
              .layoutWeight(1)
            Button(tr('retry'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.control)
              .fontColor(Colors.link)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .onClick(() => {
                if (this.selectedItem) void this.openDetail(this.selectedItem);
              })
          }
          .width('100%')
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
        }
      } else if (this.detail) {
        if (degradedHarmonyIntegrationSources(this.detail.availability).length > 0) {
          ListItem() {
            this.availabilityBanner(degradedHarmonyIntegrationSources(this.detail!.availability))
          }
        }
        ForEach(this.detail.sections, (section: HarmonyIntegrationSection, index: number) => {
          ListItem() {
            Column({ space: Tokens.spaceS }) {
              Row({ space: Tokens.spaceS }) {
                Text(tr(integrationSectionLabelKey(section.kind)))
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .fontWeight(600)
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
                PersonaStatusPill({
                  label: tr(section.edit === 'settings' ? 'integrations_v2_edit_settings' : 'integrations_v2_edit_read_only'),
                  tone: section.edit === 'settings' ? 'needs' : 'neutral'
                })
                PersonaStatusPill({
                  label: tr(integrationStateLabelKey(section.availability.state)),
                  tone: this.stateTone(section.availability.state)
                })
              }
              .width('100%')

              if (section.configuration_groups.length > 0) {
                Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                  ForEach(section.configuration_groups, (group: string) => {
                    Text(group)
                      .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('badge'))
                      .maxFontScale(Tokens.typeMaxScale('badge'))
                      .fontColor(Colors.secondary)
                      .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 3, bottom: 3 })
                      .backgroundColor(Colors.control)
                      .borderRadius(Tokens.radiusCapsule)
                  }, (group: string) => group)
                }
              }

              if (section.credentials_read_only) {
                Row({ space: Tokens.spaceXs }) {
                  SymbolGlyph($r('sys.symbol.lock')).fontSize('14vp').fontColor([Colors.secondary]).accessibilityLevel('no')
                  Text(tr('integrations_v2_credentials_read_only'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                    .layoutWeight(1)
                }
                .width('100%')
              }

              if (section.edit === 'settings' && integrationLegacyTargetForRef(section.ref).page) {
                Button(tr('integrations_v2_open_settings'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(Colors.control)
                  .fontColor(Colors.link)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .onClick(() => {
                    const target = integrationLegacyTargetForRef(section.ref);
                    if (target.page) {
                      Haptics.tap();
                      this.onOpenLegacyTarget(target.page, target.id, this.detail?.item.name || section.ref.id);
                    }
                  })
                  .id('integrations.v2.section.open.' + section.kind + '.' + String(index))
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .padding(Tokens.spaceL)
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          }
          .id('integrations.v2.section.' + section.kind + '.' + String(index))
        }, (section: HarmonyIntegrationSection, index: number) => section.kind + ':' + section.ref.kind + ':' + section.ref.id + ':' + String(index))
      }

      if (this.selectedItem && this.hostedConnectorsForRef((this.detail?.item || this.selectedItem).ref.kind, (this.detail?.item || this.selectedItem).ref.id).length > 0) {
        ListItem() {
          this.hostedConnectorsCard((this.detail?.item || this.selectedItem!).ref.kind, (this.detail?.item || this.selectedItem!).ref.id)
        }
      }
    }
    .cachedCount(5)
    .width('100%')
    .height('100%')
    .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.spaceXl })
    .backgroundColor(Colors.grouped)
    .id('integrations.v2.detail')
  }

  @Builder capabilityRow(item: HarmonyCapabilityItem, showDivider: boolean) {
    Column({ space: 0 }) {
      Button({ type: ButtonType.Normal }) {
        Row({ space: Tokens.spaceM }) {
          Column({ space: Tokens.spaceXxs }) {
            Row({ space: Tokens.spaceXs }) {
              Text(this.capabilityDisplayTitle(item))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontWeight(600)
                .fontColor(Colors.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)
              if (item.module_lifecycle && item.module_lifecycle.compiled && item.module_lifecycle.restart_required) {
                PersonaStatusPill({ label: tr('capabilities_restart_pending_badge'), tone: 'working' })
              }
              PersonaStatusPill({
                label: tr(capabilityStateLabelKey(item.availability.state)),
                tone: this.stateTone(item.availability.state)
              })
            }
            .width('100%')

            if (this.capabilitySubtitle(item)) {
              Text(this.capabilitySubtitle(item))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
                .maxLines(2)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .width('100%')
            }

            Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              if (isHarmonyInstalledCapability(item)) {
                Text(tr('capabilities_origin_extension'))
                  .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('badge'))
                  .maxFontScale(Tokens.typeMaxScale('badge'))
                  .fontColor(Colors.needs)
                  .padding({ left: Tokens.spaceSm, right: Tokens.spaceSm, top: 2, bottom: 2 })
                  .backgroundColor(Colors.needsWash)
                  .borderRadius(Tokens.radiusCapsule)
              } else if (isHarmonyBuiltinCapability(item)) {
                Text(tr('capabilities_origin_builtin'))
                  .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('badge'))
                  .maxFontScale(Tokens.typeMaxScale('badge'))
                  .fontColor(Colors.secondary)
                  .padding({ left: Tokens.spaceSm, right: Tokens.spaceSm, top: 2, bottom: 2 })
                  .backgroundColor(Colors.control)
                  .borderRadius(Tokens.radiusCapsule)
              }
              ForEach(item.categories, (catId: string) => {
                Text(this.categoryLabelMap[catId] || formatCapabilitySlugLabel(catId))
                  .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('badge'))
                  .maxFontScale(Tokens.typeMaxScale('badge'))
                  .fontColor(Colors.secondary)
                  .padding({ left: Tokens.spaceSm, right: Tokens.spaceSm, top: 2, bottom: 2 })
                  .backgroundColor(Colors.control)
                  .borderRadius(Tokens.radiusCapsule)
              }, (catId: string) => catId)
              if (this.isCodeIntelExtensionRef(item.ref.kind, item.ref.id)) {
                Text(tr('code_intel_badge'))
                  .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('badge'))
                  .maxFontScale(Tokens.typeMaxScale('badge'))
                  .fontColor(Colors.ai)
                  .padding({ left: Tokens.spaceSm, right: Tokens.spaceSm, top: 2, bottom: 2 })
                  .backgroundColor(Colors.aiWash)
                  .borderRadius(Tokens.radiusCapsule)
              }
              if (this.extensionClientSupportFor(item.ref.kind, item.ref.id).badgeText) {
                Text(this.extensionClientSupportFor(item.ref.kind, item.ref.id).badgeText)
                  .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('badge'))
                  .maxFontScale(Tokens.typeMaxScale('badge'))
                  .fontColor(Colors.secondary)
                  .padding({ left: Tokens.spaceSm, right: Tokens.spaceSm, top: 2, bottom: 2 })
                  .backgroundColor(Colors.control)
                  .borderRadius(Tokens.radiusCapsule)
              }
            }
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          SymbolGlyph($r('sys.symbol.chevron_right')).fontSize('14vp').fontColor([Colors.secondary]).accessibilityLevel('no')
        }
        .width('100%')
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding(Tokens.spaceL)
      }
      .width('100%')
      .padding(0)
      .backgroundColor(Color.Transparent)
      .onClick(() => { void this.openCapabilityDetail(item); })
      .id('integrations.v2.item.' + item.ref.kind + '.' + item.ref.id)

      if (showDivider) {
        Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
      }
    }
    .width('100%')
  }

  @Builder capabilitiesCatalogView() {
    List({ space: Tokens.spaceM }) {
      ListItem() {
        Row({ space: Tokens.spaceS }) {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph($r('sys.symbol.magnifyingglass')).fontSize('16vp').fontColor([Colors.secondary]).accessibilityLevel('no')
            TextInput({ text: this.query, placeholder: tr('capabilities_search_placeholder') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .constraintSize({ minHeight: Tokens.controlBar })
              .backgroundColor(Color.Transparent)
              .layoutWeight(1)
              .onChange((val: string) => { this.query = val; })
              .onFocus(() => { this.updateTextFocus(true); })
              .onBlur(() => { this.updateTextFocus(false); })
              .id('integrations.v2.search')
          }
          .layoutWeight(1)
          .padding({ left: Tokens.spaceM, right: Tokens.spaceS })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusCapsule)

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.refresh).fontSize('16vp').fontColor([Colors.ink]).accessibilityLevel('no')
          }
          .attributeModifier(ButtonStyles.icon)
          .width(Tokens.touch)
          .height(Tokens.touch)
          .accessibilityText(tr('retry'))
          .enabled(!this.loading)
          .onClick(() => {
            Haptics.tap();
            void this.loadCatalog();
          })
          .id('integrations.v2.refresh')
        }
        .width('100%')
      }

      ListItem() {
        Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
          ForEach(this.visibleSourceFilters, (source: HarmonyCapabilitySourceFilter) => {
            Button(this.sourceFilterLabel(source), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(this.sourceFilter === source ? Colors.action : Colors.control)
              .fontColor(this.sourceFilter === source ? Colors.onAction : Colors.ink)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .onClick(() => {
                Haptics.selection();
                this.sourceFilter = source;
              })
              .id('capabilities.source.' + source)
          }, (source: HarmonyCapabilitySourceFilter) => source + ':' + this.sourceFilterLabel(source) + ':' + (this.sourceFilter === source ? '1' : '0'))
        }
        .width('100%')
      }

      if (this.capabilityCategories.length > 0) {
        ListItem() {
          Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
            ForEach(this.capabilityCategories, (cat: HarmonyCategoryMeta) => {
              Button({ type: ButtonType.Capsule }) {
                Row({ space: Tokens.spaceXs }) {
                  SymbolGlyph(this.categorySymbol(cat.icon))
                    .fontSize('13vp')
                    .fontColor([this.selectedCategoryId === cat.id ? Colors.onAction : Colors.secondary])
                    .accessibilityLevel('no')
                  Text(cat.label + ' (' + String(cat.count) + ')')
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(this.selectedCategoryId === cat.id ? Colors.onAction : Colors.ink)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                }
              }
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(this.selectedCategoryId === cat.id ? Colors.action : Colors.surface)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCapsule })
              .onClick(() => {
                Haptics.selection();
                this.selectedCategoryId = this.selectedCategoryId === cat.id ? '' : cat.id;
              })
              .id('capabilities.category.' + cat.id)
            }, (cat: HarmonyCategoryMeta) => cat.id + ':' + String(cat.count) + ':' + cat.label + ':' + (this.selectedCategoryId === cat.id ? '1' : '0'))

            if (this.selectedCategoryId) {
              Button({ type: ButtonType.Capsule }) {
                Row({ space: Tokens.spaceXs }) {
                  SymbolGlyph($r('sys.symbol.xmark')).fontSize('12vp').fontColor([Colors.secondary]).accessibilityLevel('no')
                  Text(tr('capabilities_clear_category'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                }
              }
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.control)
              .onClick(() => {
                Haptics.selection();
                this.selectedCategoryId = '';
              })
              .id('capabilities.category.clear')
            }
          }
          .width('100%')
        }
      }

      if (this.loadError && this.capabilityCatalog) {
        ListItem() {
          Row({ space: Tokens.spaceS }) {
            Text(this.loadError)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .layoutWeight(1)
            Button(tr('retry'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.control)
              .fontColor(Colors.link)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .onClick(() => { void this.loadCatalog(); })
          }
          .width('100%')
          .padding(Tokens.spaceM)
          .backgroundColor(Colors.dangerWash)
          .borderRadius(Tokens.radiusControl)
          .id('capabilities.refresh.error')
        }
      }

      if (this.loading && !this.capabilityCatalog) {
        ListItem() {
          Row() { LoadingProgress().width(28).height(28) }.width('100%').justifyContent(FlexAlign.Center).padding(Tokens.spaceXl)
        }
      } else if (this.loadError && !this.capabilityCatalog) {
        ListItem() {
          Row({ space: Tokens.spaceS }) {
            Text(this.loadError)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.danger)
              .layoutWeight(1)
            Button(tr('retry'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.control)
              .fontColor(Colors.link)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .onClick(() => { void this.loadCatalog(); })
              .id('integrations.v2.retry')
          }
          .width('100%')
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
        }
      } else if (this.filteredCapabilities.length === 0) {
        ListItem() {
          PersonaEmptyState({
            symbol: Symbols.apps,
            title: tr(this.query.trim() || this.selectedCategoryId || this.sourceFilter !== 'all'
              ? 'capabilities_empty_search_title'
              : 'integrations_v2_empty_title'),
            message: tr(this.query.trim() || this.selectedCategoryId || this.sourceFilter !== 'all'
              ? 'capabilities_empty_search_detail'
              : 'integrations_v2_empty_message'),
            identity: 'integrations.v2.empty',
            actionLabel: tr(this.query.trim() || this.selectedCategoryId || this.sourceFilter !== 'all'
              ? 'capabilities_reset_filters'
              : 'retry'),
            onAction: () => {
              if (this.query.trim() || this.selectedCategoryId || this.sourceFilter !== 'all') {
                this.resetCapabilityFilters();
              } else {
                void this.loadCatalog();
              }
            }
          })
        }
      } else {
        if (this.capabilityPartition.primary.length > 0) {
          ListItem() {
            Column({ space: 0 }) {
              PersonaSectionLabel({ text: tr('integrations_v2_title') })
              Column({ space: 0 }) {
                ForEach(this.capabilityPartition.primary, (item: HarmonyCapabilityItem, idx: number) => {
                  this.capabilityRow(item, idx + 1 < this.capabilityPartition.primary.length)
                }, (item: HarmonyCapabilityItem) => item.ref.manager + ':' + item.ref.kind + ':' + item.ref.id + ':' + item.availability.state + ':' + (item.module_lifecycle?.restart_required ? 'r' : 'n'))
              }
              .width('100%')
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
              .shadow(PhoneStyle.cardElevation(this.env.dark))
            }
            .width('100%')
          }
        }

        if (this.capabilityPartition.advanced.length > 0) {
          ListItem() {
            Column({ space: 0 }) {
              Button({ type: ButtonType.Normal }) {
                Row({ space: Tokens.spaceM }) {
                  SymbolGlyph($r('sys.symbol.slider_horizontal_2'))
                    .fontSize('16vp')
                    .fontColor([Colors.secondary])
                    .accessibilityLevel('no')
                  Column({ space: 2 }) {
                    Text(
                      tr('capabilities_group_advanced_builtin')
                        .replace('{count}', String(this.capabilityPartition.advanced.length))
                    )
                      .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('cardTitle'))
                      .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                      .fontWeight(600)
                      .fontColor(Colors.ink)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                    Text(tr('capabilities_group_advanced_builtin_hint'))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                      .maxLines(2)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)

                  SymbolGlyph(this.advancedExpanded ? Symbols.down : Symbols.expand)
                    .fontSize('14vp')
                    .fontColor([Colors.secondary])
                    .accessibilityLevel('no')
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding(Tokens.spaceL)
              }
              .width('100%')
              .padding(0)
              .backgroundColor(Color.Transparent)
              .onClick(() => {
                Haptics.selection();
                this.advancedExpanded = !this.advancedExpanded;
              })
              .id('capabilities.advanced.toggle')

              if (this.advancedExpanded) {
                Column({ space: 0 }) {
                  Divider().strokeWidth(Tokens.divider).color(Colors.divider)
                  ForEach(this.capabilityPartition.advanced, (item: HarmonyCapabilityItem, idx: number) => {
                    this.capabilityRow(item, idx + 1 < this.capabilityPartition.advanced.length)
                  }, (item: HarmonyCapabilityItem) => item.ref.manager + ':' + item.ref.kind + ':' + item.ref.id + ':' + item.availability.state + ':' + (item.module_lifecycle?.restart_required ? 'r' : 'n'))
                }
                .width('100%')
                .id('capabilities.advanced.items')
              }
            }
            .width('100%')
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
            .shadow(PhoneStyle.cardElevation(this.env.dark))
            .id('capabilities.advanced.group')
          }
        }
      }
    }
    .cachedCount(5)
    .width('100%')
    .height('100%')
    .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.spaceXl })
    .backgroundColor(Colors.grouped)
    .id('integrations.v2.list')
  }

  @Builder legacyCatalogView() {
    List({ space: Tokens.spaceM }) {
      ListItem() {
        Row({ space: Tokens.spaceS }) {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph($r('sys.symbol.magnifyingglass')).fontSize('16vp').fontColor([Colors.secondary]).accessibilityLevel('no')
            TextInput({ text: this.query, placeholder: tr('integrations_v2_search_placeholder') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .constraintSize({ minHeight: Tokens.controlBar })
              .backgroundColor(Color.Transparent)
              .layoutWeight(1)
              .onChange((val: string) => { this.query = val; })
              .onFocus(() => { this.updateTextFocus(true); })
              .onBlur(() => { this.updateTextFocus(false); })
              .id('integrations.v2.search')
          }
          .layoutWeight(1)
          .padding({ left: Tokens.spaceM, right: Tokens.spaceS })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusCapsule)

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.refresh).fontSize('16vp').fontColor([Colors.ink]).accessibilityLevel('no')
          }
          .attributeModifier(ButtonStyles.icon)
          .width(Tokens.touch)
          .height(Tokens.touch)
          .accessibilityText(tr('retry'))
          .enabled(!this.loading)
          .onClick(() => {
            Haptics.tap();
            void this.loadCatalog();
          })
          .id('integrations.v2.refresh')
        }
        .width('100%')
      }

      ListItem() {
        Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
          ForEach(HARMONY_INTEGRATION_FILTERS.slice(), (key: HarmonyIntegrationFilterKey) => {
            Button(this.filterLabel(key), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(this.filter === key ? Colors.action : Colors.control)
              .fontColor(this.filter === key ? Colors.onAction : Colors.ink)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .onClick(() => {
                Haptics.selection();
                this.filter = key;
              })
              .id('integrations.v2.filter.' + key)
          }, (key: HarmonyIntegrationFilterKey) => key + ':' + this.filterLabel(key))
        }
        .width('100%')
      }

      if (this.degradedSources.length > 0) {
        ListItem() {
          this.availabilityBanner(this.degradedSources)
        }
      }

      if (this.loading && !this.catalog) {
        ListItem() {
          Row() { LoadingProgress().width(28).height(28) }.width('100%').justifyContent(FlexAlign.Center).padding(Tokens.spaceXl)
        }
      } else if (this.loadError && !this.catalog) {
        ListItem() {
          Row({ space: Tokens.spaceS }) {
            Text(this.loadError)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.danger)
              .layoutWeight(1)
            Button(tr('retry'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.control)
              .fontColor(Colors.link)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .onClick(() => { void this.loadCatalog(); })
              .id('integrations.v2.retry')
          }
          .width('100%')
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
        }
      } else if (this.visibleItems.length === 0) {
        ListItem() {
          PersonaEmptyState({
            symbol: Symbols.apps,
            title: tr('integrations_v2_empty_title'),
            message: tr('integrations_v2_empty_message'),
            identity: 'integrations.v2.empty',
            actionLabel: tr('retry'),
            onAction: () => { void this.loadCatalog(); }
          })
        }
      } else {
        ListItem() {
          Column({ space: 0 }) {
            PersonaSectionLabel({ text: tr('integrations_v2_title') })
            Column({ space: 0 }) {
              ForEach(this.visibleItems, (item: HarmonyIntegrationItem, idx: number) => {
                Column({ space: 0 }) {
                  Button({ type: ButtonType.Normal }) {
                    Row({ space: Tokens.spaceM }) {
                      Column({ space: Tokens.spaceXxs }) {
                        Row({ space: Tokens.spaceXs }) {
                          Text(item.name)
                            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                            .minFontScale(Tokens.typeMinScale('cardTitle'))
                            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                            .fontWeight(600)
                            .fontColor(Colors.ink)
                            .maxLines(1)
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                            .layoutWeight(1)
                          PersonaStatusPill({
                            label: tr(integrationStateLabelKey(item.availability.state)),
                            tone: this.stateTone(item.availability.state)
                          })
                        }
                        .width('100%')

                        Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                          ForEach(item.capabilities, (cap: HarmonyIntegrationCapability) => {
                            Text(tr('integrations_v2_filter_' + cap))
                              .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                              .minFontScale(Tokens.typeMinScale('badge'))
                              .maxFontScale(Tokens.typeMaxScale('badge'))
                              .fontColor(Colors.secondary)
                              .padding({ left: Tokens.spaceSm, right: Tokens.spaceSm, top: 2, bottom: 2 })
                              .backgroundColor(Colors.control)
                              .borderRadius(Tokens.radiusCapsule)
                          }, (cap: HarmonyIntegrationCapability) => cap)
                          if (this.isCodeIntelExtensionRef(item.ref.kind, item.ref.id)) {
                            Text(tr('code_intel_badge'))
                              .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                              .minFontScale(Tokens.typeMinScale('badge'))
                              .maxFontScale(Tokens.typeMaxScale('badge'))
                              .fontColor(Colors.ai)
                              .padding({ left: Tokens.spaceSm, right: Tokens.spaceSm, top: 2, bottom: 2 })
                              .backgroundColor(Colors.aiWash)
                              .borderRadius(Tokens.radiusCapsule)
                          }
                          if (this.integrationClientSupport(item).badgeText) {
                            Text(this.integrationClientSupport(item).badgeText)
                              .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                              .minFontScale(Tokens.typeMinScale('badge'))
                              .maxFontScale(Tokens.typeMaxScale('badge'))
                              .fontColor(Colors.secondary)
                              .padding({ left: Tokens.spaceSm, right: Tokens.spaceSm, top: 2, bottom: 2 })
                              .backgroundColor(Colors.control)
                              .borderRadius(Tokens.radiusCapsule)
                          }
                          if (item.subscription_alert) {
                            Text(tr('integrations_v2_alert_badge').replace('{count}', String(item.subscription_alert.count)))
                              .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                              .minFontScale(Tokens.typeMinScale('badge'))
                              .maxFontScale(Tokens.typeMaxScale('badge'))
                              .fontColor(Colors.danger)
                              .padding({ left: Tokens.spaceSm, right: Tokens.spaceSm, top: 2, bottom: 2 })
                              .backgroundColor(Colors.control)
                              .borderRadius(Tokens.radiusCapsule)
                          }
                        }
                      }
                      .layoutWeight(1)
                      .alignItems(HorizontalAlign.Start)

                      SymbolGlyph($r('sys.symbol.chevron_right')).fontSize('14vp').fontColor([Colors.secondary]).accessibilityLevel('no')
                    }
                    .width('100%')
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .padding(Tokens.spaceL)
                  }
                  .width('100%')
                  .padding(0)
                  .backgroundColor(Color.Transparent)
                  .onClick(() => { void this.openDetail(item); })
                  .id('integrations.v2.item.' + item.ref.kind + '.' + item.ref.id)

                  if (idx + 1 < this.visibleItems.length) {
                    Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                  }
                }
                .width('100%')
              }, (item: HarmonyIntegrationItem) => item.ref.manager + ':' + item.ref.kind + ':' + item.ref.id + ':' + item.availability.state)
            }
            .width('100%')
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
            .shadow(PhoneStyle.cardElevation(this.env.dark))
          }
          .width('100%')
        }
      }
    }
    .cachedCount(5)
    .width('100%')
    .height('100%')
    .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.spaceXl })
    .backgroundColor(Colors.grouped)
    .id('integrations.v2.list')
  }

  build() {
    if (this.selectedCapability) {
      this.capabilityDetailView()
    } else if (this.selectedItem) {
      this.legacyDetailView()
    } else if (this.usingCapabilities) {
      this.capabilitiesCatalogView()
    } else {
      this.legacyCatalogView()
    }
  }
}
