import { common } from '@kit.AbilityKit';
import { preferences, uniformTypeDescriptor } from '@kit.ArkData';
import { LengthMetrics } from '@kit.ArkUI';
import { util } from '@kit.ArkTS';
import { pasteboard } from '@kit.BasicServicesKit';
import { systemShare } from '@kit.ShareKit';
import type {
  PublicShareExecution,
  PublicShareMessage,
  ShareCatalog,
  SharingSite,
  ShareRequirement,
  ShareDetailResponse,
  ShareGuidance,
  ShareLifetimeDays,
  ShareMetadata,
  ShareOmissionDisplayItem,
  ShareOpenAt,
  SharePreview,
  ShareSelection,
  ShareSelectionMode,
  ShareTargetKind
} from '../core/AgentSharing';
import {
  appendShareCatalogPage,
  readShareOpening,
  shareSnapshotProblem,
  shareRequirement,
  shareExpiry,
  sharingSiteHeaders,
  copyableShareUrl,
  buildOwnershipClaimConfirmPayload,
  withSharePublicUrl,
  buildShareCreatePayload,
  buildSharePatchPayload,
  buildSharePreviewPayload,
  canSubmitShareCreate,
  compactShareExcerpt,
  compactShareSnippet,
  compactSummaryRecentMessages,
  effectiveShareOpenAt,
  formatShareTimeRange,
  isListPreservingShareError,
  isMissingShareEndpointError,
  isPreCommitShareRefusal,
  isPreviewRecoverableShareCode,
  isSafeShareLink,
  isWideningShareEdit,
  mapShareHttpCode,
  mergeExistingShareLink,
  mergePreviewPage,
  mergeShareOmissionItems,
  normalizeShareOpenAt,
  omissionLabelKey,
  ownershipClaimPath,
  parseShareCatalog,
  parseShareDetailResponse,
  parseShareIssueLinkResponse,
  parseShareListResponse,
  parseShareMessagePage,
  parseShareMetadata,
  parseSharePreview,
  requiresShareTransportAck,
  resolveShareGuidance,
  resolveSharingManager,
  sanitizeShareMarkdown,
  SHARE_OPEN_AT_STORAGE,
  SHARE_PAGE_LIMIT,
  shareBasePath,
  shareCatalogPath,
  shareDetailPath,
  shareIssueLinkPath,
  shareMessagesPath,
  sharePreviewPath
} from '../core/AgentSharing';
import { Colors } from '../design/Colors';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill, PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { MarkdownText } from './MarkdownText';
import { SharingAddress } from './SharingAddress';

const SHARE_OPEN_AT_PREFS_KEY: string = 'open_at';

/**
 * Native Agent & Assistant Sharing sheet (#24445 / #24831 / #24858 / #25543 / #25558 / #25560 / #25568 / #25614).
 * Provides a one-screen summary card, one-tap link creation, HTTP-only transport warning,
 * simplified candidate ownership claim, on-demand newest-first preview sheet with safe Markdown,
 * `open_at` start/latest toggle (remembered locally for new links), and copyable/recoverable links.
 */
@ComponentV2
export struct AgentSharingSheet {
  @Require @Param model: ClientModel;
  @Require @Param sessionRow: ResourceRow;
  @Event onClose: () => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private phase: 'loading' | 'list' | 'form' | 'edit' = 'loading';
  @Local private busy: boolean = false;
  @Local private previewBusy: boolean = false;
  @Local private previewLoadingMore: boolean = false;
  @Local private editLoadingMore: boolean = false;
  @Local private issuingLinkShareId: string = '';
  @Local private linkRecoveryUnsupported: boolean = false;
  @Local private copyableReadyShareId: string = '';
  @Local private errorCode: string = '';
  @Local private shares: ShareMetadata[] = [];
  @Local private catalog: ShareCatalog | undefined = undefined;
  @Local private preview: SharePreview | undefined = undefined;
  @Local private freshPreviewRequired: boolean = false;
  @Local private previewSheetOpen: boolean = false;
  @Local private selectionMode: ShareSelectionMode = 'all';
  @Local private fromMessageId: string = '';
  @Local private pickedMessageIds: string[] = [];
  @Local private includeFuture: boolean = false;
  @Local private showTools: boolean = false;
  @Local private openAt: ShareOpenAt = 'start';
  @Local private defaultOpenAt: ShareOpenAt = 'start';
  @Local private lifetimeDays: ShareLifetimeDays = 3;
  @Local private site: SharingSite | undefined = undefined;
  @Local private missing: ShareRequirement[] = [];
  @Local private siteSaving: boolean = false;
  @Local private linkSettings: boolean = false;
  @Local private showOld: boolean = false;
  @Local private createdId: string = '';
  @Local private editDays: number = 0;
  @Local private editExpiry: string = '';
  @Local private editingShare: ShareMetadata | undefined = undefined;
  @Local private editingDetail: ShareDetailResponse | undefined = undefined;
  @Local private editingAgentLabel: string = '';
  @Local private editingMessages: PublicShareMessage[] = [];
  @Local private editingNextCursor: string | null = null;
  @Local private editingRemovedIds: string[] = [];
  @Local private editingReplacingSelection: boolean = false;
  private openAtPrefs: preferences.Preferences | undefined = undefined;
  private readonly previewScroller: Scroller = new Scroller();
  private mounted: boolean = false;
  private sameDestination: () => boolean = (): boolean => false;
  private reqSeq: number = 0;
  private previewSeq: number = 0;

  private isAssistantMode(): boolean {
    return this.sessionRow.kind === 'conversation';
  }

  private targetKind(): ShareTargetKind {
    return this.isAssistantMode() ? 'assistant' : 'agent';
  }

  private machineId(): string {
    return (this.sessionRow.machine || '').trim();
  }

  private sessionId(): string {
    return (this.sessionRow.session || this.sessionRow.id || '').trim();
  }

  private resolvedManager(): string {
    const machineRow = this.model.machines.find((m: ResourceRow) => m.id === this.machineId());
    return resolveSharingManager({
      sessionManager: this.sessionRow.manager,
      machineManager: machineRow?.manager,
      rosterDefaultId: this.model.profile.manager || this.model.rosterDefaultId,
      rosterConfirmed: this.model.managers.length > 0 || !!this.model.profile.manager
    });
  }

  private shareHeaders(): Record<string, string> | undefined {
    const mgr = this.resolvedManager();
    if (!mgr) return undefined;
    const headers: Record<string, string> = {};
    headers['X-Persona-Manager'] = mgr;
    return headers;
  }

  aboutToAppear(): void {
    this.sameDestination = this.captureDestination();
    this.mounted = true;
    void this.initAndLoad();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.sameDestination = (): boolean => false;
    this.reqSeq++;
    this.previewSheetOpen = false;
    this.shares = [];
    this.createdId = '';
  }

  private async initAndLoad(): Promise<void> {
    const ticket = this.reqSeq;
    await this.loadStoredOpenAt();
    if (this.mounted && ticket === this.reqSeq) await this.loadInitial();
  }

  private async loadStoredOpenAt(): Promise<void> {
    try {
      const context = this.getUIContext().getHostContext() as common.Context | undefined;
      if (!context) return;
      const store = await preferences.getPreferences(context, SHARE_OPEN_AT_STORAGE);
      if (!this.mounted) return;
      this.openAtPrefs = store;
      const stored = store.getSync(SHARE_OPEN_AT_PREFS_KEY, 'start') as string;
      const normalized = normalizeShareOpenAt(stored);
      this.defaultOpenAt = normalized;
      if (this.phase !== 'edit') {
        this.openAt = normalized;
      }
    } catch (_) {}
  }

  private async saveStoredOpenAt(next: ShareOpenAt): Promise<void> {
    const normalized = normalizeShareOpenAt(next);
    this.defaultOpenAt = normalized;
    if (!this.openAtPrefs) return;
    try {
      await this.openAtPrefs.put(SHARE_OPEN_AT_PREFS_KEY, normalized);
      await this.openAtPrefs.flush();
    } catch (_) {}
  }

  private selectOpenAt(next: ShareOpenAt): void {
    Haptics.tap();
    this.openAt = normalizeShareOpenAt(next);
    if (this.phase === 'form') {
      void this.saveStoredOpenAt(this.openAt);
    }
  }

  // A newly selected owner can have a conversation with the very same key.
  // Bind displayed links and subsequent actions to the original destination.
  private captureDestination(): () => boolean {
    const owner = this.model;
    const gen = owner.connectionGeneration();
    const scope = owner.scope();
    const kind = this.targetKind();
    const machine = this.machineId();
    const session = this.sessionId();
    const manager = this.resolvedManager();
    return (): boolean => this.model === owner && owner.owns(gen, scope) && this.targetKind() === kind &&
      this.machineId() === machine && this.sessionId() === session && this.resolvedManager() === manager;
  }

  private shareReadGuard(): () => boolean {
    const seq = this.reqSeq;
    return (): boolean => this.reqSeq === seq && this.inScope();
  }

  private inScope(): boolean {
    const row = this.sessionRow, owner = this.model;
    return this.mounted && this.sameDestination() && owner.connected && !owner.demo && owner.viewerRole === 'full' && !!this.resolvedManager() &&
      (!row.group || row.group === owner.profile.id) && (!owner.selected || owner.selected.key() === row.key());
  }

  private async loadInitial(): Promise<void> {
    this.reqSeq++;
    this.busy = false;
    this.siteSaving = false;
    this.issuingLinkShareId = '';
    this.previewBusy = false;
    this.previewSheetOpen = false;
    this.preview = undefined;
    this.catalog = undefined;
    this.site = undefined;
    this.missing = [];
    this.shares = [];
    this.createdId = '';
    this.editingShare = undefined;
    this.editingDetail = undefined;
    this.showOld = false;
    this.errorCode = '';
    this.freshPreviewRequired = false;
    if (!this.inScope() || !this.machineId() || !this.sessionId()) {
      this.phase = 'list';
      this.missing = [{ code: !this.model.connected ? 'offline' : this.model.viewerRole !== 'full' ? 'device' : 'unsupported' }];
      return;
    }
    const fresh = this.shareReadGuard();
    this.phase = 'loading';
    const repo = this.model.repo(), headers = this.shareHeaders();
    const result = await readShareOpening(this.targetKind(), this.machineId(), this.sessionId(),
      (path: string, site: boolean): Promise<Record<string, Object>> => repo.call(path, 'GET', {}, '', fresh,
        false, undefined, false, undefined, site ? sharingSiteHeaders() : headers));
    if (!fresh()) return;
    this.catalog = result.catalog;
    this.shares = result.shares;
    this.site = result.site;
    this.missing = result.missing;
    if (!this.missing.length && this.catalog?.can_share && !this.activeLinks().length) {
      this.resetFormForCreate();
    } else {
      this.phase = 'list';
    }
  }

  private activeLinks(): ShareMetadata[] {
    return this.shares.filter((item: ShareMetadata) => item.status === 'active');
  }

  private oldLinks(): ShareMetadata[] {
    return this.shares.filter((item: ShareMetadata) => item.status !== 'active');
  }

  private recordBlock(code: string): void {
    const reason = shareRequirement(code);
    if (!reason) return;
    if (!this.missing.some((item: ShareRequirement) => item.code === reason)) {
      const item: ShareRequirement = { code: reason };
      this.missing = this.missing.concat([item]);
    }
    this.errorCode = '';
    this.previewSheetOpen = false;
    this.phase = 'list';
  }

  private resetFormForCreate(): void {
    this.errorCode = '';
    this.reqSeq++;
    this.preview = undefined;
    this.freshPreviewRequired = false;
    this.previewSheetOpen = false;
    this.selectionMode = 'all';
    this.fromMessageId = '';
    this.pickedMessageIds = [];
    this.includeFuture = false;
    this.showTools = false;
    this.lifetimeDays = 3;
    this.openAt = this.defaultOpenAt;
    this.linkSettings = false;
    this.editDays = 0;
    this.editExpiry = '';
    this.editingShare = undefined;
    this.editingDetail = undefined;
    this.editingAgentLabel = '';
    this.editingMessages = [];
    this.editingNextCursor = null;
    this.editingRemovedIds = [];
    this.editingReplacingSelection = false;
    this.phase = 'form';
  }

  private async confirmOwnershipClaim(): Promise<void> {
    if (this.busy || this.siteSaving || !this.inScope() || this.isAssistantMode() ||
      !this.catalog?.can_claim || this.catalog.reason !== 'ownership_unbound') return;
    const current = this.shareReadGuard();
    this.busy = true;
    this.errorCode = '';
    try {
      await this.model.repo().call(ownershipClaimPath(this.machineId(), this.sessionId()), 'POST',
        buildOwnershipClaimConfirmPayload(), util.generateRandomUUID(), current, false, undefined, false, undefined, this.shareHeaders());
      if (!current()) return;
      Haptics.success();
      toastCenter.success(tr('sharing_claim_done'));
      await this.loadInitial();
    } catch (err) {
      if (!current()) return;
      this.errorCode = mapShareHttpCode(err as Object, false);
      Haptics.error();
    } finally {
      if (current()) this.busy = false;
    }
  }

  private currentSelection(): ShareSelection {
    if (this.selectionMode === 'from' && this.fromMessageId) {
      return { mode: 'from', from_message_id: this.fromMessageId };
    }
    if (this.selectionMode === 'individual') {
      return { mode: 'individual', message_ids: this.pickedMessageIds.slice() };
    }
    return { mode: 'all' };
  }

  private isEditingWidening(): boolean {
    if (this.phase !== 'edit' || !this.editingShare) return false;
    return isWideningShareEdit({
      target: this.editingShare,
      replacingSelection: this.editingReplacingSelection,
      includeFuture: this.includeFuture,
      showTools: this.showTools,
      targetKind: this.targetKind(),
      expiresAt: this.editExpiry || undefined
    });
  }

  private needsHttpRiskAck(): boolean {
    return requiresShareTransportAck({
      catalogRequiresAck: !!this.site?.http || !!this.catalog?.requires_insecure_transport_ack,
      detailRequiresAck: !!this.editingDetail?.requires_insecure_transport_ack,
      previewRequiresAck: !!this.preview?.requires_insecure_transport_ack,
      isCreate: this.phase !== 'edit',
      isWidening: this.isEditingWidening()
    });
  }

  private selectExpiry(days: number): void {
    if (!this.editingShare || this.busy) return;
    const next = shareExpiry(this.editingShare.created_at, days);
    if (days && !next) return;
    this.editExpiry = next;
    this.editDays = days;
    this.invalidateSanitizedPreview();
  }

  private blocker(): string {
    if (this.busy) return '';
    const selecting = this.phase === 'form' || this.editingReplacingSelection;
    if (selecting && this.catalog && shareSnapshotProblem(this.catalog)) return 'share_stale_refresh_notice';
    if (selecting && !this.hasValidSelection()) {
      return this.selectionMode === 'from' ? 'sharing_pick_start' : 'sharing_pick_messages';
    }
    if (this.freshPreviewRequired && !this.preview) return 'sharing_preview_required';
    if (this.phase === 'edit') {
      if (this.isEditingWidening() && (!this.editingDetail?.can_widen || this.editingRemovedIds.length > 0 ||
        this.missing.length > 0)) return 'sharing_cannot_expand';
      if (!this.hasPendingEditChanges()) return 'sharing_unchanged';
    }
    return '';
  }

  private hasValidSelection(): boolean {
    if (this.selectionMode === 'individual') return this.pickedMessageIds.length > 0 && this.pickedMessageIds.length <= 1000;
    if (this.selectionMode === 'from') return !!this.fromMessageId;
    return true;
  }

  private canCreateNow(): boolean {
    if (!this.inScope() || this.missing.length || !this.catalog || shareSnapshotProblem(this.catalog) ||
      this.phase !== 'form' || this.previewBusy || this.siteSaving) return false;
    return canSubmitShareCreate({
      busy: this.busy,
      canShare: !!this.catalog?.can_share,
      preview: this.preview,
      freshPreviewRequired: this.freshPreviewRequired,
      hasValidSelection: this.hasValidSelection(),
      needsHttpAck: this.needsHttpRiskAck(),
      httpRiskAck: this.needsHttpRiskAck()
    });
  }

  private hasPendingEditChanges(): boolean {
    const target = this.editingShare;
    if (!target) return false;
    if (this.includeFuture !== target.include_future) return true;
    if (this.showTools !== target.show_tools || this.editExpiry) return true;
    if (this.includeFuture && target.publication_status === 'paused') return true;
    if (this.openAt !== effectiveShareOpenAt(target)) return true;
    if (this.editingRemovedIds.length > 0) return true;
    if (this.editingReplacingSelection && this.hasValidSelection()) return true;
    return false;
  }

  private canSaveEditedNow(): boolean {
    if (this.busy || this.previewBusy || !this.inScope() || !this.editingShare || this.editingShare.status !== 'active') return false;
    if (this.editExpiry && Date.parse(this.editExpiry) <= Date.now()) return false;
    if (!this.hasPendingEditChanges()) return false;
    if (this.freshPreviewRequired && !this.preview) return false;
    if (this.preview && !this.preview.can_create) return false;
    if (this.isEditingWidening()) {
      if (!this.editingDetail?.can_widen || this.missing.length > 0) return false;
      if (this.editingReplacingSelection && (!this.catalog?.can_share || shareSnapshotProblem(this.catalog))) return false;
      if (this.editingRemovedIds.length > 0) return false;
      if (this.editingReplacingSelection && !this.hasValidSelection()) return false;
    }
    return true;
  }

  private canRequestPreview(): boolean {
    if (this.busy || this.previewBusy || !this.catalog || !this.inScope()) return false;
    if (this.phase === 'edit') {
      if (!this.editingShare || this.editingRemovedIds.length > 0) return false;
      if (this.editingReplacingSelection && !this.hasValidSelection()) return false;
      return true;
    }
    return this.catalog.can_share && this.hasValidSelection();
  }

  private async openPreviewSheet(): Promise<void> {
    if (!this.canRequestPreview()) return;
    this.previewSheetOpen = true;
    await this.loadSanitizedPreview();
  }

  private async loadSanitizedPreview(): Promise<void> {
    if (!this.catalog || this.previewBusy) return;
    const current = this.shareReadGuard();
    const seq = ++this.previewSeq;
    const phase = this.phase;
    const target = phase === 'edit' ? this.editingShare : undefined;
    const fresh = (): boolean => current() && seq === this.previewSeq && this.phase === phase &&
      (!target || (target.share_id === this.editingShare?.share_id && target.revision === this.editingShare?.revision &&
        target.content_version === this.editingShare?.content_version));
    this.previewBusy = true;
    this.errorCode = '';
    try {
      const isEdit = !!target;
      const body = buildSharePreviewPayload({
        operation: isEdit ? 'update' : 'create',
        target: target,
        snapshotId: isEdit ? (this.editingReplacingSelection ? this.catalog.snapshot_id : undefined) : this.catalog.snapshot_id,
        snapshotVersion: isEdit ? (this.editingReplacingSelection ? this.catalog.snapshot_version : undefined) : this.catalog.snapshot_version,
        selection: isEdit ? (this.editingReplacingSelection ? this.currentSelection() : undefined) : this.currentSelection(),
        includeFuture: this.includeFuture,
        showTools: this.showTools,
        targetKind: this.targetKind(),
        expiresInDays: isEdit ? undefined : this.lifetimeDays,
        expiresAt: this.editExpiry || target?.expires_at
      });
      const raw = await this.model.repo().call(
        sharePreviewPath(this.targetKind(), this.machineId(), this.sessionId(), '', '', SHARE_PAGE_LIMIT, 'desc'),
        'POST',
        body,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        this.shareHeaders()
      );
      if (!fresh()) return;
      this.preview = parseSharePreview(raw);
      this.freshPreviewRequired = false;
      setTimeout(() => {
        try { this.previewScroller.scrollEdge(Edge.Bottom); } catch (_) {}
      }, 60);
    } catch (err) {
      if (!fresh()) return;
      this.errorCode = mapShareHttpCode(err as Object, this.isAssistantMode());
    } finally {
      if (current()) this.previewBusy = false;
    }
  }

  private async loadOlderPreviewPage(): Promise<void> {
    if (!this.preview || !this.preview.next_cursor || this.previewLoadingMore) return;
    const current = this.shareReadGuard();
    const previous = this.preview;
    const fresh = (): boolean => current() && previous === this.preview;
    this.previewLoadingMore = true;
    try {
      const raw = await this.model.repo().call(
        sharePreviewPath(
          this.targetKind(),
          this.machineId(),
          this.sessionId(),
          this.preview.preview_id,
          this.preview.next_cursor,
          SHARE_PAGE_LIMIT,
          'desc'
        ),
        'GET',
        {},
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        this.shareHeaders()
      );
      if (!fresh()) return;
      const nextPage = parseSharePreview(raw);
      if (nextPage.preview_id && nextPage.preview_id !== previous.preview_id) return;
      this.preview = mergePreviewPage(previous, nextPage);
    } catch (err) {
      if (!fresh()) return;
      this.errorCode = mapShareHttpCode(err as Object, this.isAssistantMode());
    } finally {
      this.previewLoadingMore = false;
    }
  }

  private async loadMoreCatalog(): Promise<void> {
    if (!this.catalog || !this.catalog.next_cursor || this.busy) return;
    const current = this.shareReadGuard();
    const previous = this.catalog;
    const fresh = (): boolean => current() && previous === this.catalog;
    this.busy = true;
    try {
      const raw = await this.model.repo().call(
        shareCatalogPath(this.targetKind(), this.machineId(), this.sessionId(), this.catalog.snapshot_id, this.catalog.next_cursor),
        'GET',
        {},
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        this.shareHeaders()
      );
      if (!fresh()) return;
      const next = parseShareCatalog(raw);
      if (next.snapshot_id !== previous.snapshot_id || next.snapshot_version !== previous.snapshot_version) return;
      this.catalog = appendShareCatalogPage(previous, next);
    } catch (err) {
      if (!fresh()) return;
      this.errorCode = mapShareHttpCode(err as Object, this.isAssistantMode());
    } finally {
      this.busy = false;
    }
  }

  private async createShareLink(): Promise<void> {
    if (!this.catalog || !this.canCreateNow()) return;
    const current = this.shareReadGuard();
    this.busy = true;
    this.errorCode = '';
    try {
      const payload = buildShareCreatePayload({
        clientRequestId: util.generateRandomUUID(),
        machineId: this.machineId(),
        sessionId: this.sessionId(),
        snapshotId: this.catalog.snapshot_id,
        snapshotVersion: this.catalog.snapshot_version,
        selection: this.currentSelection(),
        includeFuture: this.catalog.can_include_future ? this.includeFuture : false,
        showTools: this.showTools,
        openAt: this.openAt,
        targetKind: this.targetKind(),
        expiresInDays: this.lifetimeDays,
        insecureTransportAck: this.needsHttpRiskAck(),
        previewId: this.preview?.preview_id,
        policyVersion: this.preview?.policy_version
      });
      void this.saveStoredOpenAt(this.openAt);
      const res = await this.model.repo().call(
        shareBasePath(this.targetKind()),
        'POST',
        payload,
        util.generateRandomUUID(),
        current,
        false,
        undefined,
        false,
        undefined,
        this.shareHeaders()
      );
      if (!current()) return;
      const parsed = parseShareMetadata(Wire.object(res, 'share'));
      const url = copyableShareUrl(Wire.text(res, 'public_url', Wire.text(res, 'url', parsed.public_url || '')), parsed.status);
      const share: ShareMetadata = withSharePublicUrl(parsed, url);
      if (!url || !share.share_id) {
        this.errorCode = 'invalid_response';
        return;
      }
      this.createdId = share.share_id;
      this.freshPreviewRequired = false;
      this.previewSheetOpen = false;
      this.shares = [share].concat(this.shares.filter((item: ShareMetadata) => item.share_id !== share.share_id));
      this.phase = 'list';
      this.copyUrlText(url);
      Haptics.success();
    } catch (err) {
      if (!current()) return;
      Haptics.error();
      const errObj = err as Object;
      const code = mapShareHttpCode(errObj, this.isAssistantMode());
      this.errorCode = code;
      this.recordBlock(code);
      if (isPreCommitShareRefusal(errObj, this.isAssistantMode())) {
        this.freshPreviewRequired = true;
        this.preview = undefined;
        this.previewSheetOpen = false;
      }
    } finally {
      if (current()) this.busy = false;
    }
  }

  private async openEditShare(item: ShareMetadata): Promise<void> {
    if (this.busy || this.siteSaving || !this.inScope() || item.status !== 'active') return;
    this.editingShare = item;
    this.editingDetail = undefined;
    this.editingAgentLabel = '';
    this.editingMessages = [];
    this.editingNextCursor = null;
    this.editingRemovedIds = [];
    this.editingReplacingSelection = false;
    this.selectionMode = 'all';
    this.fromMessageId = '';
    this.pickedMessageIds = [];
    this.includeFuture = item.include_future;
    this.showTools = item.show_tools;
    this.openAt = effectiveShareOpenAt(item);
    this.linkSettings = false;
    this.editDays = 0;
    this.editExpiry = '';
    this.freshPreviewRequired = false;
    this.preview = undefined;
    this.errorCode = '';
    this.phase = 'edit';
    void this.loadEditDetails(item);
  }

  private async loadEditDetails(target: ShareMetadata): Promise<void> {
    this.reqSeq++;
    const current = this.shareReadGuard();
    const fresh = (): boolean => current() && this.phase === 'edit' && this.editingShare?.share_id === target.share_id;
    try {
      const rawDetail = await this.model.repo().call(
        shareDetailPath(this.targetKind(), target.share_id),
        'GET',
        {},
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        this.shareHeaders()
      );
      if (!fresh()) return;
      const detail = parseShareDetailResponse(rawDetail);
      if (detail.share.share_id !== target.share_id) return;
      const mergedShare: ShareMetadata = withSharePublicUrl(detail.share, target.public_url);
      this.editingDetail = detail;
      this.editingShare = mergedShare;
      this.includeFuture = mergedShare.include_future;
      this.showTools = mergedShare.show_tools;
      this.openAt = effectiveShareOpenAt(mergedShare);
      this.shares = this.shares.map((s: ShareMetadata) => s.share_id === mergedShare.share_id ? mergedShare : s);
    } catch (_) {}

    if (!fresh()) return;
    try {
      const rawPage = await this.model.repo().call(
        shareMessagesPath(this.targetKind(), target.share_id),
        'GET',
        {},
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        this.shareHeaders()
      );
      if (!fresh()) return;
      const page = parseShareMessagePage(rawPage);
      if (page.revision !== this.editingShare?.revision || page.content_version !== this.editingShare?.content_version) {
        this.errorCode = 'revision_conflict';
        return;
      }
      this.editingAgentLabel = page.agent_label || '';
      this.editingMessages = page.messages.slice();
      this.editingNextCursor = page.next_cursor;
    } catch (_) {}
  }

  private async loadMoreEditMessages(): Promise<void> {
    if (!this.editingShare || !this.editingNextCursor || this.editLoadingMore) return;
    const current = this.shareReadGuard();
    const target = this.editingShare;
    const fresh = (): boolean => current() && this.phase === 'edit' && this.editingShare?.share_id === target.share_id;
    this.editLoadingMore = true;
    try {
      const raw = await this.model.repo().call(
        shareMessagesPath(this.targetKind(), this.editingShare.share_id, this.editingNextCursor),
        'GET',
        {},
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        this.shareHeaders()
      );
      if (!fresh()) return;
      const page = parseShareMessagePage(raw);
      if (page.revision !== this.editingShare?.revision || page.content_version !== this.editingShare?.content_version) {
        this.errorCode = 'revision_conflict';
        return;
      }
      this.editingAgentLabel = this.editingAgentLabel || page.agent_label || '';
      const seen = new Set<string>(this.editingMessages.map((m: PublicShareMessage) => m.message_id));
      const appended = page.messages.filter((m: PublicShareMessage) => !seen.has(m.message_id));
      this.editingMessages = this.editingMessages.concat(appended);
      this.editingNextCursor = page.next_cursor;
    } catch (err) {
      if (!fresh()) return;
      this.errorCode = mapShareHttpCode(err as Object, this.isAssistantMode());
    } finally {
      this.editLoadingMore = false;
    }
  }

  private async saveEditedShare(): Promise<void> {
    const share = this.editingShare;
    if (!share || !this.canSaveEditedNow()) return;
    const current = this.shareReadGuard();
    this.busy = true;
    this.errorCode = '';
    try {
      const widening = this.isEditingWidening();
      const replacing = this.editingReplacingSelection && !!this.catalog;
      const body = buildSharePatchPayload({
        expectedRevision: share.revision,
        expectedContentVersion: widening ? share.content_version : undefined,
        includeFuture: this.includeFuture,
        showTools: this.showTools,
        openAt: this.openAt,
        targetKind: this.targetKind(),
        removeMessageIds: !replacing && this.editingRemovedIds.length > 0 ? this.editingRemovedIds : undefined,
        snapshotId: replacing ? this.catalog!.snapshot_id : undefined,
        snapshotVersion: replacing ? this.catalog!.snapshot_version : undefined,
        selection: replacing ? this.currentSelection() : undefined,
        expiresAt: this.editExpiry || undefined,
        insecureTransportAck: this.needsHttpRiskAck(),
        previewId: this.preview?.preview_id,
        policyVersion: this.preview?.policy_version
      });
      const res = await this.model.repo().call(
        shareBasePath(this.targetKind(), share.share_id),
        'PATCH',
        body,
        util.generateRandomUUID(),
        current,
        false,
        undefined,
        false,
        undefined,
        this.shareHeaders()
      );
      if (!current()) return;
      const parsed = parseShareMetadata(Wire.object(res, 'share'));
      if (parsed.share_id !== share.share_id) { this.errorCode = 'invalid_response'; return; }
      const updated: ShareMetadata = withSharePublicUrl(parsed, share.public_url);
      this.shares = this.shares.map((item: ShareMetadata) => item.share_id === updated.share_id ? updated : item);
      this.editingShare = undefined;
      this.editingDetail = undefined;
      this.freshPreviewRequired = false;
      this.previewSheetOpen = false;
      this.phase = 'list';
      Haptics.success();
      toastCenter.success(tr('share_saved_toast'));
    } catch (err) {
      if (!current()) return;
      Haptics.error();
      const errObj = err as Object;
      this.errorCode = mapShareHttpCode(errObj, this.isAssistantMode());
      if (isPreCommitShareRefusal(errObj, this.isAssistantMode())) {
        this.freshPreviewRequired = true;
        this.preview = undefined;
        this.previewSheetOpen = false;
      }
    } finally {
      if (current()) this.busy = false;
    }
  }

  private async issueCopyableLink(share: ShareMetadata): Promise<void> {
    if (this.busy || this.issuingLinkShareId || !this.inScope() || share.status !== 'active') return;
    const current = this.shareReadGuard();
    this.issuingLinkShareId = share.share_id;
    this.errorCode = '';
    try {
      const raw = await this.model.repo().call(
        shareIssueLinkPath(this.targetKind(), share.share_id),
        'POST',
        {},
        util.generateRandomUUID(),
        current,
        false,
        undefined,
        false,
        undefined,
        this.shareHeaders()
      );
      if (!current()) return;
      const issued = parseShareIssueLinkResponse(raw);
      if (issued.share.share_id !== share.share_id || !copyableShareUrl(issued.public_url, issued.share.status)) {
        this.errorCode = 'invalid_response';
        return;
      }
      this.shares = mergeExistingShareLink(this.shares, share.share_id, issued);
      if (this.editingShare && this.editingShare.share_id === share.share_id) {
        const nextEditing = this.shares.find((item: ShareMetadata) => item.share_id === share.share_id);
        if (nextEditing) this.editingShare = nextEditing;
      }
      this.copyableReadyShareId = share.share_id;
      Haptics.success();
    } catch (err) {
      if (!current()) return;
      if (isMissingShareEndpointError(err as Object)) {
        // Older Hub without `POST .../{id}/link` degrades quietly without an error banner.
        this.linkRecoveryUnsupported = true;
      } else {
        Haptics.error();
        this.errorCode = mapShareHttpCode(err as Object, this.isAssistantMode());
      }
    } finally {
      if (current()) this.issuingLinkShareId = '';
    }
  }

  private confirmRevokeShare(share: ShareMetadata): void {
    const current = this.shareReadGuard();
    this.getUIContext().showAlertDialog({
      title: tr('sharing_stop_title'),
      message: tr('sharing_stop_body'),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('sharing_stop'),
        fontColor: Colors.danger,
        action: () => { if (current()) void this.revokeShare(share); }
      }
    });
  }

  private async revokeShare(share: ShareMetadata): Promise<void> {
    if (this.busy || this.issuingLinkShareId || share.status !== 'active' || !this.inScope()) return;
    const current = this.shareReadGuard();
    this.busy = true;
    try {
      await this.model.repo().call(
        shareBasePath(this.targetKind(), share.share_id),
        'DELETE',
        Wire.payload(['expected_revision'], [share.revision]),
        util.generateRandomUUID(),
        current,
        false,
        undefined,
        false,
        undefined,
        this.shareHeaders()
      );
      if (!current()) return;
      Haptics.success();
      toastCenter.success(tr('sharing_stopped'));
      await this.loadInitial();
    } catch (err) {
      if (!current()) return;
      Haptics.error();
      this.errorCode = mapShareHttpCode(err as Object, this.isAssistantMode());
    } finally {
      if (current()) this.busy = false;
    }
  }

  private copyUrlText(url: string): void {
    const clean = copyableShareUrl(url, 'active');
    if (!clean || !this.inScope()) return;
    const current = this.shareReadGuard();
    try {
      pasteboard.getSystemPasteboard().setData(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, clean)
      ).then(() => {
        if (!current()) return;
        Haptics.success();
        toastCenter.success(tr('share_link_copied'));
      }).catch(() => { if (current()) toastCenter.error(tr('sharing_copy_failed')); });
    } catch (_) { toastCenter.error(tr('sharing_copy_failed')); }
  }

  private async shareUrlViaSystem(url: string): Promise<void> {
    const clean = copyableShareUrl(url, 'active');
    if (!clean || !this.inScope()) return;
    const current = this.shareReadGuard();
    const context = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
    if (!context) {
      this.copyUrlText(clean);
      return;
    }
    try {
      const record: systemShare.SharedRecord = {
        utd: uniformTypeDescriptor.UniformDataType.PLAIN_TEXT,
        content: clean
      };
      await new systemShare.ShareController(new systemShare.SharedData(record)).show(context, {});
      if (current()) Haptics.success();
    } catch (_) {
      if (current()) this.copyUrlText(clean);
    }
  }

  private openSafeUrl(rawUrl: string): void {
    if (!isSafeShareLink(rawUrl)) return;
    const host = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
    host?.openLink(rawUrl).catch(() => {});
  }

  private guidance(): ShareGuidance {
    const blockingCode = this.errorCode ||
      (this.preview && !this.preview.can_create ? (this.preview.reason || '') : (this.catalog && !this.catalog.can_share ? (this.catalog.reason || '') : ''));
    return resolveShareGuidance(blockingCode, !!this.catalog?.can_claim, this.isAssistantMode());
  }

  private isStaleSnapshotError(): boolean {
    return this.errorCode === 'revision_conflict' || this.errorCode === 'snapshot_expired' || this.errorCode === 'stale_snapshot';
  }

  private omissionItems(): ShareOmissionDisplayItem[] {
    if (this.preview) {
      return mergeShareOmissionItems(this.preview.omissions, this.preview.omission_counts);
    }
    if (this.catalog) {
      return mergeShareOmissionItems(this.catalog.omissions, this.catalog.omission_counts);
    }
    return [];
  }

  private omissionDisplayText(item: ShareOmissionDisplayItem): string {
    const label = tr(omissionLabelKey(item.category));
    if (item.count > 0) {
      return tr('share_omit_count_item').replace('{label}', label).replace('{count}', String(item.count));
    }
    return label;
  }

  private recentSummaryMessages(): PublicShareMessage[] {
    return compactSummaryRecentMessages(this.catalog);
  }

  private summaryTimeRangeText(): string {
    if (!this.catalog) return '';
    return formatShareTimeRange(this.catalog.first_message_at, this.catalog.last_message_at);
  }

  private pausedNoticeText(pauseReason: string | null): string {
    const r = (pauseReason || '').toLowerCase();
    if (r.includes('clear')) return tr('share_paused_cleared_notice');
    if (r.includes('rewind') || r.includes('edit')) return tr('share_paused_rewound_notice');
    return tr('share_paused_other_notice');
  }

  private roleLabel(role: string, agentLabel?: string): string {
    if (role === 'user') return tr('share_role_you');
    if (role === 'system') return tr('share_role_system');
    if (this.targetKind() === 'assistant') return agentLabel?.trim() || tr('persona');
    return tr('share_role_assistant');
  }

  private shareTone(status: string): PersonaStatusTone {
    if (status === 'active') return 'unread';
    if (status === 'revoked') return 'danger';
    return 'neutral';
  }

  private invalidateSanitizedPreview(): void {
    this.previewSeq++;
    this.preview = undefined;
  }

  private togglePickedMessage(messageId: string): void {
    this.invalidateSanitizedPreview();
    if (this.pickedMessageIds.includes(messageId)) {
      this.pickedMessageIds = this.pickedMessageIds.filter((id: string) => id !== messageId);
    } else {
      this.pickedMessageIds = this.pickedMessageIds.concat([messageId]);
    }
  }

  private toggleEditRemoveMessage(messageId: string): void {
    // Removals use sealed message IDs and are excluded from preview policy. Ignore late reads,
    // but keep any existing preview requirement intact until a policy change or a new preview.
    this.previewSeq++;
    if (this.editingRemovedIds.includes(messageId)) {
      this.editingRemovedIds = this.editingRemovedIds.filter((id: string) => id !== messageId);
    } else {
      this.editingRemovedIds = this.editingRemovedIds.concat([messageId]);
    }
  }

  private executionSummaryText(exec: PublicShareExecution): string {
    const parts: string[] = [];
    if (exec.name) parts.push(exec.name);
    if (exec.arguments) parts.push(exec.arguments);
    if (exec.text) parts.push(exec.text);
    if (exec.results && exec.results.length > 0) parts.push(exec.results.join('\n'));
    return sanitizeShareMarkdown(parts.join('\n'));
  }

  @Builder guidanceCard(g: ShareGuidance) {
    Column({ space: Tokens.spaceS }) {
      Text(tr(g.titleKey))
        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.ink)
      Text(tr(g.bodyKey))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.secondary)
      if (g.actionHintKey) {
        Text(tr(g.actionHintKey))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.link)
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
    .id('agent_share.guidance')
  }

  @Builder shareLinkControl(shareId: string, url: string | undefined, status: string, allowIssue: boolean) {
    if (url) {
      Column({ space: Tokens.spaceS }) {
        Text(url)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.link)
          .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          .copyOption(CopyOptions.LocalDevice)
          .padding(Tokens.spaceM)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .width('100%')
          .id('agent_share.url.' + shareId)
        if (this.copyableReadyShareId === shareId) {
          Text(tr('share_copyable_link_ready_notice'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.positive)
            .width('100%')
        }
        Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
          Button(tr('share_copy_link'), { type: ButtonType.Capsule })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .fontColor(Colors.ink)
            .onClick(() => this.copyUrlText(url))
            .id('agent_share.copy.' + shareId)
          Button(tr('share_action_share'), { type: ButtonType.Capsule })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .fontColor(Colors.ink)
            .onClick(() => { void this.shareUrlViaSystem(url); })
            .id('agent_share.share.' + shareId)
          if (this.phase === 'list') {
            Button(tr('sharing_stop')).constraintSize({ minHeight: Tokens.touch })
              .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.danger)
              .backgroundColor(Colors.dangerWash).enabled(!this.busy && !this.siteSaving && !this.issuingLinkShareId)
              .onClick(() => {
                const link = this.shares.find((row: ShareMetadata) => row.share_id === shareId);
                if (link) this.confirmRevokeShare(link);
              }).id('agent_share.revoke.' + shareId)
          }
        }.width('100%')
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    } else if (allowIssue && status === 'active' && !this.linkRecoveryUnsupported) {
      Column({ space: Tokens.spaceXs }) {
        Text(tr('share_copyable_link_prompt'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .width('100%')
        Button(tr(this.issuingLinkShareId === shareId ? 'share_getting_copyable_link' : 'share_get_copyable_link'), { type: ButtonType.Capsule })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(Colors.control)
          .fontColor(Colors.ink)
          .enabled(this.issuingLinkShareId === '')
          .onClick(() => {
            const target = this.shares.find((item: ShareMetadata) => item.share_id === shareId) || this.editingShare;
            if (target) void this.issueCopyableLink(target);
          })
          .id('agent_share.issue_link.' + shareId)
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder openAtPicker() {
    Column({ space: Tokens.spaceXs }) {
      PersonaSectionLabel({ text: tr('share_open_at_heading') })
      Row({ space: Tokens.spaceXs }) {
        Button(tr('share_open_at_start'), { type: ButtonType.Capsule })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .constraintSize({ minHeight: Tokens.controlBar })
          .layoutWeight(1)
          .backgroundColor(this.openAt === 'start' ? Colors.action : Colors.control)
          .fontColor(this.openAt === 'start' ? Colors.onAction : Colors.ink)
          .accessibilitySelected(this.openAt === 'start')
          .onClick(() => this.selectOpenAt('start'))
          .id('agent_share.open_at.start')
        Button(tr('share_open_at_latest'), { type: ButtonType.Capsule })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .constraintSize({ minHeight: Tokens.controlBar })
          .layoutWeight(1)
          .backgroundColor(this.openAt === 'latest' ? Colors.action : Colors.control)
          .fontColor(this.openAt === 'latest' ? Colors.onAction : Colors.ink)
          .accessibilitySelected(this.openAt === 'latest')
          .onClick(() => this.selectOpenAt('latest'))
          .id('agent_share.open_at.latest')
      }.width('100%')
      Text(tr('share_open_at_hint'))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.secondary)
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Monitor('model', 'model.profile', 'model.connected', 'model.viewerRole', 'model.selected',
    'model.rosterDefaultId', 'model.machines', 'model.managers', 'sessionRow')
  shareContextChanged(): void {
    if (!this.mounted) return;
    if (!this.inScope()) {
      this.reqSeq++;
      this.previewSheetOpen = false;
      this.shares = [];
      this.onClose();
    }
  }

  @Builder prerequisites() {
    Column({ space: Tokens.spaceM }) {
      Text(tr('sharing_before'))
        .minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab)).fontColor(Colors.ink).fontWeight(FontWeight.Medium)
      ForEach(this.missing, (step: ShareRequirement, index: number) => {
        Column({ space: Tokens.spaceS }) {
          Text(String(index + 1) + '. ' + tr(step.code === 'site' && this.site?.privateNetwork ?
            (this.site.reason === 'private_network' ? 'sharing_address_private' : 'sharing_address_internet') :
            'sharing_need_' + step.code))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontColor(Colors.ink)
            .id('agent_share.need.' + step.code)
          if (step.code === 'site' && this.site && !(this.site.privateNetwork && this.site.reason === 'private_network')) {
            SharingAddress({ model: this.model, initial: this.site, disabled: this.busy,
              onSaving: (value: boolean) => { this.siteSaving = value; },
              onSaved: () => { void this.loadInitial(); } })
          }
          if (step.code === 'claim' && !this.isAssistantMode() && this.catalog?.can_claim) {
            Button(tr('sharing_mine')).constraintSize({ minHeight: Tokens.touch })
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
              .enabled(!this.busy && !this.siteSaving)
              .onClick(() => { void this.confirmOwnershipClaim(); }).id('agent_share.claim.confirm')
          }
        }.width('100%').alignItems(HorizontalAlign.Start)
      }, (step: ShareRequirement, index: number) => step.code + String(index))
      Button(tr('sharing_check_again')).constraintSize({ minHeight: Tokens.touch })
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
        .backgroundColor(Colors.control).fontColor(Colors.ink)
        .enabled(!this.busy && !this.siteSaving).onClick(() => { void this.loadInitial(); })
        .id('agent_share.check')
    }
    .width('100%').padding(Tokens.spaceL).alignItems(HorizontalAlign.Start)
    .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius).id('agent_share.requirements')
  }

  @Builder linkSettingsCard() {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.spaceS }) {
        Text(tr('sharing_options')).fontColor(Colors.ink)
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        Text((this.editingShare && !this.editDays ? tr('sharing_keep') :
          tr('share_days_' + String(this.editingShare ? this.editDays : this.lifetimeDays))) + ' · ' +
          tr('share_open_at_' + this.openAt))
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.secondary)
          .layoutWeight(1).textAlign(TextAlign.End)
        SymbolGlyph(Symbols.down).fontColor([Colors.secondary]).fontSize(String(Tokens.meta) + 'vp')
          .rotate({ angle: this.linkSettings ? 180 : 0 })
      }.width('100%')
    }
    .width('100%').backgroundColor(Color.Transparent).padding(0).constraintSize({ minHeight: Tokens.touch })
    .accessibilityText(tr('sharing_options') + ' ' + tr(this.linkSettings ? 'collapse' : 'expand'))
    .onClick(() => { this.linkSettings = !this.linkSettings; }).id('agent_share.options')
    if (this.linkSettings) {
      PersonaSectionLabel({ text: tr('share_lifetime_heading') })
      Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
        if (this.editingShare) {
          Button(tr('sharing_keep')).constraintSize({ minHeight: Tokens.touch })
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .backgroundColor(!this.editDays ? Colors.action : Colors.control)
            .fontColor(!this.editDays ? Colors.onAction : Colors.ink)
            .onClick(() => this.selectExpiry(0)).id('agent_share.days.keep')
        }
        ForEach([1, 3, 7, 30] as ShareLifetimeDays[], (days: ShareLifetimeDays) => {
          Button(tr('share_days_' + String(days)))
            .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .constraintSize({ minHeight: Tokens.touch }).flexGrow(1)
            .backgroundColor((this.editingShare ? this.editDays : this.lifetimeDays) === days ? Colors.action : Colors.control)
            .fontColor((this.editingShare ? this.editDays : this.lifetimeDays) === days ? Colors.onAction : Colors.ink)
            .enabled(!this.editingShare || !!shareExpiry(this.editingShare.created_at, days))
            .onClick(() => {
              if (this.editingShare) this.selectExpiry(days);
              else { this.lifetimeDays = days; this.invalidateSanitizedPreview(); }
            }).id('agent_share.days.' + String(days))
        }, (days: ShareLifetimeDays) => String(days))
      }.width('100%')
      this.openAtPicker()
    }
  }

  @Builder shareChoices() {
    Row({ space: Tokens.spaceS }) {
      Text(tr('sharing_details')).fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.ink).layoutWeight(1)
      Toggle({ type: ToggleType.Switch, isOn: this.showTools })
        .accessibilityText(tr('sharing_details')).enabled(!this.busy)
        .onChange((value: boolean) => { this.showTools = value; this.invalidateSanitizedPreview(); })
        .id(this.editingShare ? 'agent_share.edit.show_tools' : 'agent_share.show_tools')
    }.width('100%').constraintSize({ minHeight: Tokens.touch })
    if (this.catalog?.can_include_future || this.editingShare?.include_future) {
      Row({ space: Tokens.spaceS }) {
        Text(tr('sharing_future')).fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.ink).layoutWeight(1)
        Toggle({ type: ToggleType.Switch, isOn: this.includeFuture })
          .accessibilityText(tr('sharing_future')).enabled(!this.busy)
          .onChange((value: boolean) => { this.includeFuture = value; this.invalidateSanitizedPreview(); })
          .id(this.editingShare ? 'agent_share.edit.include_future' : 'agent_share.include_future')
      }.width('100%').constraintSize({ minHeight: Tokens.touch })
    }
    this.linkSettingsCard()
  }

  @Builder submitNote() {
    if (this.needsHttpRiskAck()) {
      Text(tr('sharing_http_notice'))
        .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.working)
        .padding({ left: Tokens.page, right: Tokens.page }).width('100%')
        .constraintSize({ minHeight: Tokens.touch }).id('agent_share.http_warning')
    }
    if (this.blocker()) {
      Text(tr(this.blocker())).fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.secondary)
        .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
        .padding({ left: Tokens.page, right: Tokens.page }).width('100%').id('agent_share.blocker')
    }
  }

  @Builder activeLink(item: ShareMetadata) {
    Column({ space: Tokens.spaceS }) {
      if (this.createdId === item.share_id) {
        Text(tr('share_created_heading')).fontColor(Colors.positive).fontWeight(FontWeight.Medium)
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).id('agent_share.created')
        Text(tr('share_created_recoverable_notice')).fontColor(Colors.secondary)
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      }
      this.shareLinkControl(item.share_id, copyableShareUrl(item.public_url, item.status), item.status, true)
      Row({ space: Tokens.spaceS }) {
        Text(tr('share_item_messages').replace('{count}', String(item.selection.count)) +
          (item.expires_at ? ' · ' + tr('sharing_until').replace('{date}', item.expires_at.slice(0, 10)) : ''))
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.secondary).layoutWeight(1)
        Button(tr('edit')).constraintSize({ minHeight: Tokens.touch })
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.ink).backgroundColor(Colors.control)
          .enabled(!this.busy && !this.siteSaving && !this.issuingLinkShareId)
          .onClick(() => { void this.openEditShare(item); }).id('agent_share.edit.' + item.share_id)
      }.width('100%')
      if (!copyableShareUrl(item.public_url, item.status)) { this.stopButton(item) }
    }
    .width('100%').padding(Tokens.spaceL).alignItems(HorizontalAlign.Start)
    .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius).id('agent_share.link.' + item.share_id)
  }

  @Builder stopButton(item: ShareMetadata) {
    Button(tr('sharing_stop')).constraintSize({ minHeight: Tokens.touch })
      .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .backgroundColor(Colors.dangerWash).fontColor(Colors.danger)
      .enabled(!this.busy && !this.siteSaving && !this.issuingLinkShareId)
      .onClick(() => this.confirmRevokeShare(item)).id('agent_share.revoke.' + item.share_id)
  }

  @Builder stoppedLinks() {
    if (this.oldLinks().length) {
      Button(tr('sharing_older').replace('{count}', String(this.oldLinks().length)))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).backgroundColor(Colors.control)
        .fontColor(Colors.secondary).constraintSize({ minHeight: Tokens.touch })
        .onClick(() => { this.showOld = !this.showOld; }).id('agent_share.history')
      if (this.showOld) {
        ForEach(this.oldLinks(), (item: ShareMetadata) => {
          Text(tr('share_status_' + item.status) + ' · ' +
            tr('share_item_messages').replace('{count}', String(item.selection.count)) + ' · ' + item.expires_at.slice(0, 10))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontColor(Colors.secondary)
            .id('agent_share.past.' + item.share_id)
        }, (item: ShareMetadata) => item.share_id + ':' + String(item.revision) + ':' + item.status)
      }
    }
  }

  @Builder omissionsSummaryCard() {
    if (this.omissionItems().length > 0) {
      Column({ space: Tokens.spaceXs }) {
        Text(tr('share_omissions_intro'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(6), cross: LengthMetrics.vp(6) } }) {
          ForEach(this.omissionItems(), (item: ShareOmissionDisplayItem) => {
            Text(this.omissionDisplayText(item))
              .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('badge'))
              .maxFontScale(Tokens.typeMaxScale('badge'))
              .fontColor(Colors.secondary)
              .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.fine, bottom: Tokens.fine })
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusCapsule)
          }, (item: ShareOmissionDisplayItem) => item.category + ':' + String(item.count))
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .padding(Tokens.spaceM)
      .backgroundColor(Colors.surface)
      .borderRadius(PhoneStyle.cardRadius)
      .id('agent_share.omissions')
    }
  }

  @Builder messageSelectorRows() {
    if (this.catalog && this.selectionMode !== 'all') {
      Column({ space: Tokens.spaceXs }) {
        ForEach(this.catalog.messages.slice(), (m: PublicShareMessage) => {
          Button({ type: ButtonType.Normal }) {
            Row({ space: Tokens.spaceS }) {
              Text(this.roleLabel(m.role, this.catalog?.agent_label))
                .constraintSize({ maxWidth: '45%' })
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('badge'))
                .maxFontScale(Tokens.typeMaxScale('badge'))
                .fontColor(Colors.secondary)
              Column() {
                if (m.role === 'user') {
                  Text(m.text).maxLines(3).textOverflow({ overflow: TextOverflow.Ellipsis })
                    .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontColor(Colors.ink)
                } else {
                  MarkdownText({ text: compactShareExcerpt(m.text), compact: true, fixedType: true,
                    nativeTextSelection: false, outward: true, linksEnabled: false })
                    .constraintSize({ maxHeight: Number.parseFloat(Tokens.typeLineHeightVp('secondary',
                      this.env.fontScale, this.env.isCompactSlab)) * 3 }).clip(true)
                }
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)
              if (this.selectionMode === 'from' && this.fromMessageId === m.message_id || this.selectionMode === 'individual' && this.pickedMessageIds.includes(m.message_id)) {
                SymbolGlyph(Symbols.check).fontSize('14vp').fontColor([Colors.action])
              }
            }
            .width('100%')
            .padding(Tokens.spaceS)
            .alignItems(VerticalAlign.Center)
          }
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .constraintSize({ minHeight: Tokens.touch })
          .enabled(m.selectable !== false)
          .hitTestBehavior(HitTestMode.Block)
          .accessibilityText(this.roleLabel(m.role, this.catalog?.agent_label) + ': ' + compactShareSnippet(m.text))
          .onClick(() => {
            if (this.selectionMode === 'from') {
              this.fromMessageId = m.message_id;
              this.invalidateSanitizedPreview();
            } else {
              this.togglePickedMessage(m.message_id);
            }
          })
          .id('agent_share.pick.' + m.message_id)
        }, (m: PublicShareMessage) => m.message_id)
        if (this.catalog.next_cursor) {
          Button(tr('share_load_more_messages'), { type: ButtonType.Capsule })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .constraintSize({ minHeight: Tokens.controlBar })
            .backgroundColor(Colors.control)
            .fontColor(Colors.ink)
            .enabled(!this.busy)
            .onClick(() => { void this.loadMoreCatalog(); })
            .id('agent_share.catalog_more')
        }
      }.width('100%')
    }
  }

  @Builder selectionScopeCard() {
    Column({ space: Tokens.spaceS }) {
      PersonaSectionLabel({ text: tr('sharing_messages') })
      Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
        ForEach(['all', 'from', 'individual'] as ShareSelectionMode[], (mode: ShareSelectionMode) => {
          Button(tr('sharing_mode_' + mode), { type: ButtonType.Capsule })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
            .flexGrow(1)
            .backgroundColor(this.selectionMode === mode ? Colors.action : Colors.control)
            .fontColor(this.selectionMode === mode ? Colors.onAction : Colors.ink)
            .onClick(() => {
              this.selectionMode = mode;
              this.invalidateSanitizedPreview();
            })
            .id('agent_share.mode.' + mode)
        }, (mode: ShareSelectionMode) => mode)
      }.width('100%')
      this.messageSelectorRows()
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
  }

  @Builder previewSheetBuilder() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('share_preview_sheet_title'),
        closeIdentity: 'agent_share.preview.close',
        onClose: () => { this.previewSheetOpen = false; }
      })
      if (this.preview) {
        Row({ space: Tokens.spaceS }) {
          Text(
            tr('share_preview_summary')
              .replace('{selected}', String(this.preview.selected_count))
              .replace('{omitted}', String(this.preview.omitted_count))
          )
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .fontFeature(Tokens.tabularNumerals)
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.spaceS })
      }
      Divider().strokeWidth(Tokens.divider).color(Colors.divider)
      if (this.previewBusy && !this.preview) {
        Column() {
          LoadingProgress().width(28).height(28)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
      } else if (!this.preview || this.preview.messages.length === 0) {
        Column() {
          Text(tr('share_preview_empty'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .padding(Tokens.spaceL)
      } else {
        Scroll(this.previewScroller) {
          Column({ space: Tokens.spaceS }) {
            if (this.preview.next_cursor) {
              Button(tr(this.previewLoadingMore ? 'share_preview_loading_older' : 'share_preview_load_older'), { type: ButtonType.Capsule })
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .constraintSize({ minHeight: Tokens.touch })
                .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
                .backgroundColor(Colors.control)
                .fontColor(Colors.ink)
                .enabled(!this.previewLoadingMore)
                .onClick(() => { void this.loadOlderPreviewPage(); })
                .id('agent_share.preview.load_older')
            }
            ForEach(this.preview.messages.slice(), (m: PublicShareMessage) => {
              Column({ space: Tokens.spaceXs }) {
                Row({ space: Tokens.spaceS }) {
                  Text(this.roleLabel(m.role, this.preview?.agent_label))
                    .constraintSize({ maxWidth: '45%' })
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                    .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('badge'))
                    .maxFontScale(Tokens.typeMaxScale('badge'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(m.role === 'user' ? Colors.link : Colors.secondary)
                  if (m.created_at) {
                    Text(formatShareTimeRange(m.created_at, m.created_at))
                      .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('badge'))
                      .maxFontScale(Tokens.typeMaxScale('badge'))
                      .fontColor(Colors.tertiary)
                  }
                }.width('100%')
                if (m.text && m.role === 'user') {
                  Text(m.text).width('100%').fontColor(Colors.ink)
                    .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .copyOption(CopyOptions.LocalDevice)
                } else if (m.text) {
                  MarkdownText({
                    text: sanitizeShareMarkdown(m.text),
                    compact: false,
                    fixedType: true,
                    nativeTextSelection: false,
                    outward: true,
                    linksEnabled: true,
                    onLink: (address: string): void => this.openSafeUrl(address)
                  })
                }
                if (m.execution && m.execution.length > 0) {
                  ForEach(m.execution.slice(), (exec: PublicShareExecution, idx: number) => {
                    Column({ space: 2 }) {
                      MarkdownText({
                        text: this.executionSummaryText(exec),
                        compact: true,
                        fixedType: true,
                        nativeTextSelection: false,
                        outward: true,
                        linksEnabled: true,
                        onLink: (address: string): void => this.openSafeUrl(address)
                      })
                    }
                    .width('100%')
                    .padding(Tokens.spaceXs)
                    .backgroundColor(Colors.control)
                    .borderRadius(Tokens.radiusControl)
                  }, (exec: PublicShareExecution, idx: number) => (exec.tool_id || exec.kind) + ':' + String(idx))
                }
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
            }, (m: PublicShareMessage) => m.message_id)
          }
          .width('100%')
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceM, bottom: Tokens.spaceXl })
        }
        .width('100%')
        .layoutWeight(1)
        .scrollBar(BarState.Auto)
        .id('agent_share.preview.scroll')
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('agent_share.preview.sheet')
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr(
          this.phase === 'edit'
            ? 'share_edit_heading'
            : (this.isAssistantMode() ? 'assistant_share_title' : 'agent_share_title')
        ),
        closeIdentity: 'agent_share.close',
        onClose: () => this.onClose()
      })

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          if (this.phase === 'loading') {
            Row() { LoadingProgress().width(28).height(28) }.width('100%').justifyContent(FlexAlign.Center).padding(Tokens.spaceXl)
          } else if (this.phase === 'form' && this.catalog) {
            if (this.isStaleSnapshotError()) {
              Column({ space: Tokens.spaceS }) {
                Text(tr('share_stale_refresh_notice'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.danger)
                Button(tr('refresh'), { type: ButtonType.Capsule })
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .backgroundColor(Colors.control)
                  .fontColor(Colors.ink)
                  .onClick(() => { void this.loadInitial(); })
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.dangerWash)
              .borderRadius(Tokens.radiusControl)
            } else if (this.guidance().kind !== 'none') {
              this.guidanceCard(this.guidance())
            }

            this.selectionScopeCard()
            if (this.selectionMode === 'all') {
              Column({ space: Tokens.spaceS }) {
                Text(this.sessionRow.title || tr(this.isAssistantMode() ? 'assistant_share_title' : 'agent_share_title'))
                  .minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab)).fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
                PersonaSectionLabel({
                  text: tr('share_summary_heading'),
                  trailing: tr('share_item_messages').replace('{count}', String(this.catalog.total_messages))
                })
                if (this.summaryTimeRangeText()) {
                  Text(this.summaryTimeRangeText())
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                    .id('agent_share.summary.range')
                }
                Text(tr('sharing_privacy'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.secondary)
                if (this.catalog.automated_summary_warning) {
                  Text(tr('share_automated_summary_warning'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.working)
                }
                if (this.recentSummaryMessages().length > 0) {
                  Column({ space: Tokens.spaceXs }) {
                    Text(tr('share_summary_recent_heading'))
                      .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('badge'))
                      .maxFontScale(Tokens.typeMaxScale('badge'))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.secondary)
                    ForEach(this.recentSummaryMessages(), (m: PublicShareMessage) => {
                      Row({ space: Tokens.spaceXs }) {
                        Text(this.roleLabel(m.role, this.catalog?.agent_label))
                          .constraintSize({ maxWidth: '45%' })
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                          .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('badge'))
                          .maxFontScale(Tokens.typeMaxScale('badge'))
                          .fontColor(m.role === 'user' ? Colors.link : Colors.secondary)
                        Column() {
                          if (m.role === 'user') {
                            Text(m.text).maxLines(3).textOverflow({ overflow: TextOverflow.Ellipsis })
                              .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
                              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontColor(Colors.ink)
                          } else {
                            MarkdownText({ text: compactShareExcerpt(m.text), compact: true, fixedType: true,
                              nativeTextSelection: false, outward: true, linksEnabled: false })
                              .constraintSize({ maxHeight: Number.parseFloat(Tokens.typeLineHeightVp('secondary',
                                this.env.fontScale, this.env.isCompactSlab)) * 3 }).clip(true)
                          }
                        }.layoutWeight(1).alignItems(HorizontalAlign.Start)
                      }.width('100%').alignItems(VerticalAlign.Center)
                    }, (m: PublicShareMessage) => 'recent:' + m.message_id)
                  }
                  .width('100%')
                  .padding(Tokens.spaceS)
                  .backgroundColor(Colors.control)
                  .borderRadius(Tokens.radiusControl)
                  .id('agent_share.summary.recent')
                }
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
              .padding(Tokens.spaceL)
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
              .id('agent_share.summary')
            }
            this.omissionsSummaryCard()
            Column({ space: Tokens.spaceS }) {
              this.shareChoices()
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .padding(Tokens.spaceL)
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)

            this.stoppedLinks()
            if (this.activeLinks().length > 0) {
              Button(tr('share_existing_links_heading'), { type: ButtonType.Capsule })
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .constraintSize({ minHeight: Tokens.controlBar })
                .backgroundColor(Colors.control)
                .fontColor(Colors.ink)
                .onClick(() => { this.errorCode = ''; this.phase = 'list'; })
                .id('agent_share.back_to_list')
            }
          } else if (this.phase === 'edit' && this.editingShare) {
            Column({ space: Tokens.spaceM }) {
              if (this.guidance().kind !== 'none' && (this.errorCode || this.guidance().blocking)) {
                this.guidanceCard(this.guidance())
              }
              Column({ space: Tokens.spaceS }) {
                Row({ space: Tokens.spaceS }) {
                  Text(tr('share_item_messages').replace('{count}', String(this.editingShare.selection.count)))
                    .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                    .layoutWeight(1)
                  PersonaStatusPill({
                    label: tr('share_status_' + this.editingShare.status),
                    tone: this.shareTone(this.editingShare.status)
                  })
                }.width('100%')
                if (this.editingShare.publication_status === 'paused') {
                  Text(this.pausedNoticeText(this.editingShare.pause_reason))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.working)
                    .width('100%')
                }
                this.shareLinkControl(
                  this.editingShare.share_id,
                  copyableShareUrl(this.editingShare.public_url, this.editingShare.status),
                  this.editingShare.status,
                  true
                )
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
              .padding(Tokens.spaceL)
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)

              Column({ space: Tokens.spaceS }) {
                this.shareChoices()
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
              .padding(Tokens.spaceL)
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)

              if (this.editingReplacingSelection && this.catalog) {
                Column({ space: Tokens.spaceS }) {
                  Text(tr('share_replace_mode_hint'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.working)
                    .width('100%')
                  this.selectionScopeCard()
                  Button(tr('cancel'), { type: ButtonType.Capsule })
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .backgroundColor(Colors.control)
                    .fontColor(Colors.ink)
                    .onClick(() => {
                      this.editingReplacingSelection = false;
                      this.invalidateSanitizedPreview();
                    })
                    .id('agent_share.edit.cancel_replace')
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
              } else if (this.editingMessages.length > 0) {
                Column({ space: Tokens.spaceS }) {
                  Row({ space: Tokens.spaceS }) {
                    PersonaSectionLabel({ text: tr('share_sealed_messages_heading').replace('{count}', String(this.editingMessages.length)) }).layoutWeight(1)
                    if (this.editingRemovedIds.length > 0) {
                      Text(tr('share_remove_selected_action').replace('{count}', String(this.editingRemovedIds.length)))
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .fontColor(Colors.danger)
                    }
                  }.width('100%').justifyContent(FlexAlign.SpaceBetween)
                  ForEach(this.editingMessages, (m: PublicShareMessage) => {
                    Button({ type: ButtonType.Normal }) {
                      Row({ space: Tokens.spaceS }) {
                        Text(this.roleLabel(m.role, this.editingAgentLabel))
                          .constraintSize({ maxWidth: '45%' })
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                          .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('badge'))
                          .maxFontScale(Tokens.typeMaxScale('badge'))
                          .fontColor(Colors.secondary)
                        Column() {
                          if (m.role === 'user') {
                            Text(m.text).maxLines(3).textOverflow({ overflow: TextOverflow.Ellipsis })
                              .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
                              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontColor(Colors.ink)
                          } else {
                            MarkdownText({ text: compactShareExcerpt(m.text), compact: true, fixedType: true,
                              nativeTextSelection: false, outward: true, linksEnabled: false })
                              .constraintSize({ maxHeight: Number.parseFloat(Tokens.typeLineHeightVp('secondary',
                                this.env.fontScale, this.env.isCompactSlab)) * 3 }).clip(true)
                          }
                        }
                        .layoutWeight(1)
                        .alignItems(HorizontalAlign.Start)
                        if (this.editingRemovedIds.includes(m.message_id)) {
                          SymbolGlyph($r('sys.symbol.trash')).fontSize('14vp').fontColor([Colors.danger])
                        }
                      }.width('100%').padding(Tokens.spaceS)
                    }
                    .backgroundColor(this.editingRemovedIds.includes(m.message_id) ? Colors.dangerWash : Colors.control)
                    .borderRadius(Tokens.radiusControl)
                    .constraintSize({ minHeight: Tokens.touch })
                    .accessibilitySelected(this.editingRemovedIds.includes(m.message_id))
                    .hitTestBehavior(HitTestMode.Block)
                    .accessibilityText(this.roleLabel(m.role, this.editingAgentLabel) + ': ' + compactShareSnippet(m.text))
                    .onClick(() => { this.toggleEditRemoveMessage(m.message_id); })
                    .id('agent_share.edit.msg.' + m.message_id)
                  }, (m: PublicShareMessage) => 'edit:' + m.message_id)
                  if (this.editingNextCursor) {
                    Button(tr('share_load_more_messages'), { type: ButtonType.Capsule })
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .backgroundColor(Colors.control)
                      .fontColor(Colors.ink)
                      .enabled(!this.editLoadingMore)
                      .onClick(() => { void this.loadMoreEditMessages(); })
                  }
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
                .padding(Tokens.spaceL)
                .backgroundColor(Colors.surface)
                .borderRadius(PhoneStyle.cardRadius)
              }
              if (!this.editingReplacingSelection && this.catalog?.can_share && (!this.editingDetail || this.editingDetail.can_widen)) {
                Button(tr('share_replace_selection_action'), { type: ButtonType.Capsule })
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .backgroundColor(Colors.control)
                  .fontColor(Colors.ink)
                  .enabled(this.editingRemovedIds.length === 0 && !this.busy)
                  .onClick(() => {
                    this.editingRemovedIds = [];
                    this.editingReplacingSelection = true;
                    this.invalidateSanitizedPreview();
                  })
                  .id('agent_share.edit.replace')
              }

              if (this.editingShare.status === 'active') {
                Button(tr('sharing_stop'), { type: ButtonType.Capsule })
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .constraintSize({ minHeight: Tokens.touch })
                  .width('100%')
                  .backgroundColor(Colors.dangerWash)
                  .fontColor(Colors.danger)
                  .onClick(() => this.confirmRevokeShare(this.editingShare!))
                  .id('agent_share.edit.revoke')
              }
            }
          } else {
            if (this.missing.length > 0) {
              this.prerequisites()
            }
            if (this.errorCode && this.guidance().kind !== 'none') {
              this.guidanceCard(this.guidance())
            }
            if (this.shares.length > 0 || isListPreservingShareError(this.errorCode)) {
              ForEach(this.activeLinks(), (item: ShareMetadata) => {
                this.activeLink(item)
              }, (item: ShareMetadata) => item.share_id + ':' + String(item.revision) + ':' +
                String(!!item.public_url) + ':' + String(item.content_version))
              this.stoppedLinks()
            }
            if (!this.missing.length && this.catalog?.can_share) {
              Button(tr('share_new_link_action'), { type: ButtonType.Capsule })
                .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                .constraintSize({ minHeight: Tokens.touch })
                .width('100%')
                .backgroundColor(Colors.action)
                .fontColor(Colors.onAction)
                .onClick(() => { this.resetFormForCreate(); })
                .id('agent_share.new_link')
            }
          }
        }
        .width('100%')
        .enabled(!this.busy)
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceXl })
      }
      .width('100%')
      .layoutWeight(1)

      if (this.phase === 'form' && this.catalog && !this.missing.length && (!this.guidance().blocking || this.freshPreviewRequired || isPreviewRecoverableShareCode(this.errorCode))) {
        Divider().strokeWidth(Tokens.divider).color(Colors.divider)
        this.submitNote()
        Row({ space: Tokens.spaceS }) {
          Button(tr('share_preview_action'), { type: ButtonType.Capsule })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
            .backgroundColor(Colors.control)
            .fontColor(Colors.ink)
            .enabled(this.canRequestPreview())
            .onClick(() => { void this.openPreviewSheet(); })
            .id('agent_share.preview')
          Button(tr('share_create_action'), { type: ButtonType.Capsule })
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .constraintSize({ minHeight: Tokens.touch })
            .layoutWeight(1)
            .backgroundColor(Colors.action)
            .fontColor(Colors.onAction)
            .enabled(this.canCreateNow())
            .onClick(() => { void this.createShareLink(); })
            .id('agent_share.create')
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceM })
        .backgroundColor(Colors.sheetBackground)
        .id('agent_share.footer')
      } else if (this.phase === 'edit' && this.editingShare) {
        Divider().strokeWidth(Tokens.divider).color(Colors.divider)
        this.submitNote()
        Row({ space: Tokens.spaceS }) {
          Button(tr('share_preview_action'), { type: ButtonType.Capsule })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .fontColor(Colors.ink)
            .enabled(this.canRequestPreview())
            .onClick(() => { void this.openPreviewSheet(); })
            .id('agent_share.edit.preview')
          Button(tr('cancel'), { type: ButtonType.Capsule })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .fontColor(Colors.ink)
            .enabled(!this.busy)
            .onClick(() => { this.editingShare = undefined; this.editingDetail = undefined; this.errorCode = ''; this.freshPreviewRequired = false; this.phase = 'list'; })
          Button(tr(this.busy ? 'share_saving_action' : 'share_save_action'), { type: ButtonType.Capsule })
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .constraintSize({ minHeight: Tokens.touch })
            .layoutWeight(1)
            .backgroundColor(Colors.action)
            .fontColor(Colors.onAction)
            .enabled(this.canSaveEditedNow())
            .onClick(() => { void this.saveEditedShare(); })
            .id('agent_share.save_edit')
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceM })
        .backgroundColor(Colors.sheetBackground)
        .id('agent_share.edit.footer')
      }

      Column()
        .width(0)
        .height(0)
        .bindSheet($$this.previewSheetOpen, this.previewSheetBuilder(), {
          height: SheetSize.LARGE,
          showClose: false,
          dragBar: true,
          backgroundColor: Colors.sheetBackground,
          onWillDismiss: (action: DismissSheetAction) => { action.dismiss(); },
          onDisappear: () => { this.previewSheetOpen = false; }
        })
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('agent_share.sheet')
  }
}
