import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import {
  buildStorageBreadcrumbs,
  buildStorageChildBars,
  classifyStorageUsageError,
  extractStorageReclaimCandidates,
  formatStorageBytes,
  machineCleanupPath,
  offloadInventoryPath,
  offloadJobPath,
  offloadProvidersPath,
  offloadProviderTakes,
  offloadRunPath,
  parseMachineCleanupResult,
  parseOffloadInventory,
  parseOffloadJob,
  parseOffloadProviders,
  parseOffloadRunError,
  parseOffloadRunResult,
  parseStoragePurgeResult,
  parseStorageTrashResult,
  parseStorageUntrashResult,
  parseStorageUsageReport,
  resolveStorageTargetIndex,
  storageCategoryLabelKey,
  storageFixedNameKey,
  storageMachineKey,
  storageNodeFallbackName,
  storageRefusalMessageKey,
  storageTrashPath,
  storageTrashPurgePath,
  storageTrashUndoPath,
  storageUsagePath,
  uniqueStorageMachineIndices
} from '../core/StorageUsageMap';
import type {
  OffloadInventory,
  OffloadItem,
  OffloadJob,
  OffloadProvider,
  OffloadTool,
  StorageBreadcrumb,
  StorageMachineRef,
  StorageReclaimCandidate,
  StorageUsageCategory,
  StorageUsageChildBar,
  StorageUsageErrorInfo,
  StorageUsageNode,
  StorageUsageReport
} from '../core/StorageUsageMap';
import { ClientModel } from '../models/ClientModel';
import { ResourceRow, Wire } from '../models/Wire';
import { HttpFailure } from '../platform/HubTransport';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

const SCAN_POLL_MS = 1000;
const MAX_SCAN_POLLS = 15;
const OFFLOAD_POLL_MS = 1200;

@ComponentV2
export struct StorageUsageSheet {
  @Require @Param model: ClientModel;
  @Param initialMachine: ResourceRow | undefined = undefined;
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private selectedMachineId: string = '';
  @Local private selectedMachineKey: string = '';
  @Local private currentPath: string = '';
  @Local private report: StorageUsageReport | undefined = undefined;
  @Local private loading: boolean = false;
  @Local private pullRefreshing: boolean = false;
  @Local private pressedBarId: string = '';
  @Local private scanning: boolean = false;
  @Local private errorInfo: StorageUsageErrorInfo | undefined = undefined;
  @Local private paneWidth: number = 0;

  @Local private actionBusy: boolean = false;
  @Local private statusBanner: string = '';
  @Local private statusBannerTone: 'info' | 'danger' = 'info';
  @Local private pendingTrashIds: string[] = [];
  @Local private pendingTrashBytes: number = 0;

  @Local private offloadProviders: OffloadProvider[] = [];
  @Local private activeProvider: OffloadProvider | undefined = undefined;
  @Local private offloadInventory: OffloadInventory | undefined = undefined;
  @Local private offloadJobId: string = '';
  @Local private offloadJobProvider: OffloadProvider | undefined = undefined;
  @Local private offloadJob: OffloadJob | undefined = undefined;

  @Computed get isCompact(): boolean { return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth); }

  private mounted: boolean = false;
  private revision: number = 0;
  private pollTimer: number = -1;
  private offloadPollTimer: number = -1;
  private pollCount: number = 0;
  private lastScope: string = '';

  aboutToAppear(): void {
    this.mounted = true;
    this.lastScope = this.model.scope();
    this.syncDefaultMachine();
    if (this.selectedMachineId) {
      void this.loadUsage('', false);
      void this.loadOffloadState(false);
    }
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.revision++;
    this.clearPoll();
    this.clearOffloadPoll();
  }

  @Monitor('model', 'model.connected', 'model.profile', 'initialMachine')
  onContextChanged(): void {
    const scope = this.model.scope();
    if (scope !== this.lastScope) {
      this.lastScope = scope;
      this.report = undefined;
      this.currentPath = '';
      this.errorInfo = undefined;
      this.loading = false;
      this.scanning = false;
      this.pendingTrashIds = [];
      this.pendingTrashBytes = 0;
      this.offloadProviders = [];
      this.activeProvider = undefined;
      this.offloadInventory = undefined;
      this.offloadJobId = '';
      this.offloadJobProvider = undefined;
      this.offloadJob = undefined;
      this.clearOffloadPoll();
    }
    this.syncDefaultMachine();
    if (this.selectedMachineId) {
      void this.loadUsage(this.currentPath, false);
      void this.loadOffloadState(false);
    }
  }

  private clearPoll(): void {
    if (this.pollTimer !== -1) {
      clearTimeout(this.pollTimer);
      this.pollTimer = -1;
    }
  }

  private clearOffloadPoll(): void {
    if (this.offloadPollTimer !== -1) {
      clearTimeout(this.offloadPollTimer);
      this.offloadPollTimer = -1;
    }
  }

  private showBanner(message: string, tone: 'info' | 'danger' = 'info'): void {
    this.statusBanner = message;
    this.statusBannerTone = tone;
  }

  private toRef(row: ResourceRow): StorageMachineRef {
    return {
      id: row.id,
      group: row.group || this.model.profile.id,
      manager: row.manager || '',
      title: row.title || row.id
    };
  }

  private machineOptions(): ResourceRow[] {
    const base = this.model.directoryMachines.length > 0 ? this.model.directoryMachines : this.model.machines;
    const pool = this.initialMachine && !base.some((r: ResourceRow) =>
      storageMachineKey(this.toRef(r)) === storageMachineKey(this.toRef(this.initialMachine!))
    ) ? [this.initialMachine].concat(base) : base;
    const refs = pool.map((r: ResourceRow) => this.toRef(r));
    const indices = uniqueStorageMachineIndices(refs);
    return indices.map((idx: number) => pool[idx]);
  }

  private syncDefaultMachine(): void {
    const options = this.machineOptions();
    const refs = options.map((r: ResourceRow) => this.toRef(r));
    const initRef = this.initialMachine ? this.toRef(this.initialMachine) : undefined;
    const idx = resolveStorageTargetIndex(refs, initRef, this.selectedMachineKey, this.model.mainMachineId);
    if (idx >= 0 && options[idx]) {
      this.selectedMachineId = options[idx].id;
      this.selectedMachineKey = storageMachineKey(refs[idx]);
    } else if (this.initialMachine) {
      this.selectedMachineId = this.initialMachine.id;
      this.selectedMachineKey = storageMachineKey(this.toRef(this.initialMachine));
    } else {
      this.selectedMachineId = '';
      this.selectedMachineKey = '';
    }
  }

  private selectedMachineRow(): ResourceRow | undefined {
    const options = this.machineOptions();
    const byKey = options.find((r: ResourceRow) => storageMachineKey(this.toRef(r)) === this.selectedMachineKey);
    return byKey || this.initialMachine || options.find((r: ResourceRow) => r.id === this.selectedMachineId);
  }

  private selectedMachineName(): string {
    const row = this.selectedMachineRow();
    return row?.title || this.model.machineName(this.selectedMachineId) || this.selectedMachineId;
  }

  private ownerForMachine(): ClientModel {
    const row = this.selectedMachineRow();
    if (!row) return this.model;
    return this.model.directoryOwnerFor(row) || this.model;
  }

  private async loadUsage(path: string, rescan: boolean, isPoll: boolean = false): Promise<void> {
    const machineId = this.selectedMachineId;
    if (!machineId) return;
    this.clearPoll();
    if (!isPoll) {
      this.pollCount = 0;
    }
    const owner = this.ownerForMachine();
    const rev = ++this.revision;
    if (!owner.connected && !owner.demo) {
      this.loading = false;
      this.scanning = false;
      this.errorInfo = classifyStorageUsageError(503, 'machine_offline', tr('offline'));
      return;
    }
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const current = (): boolean => this.mounted && rev === this.revision && owner.owns(generation, scope);
    this.currentPath = path;
    if (!isPoll) {
      this.loading = true;
    }
    this.errorInfo = undefined;
    try {
      const raw = await owner.repo().call(storageUsagePath(machineId, path, rescan, 1500));
      if (!current()) return;
      const parsed = parseStorageUsageReport(raw);
      if (!parsed) {
        this.errorInfo = classifyStorageUsageError(502, 'usage_failed', tr('failed'));
        this.scanning = false;
        return;
      }
      this.report = parsed;
      this.scanning = parsed.state === 'scanning';
      if (this.scanning && this.pollCount < MAX_SCAN_POLLS) {
        this.pollCount++;
        this.pollTimer = setTimeout(() => {
          if (current()) {
            void this.loadUsage(path, false, true);
          }
        }, SCAN_POLL_MS);
      }
    } catch (err) {
      if (!current()) return;
      const status = err instanceof HttpFailure ? err.status : 0;
      const code = err instanceof HttpFailure ? err.code : '';
      this.errorInfo = classifyStorageUsageError(status, code, trError((err as Error).message || 'failed'));
      this.scanning = false;
    } finally {
      if (current()) {
        this.loading = false;
      }
    }
  }

  private async loadOffloadState(refresh: boolean): Promise<void> {
    const machineId = this.selectedMachineId;
    if (!machineId) return;
    const owner = this.ownerForMachine();
    if (!owner.connected && !owner.demo) return;
    try {
      const providersRaw = await owner.repo().call(offloadProvidersPath(machineId));
      if (!this.mounted || machineId !== this.selectedMachineId) return;
      const providers = parseOffloadProviders(providersRaw);
      this.offloadProviders = providers;
      const chosen = providers.find((p: OffloadProvider) => p.key === this.activeProvider?.key) || providers[0];
      this.activeProvider = chosen;
      if (!chosen) {
        this.offloadInventory = undefined;
        return;
      }
      const invRaw = await owner.repo().call(offloadInventoryPath(chosen.extension, chosen.id, machineId, refresh));
      if (!this.mounted || machineId !== this.selectedMachineId) return;
      this.offloadInventory = parseOffloadInventory(invRaw);
    } catch (_) {
      // disk_offload extension point is optional.
    }
  }

  private providerForNode(node: StorageUsageNode): OffloadProvider | undefined {
    if (!node.can_offload || !node.path) return undefined;
    if (this.activeProvider && offloadProviderTakes(this.activeProvider, node.kind)) return this.activeProvider;
    return this.offloadProviders.find((p: OffloadProvider) => offloadProviderTakes(p, node.kind));
  }

  private confirmCleanCache(node: StorageUsageNode): void {
    if (!node.cache_id || this.actionBusy) return;
    const name = this.resolveNodeName(node);
    const inUseNote = node.cache_in_use ? ('\n' + tr('storage_reclaim_cache_in_use')) : '';
    this.getUIContext().showAlertDialog({
      title: tr('storage_reclaim_clean_confirm_title').replace('{name}', name),
      message: tr('storage_reclaim_clean_confirm_body')
        .replace('{size}', formatStorageBytes(node.bytes)) + inUseNote,
      primaryButton: { value: tr('cancel'), action: (): void => {} },
      secondaryButton: {
        value: tr('storage_reclaim_clean_action'),
        action: (): void => { void this.executeCleanCache(node); }
      }
    });
  }

  private async executeCleanCache(node: StorageUsageNode): Promise<void> {
    const machineId = this.selectedMachineId;
    if (!machineId || !node.cache_id || this.actionBusy) return;
    const owner = this.ownerForMachine();
    this.actionBusy = true;
    try {
      const raw = await owner.repo().call(
        machineCleanupPath(machineId),
        'POST',
        Wire.payload(['ids'], [[node.cache_id]])
      );
      if (!this.mounted) return;
      const result = parseMachineCleanupResult(raw);
      Haptics.tap();
      const firstItem = result.items[0];
      if (firstItem && firstItem.status === 'in_use') {
        this.showBanner(tr('storage_reclaim_cache_in_use'), 'danger');
      } else if (firstItem && firstItem.status && firstItem.status !== 'cleaned') {
        this.showBanner(firstItem.error || tr('failed'), 'danger');
      } else {
        this.showBanner(tr('storage_reclaim_cleaned_done').replace('{size}', formatStorageBytes(result.freed_bytes)), 'info');
      }
      void this.loadUsage(this.currentPath, true);
    } catch (err) {
      if (this.mounted) this.showBanner(trError((err as Error).message || 'failed'), 'danger');
    } finally {
      if (this.mounted) this.actionBusy = false;
    }
  }

  private async previewAndConfirmTrash(node: StorageUsageNode): Promise<void> {
    const machineId = this.selectedMachineId;
    if (!machineId || !node.path || this.actionBusy) return;
    const owner = this.ownerForMachine();
    this.actionBusy = true;
    try {
      const dryRaw = await owner.repo().call(
        storageTrashPath(machineId),
        'POST',
        Wire.payload(['paths', 'dry_run'], [[node.path], true])
      );
      if (!this.mounted) return;
      const preview = parseStorageTrashResult(dryRaw);
      const item = preview.items[0];
      if (item && item.status === 'refused') {
        const key = storageRefusalMessageKey(item.refusal);
        this.showBanner(key ? tr(key) : (item.error || tr('storage_refusal_protected')), 'danger');
        return;
      }
      const displayPath = item?.display || node.display || node.path;
      const previewSize = formatStorageBytes(item?.bytes || node.bytes);
      this.getUIContext().showAlertDialog({
        title: tr('storage_reclaim_trash_confirm_title'),
        message: tr('storage_reclaim_trash_confirm_body')
          .replace('{path}', displayPath)
          .replace('{size}', previewSize),
        primaryButton: { value: tr('cancel'), action: (): void => {} },
        secondaryButton: {
          value: tr('storage_reclaim_trash_action'),
          action: (): void => { void this.executeTrash(node.path); }
        }
      });
    } catch (err) {
      if (this.mounted) this.showBanner(trError((err as Error).message || 'failed'), 'danger');
    } finally {
      if (this.mounted) this.actionBusy = false;
    }
  }

  private async executeTrash(targetPath: string): Promise<void> {
    const machineId = this.selectedMachineId;
    if (!machineId || !targetPath || this.actionBusy) return;
    const owner = this.ownerForMachine();
    this.actionBusy = true;
    try {
      const raw = await owner.repo().call(
        storageTrashPath(machineId),
        'POST',
        Wire.payload(['paths', 'confirm'], [[targetPath], true])
      );
      if (!this.mounted) return;
      const result = parseStorageTrashResult(raw);
      if (result.trash_ids.length > 0) {
        this.pendingTrashIds = this.pendingTrashIds.concat(result.trash_ids);
        this.pendingTrashBytes += result.pending_bytes;
        Haptics.tap();
        this.showBanner(tr('storage_reclaim_trashed_done').replace('{size}', formatStorageBytes(result.pending_bytes)), 'info');
        void this.loadUsage(this.currentPath, true);
      } else {
        const refused = result.items.find((i) => i.status === 'refused' || i.status === 'failed');
        const refusalKey = refused?.refusal ? storageRefusalMessageKey(refused.refusal) : '';
        this.showBanner(refusalKey ? tr(refusalKey) : (refused?.error || tr('storage_refusal_protected')), 'danger');
      }
    } catch (err) {
      if (this.mounted) this.showBanner(trError((err as Error).message || 'failed'), 'danger');
    } finally {
      if (this.mounted) this.actionBusy = false;
    }
  }

  private async executeUndoTrash(): Promise<void> {
    const machineId = this.selectedMachineId;
    if (!machineId || this.pendingTrashIds.length === 0 || this.actionBusy) return;
    const owner = this.ownerForMachine();
    this.actionBusy = true;
    try {
      const raw = await owner.repo().call(
        storageTrashUndoPath(machineId),
        'POST',
        Wire.payload(['trash_ids'], [this.pendingTrashIds])
      );
      if (!this.mounted) return;
      const result = parseStorageUntrashResult(raw);
      this.pendingTrashIds = [];
      this.pendingTrashBytes = 0;
      Haptics.tap();
      this.showBanner(tr('storage_reclaim_restored_done').replace('{count}', String(result.restored.length)), 'info');
      void this.loadUsage(this.currentPath, true);
    } catch (err) {
      if (this.mounted) this.showBanner(trError((err as Error).message || 'failed'), 'danger');
    } finally {
      if (this.mounted) this.actionBusy = false;
    }
  }

  private confirmPurgeTrash(): void {
    if (this.pendingTrashIds.length === 0 || this.actionBusy) return;
    this.getUIContext().showAlertDialog({
      title: tr('storage_reclaim_purge_confirm_title'),
      message: tr('storage_reclaim_purge_confirm_body')
        .replace('{count}', String(this.pendingTrashIds.length))
        .replace('{size}', formatStorageBytes(this.pendingTrashBytes)),
      primaryButton: { value: tr('cancel'), action: (): void => {} },
      secondaryButton: {
        value: tr('storage_reclaim_purge_action'),
        action: (): void => { void this.executePurgeTrash(); }
      }
    });
  }

  private async executePurgeTrash(): Promise<void> {
    const machineId = this.selectedMachineId;
    if (!machineId || this.pendingTrashIds.length === 0 || this.actionBusy) return;
    const owner = this.ownerForMachine();
    this.actionBusy = true;
    try {
      const raw = await owner.repo().call(
        storageTrashPurgePath(machineId),
        'POST',
        Wire.payload(['trash_ids', 'confirm'], [this.pendingTrashIds, true])
      );
      if (!this.mounted) return;
      const result = parseStoragePurgeResult(raw);
      this.pendingTrashIds = [];
      this.pendingTrashBytes = 0;
      Haptics.tap();
      if (result.unsupported) {
        this.showBanner(tr('storage_reclaim_purge_unsupported'), 'danger');
      } else {
        this.showBanner(tr('storage_reclaim_purged_done').replace('{size}', formatStorageBytes(result.freed_bytes)), 'info');
      }
      void this.loadUsage(this.currentPath, true);
    } catch (err) {
      if (this.mounted) this.showBanner(trError((err as Error).message || 'failed'), 'danger');
    } finally {
      if (this.mounted) this.actionBusy = false;
    }
  }

  private async previewAndConfirmOffload(node: StorageUsageNode): Promise<void> {
    const provider = this.providerForNode(node);
    const machineId = this.selectedMachineId;
    if (!provider || !machineId || !node.path || this.actionBusy) return;
    const owner = this.ownerForMachine();
    this.actionBusy = true;
    try {
      const body = Wire.payload(['machine', 'action', 'paths', 'dry_run'], [machineId, 'offload', [node.path], true]);
      const raw = await owner.repo().call(
        offloadRunPath(provider.extension, provider.id),
        'POST',
        body
      );
      if (!this.mounted) return;
      const preview = parseOffloadRunResult(raw);
      const blocked = preview.items.find((item) => !item.ok);
      if (blocked) {
        this.showBanner(blocked.reason || tr('storage_offload_refused_generic'), 'danger');
        return;
      }
      this.getUIContext().showAlertDialog({
        title: tr('storage_offload_confirm_title').replace('{provider}', provider.name),
        message: tr('storage_offload_confirm_body')
          .replace('{path}', node.display || node.path)
          .replace('{size}', formatStorageBytes(node.bytes))
          .replace('{provider}', provider.name),
        primaryButton: { value: tr('cancel'), action: (): void => {} },
        secondaryButton: {
          value: tr('storage_offload_action'),
          action: (): void => { void this.executeOffloadRun(provider, 'offload', [node.path], [], false); }
        }
      });
    } catch (err) {
      this.handleOffloadRunFailure(err, provider, 'offload', [node.path], []);
    } finally {
      if (this.mounted) this.actionBusy = false;
    }
  }

  private confirmRestoreOffload(item: OffloadItem): void {
    const provider = this.activeProvider;
    if (!provider || !provider.restore || !item.restorable || this.actionBusy) return;
    this.getUIContext().showAlertDialog({
      title: tr('storage_offload_restore_title'),
      message: tr('storage_offload_restore_body')
        .replace('{name}', item.name)
        .replace('{size}', formatStorageBytes(item.bytes)),
      primaryButton: { value: tr('cancel'), action: (): void => {} },
      secondaryButton: {
        value: tr('storage_offload_restore_action'),
        action: (): void => { void this.executeOffloadRun(provider, 'restore', [], [item.id], false); }
      }
    });
  }

  private handleOffloadRunFailure(
    err: Object,
    provider: OffloadProvider,
    action: 'offload' | 'restore',
    paths: string[],
    items: string[]
  ): void {
    if (!this.mounted) return;
    const status = err instanceof HttpFailure ? err.status : 0;
    const code = err instanceof HttpFailure ? err.code : '';
    const rawBody = err instanceof HttpFailure ? err.rawBody : '';
    const info = parseOffloadRunError(status, code, rawBody, (err as Error).message || '');
    if (info.kind === 'tool_install_required') {
      const tool: OffloadTool | null = info.tool;
      const toolName = tool?.shownName || provider.name;
      const detail = tool?.source || tool?.detail || info.message;
      this.getUIContext().showAlertDialog({
        title: tr('storage_offload_install_title').replace('{tool}', toolName),
        message: detail || tr('storage_offload_install_body').replace('{tool}', toolName),
        primaryButton: { value: tr('cancel'), action: (): void => {} },
        secondaryButton: {
          value: tr('storage_offload_install_confirm'),
          action: (): void => { void this.executeOffloadRun(provider, action, paths, items, true); }
        }
      });
      return;
    }
    if (info.kind === 'offload_refused') {
      const firstReason = info.items[0]?.reason || info.message || tr('storage_offload_refused_generic');
      this.showBanner(firstReason, 'danger');
      return;
    }
    this.showBanner(info.message || tr('failed'), 'danger');
  }

  private async executeOffloadRun(
    provider: OffloadProvider,
    action: 'offload' | 'restore',
    paths: string[],
    items: string[],
    install: boolean
  ): Promise<void> {
    const machineId = this.selectedMachineId;
    if (!machineId || this.actionBusy) return;
    const owner = this.ownerForMachine();
    this.actionBusy = true;
    try {
      const keys: string[] = ['machine', 'action', 'confirm'];
      const vals: Object[] = [machineId, action, true];
      if (action === 'offload') { keys.push('paths'); vals.push(paths); }
      else { keys.push('items'); vals.push(items); }
      if (install) { keys.push('install'); vals.push(true); }
      const raw = await owner.repo().call(
        offloadRunPath(provider.extension, provider.id),
        'POST',
        Wire.payload(keys, vals)
      );
      if (!this.mounted) return;
      const res = parseOffloadRunResult(raw);
      if (res.job) {
        this.offloadJobId = res.job;
        this.offloadJobProvider = provider;
        this.offloadJob = {
          state: 'running',
          phase: 'check',
          done_bytes: 0,
          total_bytes: 0,
          freed_bytes: 0,
          error: '',
          items: [],
          fraction: 0,
          finished: false
        };
        Haptics.tap();
        void this.pollOffloadJob(provider, res.job);
      }
    } catch (err) {
      this.handleOffloadRunFailure(err, provider, action, paths, items);
    } finally {
      if (this.mounted) this.actionBusy = false;
    }
  }

  private async pollOffloadJob(provider: OffloadProvider, jobId: string): Promise<void> {
    this.clearOffloadPoll();
    const machineId = this.selectedMachineId;
    if (!machineId || !jobId) return;
    const owner = this.ownerForMachine();
    try {
      const raw = await owner.repo().call(offloadJobPath(provider.extension, provider.id, jobId, machineId));
      if (!this.mounted || this.offloadJobId !== jobId) return;
      const job = parseOffloadJob(raw);
      this.offloadJob = job;
      if (job.finished) {
        this.offloadJobId = '';
        this.offloadJobProvider = undefined;
        if (job.state === 'done') {
          this.showBanner(tr('storage_offload_job_done').replace('{size}', formatStorageBytes(job.freed_bytes || job.done_bytes)), 'info');
        } else if (job.state === 'canceled') {
          this.showBanner(tr('storage_offload_job_canceled'), 'info');
        } else {
          this.showBanner(job.error || tr('failed'), 'danger');
        }
        void this.loadUsage(this.currentPath, true);
        void this.loadOffloadState(true);
        return;
      }
      this.offloadPollTimer = setTimeout((): void => {
        if (this.mounted && this.offloadJobId === jobId) void this.pollOffloadJob(provider, jobId);
      }, OFFLOAD_POLL_MS);
    } catch (err) {
      if (this.mounted && this.offloadJobId === jobId) {
        this.offloadJobId = '';
        this.offloadJobProvider = undefined;
        this.showBanner(trError((err as Error).message || 'failed'), 'danger');
      }
    }
  }

  private async cancelOffloadJob(): Promise<void> {
    const provider = this.offloadJobProvider || this.activeProvider;
    const jobId = this.offloadJobId;
    const machineId = this.selectedMachineId;
    if (!provider || !jobId || !machineId) return;
    const owner = this.ownerForMachine();
    try {
      const res = await owner.repo().call(
        offloadJobPath(provider.extension, provider.id, jobId, machineId),
        'DELETE',
        {},
        '',
        undefined,
        false,
        undefined,
        true
      );
      if (!this.mounted) return;
      if (Wire.bool(res, 'canceled', false)) {
        this.clearOffloadPoll();
        this.offloadJobId = '';
        this.offloadJobProvider = undefined;
        this.offloadJob = undefined;
        this.showBanner(tr('storage_offload_job_canceled'), 'info');
      } else {
        this.showBanner(tr('storage_offload_cancel_unsupported'), 'danger');
      }
    } catch (err) {
      if (this.mounted) this.showBanner(trError((err as Error).message || 'failed'), 'danger');
    }
  }

  private activateCandidate(c: StorageReclaimCandidate): void {
    Haptics.tap();
    if (c.action === 'clean') this.confirmCleanCache(c.node);
    else if (c.action === 'trash') void this.previewAndConfirmTrash(c.node);
    else void this.previewAndConfirmOffload(c.node);
  }

  private resolveNodeName(node: StorageUsageNode): string {
    const fixedKey = storageFixedNameKey(node);
    if (fixedKey) return tr(fixedKey);
    return storageNodeFallbackName(node, this.selectedMachineName());
  }

  private categoryColor(category: StorageUsageCategory): ResourceColor {
    switch (category) {
      case 'apps': return Colors.ai;
      case 'personal': return Colors.link;
      case 'appdata': return Colors.teal;
      case 'cache': return Colors.working;
      case 'system': return Colors.secondary;
      case 'free': return Colors.positive;
      default: return Colors.tertiary;
    }
  }

  private breadcrumbs(): StorageBreadcrumb[] {
    return buildStorageBreadcrumbs(
      this.selectedMachineName() || tr('storage_map_root'),
      this.currentPath,
      this.report?.home || ''
    );
  }

  private childBars(): StorageUsageChildBar[] {
    if (!this.report) return [];
    return buildStorageChildBars(
      this.report.node,
      this.selectedMachineName(),
      (n: StorageUsageNode) => this.resolveNodeName(n)
    );
  }

  private candidates(): StorageReclaimCandidate[] {
    if (!this.report) return [];
    return extractStorageReclaimCandidates(this.report.node, this.offloadProviders, 5);
  }

  private drillInto(bar: StorageUsageChildBar): void {
    if (!bar.zoomable || !bar.node.path) return;
    Haptics.selection();
    void this.loadUsage(bar.node.path, false);
  }

  private errorText(info: StorageUsageErrorInfo): string {
    const mapped = tr(info.messageKey);
    if (mapped && mapped !== info.messageKey) return mapped;
    return info.rawMessage || tr('failed');
  }

  private nodeSubtitle(node: StorageUsageNode, displayName: string): string {
    const parts: string[] = [];
    const cat = tr(storageCategoryLabelKey(node.category));
    if (cat !== displayName) parts.push(cat);
    if (node.app?.version) parts.push('v' + node.app.version);
    if (node.cache_id && node.cache_in_use) parts.push(tr('storage_reclaim_in_use_badge'));
    if (node.refusal) {
      const refKey = storageRefusalMessageKey(node.refusal);
      if (refKey) parts.push(tr(refKey));
    }
    return parts.join(' · ');
  }

  @Builder machinePicker() {
    if (this.machineOptions().length > 1) {
      Scroll() {
        Row({ space: Tokens.spaceS }) {
          ForEach(this.machineOptions(), (row: ResourceRow) => {
            Button(row.title || row.id, { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .fontSize(Tokens.typeSize('caption', this.isCompact))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(storageMachineKey(this.toRef(row)) === this.selectedMachineKey ? FontWeight.Bold : FontWeight.Medium)
              .fontColor(storageMachineKey(this.toRef(row)) === this.selectedMachineKey ? Colors.link : Colors.secondary)
              .backgroundColor(storageMachineKey(this.toRef(row)) === this.selectedMachineKey ? Colors.needsWash : Colors.control)
              .onClick(() => {
                const nextKey = storageMachineKey(this.toRef(row));
                if (nextKey !== this.selectedMachineKey) {
                  Haptics.selection();
                  this.selectedMachineId = row.id;
                  this.selectedMachineKey = nextKey;
                  this.report = undefined;
                  this.pendingTrashIds = [];
                  this.pendingTrashBytes = 0;
                  this.offloadJobId = '';
                  this.offloadJobProvider = undefined;
                  this.offloadJob = undefined;
                  this.clearOffloadPoll();
                  void this.loadUsage('', false);
                  void this.loadOffloadState(false);
                }
              })
              .id('storage.map.machine.' + row.id)
          }, (row: ResourceRow) => storageMachineKey(this.toRef(row)))
        }
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS })
      }
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)
      .width('100%')
    }
  }

  @Builder breadcrumbBar() {
    Scroll() {
      Row({ space: Tokens.spaceXs }) {
        ForEach(this.breadcrumbs(), (crumb: StorageBreadcrumb, idx: number) => {
          if (idx > 0) {
            SymbolGlyph(Symbols.expand).fontSize('10vp').fontColor([Colors.tertiary])
          }
          Button(crumb.label, { type: ButtonType.Normal })
            .buttonStyle(ButtonStyleMode.TEXTUAL)
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
            .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(crumb.path === this.currentPath ? FontWeight.Bold : FontWeight.Medium)
            .fontColor(crumb.path === this.currentPath ? Colors.ink : Colors.link)
            .backgroundColor(crumb.path === this.currentPath ? Colors.control : Color.Transparent)
            .borderRadius(Tokens.radiusControl)
            .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
            .onClick(() => {
              if (crumb.path !== this.currentPath) {
                Haptics.selection();
                void this.loadUsage(crumb.path, false);
              }
            })
            .id('storage.map.crumb.' + String(idx))
        }, (crumb: StorageBreadcrumb, idx: number) => String(idx) + ':' + crumb.path)
      }
      .alignItems(VerticalAlign.Center)
    }
    .scrollable(ScrollDirection.Horizontal)
    .scrollBar(BarState.Off)
    .align(Alignment.Start)
    .width('100%')
  }

  @Builder trashPendingCard() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        SymbolGlyph($r('sys.symbol.trash')).fontSize('18vp').fontColor([Colors.working])
        Text(tr('storage_reclaim_trash_pending')
          .replace('{count}', String(this.pendingTrashIds.length))
          .replace('{size}', formatStorageBytes(this.pendingTrashBytes)))
          .fontSize(Tokens.typeSize('caption', this.isCompact))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .layoutWeight(1)
      }.width('100%')
      Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
        Button(tr('storage_reclaim_undo_action'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.link).backgroundColor(Colors.needsWash)
          .enabled(!this.actionBusy)
          .id('storage.reclaim.undo')
          .onClick((): void => { void this.executeUndoTrash(); })
        Button(tr('storage_reclaim_purge_action'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger).backgroundColor(Colors.dangerWash)
          .enabled(!this.actionBusy)
          .id('storage.reclaim.purge')
          .onClick((): void => this.confirmPurgeTrash())
      }.width('100%')
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.workingWash)
    .borderRadius(PhoneStyle.cardRadius)
    .id('storage.reclaim.trash_banner')
  }

  @Builder offloadJobCard(job: OffloadJob) {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        LoadingProgress().width(18).height(18).color(Colors.link)
        Text(tr('storage_offload_job_running').replace('{phase}', job.phase || 'upload'))
          .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .layoutWeight(1)
        Button(tr('cancel'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger).backgroundColor(Colors.dangerWash)
          .id('storage.offload.cancel')
          .onClick((): void => { void this.cancelOffloadJob(); })
      }.width('100%')
      Progress({ value: Math.round(job.fraction * 100), total: 100, type: ProgressType.Linear })
        .width('100%').height(6).style({ strokeWidth: 6 }).color(Colors.link).backgroundColor(Colors.control)
      if (job.total_bytes > 0) {
        Text(formatStorageBytes(job.done_bytes) + ' / ' + formatStorageBytes(job.total_bytes))
          .fontSize(Tokens.typeSize('label', this.isCompact))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
      }
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
    .id('storage.offload.job')
  }

  @Builder offloadInventorySection(inv: OffloadInventory, provider: OffloadProvider) {
    Column({ space: Tokens.spaceXs }) {
      PersonaSectionLabel({
        text: tr('storage_offload_cloud_title').replace('{provider}', provider.name),
        trailing: formatStorageBytes(inv.total_bytes)
      })
      Column() {
        ForEach(inv.items, (item: OffloadItem, idx: number) => {
          if (idx > 0) Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
          Row({ space: Tokens.spaceS }) {
            Column({ space: 2 }) {
              Text(item.name)
                .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
              Text(formatStorageBytes(item.bytes) + (item.origin_path ? ' · ' + item.origin_path : ''))
                .fontSize(Tokens.typeSize('label', this.isCompact))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.secondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }.layoutWeight(1).alignItems(HorizontalAlign.Start)
            if (provider.restore && item.restorable) {
              Button(tr('storage_offload_restore_action'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.touch })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.link).backgroundColor(Colors.needsWash)
                .enabled(!this.actionBusy && !this.offloadJobId)
                .id('storage.offload.restore.' + item.id)
                .onClick((): void => this.confirmRestoreOffload(item))
            }
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })
        }, (item: OffloadItem) => item.id + ':' + String(item.bytes) + ':' + String(item.restorable))
      }
      .width('100%')
      .backgroundColor(Colors.sheetCard)
      .borderRadius(PhoneStyle.cardRadius)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
      .clip(true)
    }
    .width('100%')
    .id('storage.offload.inventory')
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('storage_map_title'),
        subtitle: this.selectedMachineName(),
        closeIdentity: 'storage.map.close',
        trailingLabel: this.selectedMachineId ? tr('storage_map_rescan') : '',
        trailingIdentity: 'storage.map.rescan',
        showDivider: true,
        onClose: () => this.onClose(),
        onTrailing: () => {
          if (this.selectedMachineId && !this.loading) {
            Haptics.tap();
            void this.loadUsage(this.currentPath, true);
            void this.loadOffloadState(true);
          }
        }
      })

      this.machinePicker()

      if (!this.selectedMachineId) {
        Column({ space: Tokens.spaceS }) {
          SymbolGlyph($r('sys.symbol.externaldrive')).fontSize('26vp').fontColor([Colors.secondary])
          Text(tr('storage_map_no_machine'))
            .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
        .id('storage.map.empty_machine')
      } else if (this.errorInfo && !this.report) {
        Column({ space: Tokens.spaceS }) {
          Stack({ alignContent: Alignment.Center }) {
            SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill')).fontSize('26vp').fontColor([Colors.danger])
          }
          .width(56)
          .height(56)
          .borderRadius(Tokens.radiusPanel)
          .backgroundColor(Colors.dangerWash)

          Text(this.errorText(this.errorInfo))
            .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink)
            .textAlign(TextAlign.Center)
            .constraintSize({ maxWidth: 320 })

          if (this.errorInfo.retryable) {
            Button(tr('retry'), { type: ButtonType.Capsule })
              .constraintSize({ minWidth: 96, minHeight: Tokens.controlBar })
              .fontSize(Tokens.typeSize('buttonSecondary', this.isCompact))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontColor(Colors.link)
              .backgroundColor(Colors.needsWash)
              .onClick(() => { void this.loadUsage(this.currentPath, false); })
              .id('storage.map.retry')
          }
        }
        .width('100%')
        .layoutWeight(1)
        .padding(Tokens.spaceXl)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
        .id('storage.map.error')
      } else if (this.loading && !this.report) {
        Column() {
          LoadingProgress().width(32).height(32).color(Colors.link)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
        .id('storage.map.loading')
      } else if (this.report) {
        Refresh({ refreshing: $$this.pullRefreshing }) {
        Scroll() {
          Column({ space: Tokens.spaceM }) {
            if (this.breadcrumbs().length > 1) {
              this.breadcrumbBar()
            }

            if (this.statusBanner) {
              Row({ space: Tokens.spaceS }) {
                Text(this.statusBanner)
                  .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(this.statusBannerTone === 'danger' ? Colors.danger : Colors.ink)
                  .layoutWeight(1)
                Button({ type: ButtonType.Circle }) {
                  SymbolGlyph($r('sys.symbol.xmark')).fontSize('12vp').fontColor([Colors.secondary])
                }
                .width(Tokens.touch).height(Tokens.touch).padding(0).backgroundColor(Color.Transparent)
                .accessibilityText(tr('dismiss'))
                .onClick((): void => { this.statusBanner = ''; })
              }
              .width('100%')
              .padding({ left: Tokens.spaceM, right: Tokens.spaceXs, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
              .backgroundColor(this.statusBannerTone === 'danger' ? Colors.dangerWash : Colors.needsWash)
              .borderRadius(PhoneStyle.cardRadius)
              .id('storage.reclaim.banner')
            }

            if (this.pendingTrashIds.length > 0) {
              this.trashPendingCard()
            }

            if (this.offloadJob && !this.offloadJob.finished) {
              this.offloadJobCard(this.offloadJob)
            }

            if (this.scanning) {
              Row({ space: Tokens.spaceS }) {
                LoadingProgress().width(18).height(18).color(Colors.working)
                Text(tr('storage_map_scanning'))
                  .fontSize(Tokens.typeSize('caption', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.working)
                  .layoutWeight(1)
                PersonaStatusPill({ tone: 'working', label: tr('working') })
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.workingWash)
              .borderRadius(PhoneStyle.cardRadius)
              .id('storage.map.scanning')
            }

            if (this.errorInfo) {
              Row({ space: Tokens.spaceS }) {
                Text(this.errorText(this.errorInfo))
                  .fontSize(Tokens.typeSize('caption', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.danger)
                  .layoutWeight(1)
                if (this.errorInfo.retryable) {
                  Button(tr('retry'), { type: ButtonType.Normal })
                    .buttonStyle(ButtonStyleMode.TEXTUAL)
                    .fontSize(Tokens.typeSize('buttonSecondary', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                    .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
                    .fontColor(Colors.link)
                    .onClick(() => { void this.loadUsage(this.currentPath, false); })
                }
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.dangerWash)
              .borderRadius(PhoneStyle.cardRadius)
            }

            if (this.report.volume) {
              Column({ space: Tokens.spaceS }) {
                Row({ space: Tokens.spaceS }) {
                  Text(tr('storage_map_volume_used')
                    .replace('{used}', formatStorageBytes(this.report.volume.used_bytes))
                    .replace('{total}', formatStorageBytes(this.report.volume.total_bytes)))
                    .fontSize(Tokens.typeSize('cardTitle', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.isCompact))
                    .fontFeature(Tokens.tabularNumerals)
                    .fontWeight(600)
                    .fontColor(Colors.ink)
                    .layoutWeight(1)
                  Text(tr('storage_map_volume_free').replace('{free}', formatStorageBytes(this.report.volume.free_bytes)))
                    .fontSize(Tokens.typeSize('caption', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontFeature(Tokens.tabularNumerals)
                    .fontColor(Colors.positive)
                }
                .width('100%')

                Progress({
                  value: Math.min(this.report.volume.total_bytes, this.report.volume.used_bytes),
                  total: Math.max(1, this.report.volume.total_bytes),
                  type: ProgressType.Linear
                })
                  .width('100%')
                  .height(8)
                  .style({ strokeWidth: 8 })
                  .color(Colors.link)
                  .backgroundColor(Colors.control)
              }
              .width('100%')
              .padding(Tokens.spaceL)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(PhoneStyle.cardRadius)
              .border({
                width: PhoneStyle.surfaceEdgeWidth(0.5),
                color: PhoneStyle.cardBorder(this.env.dark),
                radius: PhoneStyle.cardRadius
              })
              .shadow(PhoneStyle.cardElevation(this.env.dark))
              .id('storage.map.volume')
            }

            if (this.candidates().length > 0) {
              Column({ space: Tokens.spaceXs }) {
                PersonaSectionLabel({ text: tr('storage_reclaim_suggestions'), trailing: '' })
                Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                  ForEach(this.candidates(), (c: StorageReclaimCandidate) => {
                    Button(this.resolveNodeName(c.node) + ' · ' + formatStorageBytes(c.node.bytes), { type: ButtonType.Capsule })
                      .constraintSize({ minHeight: Tokens.touch })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                      .fontSize(Tokens.typeSize('caption', this.isCompact))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.working)
                      .backgroundColor(Colors.workingWash)
                      .enabled(!this.actionBusy)
                      .id('storage.reclaim.chip.' + c.id)
                      .onClick((): void => this.activateCandidate(c))
                  }, (c: StorageReclaimCandidate) => c.id + ':' + c.action + ':' + String(c.node.bytes))
                }.width('100%')
              }.width('100%')
            }

            Column({ space: Tokens.spaceXs }) {
              PersonaSectionLabel({
                text: this.resolveNodeName(this.report.node),
                trailing: formatStorageBytes(this.report.node.bytes)
              })

              Column() {
                if (this.childBars().length === 0) {
                  Text(tr('storage_map_empty_folder'))
                    .fontSize(Tokens.typeSize('secondary', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontColor(Colors.secondary)
                    .width('100%')
                    .padding(Tokens.spaceL)
                } else {
                  ForEach(this.childBars(), (bar: StorageUsageChildBar, idx: number) => {
                    if (idx > 0) Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                    Column({ space: 0 }) {
                      Button({ type: ButtonType.Normal }) {
                        Column({ space: Tokens.spaceXs }) {
                          Row({ space: Tokens.spaceS }) {
                            Circle().width(8).height(8).fill(this.categoryColor(bar.node.category)).flexShrink(0)
                            Column({ space: Tokens.spaceXxs }) {
                              Text(bar.displayName)
                                .fontSize(Tokens.typeSize('bodyUi', this.isCompact))
                                .minFontScale(Tokens.typeMinScale('bodyUi'))
                                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                                .fontWeight(FontWeight.Medium)
                                .fontColor(Colors.ink)
                                .maxLines(1)
                                .textOverflow({ overflow: TextOverflow.Ellipsis })
                              if (this.nodeSubtitle(bar.node, bar.displayName)) {
                                Text(this.nodeSubtitle(bar.node, bar.displayName))
                                  .fontSize(Tokens.typeSize('label', this.isCompact))
                                  .minFontScale(Tokens.typeMinScale('label'))
                                  .maxFontScale(Tokens.typeMaxScale('label'))
                                  .fontColor(bar.node.cache_in_use ? Colors.working : Colors.secondary)
                                  .maxLines(1)
                                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                              }
                            }
                            .layoutWeight(1)
                            .alignItems(HorizontalAlign.Start)
                            Text(bar.sizeText)
                              .fontSize(Tokens.typeSize('secondary', this.isCompact))
                              .minFontScale(Tokens.typeMinScale('secondary'))
                              .maxFontScale(Tokens.typeMaxScale('secondary'))
                              .fontFeature(Tokens.tabularNumerals)
                              .fontWeight(FontWeight.Medium)
                              .fontColor(Colors.ink)
                              .textAlign(TextAlign.End)
                            Stack({ alignContent: Alignment.Center }) {
                              if (bar.zoomable) {
                                SymbolGlyph(Symbols.expand).fontSize('12vp').fontColor([Colors.tertiary])
                              }
                            }
                            .width(14)
                            .flexShrink(0)
                          }
                          .width('100%')
                          .alignItems(VerticalAlign.Center)

                          Row({ space: Tokens.spaceS }) {
                            Progress({
                              value: Math.round(bar.fraction * 1000),
                              total: 1000,
                              type: ProgressType.Linear
                            })
                              .layoutWeight(1)
                              .height(6)
                              .style({ strokeWidth: 6 })
                              .color(this.categoryColor(bar.node.category))
                              .backgroundColor(Colors.control)
                            Text(bar.percentText)
                              .constraintSize({ minWidth: 48 })
                              .textAlign(TextAlign.End)
                              .fontSize(Tokens.typeSize('caption', this.isCompact))
                              .minFontScale(Tokens.typeMinScale('caption'))
                              .maxFontScale(Tokens.typeMaxScale('caption'))
                              .fontFeature(Tokens.tabularNumerals)
                              .fontColor(Colors.secondary)
                              .maxLines(1)
                              .flexShrink(0)
                            Blank().width(14).flexShrink(0)
                          }
                          .width('100%')
                          .alignItems(VerticalAlign.Center)
                        }
                        .width('100%')
                        .constraintSize({ minHeight: Tokens.controlTouch })
                        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceS })
                      }
                      .width('100%')
                      .padding(0)
                      .backgroundColor(this.pressedBarId === bar.node.id ? Colors.pressOverlay : Color.Transparent)
                      .onTouch((event: TouchEvent) => {
                        if (event.type === TouchType.Down) this.pressedBarId = bar.node.id;
                        else if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
                          if (this.pressedBarId === bar.node.id) this.pressedBarId = '';
                        }
                      })
                      .onClick(() => this.drillInto(bar))
                      .id('storage.map.node.' + bar.node.id)

                      if (bar.node.cache_id || (bar.node.can_trash && bar.node.path) || this.providerForNode(bar.node)) {
                        Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                          if (bar.node.cache_id) {
                            Button(tr('storage_reclaim_clean_action'), { type: ButtonType.Capsule })
                              .constraintSize({ minHeight: Tokens.touch })
                              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                              .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
                              .fontColor(Colors.working).backgroundColor(Colors.workingWash)
                              .enabled(!this.actionBusy)
                              .id('storage.reclaim.clean.' + bar.node.cache_id)
                              .onClick((): void => this.confirmCleanCache(bar.node))
                          }
                          if (bar.node.can_trash && bar.node.path) {
                            Button(tr('storage_reclaim_trash_action'), { type: ButtonType.Capsule })
                              .constraintSize({ minHeight: Tokens.touch })
                              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                              .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
                              .fontColor(Colors.danger).backgroundColor(Colors.dangerWash)
                              .enabled(!this.actionBusy)
                              .id('storage.reclaim.trash.' + bar.node.id)
                              .onClick((): void => { void this.previewAndConfirmTrash(bar.node); })
                          }
                          if (this.providerForNode(bar.node)) {
                            Button(tr('storage_offload_action'), { type: ButtonType.Capsule })
                              .constraintSize({ minHeight: Tokens.touch })
                              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                              .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
                              .fontColor(Colors.link).backgroundColor(Colors.needsWash)
                              .enabled(!this.actionBusy && !this.offloadJobId)
                              .id('storage.reclaim.offload.' + bar.node.id)
                              .onClick((): void => { void this.previewAndConfirmOffload(bar.node); })
                          }
                        }
                        .width('100%')
                        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceS })
                      }
                    }.width('100%')
                  }, (bar: StorageUsageChildBar) => bar.node.id + ':' + String(bar.node.bytes) + ':' + bar.node.cache_id + ':' + String(bar.node.can_trash) + ':' + String(bar.node.can_offload))
                }
              }
              .width('100%')
              .backgroundColor(Colors.sheetCard)
              .borderRadius(PhoneStyle.cardRadius)
              .border({
                width: PhoneStyle.surfaceEdgeWidth(0.5),
                color: PhoneStyle.cardBorder(this.env.dark),
                radius: PhoneStyle.cardRadius
              })
              .shadow(PhoneStyle.cardElevation(this.env.dark))
              .clip(true)
            }
            .width('100%')

            if (this.activeProvider && this.offloadInventory && this.offloadInventory.items.length > 0) {
              this.offloadInventorySection(this.offloadInventory, this.activeProvider)
            }
          }
          .width('100%')
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceXl })
        }
        .width('100%')
        .height('100%')
        .align(Alignment.TopStart)
        }.layoutWeight(1).width('100%').onRefreshing(() => {
          this.pullRefreshing = true;
          Promise.all([
            this.loadUsage(this.currentPath, false),
            this.loadOffloadState(false)
          ]).finally(() => { this.pullRefreshing = false; });
        })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .onAreaChange((_old: Area, area: Area) => {
      const w = Number(area.width);
      if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) this.paneWidth = w;
    })
    .id('storage.map.sheet')
  }
}
