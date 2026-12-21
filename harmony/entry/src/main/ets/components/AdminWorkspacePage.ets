import { LengthMetrics } from '@kit.ArkUI';
import { util } from '@kit.ArkTS';
import { hubUpgradePlatformLabel } from '../core/HubCompat';
import type { HubUpgradeAffectedClient, HubUpgradeCheckSummary, HubUpgradeDecisionView } from '../core/HubCompat';
import {
  buildMemoryCardPatch,
  filterMemoryCards
} from '../core/MemoryDreaming';
import type { MemoryCardEntry } from '../core/MemoryDreaming';
import type {
  HubDevelopmentProgress,
  HubDevelopmentStatus,
  HubSourceOption,
  HubUpdateSource
} from '../core/WebPublish';
import {
  buildHubUpdateSourcePayload,
  canShowHubUpdateSourcePicker,
  formatWebPublishBytes,
  hubShortCommit,
  hubSourceOptions,
  parseHubDevelopment,
  parseHubDevelopmentProgress,
  parseHubUpdateSource
} from '../core/WebPublish';
import { IconActions } from '../design/IconActions';
import { Colors } from '../design/Colors';
import { ButtonStyles, SelectStyles } from '../design/Controls';
import { PersonaSheetHeader, PersonaStatusPill, PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { pasteboard } from '@kit.BasicServicesKit';
import { ClientModel } from '../models/ClientModel';
import { AdminManager, AdminMemory, AdminSnapshot, AdminWorkspace } from '../models/AdminWorkspace';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { Tokens } from '../design/Tokens';
import { tr, trError } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { MemoryDreamingCard } from './MemoryDreamingCard';
import { MemoryDreamHistoryPanel } from './MemoryDreamHistoryPanel';
import { ModelLaunchersDirectory } from './ModelLaunchersDirectory';
import { BlockedCodexDirsSheet } from './BlockedCodexDirsSheet';

const LAUNCHER_KINDS: string[] = ['api', 'launcher'];
const LAUNCHER_APIS: string[] = ['messages', 'responses', 'chat'];
const LAUNCHER_AUTHS: string[] = ['api_key', 'bearer'];
const MEMORY_FILTER_CATEGORIES: string[] = ['all', 'user', 'feedback', 'project', 'reference', 'uncategorized'];
const MEMORY_EDIT_CATEGORIES: string[] = ['', 'user', 'feedback', 'project', 'reference'];

@ComponentV2
export struct AdminWorkspacePage {
  @Require @Param model: ClientModel;
  @Param page: string = '';
  @Param createManagerOnly: boolean = false;
  @Param active: boolean = false;
  @Param refreshRevision: number = 0;
  @Param row: ResourceRow | undefined = undefined;
  @Param installingManager: string = '';
  private focusedInstallation: string = '';
  @Event onOpenResource: (row: ResourceRow) => void = (_row: ResourceRow) => {};
  @Event onOpenMachine: (row: ResourceRow) => void = (_row: ResourceRow) => {};
  @Event onOpenPage: (page: string) => void = (_page: string) => {};
  @Event onMemorySource: (href: string) => void = (_href: string) => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local workspace: AdminWorkspace = new AdminWorkspace();
  @Local newManagerName: string = '';
  @Local activePage: boolean = false;
  @Local private memoryCategory: string = 'all';
  @Local private memoryQuery: string = '';
  @Local private cardSheetOpen: boolean = false;
  @Local private editingCard: MemoryCardEntry | undefined = undefined;
  @Local private cardEditTitle: string = '';
  @Local private cardEditCategory: string = '';
  @Local private cardEditBody: string = '';
  @Local private savingHubSource: boolean = false;
  @Local private cancellingHubUpdate: boolean = false;
  @Local private codexDirsSheetOpen: boolean = false;
  private routeRevision: number = 0;
  private stopObservingEvents: (() => void) | undefined = undefined;
  private eventOwner: ClientModel | undefined = undefined;

  aboutToAppear(): void { this.attachEventObserver(); this.syncRoute(); }
  aboutToDisappear(): void {
    this.activePage = false; this.cardSheetOpen = false; this.codexDirsSheetOpen = false; this.routeRevision++;
    this.detachEventObserver();
    this.workspace.hide();
  }

  private attachEventObserver(): void {
    if (this.eventOwner === this.model && this.stopObservingEvents) return;
    this.detachEventObserver();
    const owner = this.model;
    this.eventOwner = owner;
    this.stopObservingEvents = owner.observeEvents((_payload: string, type: string) => {
      if (!this.activePage || this.page !== 'hub_update') return;
      if (type === 'hub_update' || type === 'hello') {
        this.workspace.refresh().catch(() => undefined);
      }
    });
  }

  private detachEventObserver(): void {
    if (this.stopObservingEvents) {
      this.stopObservingEvents();
      this.stopObservingEvents = undefined;
    }
    this.eventOwner = undefined;
  }

  @Monitor('refreshRevision') refreshChanged(): void { if (this.activePage) this.workspace.refresh().catch(() => undefined); }
  @Monitor('active') activeChanged(): void { if (!this.active) this.codexDirsSheetOpen = false; this.attachEventObserver(); this.syncRoute(); }
  @Monitor('page') pageChanged(): void { this.codexDirsSheetOpen = false; if (this.activePage) this.syncRoute(); }
  @Monitor('row') rowChanged(): void { if (this.activePage) this.syncRoute(); }
  @Monitor('model.profile') profileChanged(): void { this.codexDirsSheetOpen = false; if (this.activePage) this.syncRoute(); }
  @Monitor('model') modelChanged(): void { this.codexDirsSheetOpen = false; this.attachEventObserver(); if (this.activePage) this.syncRoute(); }
  @Monitor('model.connected') connectionChanged(): void {
    if (this.activePage && this.model.connected) this.syncRoute();
  }

  private syncRoute(): void {
    const revision = ++this.routeRevision;
    this.activePage = this.active;
    if (!this.activePage) { this.workspace.hide(); return; }
    this.workspace.open(this.model, this.page, true, this.row).then(() => {
      if (revision !== this.routeRevision || !this.activePage) return;
      if (this.page === 'managers' && this.installingManager && this.focusedInstallation !== this.installingManager &&
          this.workspace.managers.some((manager: AdminManager) => manager.id === this.installingManager && !!manager.installing)) {
        this.workspace.selectManager(this.installingManager);
        this.focusedInstallation = this.installingManager;
      }
    }).catch(() => undefined);
  }

  private options(values: string[]): SelectOption[] {
    return values.map((value: string): SelectOption => ({ value: value }));
  }

  private selectedOptionValue(values: string[], index: number): string {
    return index >= 0 && index < values.length ? values[index] : '';
  }

  private machineChoices(): ResourceRow[] { return this.workspace.machineChoices(); }
  private machineLabel(row: ResourceRow): string { return row.title || row.id; }
  private machineIndex(): number {
    return this.machineChoices().findIndex((row: ResourceRow) => row.id === this.workspace.selectedMachine);
  }
  private chooseMachine(index: number): void {
    const row = this.machineChoices()[index];
    if (row) { this.codexDirsSheetOpen = false; this.workspace.selectMachine(row.id); this.workspace.refresh().catch(() => undefined); }
  }
  private machineSelectOptions(): SelectOption[] {
    return this.machineChoices().map((row: ResourceRow): SelectOption => ({ value: this.machineLabel(row) + ' · ' + (row.manager || this.model.profile.manager) }));
  }
  private machineSelectValue(): string {
    const row = this.machineChoices().find((item: ResourceRow) => item.id === this.workspace.selectedMachine);
    return row ? this.machineLabel(row) + ' · ' + (row.manager || this.model.profile.manager) : '';
  }
  private managerLabels(): string[] {
    return this.workspace.managers.map((row: AdminManager) => row.name + ' · ' + row.id);
  }
  private moveMachineLabels(): string[] {
    return this.workspace.moveChoices().map((row: ResourceRow) => (row.title || row.id) + ' · ' + row.manager);
  }
  private launcherAgent(): string { return this.workspace.launcherNew ? 'claude' : Wire.text(this.workspace.launcherDetail, 'agent', 'claude') || 'claude'; }
  private launcherAPIs(): string[] { return this.workspace.formText('kind', 'launcher') === 'launcher' ? (this.launcherAgent() === 'claude' ? ['messages'] : ['messages', 'responses']) : LAUNCHER_APIS; }
  private launcherSaveAllowed(): boolean {
    const kind = this.workspace.formText('kind', 'launcher'), agent = this.launcherAgent();
    return this.writeAllowed() && !!this.workspace.formText('name').trim() && !!this.workspace.formText('model').trim() &&
      (!(kind === 'api' || !agent || agent === 'claude') || !!this.workspace.formText('base_url').trim());
  }
  private memoryNames(): string[] { return this.workspace.memoryRows.map((row: AdminMemory) => row.name); }
  private engineDefaultLabels(): string[] { return this.workspace.selectedEngineHosts.map((id: string) => this.engineLabel(id)); }
  private legacyEngineLabels(): string[] { return this.workspace.engineOptions().map((id: string) => this.engineLabel(id)); }
  private launcherLabels(): string[] {
    return this.workspace.launchers.map((row: Record<string, Object>) =>
      Wire.text(row, 'display_name', Wire.text(row, 'name')) + ' · ' + Wire.text(row, 'name'));
  }
  private launcherIndex(): number {
    return this.workspace.launchers.findIndex((row: Record<string, Object>) => Wire.text(row, 'name') === this.workspace.selectedLauncher);
  }
  private managerIndex(): number {
    return this.workspace.managers.findIndex((row: AdminManager) => row.id === this.workspace.selectedManager);
  }
  private memoryIndex(): number {
    return this.workspace.memoryRows.findIndex((row: AdminMemory) => row.name === this.workspace.selectedMemory);
  }
  private currentManager(): AdminManager | undefined {
    return this.workspace.managers.find((row: AdminManager) => row.id === this.workspace.selectedManager);
  }
  private currentLauncher(): Record<string, Object> {
    return this.workspace.launchers.find((row: Record<string, Object>) => Wire.text(row, 'name') === this.workspace.selectedLauncher) || {};
  }
  private currentMemory(): AdminMemory | undefined {
    return this.workspace.memoryRows.find((row: AdminMemory) => row.name === this.workspace.selectedMemory);
  }
  private managerName(id: string): string {
    return this.workspace.managers.find((row: AdminManager) => row.id === id)?.name || id;
  }
  private managerForMoveMachine(id: string): string {
    return this.workspace.moveChoices().find((row: ResourceRow) => row.id === id)?.manager || '';
  }
  private moveMachineIndex(): number {
    return this.workspace.moveChoices().findIndex((row: ResourceRow) => row.id === this.workspace.selectedMoveMachine);
  }
  private moveDestinationOptions(): string[] {
    const owner = this.managerForMoveMachine(this.workspace.selectedMoveMachine);
    return this.workspace.managers.filter((row: AdminManager) => !row.installing && row.id !== owner).map((row: AdminManager) => row.name + ' · ' + row.id);
  }
  private moveDestinationIds(): string[] {
    const owner = this.managerForMoveMachine(this.workspace.selectedMoveMachine);
    return this.workspace.managers.filter((row: AdminManager) => !row.installing && row.id !== owner).map((row: AdminManager) => row.id);
  }
  private moveDestinationIndex(): number { return this.moveDestinationIds().indexOf(this.workspace.selectedMoveDestination); }
  private engineDefaultIndex(): number { return this.workspace.selectedEngineHosts.indexOf(this.workspace.selectedEngineDefault); }
  private legacyEngineIndex(): number {
    const id = this.workspace.selectedEngineHosts[0] || this.workspace.selectedEngine;
    return this.workspace.engineOptions().indexOf(id);
  }
  private writeAllowed(): boolean { return !this.workspace.saving && !['pending', 'result_unknown'].includes(this.workspace.writeState); }

  private confirmWrite(titleKey: string, targetLabel: string, path: string, snapshot: AdminSnapshot,
    action: () => void, detail: string = '', impact: string = ''): void {
    const message = tr('admin_confirmation_target') + ': ' + targetLabel +
      (detail ? '\n' + tr(detail) : '') + (impact ? '\n' + impact : '');
    this.getUIContext().showAlertDialog({ title: tr(titleKey), message: message,
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: { value: tr('confirm'), action: () => {
        if (!this.activePage || !this.workspace.admits(snapshot, path)) return;
        action();
      } } });
  }

  private saveAssistant(): void {
    const snapshot = this.workspace.capture('/api/v1/assistant');
    this.workspace.saveAssistant(snapshot).catch(() => undefined);
  }

  private confirmDeleteMemory(file: AdminMemory): void {
    const path = '/api/v1/assistant/memory/' + encodeURIComponent(file.name), snapshot = this.workspace.capture(path);
    this.confirmWrite('admin_memory_delete', file.name, path, snapshot,
      () => { this.workspace.deleteMemory(snapshot, file.name).catch(() => undefined); }, 'admin_delete_memory_note');
  }

  private createMemory(): void {
    const path = '/api/v1/assistant/memory/' + encodeURIComponent(this.workspace.newMemoryName.trim());
    this.workspace.createMemory(this.workspace.capture(path)).catch(() => undefined);
  }

  private confirmCreateManager(): void {
    const name = this.newManagerName.trim(); if (!name) return;
    const path = '/api/v1/managers', snapshot = this.workspace.capture(path);
    this.confirmWrite('admin_manager_create', name, path, snapshot, () => {
      this.workspace.createManager(snapshot, name).then((ok: boolean) => { if (ok && this.workspace.admits(snapshot)) this.newManagerName = ''; }).catch(() => undefined);
    }, 'admin_manager_create_note');
  }

  private confirmRenameManager(manager: AdminManager): void {
    const name = this.workspace.managerNameDraft.trim(); if (!name || name === manager.name) return;
    const path = '/api/v1/managers/' + encodeURIComponent(manager.id);
    const snapshot = this.workspace.capture(path);
    this.confirmWrite('admin_manager_rename', manager.name + ' · ' + manager.id + ' → ' + name, path, snapshot,
      () => { this.workspace.renameManager(snapshot, manager.id, name).catch(() => undefined); }, 'admin_manager_rename_note');
  }

  private confirmDefaultManager(manager: AdminManager): void {
    const path = '/api/v1/managers/' + encodeURIComponent(manager.id);
    const snapshot = this.workspace.capture(path);
    this.confirmWrite('admin_manager_default', manager.name + ' · ' + manager.id, path, snapshot,
      () => { this.workspace.makeDefaultManager(snapshot, manager.id).catch(() => undefined); }, 'admin_manager_default_note');
  }

  private confirmDeleteManager(manager: AdminManager): void {
    const path = '/api/v1/managers/' + encodeURIComponent(manager.id), snapshot = this.workspace.capture(path);
    this.confirmWrite('admin_manager_delete', manager.name + ' · ' + manager.id, path, snapshot,
      () => { this.workspace.deleteManager(snapshot, manager.id).catch(() => undefined); }, 'admin_delete_manager_note');
  }

  private confirmManagerCode(manager: AdminManager): void {
    const path = '/api/v1/managers/' + encodeURIComponent(manager.id) + '/code', snapshot = this.workspace.capture(path);
    this.confirmWrite('admin_manager_code', manager.name + ' · ' + manager.id, path, snapshot,
      () => { this.workspace.renewManagerCode(snapshot, manager.id).catch(() => undefined); }, 'admin_manager_code_note');
  }

  private selectMoveMachine(index: number): void {
    const row = this.workspace.moveChoices()[index]; if (!row) return;
    this.workspace.selectMoveMachine(row.id);
    const ids = this.moveDestinationIds();
    this.workspace.selectMoveDestination(ids.includes(this.workspace.selectedMoveDestination) ? this.workspace.selectedMoveDestination : (ids[0] || ''));
  }

  private confirmMoveMachine(): void {
    const machineID = this.workspace.selectedMoveMachine, destination = this.workspace.selectedMoveDestination;
    const row = this.workspace.moveChoices().find((item: ResourceRow) => item.id === machineID);
    if (!row || !destination || destination === row.manager) return;
    const path = '/api/v1/managers/' + encodeURIComponent(destination) + '/machines';
    const target = (row.title || row.id) + ' · ' + row.id + ' → ' + this.managerName(destination);
    const snapshot = this.workspace.capture(path);
    this.confirmWrite('admin_manager_move', target, path, snapshot,
      () => { this.workspace.moveMachine(snapshot, destination, machineID).catch(() => undefined); }, 'admin_manager_move_note');
  }

  private selectLauncher(index: number): void {
    const row = this.workspace.launchers[index]; if (!row) return;
    this.workspace.selectLauncher(Wire.text(row, 'name'));
    this.workspace.refresh().catch(() => undefined);
  }
  private beginLauncher(isNew: boolean): void { this.workspace.beginLauncher(isNew); }
  private saveLauncher(): void {
    if (!this.workspace.formText('name').trim() || !this.writeAllowed()) return;
    const path = this.workspace.launcherNew ? '/api/v1/launchers' : '/api/v1/launchers/' + encodeURIComponent(this.workspace.selectedLauncher);
    const snapshot = this.workspace.capture(path);
    this.workspace.saveLauncher(snapshot).catch(() => undefined);
  }

  private async copyInstallCommand(name: string): Promise<void> {
    const command = this.workspace.managerInstallCommand(name);
    if (!command) return;
    try {
      await pasteboard.getSystemPasteboard().setData(pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, command));
      this.workspace.notice = 'admin_command_copied';
    } catch (_) { this.workspace.error = 'admin_command_copy_failed'; }
  }

  private confirmDeleteLauncher(row: Record<string, Object>): void {
    const name = Wire.text(row, 'name'), path = '/api/v1/launchers/' + encodeURIComponent(name), snapshot = this.workspace.capture(path);
    this.confirmWrite('admin_launcher_delete', Wire.text(row, 'display_name', name) + ' · ' + name, path, snapshot,
      () => { this.workspace.deleteLauncher(snapshot, name).catch(() => undefined); }, 'admin_delete_launcher_note');
  }

  private confirmAddPreset(row: Record<string, Object>): void {
    const id = Wire.text(row, 'id'), path = '/api/v1/launchers', snapshot = this.workspace.capture(path);
    this.confirmWrite('admin_preset_add', Wire.text(row, 'name', id), path, snapshot,
      () => { this.workspace.addPreset(snapshot, id).catch(() => undefined); }, 'admin_preset_add_note');
  }

  private confirmImportLaunchers(): void {
    const machine = this.workspace.selectedMachine, providers = this.workspace.importerSelection.slice();
    const path = '/api/v1/launchers/import';
    const snapshot = this.workspace.capture(path), target = this.workspace.machineName(machine) + ' · ' + machine;
    const impact = tr('admin_import_providers') + ': ' + providers.join(', ');
    this.confirmWrite('admin_launcher_import', target, path, snapshot,
      () => { this.workspace.importLaunchers(snapshot, machine, providers).catch(() => undefined); }, 'admin_launcher_import_note', impact);
  }

  private loadImporter(): void {
    const machine = this.workspace.selectedMachine; if (!machine) return;
    const path = '/api/v1/launchers/import?machine=' + encodeURIComponent(machine);
    this.workspace.loadImporter(this.workspace.capture(path), machine).catch(() => undefined);
  }

  private confirmLauncherCheck(): void {
    const row = this.currentLauncher(), name = Wire.text(row, 'name'); if (!name) return;
    const machine = this.workspace.selectedMachine, path = '/api/v1/launchers/' + encodeURIComponent(name) + '/check' +
      (machine ? '?machine=' + encodeURIComponent(machine) : ''), snapshot = this.workspace.capture(path);
    this.confirmWrite('admin_launcher_check', Wire.text(row, 'display_name', name) + ' · ' + (machine ? this.workspace.machineName(machine) : tr('admin_default_machine')),
      path, snapshot, () => {
        this.workspace.checkLauncher(snapshot, name).then((ok: boolean) => { if (ok && this.workspace.admits(snapshot)) this.workspace.refresh().catch(() => undefined); }).catch(() => undefined);
      }, 'admin_launcher_check_note');
  }

  private confirmHealthCheck(): void {
    const machine = this.workspace.selectedMachine;
    const path = '/api/v1/launchers/health/check' + (machine ? '?machine=' + encodeURIComponent(machine) : '');
    const snapshot = this.workspace.capture(path), target = machine ? this.workspace.machineName(machine) + ' · ' + machine : tr('admin_all_online_machines');
    this.confirmWrite('admin_health_check', target, path, snapshot,
      () => { this.workspace.checkLauncherHealth(snapshot).then((ok: boolean) => { if (ok && this.workspace.admits(snapshot)) this.workspace.refresh().catch(() => undefined); }).catch(() => undefined); },
      'admin_health_check_note');
  }

  private confirmEngineSave(): void {
    const machineID = this.workspace.selectedMachine, row = this.machineChoices().find((item: ResourceRow) => item.id === machineID);
    if (!row) return;
    const path = '/api/v1/machines/' + encodeURIComponent(machineID) + '/engine';
    const snapshot = this.workspace.capture(path), target = (row.title || row.id) + ' · ' + (row.manager || this.model.profile.manager) + ' · ' + row.id;
    const hosts = this.workspace.selectedEngineHosts.map((id: string) => this.engineLabel(id));
    const defaultHost = this.workspace.selectedEngineHosts.includes(this.workspace.selectedEngineDefault) ? this.engineLabel(this.workspace.selectedEngineDefault) : '';
    const impact = tr('admin_engine_confirm_selection') + ': ' + (hosts.length ? hosts.join(', ') : tr('admin_engine_no_default')) +
      (defaultHost ? ' · ' + tr('admin_engine_default') + ': ' + defaultHost : '');
    this.confirmWrite('admin_engine_save', target, path, snapshot,
      () => { this.workspace.saveEngineSelection(snapshot).catch(() => undefined); }, 'admin_engine_save_note', impact);
  }

  private confirmNodeDeploy(): void {
    const machineID = this.workspace.selectedMachine, row = this.machineChoices().find((item: ResourceRow) => item.id === machineID);
    if (!row) return;
    const path = '/api/v1/machines/' + encodeURIComponent(machineID) + '/deploy', snapshot = this.workspace.capture(path);
    const target = (row.title || row.id) + ' · ' + (row.manager || this.model.profile.manager) + ' · ' + machineID + ' · ' +
      Wire.text(this.workspace.machineData, 'node_version', tr('unknown'));
    this.confirmWrite('admin_node_update', target, path, snapshot,
      () => { this.workspace.deployNode(snapshot).then((ok: boolean) => { if (ok && this.workspace.admits(snapshot)) this.workspace.refresh().catch(() => undefined); }).catch(() => undefined); },
      'admin_node_update_note');
  }

  private confirmHubCheck(): void {
    const path = '/api/v1/hub/update/check', snapshot = this.workspace.capture(path);
    const detail = Wire.bool(this.workspace.hubUpdate, 'auto') ? 'admin_hub_check_auto_note' : 'admin_hub_check_note';
    this.confirmWrite('admin_hub_check', this.model.profile.name, path, snapshot,
      () => {
        this.workspace.checkHubUpdate(snapshot).then((ok: boolean) => {
          if (ok && this.workspace.admits(snapshot)) this.workspace.refresh().catch(() => undefined);
        }).catch(() => undefined);
      }, detail);
  }

  private async switchHubUpdateSource(nextSource: HubUpdateSource): Promise<void> {
    if (this.savingHubSource || this.workspace.hubUpdateWorking() || !this.writeAllowed()) return;
    if (parseHubUpdateSource(this.workspace.hubUpdate) === nextSource) return;
    const path = '/api/v1/hub/update/settings';
    const snapshot = this.workspace.capture(path);
    this.savingHubSource = true;
    try {
      const res = await this.model.repo().call(path, 'PUT', buildHubUpdateSourcePayload(nextSource), util.generateRandomUUID());
      if (this.workspace.admits(snapshot)) {
        this.workspace.hubUpdate = res;
        Haptics.success();
        await this.workspace.refresh().catch(() => undefined);
      }
    } catch (err) {
      Haptics.error();
      toastCenter.error(trError(err instanceof Error ? err.message : 'failed'));
    } finally {
      this.savingHubSource = false;
    }
  }

  private async cancelHubUpdate(): Promise<void> {
    if (this.cancellingHubUpdate || !this.writeAllowed()) return;
    const path = '/api/v1/hub/update/cancel';
    const snapshot = this.workspace.capture(path);
    this.cancellingHubUpdate = true;
    try {
      const res = await this.model.repo().call(path, 'POST', {}, util.generateRandomUUID());
      if (this.workspace.admits(snapshot)) {
        this.workspace.hubUpdate = res;
        Haptics.success();
        await this.workspace.refresh().catch(() => undefined);
      }
    } catch (err) {
      Haptics.error();
      toastCenter.error(trError(err instanceof Error ? err.message : 'failed'));
    } finally {
      this.cancellingHubUpdate = false;
    }
  }

  private hubDevProgressText(dp: HubDevelopmentProgress): string {
    const parts: string[] = [];
    if (dp.bytesTotal > 0) {
      parts.push(formatWebPublishBytes(dp.bytesDone) + ' / ' + formatWebPublishBytes(dp.bytesTotal));
    } else if (dp.itemTotal > 0 && dp.itemLabel) {
      parts.push(String(dp.itemDone) + '/' + String(dp.itemTotal) + ' ' + dp.itemLabel);
    }
    if (dp.bytesPerSecond > 0) {
      parts.push(formatWebPublishBytes(dp.bytesPerSecond) + '/s');
    }
    if (dp.elapsedSeconds > 0) {
      parts.push(String(dp.elapsedSeconds) + 's');
    }
    return parts.join(' · ');
  }

  private confirmHubApply(now: boolean): void {
    const decision = this.workspace.hubUpgradeDecision();
    if (decision.hardBlocked) return;
    if (decision.requiresClientConfirmation) {
      this.workspace.openClientCompatConfirm(now);
      return;
    }
    const path = '/api/v1/hub/update', snapshot = this.workspace.capture(path);
    const detail = now ? 'admin_hub_update_now_note' : 'admin_hub_update_note';
    this.confirmWrite(now ? 'admin_hub_update_now' : 'admin_hub_update', this.model.profile.name + ' · ' + Wire.text(this.workspace.hubUpdate, 'version'),
      path, snapshot, () => { this.workspace.applyHubUpdate(snapshot, now).then((ok: boolean) => { if (ok && this.workspace.admits(snapshot)) this.workspace.refresh().catch(() => undefined); }).catch(() => undefined); }, detail);
  }

  private proceedConfirmedHubUpdate(): void {
    const path = '/api/v1/hub/update';
    const snapshot = this.workspace.capture(path);
    this.workspace.confirmClientCompatUpdate(snapshot).then((ok: boolean) => {
      if (ok && this.workspace.admits(snapshot)) {
        Haptics.success();
        this.workspace.refresh().catch(() => undefined);
      }
    }).catch(() => undefined);
  }

  private hubUpgradeCheckLabel(check: HubUpgradeCheckSummary): string {
    const key = 'hub_upgrade_check_' + check.code;
    const translated = tr(key);
    return translated !== key ? translated : tr('hub_upgrade_check_check_required');
  }

  private affectedClientTitle(client: HubUpgradeAffectedClient): string {
    const platform = hubUpgradePlatformLabel(client.platform);
    if (client.name && platform) return client.name + ' · ' + platform;
    return client.name || platform || tr('unknown');
  }

  private affectedClientSubtitle(client: HubUpgradeAffectedClient): string {
    const parts: string[] = [];
    if (client.version) parts.push(client.version);
    if (client.build && client.build !== client.version) parts.push('#' + client.build);
    if (!client.online && client.lastSeen) {
      parts.push(tr('hub_upgrade_device_last_seen').replace('{time}', client.lastSeen));
    }
    if (client.previouslyIncompatible) {
      parts.push(tr('hub_upgrade_device_previous'));
    }
    return parts.join(' · ');
  }

  @Builder private affectedClientRow(client: HubUpgradeAffectedClient, index: number, prefix: string) {
    Row({ space: Tokens.spaceS }) {
      Column({ space: Tokens.spaceXxs }) {
        Text(this.affectedClientTitle(client))
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        if (this.affectedClientSubtitle(client)) {
          Text(this.affectedClientSubtitle(client))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)
      PersonaStatusPill({
        tone: client.online ? 'working' : 'neutral',
        label: tr(client.online ? 'hub_upgrade_device_online' : 'hub_upgrade_device_offline')
      })
    }
    .width('100%')
    .padding(Tokens.spaceS)
    .backgroundColor(Colors.surface)
    .borderRadius(Tokens.radiusControl)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
    .alignItems(VerticalAlign.Center)
    .id(prefix + '.device.' + String(index))
  }

  @Builder private affectedClientsSection(decision: HubUpgradeDecisionView, prefix: string) {
    Column({ space: Tokens.spaceS }) {
      if (decision.newlyIncompatibleCount > 0 || decision.previouslyIncompatibleCount > 0) {
        Text(tr('hub_upgrade_affected_counts')
          .replace('{newly}', String(decision.newlyIncompatibleCount))
          .replace('{previous}', String(decision.previouslyIncompatibleCount)))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
          .width('100%')
          .id(prefix + '.counts')
      }
      ForEach(decision.visibleClients, (client: HubUpgradeAffectedClient, index: number) => {
        this.affectedClientRow(client, index, prefix + '.visible')
      }, (client: HubUpgradeAffectedClient, index: number) => 'v:' + client.name + ':' + client.platform + ':' + client.version + ':' + String(index))
      if (decision.collapsedClients.length > 0) {
        Button(
          tr(this.workspace.showCollapsedClients ? 'hub_upgrade_collapsed_hide' : 'hub_upgrade_collapsed_show')
            .replace('{count}', String(decision.collapsedClients.length)),
          { buttonStyle: ButtonStyleMode.TEXTUAL }
        )
          .constraintSize({ minHeight: Tokens.controlBar })
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.link)
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .onClick(() => { Haptics.tap(); this.workspace.toggleCollapsedClients(); })
          .id(prefix + '.collapsed_toggle')
        if (this.workspace.showCollapsedClients) {
          ForEach(decision.collapsedClients, (client: HubUpgradeAffectedClient, index: number) => {
            this.affectedClientRow(client, index, prefix + '.collapsed')
          }, (client: HubUpgradeAffectedClient, index: number) => 'c:' + client.name + ':' + client.platform + ':' + client.version + ':' + String(index))
        }
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder private hubCompatConfirmSheet() {
    Column({ space: Tokens.section }) {
      PersonaSheetHeader({
        title: tr('hub_upgrade_confirm_title'),
        closeIdentity: 'admin.hub_update.compat_confirm.close',
        showDivider: true,
        onClose: () => { this.workspace.dismissClientCompatConfirm(); }
      })
      Scroll() {
        Column({ space: Tokens.gap }) {
          if (this.workspace.hubUpgradeDecision().affectsInitiatingClient) {
            Column({ space: Tokens.spaceXs }) {
              Row({ space: Tokens.spaceS }) {
                SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
                  .fontSize('15vp')
                  .fontColor([Colors.danger])
                  .accessibilityLevel('no')
                Text(tr('hub_upgrade_confirm_self_lockout_title'))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.danger)
                  .layoutWeight(1)
              }.width('100%').alignItems(VerticalAlign.Center)
              Text(tr('hub_upgrade_confirm_self_lockout_body'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.ink)
                .width('100%')
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.dangerWash)
            .borderRadius(Tokens.radiusCard)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.danger, radius: Tokens.radiusCard })
            .id('admin.hub_update.compat_confirm.self_lockout')
          }
          Text(tr('hub_upgrade_confirm_body'))
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.ink)
            .width('100%')
          this.affectedClientsSection(this.workspace.hubUpgradeDecision(), 'admin.hub_update.compat_confirm')
          Text(tr('hub_upgrade_confirm_consequence'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .width('100%')
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
        .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.spaceM })
      }
      .layoutWeight(1)
      .width('100%')
      Row({ space: Tokens.gap }) {
        Button(tr('hub_upgrade_update_apps_first'), { type: ButtonType.Capsule })
          .layoutWeight(1)
          .constraintSize({ minHeight: Tokens.touch })
          .backgroundColor(Colors.action)
          .fontColor(Colors.onAction)
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .onClick(() => { Haptics.tap(); this.workspace.dismissClientCompatConfirm(); })
          .id('admin.hub_update.compat_confirm.update_apps_first')
        if (!this.workspace.hubUpgradeDecision().hardBlocked && this.workspace.hubUpgradeDecision().requiresClientConfirmation) {
          Button(tr('hub_upgrade_proceed_anyway'), { type: ButtonType.Capsule })
            .layoutWeight(1)
            .constraintSize({ minHeight: Tokens.touch })
            .backgroundColor(Colors.dangerWash)
            .fontColor(Colors.danger)
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .enabled(this.writeAllowed() && !this.workspace.hubUpdateWorking())
            .onClick(() => { Haptics.tap(); this.proceedConfirmedHubUpdate(); })
            .id('admin.hub_update.compat_confirm.proceed')
        }
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.spaceL })
    }
    .width('100%')
    .height('100%')
    .id('admin.hub_update.compat_confirm_sheet')
  }

  private confirmHubSetting(key: 'auto' | 'auto_update_nodes' | 'hide_update_notice', enabled: boolean): void {
    const path = '/api/v1/hub/update/settings', snapshot = this.workspace.capture(path);
    const detail = key === 'auto_update_nodes' ? 'admin_hub_node_policy_note' : key === 'hide_update_notice' ? 'admin_hub_hide_notice_policy_note' : 'admin_hub_auto_policy_note';
    const setting = tr(key === 'auto' ? 'admin_auto_update' : key === 'auto_update_nodes' ? 'admin_auto_update_nodes' : 'admin_hide_update_notice');
    const impact = tr(enabled ? 'admin_setting_enable' : 'admin_setting_disable') + ': ' + setting;
    this.confirmWrite('admin_hub_setting', this.model.profile.name + ' · ' + setting, path, snapshot,
      () => { this.workspace.setHubUpdateSetting(snapshot, key, enabled).then((ok: boolean) => { if (ok && this.workspace.admits(snapshot)) this.workspace.refresh().catch(() => undefined); }).catch(() => undefined); }, detail, impact);
  }

  private engineLabel(id: string): string { return this.workspace.engineName(id); }

  @Builder hubUpdateMenu() {
    Menu() {
      MenuItem({ content: tr('admin_hub_update') }).enabled(this.writeAllowed())
        .onClick(() => this.confirmHubApply(false))
      MenuItem({ content: tr('admin_hub_update_now') }).enabled(this.writeAllowed())
        .onClick(() => this.confirmHubApply(true))
    }
  }

  @Builder private feedbackBanner(text: string, danger: boolean) {
    Row() {
      Text(text)
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(danger ? Colors.danger : Colors.link)
        .width('100%')
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(danger ? Colors.dangerWash : Colors.needsWash)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: danger ? Colors.danger : Colors.hairlineGlass,
      radius: Tokens.radiusCard
    })
  }

  @Builder feedback() {
    if (this.workspace.loading && !this.workspace.saving) LoadingProgress().width(Tokens.touch).height(Tokens.touch)
    if (this.workspace.notice) this.feedbackBanner(tr(this.workspace.notice), false)
    if (this.workspace.writeState) {
      this.feedbackBanner(
        tr('admin_state_' + this.workspace.writeState),
        this.workspace.writeState === 'failed' || this.workspace.writeState === 'pending' || this.workspace.writeState === 'result_unknown'
      )
    }
    if (this.workspace.refreshFailed) this.feedbackBanner(tr('admin_refresh_failed'), true)
    if (this.workspace.error) this.feedbackBanner(tr(this.workspace.error), true)
    if (this.workspace.unsupported) Row() {
      Text(tr('admin_unsupported'))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.secondary)
        .width('100%')
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.surface)
    .borderRadius(Tokens.radiusCard)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCard })
  }

  @Builder private title(key: string) {
    Text(tr(key))
      .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('cardTitle'))
      .maxFontScale(Tokens.typeMaxScale('cardTitle'))
      .fontWeight(FontWeight.Medium).fontColor(Colors.ink).width('100%')
  }

  @Builder private assistantContent() {
    Column({ space: Tokens.section }) {
      Column({ space: Tokens.gap }) {
        TextInput({ text: this.workspace.formText('timezone'), placeholder: tr('admin_timezone') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((value: string) => this.workspace.setForm('timezone', value)).id('admin.assistant.timezone')
        TextInput({ text: this.workspace.formText('machine_id'), placeholder: tr('admin_machine_id') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((value: string) => this.workspace.setForm('machine_id', value)).id('admin.assistant.machine')
        TextInput({ text: this.workspace.formText('launcher'), placeholder: tr('admin_launcher_id') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((value: string) => this.workspace.setForm('launcher', value)).id('admin.assistant.launcher')
        TextArea({ text: this.workspace.formText('notes'), placeholder: tr('admin_about_me') }).height(Tokens.inputExpanded)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
          .onChange((value: string) => this.workspace.setForm('notes', value)).id('admin.assistant.notes')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
      Column({ space: Tokens.gap }) {
        this.title('admin_preferences')
        Row({ space: Tokens.gap }) {
          Text(tr('admin_main_tasks_quiet')).layoutWeight(1)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.ink)
          Toggle({ type: ToggleType.Switch, isOn: this.workspace.formBool('main_tasks_quiet', true) })
            .enabled(!this.workspace.saving).onChange((value: boolean) => { Haptics.selection(); this.workspace.setForm('main_tasks_quiet', value); }).id('admin.assistant.main_tasks_quiet')
        }.width('100%').constraintSize({ minHeight: Tokens.touch })
        Row({ space: Tokens.gap }) {
          Text(tr('admin_agent_tasks')).layoutWeight(1)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.ink)
          Toggle({ type: ToggleType.Switch, isOn: this.workspace.formBool('agent_tasks') })
            .enabled(!this.workspace.saving).onChange((value: boolean) => { Haptics.selection(); this.workspace.setForm('agent_tasks', value); }).id('admin.assistant.agent_tasks')
        }.width('100%').constraintSize({ minHeight: Tokens.touch })
        Row({ space: Tokens.gap }) {
          Text(tr('admin_inbox_signals')).layoutWeight(1)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.ink)
          Toggle({ type: ToggleType.Switch, isOn: this.workspace.formBool('inbox_signals') })
            .enabled(!this.workspace.saving).onChange((value: boolean) => { Haptics.selection(); this.workspace.setForm('inbox_signals', value); }).id('admin.assistant.inbox_signals')
        }.width('100%').constraintSize({ minHeight: Tokens.touch })
        if (Wire.has(this.workspace.assistantData, 'interject_background')) {
          Row({ space: Tokens.gap }) {
            Column({ space: Tokens.fine }) {
              Text(tr('admin_interject_background'))
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.ink)
                .width('100%')
              Text(tr('follow_up_behavior_note'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
                .width('100%')
            }.layoutWeight(1).alignItems(HorizontalAlign.Start)
            Toggle({ type: ToggleType.Switch, isOn: this.workspace.formBool('interject_background') })
              .enabled(!this.workspace.saving).onChange((value: boolean) => { Haptics.selection(); this.workspace.setForm('interject_background', value); }).id('admin.assistant.interject_background')
          }.width('100%').constraintSize({ minHeight: Tokens.touch })
        }
        Row({ space: Tokens.gap }) {
          Text(tr('admin_knowledge_topics')).layoutWeight(1)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.ink)
          Toggle({ type: ToggleType.Switch, isOn: this.workspace.formBool('kb_topics', true) })
            .enabled(!this.workspace.saving).onChange((value: boolean) => { Haptics.selection(); this.workspace.setForm('kb_topics', value); }).id('admin.assistant.kb_topics')
        }.width('100%').constraintSize({ minHeight: Tokens.touch })
        TextInput({ text: this.workspace.formText('idle_close_hours', '12'), placeholder: tr('admin_idle_hours') }).type(InputType.Number)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .fontFeature(Tokens.tabularNumerals)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((value: string) => this.workspace.setForm('idle_close_hours', value)).id('admin.assistant.idle_close_hours')
        TextInput({ text: this.workspace.formText('archive_closed_days', '3'), placeholder: tr('admin_archive_days') }).type(InputType.Number)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .fontFeature(Tokens.tabularNumerals)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((value: string) => this.workspace.setForm('archive_closed_days', value)).id('admin.assistant.archive_closed_days')
        TextInput({ text: this.workspace.formText('recording_days', '14'), placeholder: tr('admin_recording_days') }).type(InputType.Number)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .fontFeature(Tokens.tabularNumerals)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((value: string) => this.workspace.setForm('recording_days', value)).id('admin.assistant.recording_days')
        TextInput({ text: this.workspace.formText('minutes_days', '0'), placeholder: tr('admin_minutes_days') }).type(InputType.Number)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .fontFeature(Tokens.tabularNumerals)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((value: string) => this.workspace.setForm('minutes_days', value)).id('admin.assistant.minutes_days')
        Row({ space: Tokens.gap }) {
          Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_save')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_save', true)]) }.attributeModifier(ButtonStyles.iconPrimary).accessibilityText(tr('admin_save')).bindTips(tr('admin_save')).enabled(this.workspace.draftDirty && this.writeAllowed())
            .onClick(() => { Haptics.tap(); this.saveAssistant(); }).id('admin.assistant.save')
          if (this.workspace.saving) LoadingProgress().width(Tokens.touch).height(Tokens.touch)
        }.width('100%')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
      if (typeof this.workspace.assistantData['next_suggestions'] === 'boolean') Column({ space: 6 }) {
        Text(tr('next_suggestions_title'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
        Row({ space: Tokens.inset }) {
          SymbolGlyph($r('sys.symbol.wand_and_stars')).fontSize('22vp').fontColor([Colors.ai])
          Text(tr('next_suggestions_title')).layoutWeight(1)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.ink).maxLines(this.env.isCompactSlab ? 2 : 1).textOverflow({ overflow: TextOverflow.Ellipsis })
          Toggle({ type: ToggleType.Switch, isOn: Wire.bool(this.workspace.assistantData, 'next_suggestions') })
            .enabled(!this.workspace.saving).accessibilityText(tr('next_suggestions_title')).onChange((on: boolean) => {
              if (on !== Wire.bool(this.workspace.assistantData, 'next_suggestions')) {
                Haptics.selection();
                this.workspace.setNextSuggestions(this.workspace.capture('/api/v1/assistant'), on).catch(() => undefined);
              }
            }).id('admin.assistant.next_suggestions')
        }.width('100%').constraintSize({ minHeight: 48 }).padding({ left: Tokens.inset, right: Tokens.inset, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))
        Text(tr('next_suggestions_note'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary).width('100%').id('admin.assistant.next_suggestions.help')
      }.width('100%').alignItems(HorizontalAlign.Start)
      if (typeof this.workspace.assistantData['recent_task_chats'] === 'boolean') Column({space:6}) {
        Text(tr('phone_sidebar_recent_heading'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
        Row({space:Tokens.inset}) {
          SymbolGlyph($r('sys.symbol.clock')).fontSize('22vp').fontColor([Colors.link])
          Text(tr('phone_sidebar_show_scheduled')).layoutWeight(1)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.ink).maxLines(this.env.isCompactSlab ? 2 : 1).textOverflow({overflow:TextOverflow.Ellipsis})
          Toggle({type:ToggleType.Switch,isOn:Wire.bool(this.workspace.assistantData,'recent_task_chats')})
            .enabled(!this.workspace.saving).accessibilityText(tr('phone_sidebar_show_scheduled')).onChange((on:boolean) => {
              Haptics.selection();
              this.workspace.setRecentTaskChats(this.workspace.capture('/api/v1/assistant'),on).catch(() => undefined);
            }).id('admin.assistant.recent_task_chats')
        }.width('100%').constraintSize({minHeight:48}).padding({left:Tokens.inset,right:Tokens.inset,top:Tokens.spaceXs,bottom:Tokens.spaceXs})
          .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))
        Text(tr('phone_sidebar_recent_help'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary).width('100%').id('admin.assistant.recent_task_chats.help')
      }.width('100%').alignItems(HorizontalAlign.Start)
      Button({ type: ButtonType.Normal }) {
        Row({ space: Tokens.inset }) {
          SymbolGlyph($r('sys.symbol.book')).fontSize('20vp').fontColor([Colors.working]).accessibilityLevel('no')
          Text(tr('admin_memory')).layoutWeight(1)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.ink)
          SymbolGlyph($r('sys.symbol.chevron_right')).fontSize('14vp').fontColor([Colors.secondary]).accessibilityLevel('no')
        }.width('100%').constraintSize({ minHeight: 48 }).padding({ left: Tokens.inset, right: Tokens.inset })
      }
      .buttonStyle(ButtonStyleMode.TEXTUAL)
      .width('100%')
      .backgroundColor(Colors.surface)
      .borderRadius(PhoneStyle.cardRadius)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
      .onClick(() => { Haptics.tap(); this.onOpenPage('memory'); })
      .id('admin.assistant.open_memory')
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  private memoryCategoryLabel(category: string): string {
    if (category === 'all') return tr('memory_cat_all');
    if (category === 'user') return tr('memory_cat_user');
    if (category === 'feedback') return tr('memory_cat_feedback');
    if (category === 'project') return tr('memory_cat_project');
    if (category === 'reference') return tr('memory_cat_reference');
    if (category === '' || category === 'uncategorized') return tr('memory_cat_uncategorized');
    return tr('memory_cat_other');
  }

  private memoryCategoryTone(category: string): PersonaStatusTone {
    if (category === 'user') return 'ai';
    if (category === 'feedback') return 'working';
    if (category === 'project') return 'teal';
    if (category === 'reference') return 'unread';
    return 'neutral';
  }

  private filteredCards(): MemoryCardEntry[] {
    return filterMemoryCards(this.workspace.memoryCards, this.memoryCategory, this.memoryQuery);
  }

  private openCardEditor(card: MemoryCardEntry): void {
    this.workspace.selectMemory(card.name);
    this.editingCard = card;
    this.cardEditTitle = card.title;
    this.cardEditCategory = card.category;
    this.cardEditBody = card.body;
    this.cardSheetOpen = true;
  }

  private cardHasChanges(): boolean {
    const card = this.editingCard;
    if (!card || !card.editable) return false;
    return !!buildMemoryCardPatch(card.revision, { title: card.title, category: card.category, body: card.body }, {
      title: this.cardEditTitle,
      category: this.cardEditCategory,
      body: this.cardEditBody
    });
  }

  private saveCardDraft(): void {
    const card = this.editingCard;
    if (!card || !card.editable || !this.writeAllowed()) return;
    const snapshot = this.workspace.capture('/api/v1/assistant/memory/' + encodeURIComponent(card.name));
    this.workspace.patchMemoryCard(snapshot, card.name, card, {
      title: this.cardEditTitle,
      category: this.cardEditCategory,
      body: this.cardEditBody
    }).then((ok: boolean) => {
      if (ok) {
        this.cardSheetOpen = false;
        toastCenter.success(tr('memory_card_saved'));
      }
    }).catch(() => undefined);
  }

  @Builder private memoryCardSheet() {
    Column({ space: Tokens.section }) {
      PersonaSheetHeader({
        title: this.editingCard ? this.editingCard.title : tr('memory_card_edit'),
        closeIdentity: 'admin.memory.card.close',
        trailingLabel: this.editingCard?.editable ? tr('save') : '',
        trailingIdentity: 'admin.memory.card.save',
        showDivider: true,
        onClose: () => { this.cardSheetOpen = false; },
        onTrailing: () => { if (this.cardHasChanges()) this.saveCardDraft(); }
      })
      if (this.editingCard) {
        Scroll() {
          Column({ space: Tokens.gap }) {
            if (!this.editingCard.editable) {
              Text(tr('memory_card_read_only'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
                .width('100%')
            }
            Text(tr('memory_card_title_label'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
            TextInput({ text: this.cardEditTitle, placeholder: tr('memory_card_title_label') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .placeholderColor(Colors.secondary)
              .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
              .enabled(this.editingCard.editable && this.editingCard.edit_metadata && this.writeAllowed())
              .backgroundColor(Colors.surface)
              .borderRadius(Tokens.radiusControl)
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((value: string) => { this.cardEditTitle = value; })
              .id('admin.memory.card.title')

            Text(tr('memory_card_category_label'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
            Select(MEMORY_EDIT_CATEGORIES.map((cat: string): SelectOption => ({ value: this.memoryCategoryLabel(cat) })))
              .attributeModifier(SelectStyles.inline)
              .selected(Math.max(0, MEMORY_EDIT_CATEGORIES.indexOf(this.cardEditCategory)))
              .value(this.memoryCategoryLabel(this.cardEditCategory))
              .enabled(this.editingCard.editable && this.editingCard.edit_metadata && this.writeAllowed())
              .onSelect((index: number) => { this.cardEditCategory = MEMORY_EDIT_CATEGORIES[index] ?? ''; })
              .id('admin.memory.card.category')

            Text(tr('memory_card_body_label'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
            TextArea({ text: this.cardEditBody, placeholder: tr('admin_memory_content') })
              .height(200)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .placeholderColor(Colors.secondary)
              .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
              .enabled(this.editingCard.editable && this.writeAllowed())
              .backgroundColor(Colors.surface)
              .borderRadius(Tokens.radiusControl)
              .padding(Tokens.spaceM)
              .onChange((value: string) => { this.cardEditBody = value; })
              .id('admin.memory.card.body')
          }
          .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.page })
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }.layoutWeight(1).width('100%')
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.grouped)
  }

  @Builder private memoryContent() {
    Column({ space: Tokens.section }) {
      if (this.workspace.memoryDreamingSupported) {
        MemoryDreamingCard({
          dreamingEnabled: this.workspace.memoryDreaming,
          saving: this.workspace.memoryDreamingSaving,
          canWrite: this.writeAllowed(),
          errorMessage: this.workspace.memoryDreamingError ? trError(this.workspace.memoryDreamingError) : '',
          onToggle: (next: boolean) => {
            this.workspace.setMemoryDreaming(this.workspace.capture('/api/v1/assistant'), next).catch(() => false);
          }
        })
      }

      MemoryDreamHistoryPanel({
        model: this.model,
        active: this.activePage,
        saving: this.workspace.memoryDreamingSaving,
        canWrite: this.writeAllowed(),
        onMemoryChanged: () => { if (this.activePage) void this.workspace.refresh(); },
        onSource: (href: string) => { if (this.activePage) this.onMemorySource(href); }
      })

      Column({ space: Tokens.gap }) {
        this.title('memory_cards_title')
        Search({ value: this.memoryQuery, placeholder: tr('memory_cards_search') })
          .textFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .constraintSize({ minHeight: 40 })
          .borderRadius(Tokens.radiusCapsule)
          .backgroundColor(Colors.control)
          .onChange((value: string) => { this.memoryQuery = value; })
          .id('admin.memory.cards.search')
        Scroll() {
          Row({ space: Tokens.spaceS }) {
            ForEach(MEMORY_FILTER_CATEGORIES, (cat: string) => {
              Button(this.memoryCategoryLabel(cat), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: 32 })
                .padding({ left: 12, right: 12 })
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(this.memoryCategory === cat ? FontWeight.Medium : FontWeight.Normal)
                .backgroundColor(this.memoryCategory === cat ? Colors.action : Colors.control)
                .fontColor(this.memoryCategory === cat ? Colors.onAction : Colors.ink)
                .onClick(() => { Haptics.selection(); this.memoryCategory = cat; })
                .id('admin.memory.filter.' + cat)
            }, (cat: string) => cat)
          }
        }
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Off)
        .width('100%')

        if (this.filteredCards().length > 0) {
          Column({ space: Tokens.spaceS }) {
            ForEach(this.filteredCards(), (card: MemoryCardEntry) => {
              Button({ type: ButtonType.Normal }) {
                Column({ space: 4 }) {
                  Row({ space: Tokens.spaceS }) {
                    Text(card.title)
                      .layoutWeight(1)
                      .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('cardTitle'))
                      .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.ink)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                    if (card.isDreamingNote) {
                      PersonaStatusPill({ tone: 'ai', label: tr('memory_dreaming_badge') })
                    }
                    PersonaStatusPill({
                      tone: this.memoryCategoryTone(card.category),
                      label: this.memoryCategoryLabel(card.category || 'uncategorized')
                    })
                  }.width('100%').alignItems(VerticalAlign.Center)
                  if (card.description || card.body) {
                    Text(card.description || card.body.split('\n')[0] || '')
                      .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('secondary'))
                      .maxFontScale(Tokens.typeMaxScale('secondary'))
                      .fontColor(Colors.secondary)
                      .maxLines(2)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .width('100%')
                      .textAlign(TextAlign.Start)
                  }
                  if (card.updated_at) {
                    Text(card.updated_at)
                      .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('label'))
                      .maxFontScale(Tokens.typeMaxScale('label'))
                      .fontFeature(Tokens.tabularNumerals)
                      .fontColor(Colors.tertiary)
                      .width('100%')
                      .textAlign(TextAlign.Start)
                  }
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
                .padding(Tokens.spaceM)
              }
              .buttonStyle(ButtonStyleMode.TEXTUAL)
              .width('100%')
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusCard)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusCard })
              .onClick(() => { Haptics.tap(); this.openCardEditor(card); })
              .id('admin.memory.card.' + card.name)
            }, (card: MemoryCardEntry) => card.name + ':' + card.updated_at + ':' + card.revision)
          }.width('100%')
        } else if (!this.workspace.loading && !this.workspace.error) {
          Text(tr(this.workspace.memoryCards.length ? 'memory_cards_empty' : 'admin_memory_empty'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .width('100%')
        }
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
        .id('admin.memory.cards')

      Column({ space: Tokens.gap }) {
        this.title('memory_raw_editor_title')
        if (this.workspace.memoryRows.length) {

          Select(this.options(this.memoryNames())).attributeModifier(SelectStyles.inline).selected(this.memoryIndex()).value(this.selectedOptionValue(this.memoryNames(), this.memoryIndex()))
            .constraintSize({ maxWidth: '100%' })
            .onSelect((index: number) => { const row = this.workspace.memoryRows[index]; if (row) this.workspace.selectMemory(row.name); }).id('admin.memory.file')
          if (this.currentMemory()) {
            Text(this.currentMemory()?.updatedAt || tr('admin_updated_unknown'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary).width('100%')
            TextArea({ text: this.workspace.memoryDraft, placeholder: tr('admin_memory_content') }).height(Tokens.inputExpanded)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .placeholderColor(Colors.secondary)
              .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
              .onChange((value: string) => this.workspace.setMemoryDraft(value)).id('admin.memory.content')
            Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.gap) } }) {
              Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_save')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_save', true)]) }.attributeModifier(ButtonStyles.iconPrimary).accessibilityText(tr('admin_save')).bindTips(tr('admin_save')).enabled(this.workspace.memoryDirty && this.writeAllowed())
                .onClick(() => { Haptics.tap(); this.workspace.saveMemory(this.workspace.capture('/api/v1/assistant/memory/' + encodeURIComponent(this.workspace.selectedMemory))).catch(() => false); }).id('admin.memory.save')
              if (this.workspace.selectedMemory !== 'MEMORY.md') Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('delete')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('delete', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('delete')).bindTips(tr('delete'))
                .enabled(this.writeAllowed()).onClick(() => { Haptics.tap(); this.confirmDeleteMemory(this.currentMemory() as AdminMemory); }).id('admin.memory.delete')
            }.width('100%')
          }
        } else if (!this.workspace.loading && !this.workspace.error) Text(tr('admin_memory_empty'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))

      Column({ space: Tokens.gap }) {
        this.title('admin_new_memory')
        TextInput({ text: this.workspace.newMemoryName, placeholder: tr('admin_memory_filename') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((value: string) => this.workspace.setNewMemoryName(value)).id('admin.memory.new_name')
        if (this.workspace.memoryCreateError()) Text(tr(this.workspace.memoryCreateError()))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.danger).width('100%')
        TextArea({ text: this.workspace.newMemoryContent, placeholder: tr('admin_memory_content') }).height(Tokens.inputExpanded)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
          .onChange((value: string) => this.workspace.setNewMemoryContent(value)).id('admin.memory.new_content')
        Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_create_memory')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_create_memory', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_create_memory')).bindTips(tr('admin_create_memory')).enabled(this.workspace.canCreateMemory() && this.writeAllowed())
          .onClick(() => { Haptics.tap(); this.createMemory(); }).id('admin.memory.create')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder private createManagerForm() {
    Column({ space: Tokens.gap }) {
      this.title(this.createManagerOnly ? 'phone_new_assistant' : 'admin_new_manager')
      TextInput({ text: this.newManagerName, placeholder: tr('admin_manager_name') })
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.ink)
        .placeholderColor(Colors.secondary)
        .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusControl)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .constraintSize({ minHeight: Tokens.controlTouch })
        .onChange((value: string) => this.newManagerName = value).id('admin.manager.new_name')
      Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_create_manager')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_create_manager', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_create_manager')).bindTips(tr('admin_create_manager'))
        .enabled(this.writeAllowed() && !!this.newManagerName.trim()).onClick(() => { Haptics.tap(); this.confirmCreateManager(); }).id('admin.manager.create')
    }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
      .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
  }

  @Builder private managersContent() {
    Column({ space: Tokens.section }) {
      Column({ space: Tokens.gap }) {
        if (this.workspace.managers.length) {

          Select(this.options(this.managerLabels())).attributeModifier(SelectStyles.inline).selected(this.managerIndex())
            .value(this.selectedOptionValue(this.managerLabels(), this.managerIndex()))
            .constraintSize({ maxWidth: '100%' })
            .onSelect((index: number) => { const row = this.workspace.managers[index]; if (row) this.workspace.selectManager(row.id); }).id('admin.manager.select')
          if (this.currentManager()) {
            Text(tr(this.currentManager()?.online ? 'admin_manager_online' : 'admin_manager_offline') + ' · ' +
              (this.currentManager()?.isDefault ? tr('admin_default') : '') + (this.currentManager()?.builtin ? ' · ' + tr('admin_builtin') : ''))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary).width('100%')
            TextInput({ text: this.workspace.managerNameDraft, placeholder: tr('admin_manager_name') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .placeholderColor(Colors.secondary)
              .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .constraintSize({ minHeight: Tokens.controlTouch })
              .onChange((value: string) => this.workspace.setManagerNameDraft(value)).id('admin.manager.name')
            Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.gap) } }) {
              Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_rename')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_rename', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_rename')).bindTips(tr('admin_rename')).enabled(this.writeAllowed() && !!this.workspace.managerNameDraft.trim() && this.workspace.managerNameDraft.trim() !== this.currentManager()?.name)
                .onClick(() => { Haptics.tap(); this.confirmRenameManager(this.currentManager() as AdminManager); }).id('admin.manager.rename')
              if (!this.currentManager()?.isDefault) Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_make_default')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_make_default', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_make_default')).bindTips(tr('admin_make_default')).enabled(this.writeAllowed() && !this.currentManager()?.installing)
                .onClick(() => { Haptics.tap(); this.confirmDefaultManager(this.currentManager() as AdminManager); }).id('admin.manager.default')
            }.width('100%')
            Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.gap) } }) {
              Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_new_install_code')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_new_install_code', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_new_install_code')).bindTips(tr('admin_new_install_code')).enabled(this.writeAllowed() && !this.currentManager()?.builtin)
                .onClick(() => { Haptics.tap(); this.confirmManagerCode(this.currentManager() as AdminManager); }).id('admin.manager.code')
              Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('delete')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('delete', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('delete')).bindTips(tr('delete'))
                .enabled(this.writeAllowed() && this.workspace.managerCanDelete(this.currentManager()))
                .onClick(() => { Haptics.tap(); this.confirmDeleteManager(this.currentManager() as AdminManager); }).id('admin.manager.delete')
            }.width('100%')
            if (this.currentManager()?.installing) Text(tr('admin_manager_installing'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary).width('100%')
          }
          if (Object.keys(this.workspace.installCode).length) {
            Text(tr('admin_install_code'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontWeight(FontWeight.Medium).fontColor(Colors.ink).width('100%')
            Text(Wire.text(this.workspace.installCode, 'code'))
              .fontSize(Tokens.typeSize('pageTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('pageTitle'))
              .maxFontScale(Tokens.typeMaxScale('pageTitle'))
              .fontFeature(Tokens.tabularNumerals)
              .fontWeight(FontWeight.Bold).fontColor(Colors.ink).width('100%')
            Text(tr('admin_code_expires') + ': ' + Wire.text(this.workspace.installCode, 'expires_at'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary).width('100%')
            ForEach(this.workspace.managerInstallCommandKinds(), (commandName: string) => {
              Text(tr('admin_command_' + commandName))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontWeight(FontWeight.Medium).fontColor(Colors.ink).width('100%')
              Text(this.workspace.managerInstallCommand(commandName))
                .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('codeBlock'))
                .maxFontScale(Tokens.typeMaxScale('codeBlock'))
                .lineHeight(Tokens.typeLineHeightVp('codeBlock', this.env.fontScale, this.env.isCompactSlab))
                .fontFamily('monospace')
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.ink)
                .copyOption(CopyOptions.LocalDevice)
                .padding(Tokens.spaceM)
                .backgroundColor(Colors.codeSurface)
                .borderRadius(Tokens.radiusControl)
                .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
                .width('100%')
              Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('copy')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('copy', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('copy')).bindTips(tr('copy')).onClick(() => { Haptics.tap(); void this.copyInstallCommand(commandName); }).id('admin.manager.copy.' + commandName)
            }, (commandName: string) => commandName)
          }
        } else if (!this.workspace.loading && !this.workspace.error) Text(tr('admin_managers_empty'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))

      this.createManagerForm()

      Column({ space: Tokens.gap }) {
        this.title('admin_move_machine')
        if (this.workspace.moveChoices().length && this.workspace.managers.length > 1) {

          Select(this.options(this.moveMachineLabels())).attributeModifier(SelectStyles.inline).selected(this.moveMachineIndex())
            .value(this.selectedOptionValue(this.moveMachineLabels(), this.moveMachineIndex()))
            .constraintSize({ maxWidth: '100%' })
            .onSelect((index: number) => this.selectMoveMachine(index)).id('admin.manager.move_machine')
          if (this.moveDestinationIds().length) Select(this.options(this.moveDestinationOptions())).attributeModifier(SelectStyles.inline).selected(this.moveDestinationIndex())
            .value(this.selectedOptionValue(this.moveDestinationOptions(), this.moveDestinationIndex()))
            .constraintSize({ maxWidth: '100%' })
            .onSelect((index: number) => this.workspace.selectMoveDestination(this.moveDestinationIds()[index] || '')).id('admin.manager.move_destination')
          Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_move')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_move', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_move')).bindTips(tr('admin_move')).enabled(this.writeAllowed() && !!this.workspace.selectedMoveMachine && !!this.workspace.selectedMoveDestination)
            .onClick(() => { Haptics.tap(); this.confirmMoveMachine(); }).id('admin.manager.move')
        } else Text(tr('admin_no_machine_move'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary).width('100%')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder private launcherEditorContent() {
    Column({ space: Tokens.gap }) {
      TextInput({ text: this.workspace.formText('name'), placeholder: tr('admin_launcher_name') }).enabled(this.workspace.launcherNew)
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.ink)
        .placeholderColor(Colors.secondary)
        .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusControl)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .constraintSize({ minHeight: Tokens.controlTouch })
        .onChange((value: string) => this.workspace.setForm('name', value)).id('admin.launcher.edit.name')
      TextInput({ text: this.workspace.formText('display_name'), placeholder: tr('admin_launcher_display_name') })
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.ink)
        .placeholderColor(Colors.secondary)
        .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusControl)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .constraintSize({ minHeight: Tokens.controlTouch })
        .onChange((value: string) => this.workspace.setForm('display_name', value)).id('admin.launcher.edit.display_name')
      Select(this.options(LAUNCHER_KINDS)).attributeModifier(SelectStyles.inline).selected(LAUNCHER_KINDS.indexOf(this.workspace.formText('kind', 'api')))
        .value(this.selectedOptionValue(LAUNCHER_KINDS, LAUNCHER_KINDS.indexOf(this.workspace.formText('kind', 'api'))))
        .constraintSize({ maxWidth: '100%' })
        .onSelect((index: number) => this.workspace.setForm('kind', LAUNCHER_KINDS[index] || 'api')).id('admin.launcher.edit.kind')
      Column({ space: Tokens.gap }) {
        Select(this.options(this.launcherAPIs())).attributeModifier(SelectStyles.inline).selected(this.launcherAPIs().indexOf(this.workspace.formText('api', 'messages')))
          .value(this.selectedOptionValue(this.launcherAPIs(), this.launcherAPIs().indexOf(this.workspace.formText('api', 'messages'))))
          .constraintSize({ maxWidth: '100%' })
          .onSelect((index: number) => this.workspace.setForm('api', this.launcherAPIs()[index] || 'messages')).id('admin.launcher.edit.api')
        TextInput({ text: this.workspace.formText('base_url'), placeholder: tr('admin_launcher_base_url') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .fontFeature(Tokens.tabularNumerals)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((value: string) => this.workspace.setForm('base_url', value)).id('admin.launcher.edit.base_url')
        TextInput({ text: this.workspace.formText('model'), placeholder: tr('admin_launcher_model') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .fontFeature(Tokens.tabularNumerals)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((value: string) => this.workspace.setForm('model', value)).id('admin.launcher.edit.model')
        Select(this.options(LAUNCHER_AUTHS)).attributeModifier(SelectStyles.inline).selected(LAUNCHER_AUTHS.indexOf(this.workspace.formText('auth', 'api_key')))
          .value(this.selectedOptionValue(LAUNCHER_AUTHS, LAUNCHER_AUTHS.indexOf(this.workspace.formText('auth', 'api_key'))))
          .constraintSize({ maxWidth: '100%' })
          .onSelect((index: number) => this.workspace.setForm('auth', LAUNCHER_AUTHS[index] || 'api_key')).id('admin.launcher.edit.auth')
        TextInput({ text: this.workspace.launcherSecretDraft, placeholder: tr(this.workspace.launcherNew ? 'admin_launcher_key' : 'admin_launcher_replace_key') })
          .type(InputType.Password).showPasswordIcon(false)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .onChange((value: string) => this.workspace.setLauncherSecretDraft(value)).id('admin.launcher.edit.key')
      }.width('100%')
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.gap) } }) {
        Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('cancel')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('cancel', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('cancel')).bindTips(tr('cancel')).enabled(!this.workspace.saving)
          .onClick(() => { Haptics.tap(); this.workspace.cancelLauncherEdit(); }).id('admin.launcher.edit.cancel')
        Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_save')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_save', true)]) }.attributeModifier(ButtonStyles.iconPrimary).accessibilityText(tr('admin_save')).bindTips(tr('admin_save')).enabled(this.launcherSaveAllowed())
          .onClick(() => { Haptics.tap(); this.saveLauncher(); }).id('admin.launcher.edit.save')
      }.width('100%')
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder private launcherSummary() {
    if (this.workspace.selectedLauncher) {
      Text(Wire.text(this.currentLauncher(), 'display_name', Wire.text(this.currentLauncher(), 'name')))
        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .fontWeight(FontWeight.Medium).fontColor(Colors.ink).width('100%')
      Text(Wire.text(this.currentLauncher(), 'source') + ' · ' + Wire.text(this.currentLauncher(), 'kind', Wire.text(this.currentLauncher(), 'agent')))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.secondary).width('100%')
      if (Wire.text(this.currentLauncher(), 'base_url')) Text(Wire.text(this.currentLauncher(), 'base_url'))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontFeature(Tokens.tabularNumerals)
        .fontColor(Colors.ink).width('100%')
      if (Wire.text(this.currentLauncher(), 'model')) Text(tr('admin_launcher_model') + ': ' + Wire.text(this.currentLauncher(), 'model'))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontFeature(Tokens.tabularNumerals)
        .fontColor(Colors.ink).width('100%')
      Text(tr(Wire.bool(this.currentLauncher(), 'has_key') ? 'admin_launcher_key_present' : 'admin_launcher_key_missing'))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.secondary).width('100%')
      if (Wire.strings(this.currentLauncher(), 'machines').length) Text(tr('admin_machines') + ': ' + Wire.strings(this.currentLauncher(), 'machines').join(', '))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.ink).width('100%')
      if (Wire.strings(this.currentLauncher(), 'stale').length) Text(tr('admin_launcher_stale') + ': ' + Wire.strings(this.currentLauncher(), 'stale').join(', '))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.danger).width('100%')
      if (Object.keys(this.workspace.launcherDetail).length) {
        if (Wire.bool(this.workspace.launcherDetail, 'has_headers')) Text(tr('admin_launcher_headers_present'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary).width('100%')
        if (Wire.bool(this.workspace.launcherDetail, 'has_env')) Text(tr('admin_launcher_env_present'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary).width('100%')
        if (Wire.rows(this.workspace.launcherDetail, 'models').length) Text(tr('admin_launcher_models') + ': ' + Wire.rows(this.workspace.launcherDetail, 'models').map((item: Record<string, Object>) => Wire.text(item, 'id', Wire.text(item, 'name'))).join(', '))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.ink).width('100%')
      }
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.gap) } }) {
        Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_launcher_check')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_launcher_check', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_launcher_check')).bindTips(tr('admin_launcher_check')).enabled(this.writeAllowed())
          .onClick(() => { Haptics.tap(); this.confirmLauncherCheck(); }).id('admin.launcher.check')
        if (Wire.text(this.currentLauncher(), 'source') === 'persona') Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_edit')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_edit', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_edit')).bindTips(tr('admin_edit')).enabled(this.writeAllowed())
          .onClick(() => { Haptics.tap(); this.beginLauncher(false); }).id('admin.launcher.edit')
        Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('delete')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('delete', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('delete')).bindTips(tr('delete')).enabled(this.writeAllowed())
          .onClick(() => { Haptics.tap(); this.confirmDeleteLauncher(this.currentLauncher()); }).id('admin.launcher.delete')
      }.width('100%')
      if (Object.keys(this.workspace.healthResult).length) {
        Text(tr(Wire.bool(this.workspace.healthResult, 'ok') ? 'admin_check_ok' : 'admin_check_failed') + ' · ' + Wire.text(this.workspace.healthResult, 'model') + ' · ' + Wire.text(this.workspace.healthResult, 'error'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Wire.bool(this.workspace.healthResult, 'ok') ? Colors.positive : Colors.danger).width('100%')
      }
    } else Text(tr('admin_launcher_select'))
      .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('secondary'))
      .maxFontScale(Tokens.typeMaxScale('secondary'))
      .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
      .fontColor(Colors.secondary).width('100%')
  }

  @Builder private launcherContent() {
    Column({ space: Tokens.section }) {
      ModelLaunchersDirectory({
        model: this.model,
        workspace: this.workspace,
        onRefresh: () => { this.workspace.refresh().catch(() => undefined); }
      })

      Column({ space: Tokens.gap }) {
        if (this.workspace.launchers.length) Select(this.options(this.launcherLabels())).attributeModifier(SelectStyles.inline).selected(this.launcherIndex())
          .value(this.selectedOptionValue(this.launcherLabels(), this.launcherIndex()))
          .constraintSize({ maxWidth: '100%' })
          .onSelect((index: number) => this.selectLauncher(index)).id('admin.launcher.select')
        Row({ space: Tokens.gap }) {
          Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_new_launcher')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_new_launcher', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_new_launcher')).bindTips(tr('admin_new_launcher')).onClick(() => { Haptics.tap(); this.beginLauncher(true); }).id('admin.launcher.new')
        }.width('100%')
        if (this.workspace.launcherEditor) this.launcherEditorContent()
        else this.launcherSummary()
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))

      Column({ space: Tokens.gap }) {
        this.title('admin_launcher_import')
        Select(this.machineSelectOptions()).attributeModifier(SelectStyles.inline).selected(this.machineIndex()).value(this.machineSelectValue()).enabled(this.machineChoices().length > 0)
          .constraintSize({ maxWidth: '100%' })
          .onSelect((index: number) => this.chooseMachine(index)).id('admin.launcher.import_machine')
        Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_load_import')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_load_import', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_load_import')).bindTips(tr('admin_load_import')).enabled(!!this.workspace.selectedMachine && !this.workspace.loading)
          .onClick(() => { Haptics.tap(); this.loadImporter(); }).id('admin.launcher.import_load')
        ForEach(Wire.rows(this.workspace.importer, 'providers'), (item: Record<string, Object>) => {
          Row({ space: Tokens.gap }) {
            Toggle({ type: ToggleType.Checkbox, isOn: this.workspace.importerSelection.includes(Wire.text(item, 'name')) })
              .enabled(this.writeAllowed()).onChange((checked: boolean) => { Haptics.selection(); this.workspace.selectImport(Wire.text(item, 'name'), checked); })
            Text(Wire.text(item, 'name') + (Wire.bool(item, 'has_key') ? ' · ' + tr('admin_launcher_key_present') : '')).layoutWeight(1)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
          }.width('100%').constraintSize({ minHeight: Tokens.touch })
        }, (item: Record<string, Object>) => Wire.text(item, 'name'))
        if (this.workspace.importerSelection.length) Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_import_selected')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_import_selected', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_import_selected')).bindTips(tr('admin_import_selected'))
          .enabled(this.writeAllowed() && this.workspace.importerMachine === this.workspace.selectedMachine)
          .onClick(() => { Haptics.tap(); this.confirmImportLaunchers(); }).id('admin.launcher.import_commit')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))

      Column({ space: Tokens.gap }) {
        this.title('admin_launcher_presets')
        if (this.workspace.presets.length) ForEach(this.workspace.presets, (preset: Record<string, Object>) => {
          Button({ type: ButtonType.Normal }) { Row({ space: Tokens.inset }) { Text(Wire.text(preset, 'name', Wire.text(preset, 'id'))).fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab)).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).fontColor(Colors.ink).layoutWeight(1); SymbolGlyph($r('sys.symbol.chevron_right')).fontSize('14vp').fontColor([Colors.secondary]) }.width('100%').constraintSize({ minHeight: Tokens.touch }) }.buttonStyle(ButtonStyleMode.TEXTUAL).backgroundColor(Color.Transparent).padding({ left: Tokens.page, right: Tokens.page }).width('100%').constraintSize({ minHeight: Tokens.touch }).enabled(this.writeAllowed())
            .onClick(() => { Haptics.tap(); this.confirmAddPreset(preset); }).id('admin.launcher.preset.' + Wire.text(preset, 'id'))
        }, (preset: Record<string, Object>) => Wire.text(preset, 'id'))
        else Text(tr('admin_launcher_presets_empty'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary).width('100%')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))

      Column({ space: Tokens.gap }) {
        this.title('admin_launcher_health')
        Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_health_check')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_health_check', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_health_check')).bindTips(tr('admin_health_check')).enabled(this.writeAllowed())
          .onClick(() => { Haptics.tap(); this.confirmHealthCheck(); }).id('admin.launcher.health_check')
        ForEach(this.workspace.healthRecords, (record: Record<string, Object>) => {
          Column({ space: Tokens.fine }) {
            Text(Wire.text(record, 'launcher') + ' · ' + Wire.text(record, 'machine'))
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontWeight(FontWeight.Medium).fontColor(Colors.ink).width('100%')
            Text(Wire.text(record, 'state') + ' · ' + Wire.text(record, 'error', Wire.text(record, 'checked_at')))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Wire.text(record, 'state') === 'healthy' ? Colors.secondary : Colors.danger).width('100%')
          }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.inset)
            .backgroundColor(Colors.control).borderRadius(Tokens.radiusCard)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusCard })
        }, (record: Record<string, Object>) => Wire.text(record, 'machine') + ':' + Wire.text(record, 'launcher'))
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder private engineContent() {
    Column({ space: Tokens.section }) {
      Column({ space: Tokens.gap }) {
        Select(this.machineSelectOptions()).attributeModifier(SelectStyles.inline).selected(this.machineIndex()).value(this.machineSelectValue()).enabled(this.machineChoices().length > 0)
          .constraintSize({ maxWidth: '100%' })
          .onSelect((index: number) => this.chooseMachine(index)).id('admin.engine.machine')
        if (this.workspace.selectedMachine && Object.keys(this.workspace.machineData).length) {
          Text((this.workspace.machineName(this.workspace.selectedMachine) || this.workspace.selectedMachine) + ' · ' + Wire.text(this.workspace.machineData, 'manager', this.model.profile.manager))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary).width('100%')
          if (this.workspace.engineSetsSupported()) {
            ForEach(this.workspace.engineOptions().concat(['none']), (id: string) => {
              Row({ space: Tokens.gap }) {
                Toggle({ type: ToggleType.Checkbox, isOn: id === 'none' ? this.workspace.selectedEngineHosts.length === 0 : this.workspace.selectedEngineHosts.includes(id) })
                  .onChange((checked: boolean) => { Haptics.selection(); this.workspace.selectEngineHost(id, checked); }).id('admin.engine.option.' + id)
                Text(this.engineLabel(id)).layoutWeight(1)
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontColor(Colors.ink)
              }.width('100%').constraintSize({ minHeight: Tokens.touch })
            }, (id: string) => id)
            if (this.workspace.selectedEngineHosts.length) {
              Text(tr('admin_engine_default'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.secondary).width('100%')

              Select(this.options(this.engineDefaultLabels())).attributeModifier(SelectStyles.inline).selected(this.engineDefaultIndex())
                .value(this.selectedOptionValue(this.engineDefaultLabels(), this.engineDefaultIndex()))
                .constraintSize({ maxWidth: '100%' })
                .onSelect((index: number) => this.workspace.selectEngineDefault(this.workspace.selectedEngineHosts[index] || '')).id('admin.engine.default')
            } else Text(tr('admin_engine_no_default'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary).width('100%')
          } else {

            Select(this.options(this.legacyEngineLabels())).attributeModifier(SelectStyles.inline).selected(this.legacyEngineIndex())
              .value(this.selectedOptionValue(this.legacyEngineLabels(), this.legacyEngineIndex()))
              .constraintSize({ maxWidth: '100%' })
              .onSelect((index: number) => this.workspace.chooseLegacyEngine(this.workspace.engineOptions()[index] || 'herdr')).id('admin.engine.legacy')
          }
          if (Wire.bool(this.workspace.machineData, 'engine_sets_unsupported')) Text(tr('admin_engine_sets_unsupported'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.danger).width('100%')
          Row({ space: Tokens.gap }) {
            Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_save')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_save', true)]) }.attributeModifier(ButtonStyles.iconPrimary).accessibilityText(tr('admin_save')).bindTips(tr('admin_save')).enabled(this.writeAllowed() && this.machineChoices().length > 0)
              .onClick(() => { Haptics.tap(); this.confirmEngineSave(); }).id('admin.engine.save')
            if (this.workspace.selectedMachine) {
              Button(tr('codex_dirs_manage')).attributeModifier(ButtonStyles.secondary)
                .constraintSize({ minHeight: Tokens.touch })
                .onClick(() => {
                  Haptics.tap();
                  this.codexDirsSheetOpen = true;
                })
                .id('admin.engine.codex_dirs')
            }
          }.width('100%')
        } else if (!this.workspace.loading) Text(tr('admin_machine_unavailable'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary).width('100%')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder private nodeUpdateContent() {
    Column({ space: Tokens.section }) {
      Column({ space: Tokens.gap }) {
        Select(this.machineSelectOptions()).attributeModifier(SelectStyles.inline).selected(this.machineIndex()).value(this.machineSelectValue()).enabled(this.machineChoices().length > 0)
          .constraintSize({ maxWidth: '100%' })
          .onSelect((index: number) => this.chooseMachine(index)).id('admin.node_update.machine')
        if (this.workspace.selectedMachine && Object.keys(this.workspace.machineData).length) {
          Text((this.workspace.machineName(this.workspace.selectedMachine) || this.workspace.selectedMachine) + ' · ' + this.workspace.selectedMachine)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontWeight(FontWeight.Medium).fontColor(Colors.ink).width('100%')
          Text(tr('admin_node_version') + ': ' + Wire.text(this.workspace.machineData, 'node_version', tr('unknown')))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.ink).width('100%')
          if (Wire.bool(this.workspace.machineData, 'node_mismatch')) Text(tr('admin_node_mismatch'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.danger).width('100%')
          if (Wire.bool(this.workspace.machineData, 'deploying')) Text(tr('admin_node_deploying') + ' · ' + Wire.text(this.workspace.machineData, 'deploy_phase'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink).width('100%')
          if (Wire.text(this.workspace.machineData, 'deploy_error')) Text(Wire.text(this.workspace.machineData, 'deploy_error'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.danger).width('100%')
          if (!Wire.bool(this.workspace.machineData, 'can_deploy')) Text(Wire.text(this.workspace.machineData, 'deploy_reason', tr('admin_node_cannot_deploy')))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary).width('100%')
          Button({ type: ButtonType.Circle }) { if (IconActions.busy(Wire.bool(this.workspace.machineData, 'deploying') || this.workspace.writeState === 'running' ? 'admin_node_deploying' : 'admin_redeploy')) LoadingProgress().width(Tokens.symbol).height(Tokens.symbol).color(Colors.link); else SymbolGlyph(IconActions.symbol(Wire.bool(this.workspace.machineData, 'deploying') || this.workspace.writeState === 'running' ? 'admin_node_deploying' : 'admin_redeploy')).fontSize(Tokens.symbolFont).fontColor([IconActions.color(Wire.bool(this.workspace.machineData, 'deploying') || this.workspace.writeState === 'running' ? 'admin_node_deploying' : 'admin_redeploy', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr(Wire.bool(this.workspace.machineData, 'deploying') || this.workspace.writeState === 'running' ? 'admin_node_deploying' : 'admin_redeploy')).bindTips(tr(Wire.bool(this.workspace.machineData, 'deploying') || this.workspace.writeState === 'running' ? 'admin_node_deploying' : 'admin_redeploy')).enabled(this.writeAllowed() && Wire.bool(this.workspace.machineData, 'can_deploy') && !Wire.bool(this.workspace.machineData, 'deploying'))
            .onClick(() => { Haptics.tap(); this.confirmNodeDeploy(); }).id('admin.node_update.deploy')
        } else if (!this.workspace.loading) Text(tr('admin_machine_unavailable'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary).width('100%')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder private hubUpdateContent() {
    Column({ space: Tokens.section }) {
      Column({ space: Tokens.gap }) {
        if (Object.keys(this.workspace.hubUpdate).length) {
          Text(tr('admin_hub_version') + ': ' + Wire.text(this.workspace.hubUpdate, 'version') + ' · ' + (Wire.text(this.workspace.hubUpdate, 'version').startsWith('web-dev-') ? 'web-dev' : Wire.text(this.workspace.hubUpdate, 'channel')))
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.ink).width('100%')
          if (parseHubDevelopment(this.workspace.hubUpdate)?.branch || parseHubDevelopment(this.workspace.hubUpdate)?.currentCommit) {
            Text([
              parseHubDevelopment(this.workspace.hubUpdate)?.branch || '',
              hubShortCommit(parseHubDevelopment(this.workspace.hubUpdate)?.currentCommit || ''),
              parseHubDevelopment(this.workspace.hubUpdate)?.currentUpdatedAt || ''
            ].filter((s: string) => !!s).join(' · '))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary).width('100%')
              .id('admin.hub_update.dev_meta')
          }
          if (parseHubDevelopmentProgress(this.workspace.hubUpdate)) {
            Column({ space: Tokens.spaceXs }) {
              Row({ space: Tokens.spaceS }) {
                Text(parseHubDevelopmentProgress(this.workspace.hubUpdate)!.phase || tr('admin_hub_state_' + Wire.text(this.workspace.hubUpdate, 'state', 'idle')))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
                if (parseHubDevelopmentProgress(this.workspace.hubUpdate)!.stepTotal > 0) {
                  Text(String(parseHubDevelopmentProgress(this.workspace.hubUpdate)!.stepIndex) + '/' + String(parseHubDevelopmentProgress(this.workspace.hubUpdate)!.stepTotal))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontFeature(Tokens.tabularNumerals)
                    .fontColor(Colors.secondary)
                }
              }.width('100%')
              if (parseHubDevelopmentProgress(this.workspace.hubUpdate)!.step) {
                Text(parseHubDevelopmentProgress(this.workspace.hubUpdate)!.step)
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.secondary)
                  .width('100%')
              }
              if (parseHubDevelopmentProgress(this.workspace.hubUpdate)!.percent !== undefined) {
                Progress({ value: parseHubDevelopmentProgress(this.workspace.hubUpdate)!.percent!, total: 100, type: ProgressType.Linear })
                  .width('100%')
                  .color(Colors.link)
              }
              if (this.hubDevProgressText(parseHubDevelopmentProgress(this.workspace.hubUpdate)!)) {
                Text(this.hubDevProgressText(parseHubDevelopmentProgress(this.workspace.hubUpdate)!))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontColor(Colors.secondary)
                  .width('100%')
              }
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusControl)
            .id('admin.hub_update.dev_progress')
          } else {
            Text(tr('admin_hub_state') + ': ' + tr('admin_hub_state_' + Wire.text(this.workspace.hubUpdate, 'state', 'idle')) + ' · ' + Wire.text(this.workspace.hubUpdate, 'progress'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary).width('100%')
          }
          if (Wire.bool(this.workspace.hubUpdate, 'can_cancel')) {
            Button(tr(this.cancellingHubUpdate ? 'hub_update_cancelling' : 'hub_update_cancel'), { type: ButtonType.Capsule })
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.dangerWash)
              .fontColor(Colors.danger)
              .enabled(!this.cancellingHubUpdate && this.writeAllowed())
              .onClick(() => { void this.cancelHubUpdate(); })
              .id('admin.hub_update.cancel')
          }
          if (Wire.text(this.workspace.hubUpdate, 'last_check')) Text(tr('admin_last_check') + ': ' + Wire.text(this.workspace.hubUpdate, 'last_check'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary).width('100%')
          if (Object.keys(Wire.object(this.workspace.hubUpdate, 'latest')).length) {
            Text(tr('admin_latest_version') + ': ' + Wire.text(Wire.object(this.workspace.hubUpdate, 'latest'), 'version') + (Wire.bool(Wire.object(this.workspace.hubUpdate, 'latest'), 'newer') ? ' · ' + tr('admin_update_available') : ''))
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontFeature(Tokens.tabularNumerals)
              .fontWeight(FontWeight.Medium).fontColor(Colors.ink).width('100%')
            if (Wire.text(Wire.object(this.workspace.hubUpdate, 'latest'), 'commit') || Wire.text(Wire.object(this.workspace.hubUpdate, 'latest'), 'branch')) {
              Text([Wire.text(Wire.object(this.workspace.hubUpdate, 'latest'), 'branch'), hubShortCommit(Wire.text(Wire.object(this.workspace.hubUpdate, 'latest'), 'commit'))].filter((s: string) => !!s).join(' · '))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.secondary).width('100%')
            }
            if (Wire.text(Wire.object(this.workspace.hubUpdate, 'latest'), 'notes')) Text(Wire.text(Wire.object(this.workspace.hubUpdate, 'latest'), 'notes'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.ink).width('100%')
              .copyOption(CopyOptions.LocalDevice)
              .id('admin.hub_update.latest.notes')
            if (Wire.text(Wire.object(this.workspace.hubUpdate, 'latest'), 'held')) Text(tr('admin_update_held') + ': ' + Wire.text(Wire.object(this.workspace.hubUpdate, 'latest'), 'held'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.danger).width('100%')
            if (Wire.bool(Wire.object(this.workspace.hubUpdate, 'latest'), 'bad')) Text(tr('admin_update_rolled_back'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.danger).width('100%')
          }
          if (Wire.text(this.workspace.hubUpdate, 'error')) Text(Wire.text(this.workspace.hubUpdate, 'error'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.danger).width('100%')
          if (this.workspace.hubUpgradeDecision().autoPausedForClientCompat) {
            Column({ space: Tokens.spaceXs }) {
              Row({ space: Tokens.spaceS }) {
                SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
                  .fontSize('15vp')
                  .fontColor([Colors.working])
                  .accessibilityLevel('no')
                Text(tr('hub_upgrade_auto_paused_title'))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
              }.width('100%').alignItems(VerticalAlign.Center)
              Text(tr('hub_upgrade_auto_paused_body'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.ink)
                .width('100%')
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.workingWash)
            .borderRadius(Tokens.radiusCard)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.working, radius: Tokens.radiusCard })
            .id('admin.hub_update.auto_paused')
          }
          if (this.workspace.hubUpgradeDecision().hardBlocked) {
            Column({ space: Tokens.spaceXs }) {
              Row({ space: Tokens.spaceS }) {
                SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
                  .fontSize('15vp')
                  .fontColor([Colors.danger])
                  .accessibilityLevel('no')
                Text(tr(this.workspace.hubUpgradeDecision().recoveryBlocked ? 'hub_upgrade_recovery_blocked_title' : 'hub_upgrade_hard_block_title'))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.danger)
                  .layoutWeight(1)
              }.width('100%').alignItems(VerticalAlign.Center)
              Text(this.workspace.hubUpgradeDecision().errorMessage || tr('hub_upgrade_hard_block_body'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.ink)
                .width('100%')
              ForEach(this.workspace.hubUpgradeDecision().checks, (check: HubUpgradeCheckSummary, index: number) => {
                Text('· ' + this.hubUpgradeCheckLabel(check))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .width('100%')
                  .id('admin.hub_update.hard_block.check.' + String(index))
              }, (check: HubUpgradeCheckSummary, index: number) => check.category + ':' + check.code + ':' + String(index))
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.dangerWash)
            .borderRadius(Tokens.radiusCard)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.danger, radius: Tokens.radiusCard })
            .id('admin.hub_update.hard_block')
          } else if (this.workspace.hubUpgradeDecision().risk === 'client_compat_warning') {
            Column({ space: Tokens.spaceS }) {
              Text(tr('hub_upgrade_client_warning_title'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .width('100%')
              Text(tr('hub_upgrade_client_warning_body'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
                .width('100%')
              this.affectedClientsSection(this.workspace.hubUpgradeDecision(), 'admin.hub_update.client_compat')
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.workingWash)
            .borderRadius(Tokens.radiusCard)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.working, radius: Tokens.radiusCard })
            .id('admin.hub_update.client_compat')
          }
          if (this.workspace.hubBusyLabels().length) Text(tr('admin_hub_busy') + ': ' + this.workspace.hubBusyLabels().join(', '))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.ink).width('100%')
          Row({ space: Tokens.gap }) {
            Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('admin_hub_check')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('admin_hub_check', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_hub_check')).bindTips(tr('admin_hub_check')).enabled(this.writeAllowed() && !this.workspace.hubUpdateWorking())
              .onClick(() => { Haptics.tap(); this.confirmHubCheck(); }).id('admin.hub_update.check')
          }.width('100%')
          if (this.workspace.hubUpgradeDecision().canUpdate && Wire.bool(Wire.object(this.workspace.hubUpdate, 'latest'), 'newer') && !this.workspace.hubUpdateWorking()) {
            Row({ space: Tokens.gap }) {
              Button({ type: ButtonType.Circle }) { SymbolGlyph($r('sys.symbol.ellipsis_circle')).fontSize(Tokens.symbolFont).fontColor([Colors.link]) }
                .attributeModifier(ButtonStyles.icon).accessibilityText(tr('admin_hub_update')).enabled(this.writeAllowed())
                .bindMenu(this.hubUpdateMenu).id('admin.hub_update.options')
            }.width('100%')
          } else if (!this.workspace.hubUpgradeDecision().canUpdate && !this.workspace.hubUpgradeDecision().hardBlocked) Text(Wire.text(this.workspace.hubUpdate, 'why_not', tr('admin_hub_cannot_update')))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary).width('100%')
          if (canShowHubUpdateSourcePicker(this.workspace.hubUpdate)) {
            Row({ space: Tokens.gap }) {
              Text(tr('hub_update_source_label')).layoutWeight(1)
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
            }.width('100%')
            Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              ForEach(hubSourceOptions(this.workspace.hubUpdate), (opt: HubSourceOption) => {
                Button(tr(opt.titleKey), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(opt.selected ? Colors.action : Colors.control)
                  .fontColor(opt.selected ? Colors.onAction : (opt.enabled ? Colors.ink : Colors.secondary))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .enabled(opt.enabled && !this.savingHubSource && !this.workspace.hubUpdateWorking() && this.writeAllowed())
                  .onClick(() => { void this.switchHubUpdateSource(opt.source); })
                  .id('admin.hub_update.source.' + opt.source)
              }, (opt: HubSourceOption) => opt.source + ':' + (opt.selected ? '1' : '0') + ':' + (opt.enabled ? '1' : '0'))
            }.width('100%')
            if (parseHubDevelopment(this.workspace.hubUpdate) && !parseHubDevelopment(this.workspace.hubUpdate)!.configured && parseHubDevelopment(this.workspace.hubUpdate)!.why) {
              Text(parseHubDevelopment(this.workspace.hubUpdate)!.why)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
                .width('100%')
                .id('admin.hub_update.source.why')
            }
          }
          Row({ space: Tokens.gap }) {
            Text(tr('admin_auto_update')).layoutWeight(1)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
            Toggle({ type: ToggleType.Switch, isOn: Wire.bool(this.workspace.hubUpdate, 'auto') }).enabled(this.writeAllowed() && !this.workspace.hubUpdateWorking())
              .onChange((value: boolean) => { Haptics.selection(); this.confirmHubSetting('auto', value); }).id('admin.hub_update.auto')
          }.width('100%').constraintSize({ minHeight: Tokens.touch })
          Row({ space: Tokens.gap }) {
            Text(tr('admin_auto_update_nodes')).layoutWeight(1)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
            Toggle({ type: ToggleType.Switch, isOn: Wire.bool(this.workspace.hubUpdate, 'auto_update_nodes') }).enabled(this.writeAllowed() && !this.workspace.hubUpdateWorking())
              .onChange((value: boolean) => { Haptics.selection(); this.confirmHubSetting('auto_update_nodes', value); }).id('admin.hub_update.auto_nodes')
          }.width('100%').constraintSize({ minHeight: Tokens.touch })
          if (Object.keys(this.workspace.hubUpdate).includes('hide_update_notice')) {
            Row({ space: Tokens.gap }) {
              Text(tr('admin_hide_update_notice')).layoutWeight(1)
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
              Toggle({ type: ToggleType.Switch, isOn: Wire.bool(this.workspace.hubUpdate, 'hide_update_notice') }).enabled(this.writeAllowed())
                .onChange((value: boolean) => { Haptics.selection(); this.confirmHubSetting('hide_update_notice', value); }).id('admin.hub_update.hide_notice')
            }.width('100%').constraintSize({ minHeight: Tokens.touch })
          }
        } else if (!this.workspace.loading) {
          Column({ space: Tokens.gap }) {
            Text(this.workspace.unsupported ? tr('admin_unsupported') : tr('admin_hub_no_status'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary).width('100%')
            Button(tr('retry'), { buttonStyle: ButtonStyleMode.TEXTUAL })
              .constraintSize({ minHeight: Tokens.controlBar })
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontColor(Colors.link)
              .onClick(() => { Haptics.tap(); this.workspace.refresh().catch(() => undefined); })
              .id('admin.hub_update.retry')
          }.width('100%').alignItems(HorizontalAlign.Start)
        }
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))

      Column({ space: Tokens.gap }) {
        this.title('admin_hub_update_history')
        if (this.workspace.updateHistoryUnsupported) Text(tr('admin_history_unsupported'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary).width('100%')
        else if (this.workspace.updateHistory.length) ForEach(this.workspace.updateHistory, (record: Record<string, Object>) => {
          Column({ space: Tokens.fine }) {
            Row({ space: Tokens.spaceXs }) {
              Text(Wire.text(record, 'result', Wire.text(record, 'state')) + (Wire.bool(record, 'auto') ? ' · ' + tr('admin_auto_update') : ''))
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontWeight(FontWeight.Medium).fontColor(Colors.ink).layoutWeight(1)
              if (Wire.text(record, 'source')) {
                Text(Wire.text(record, 'source'))
                  .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('badge'))
                  .maxFontScale(Tokens.typeMaxScale('badge'))
                  .fontColor(Colors.secondary)
                  .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 2, bottom: 2 })
                  .backgroundColor(Colors.surface)
                  .borderRadius(Tokens.radiusCapsule)
              }
            }.width('100%')
            Text(Wire.text(record, 'from_version') + ' → ' + Wire.text(record, 'to_version') + (Wire.text(record, 'commit') ? ' · ' + hubShortCommit(Wire.text(record, 'commit')) : '') + ' · ' + Wire.text(record, 'ended', Wire.text(record, 'started')))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary).width('100%')
            if (Wire.text(record, 'reason')) Text(Wire.text(record, 'reason'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.ink).width('100%')
          }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.inset)
            .backgroundColor(Colors.control).borderRadius(Tokens.radiusCard)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusCard })
        }, (record: Record<string, Object>, index: number) => Wire.text(record, 'id', Wire.text(record, 'started') + ':' + String(index)))
        else if (!this.workspace.loading) Text(tr('admin_history_empty'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary).width('100%')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder private codexDirsSheet() {
    BlockedCodexDirsSheet({
      model: this.model,
      machineId: this.workspace.selectedMachine || this.model.mainMachineId,
      machineLabel: this.workspace.machineName(this.workspace.selectedMachine) || this.workspace.selectedMachine,
      canEdit: this.writeAllowed(),
      onClose: () => { this.codexDirsSheetOpen = false; },
      onUpdated: () => { void this.workspace.refresh(); }
    })
  }

  build(): void {
    Stack() {
      Scroll() {
        Column({ space: Tokens.section }) {
          if (this.workspace.saving || this.workspace.loading) LoadingProgress().width(Tokens.touch).height(Tokens.touch)
          this.feedback()
          if (this.page === 'assistant') this.assistantContent()
          else if (this.page === 'memory') this.memoryContent()
          else if (this.page === 'managers' && this.createManagerOnly) this.createManagerForm()
          else if (this.page === 'managers') this.managersContent()
          else if (this.page === 'launchers') this.launcherContent()
          else if (this.page === 'engine') this.engineContent()
          else if (this.page === 'node_update') this.nodeUpdateContent()
          else if (this.page === 'hub_update') this.hubUpdateContent()
          else Text(tr('admin_unsupported'))
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .width('100%')
        }.padding(Tokens.page).width('100%').alignItems(HorizontalAlign.Start)
      }.width('100%').height('100%')
        .bindSheet($$this.cardSheetOpen, this.memoryCardSheet(), {
          height: SheetSize.LARGE,
          showClose: false,
          dragBar: true,
          backgroundColor: Colors.sheetBackground
        })
      Column() {}.width(0).height(0)
        .bindSheet($$this.codexDirsSheetOpen, this.codexDirsSheet(), {
          height: SheetSize.LARGE,
          showClose: false,
          dragBar: true,
          backgroundColor: Colors.sheetBackground,
          onDisappear: () => { this.codexDirsSheetOpen = false; }
        })
      Column() {}.width(0).height(0)
        .bindSheet($$this.workspace.clientCompatConfirmOpen, this.hubCompatConfirmSheet(), {
          height: SheetSize.LARGE,
          showClose: false,
          dragBar: true,
          backgroundColor: Colors.sheetBackground,
          onDisappear: () => { this.workspace.dismissClientCompatConfirm(); }
        })
    }.width('100%').height('100%')
  }
}
