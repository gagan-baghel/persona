import { common } from '@kit.AbilityKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { fileIo, picker } from '@kit.CoreFileKit';
import { LengthMetrics } from '@kit.ArkUI';
import { util } from '@kit.ArkTS';
import type {
  WebPublishUpload,
  WebPublishArtifact,
  WebPublishConfig,
  WebPublishDraft,
  WebPublishEffectiveStatus,
  WebPublishLifetime,
  WebPublishOrigin,
  WebPublishVersion,
  WebPublishWarning
} from '../core/WebPublish';
import {
  canUpdateWebPage,
  initialWebPublishLifetime,
  webPublishHtmlBody,
  webPublishUploadPath,
  buildPermanentDeletePayload,
  canPermanentlyDeleteArtifact,
  filterWebPublishArtifacts,
  formatWebPublishBytes,
  mapWebPublishConflict,
  parseWebPublishArtifact,
  parseWebPublishConfig,
  parseWebPublishDraft,
  parseWebPublishVersion,
  permanentDeleteArtifactPath,
  validatedPreviewURL,
  validatedPublishedURL,
  webPublishLifetimeDays
} from '../core/WebPublish';
import { Colors } from '../design/Colors';
import { ButtonStyles, ScrollStyles } from '../design/Controls';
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
import { WebPublishPreview } from './WebPublishPreview';
import { PersonaEmptyState } from './PersonaEmptyState';

type FilterKind = 'all' | WebPublishEffectiveStatus;

/**
 * Native Web Publishing management, draft confirmation, bundle upload, origin-guarded
 * preview/open, version history/rollback, revoke/republish, and irreversible
 * permanent deletion for revoked sites (#25081 / #25174 / #25266 / #25333 / #6d9ba8e03b).
 */
@ComponentV2
export struct WebPublishPage {
  @Require @Param model: ClientModel;
  @Event onOpenLink: (address: string) => void = (_address: string): void => {};
  @Event onOpenAgentSession: (machineId: string, sessionId: string) => void = (_m: string, _s: string): void => {};
  @Event onClose: () => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  private pageScroll: Scroller = new Scroller();

  @Monitor('model.profile', 'model.connected', 'model.viewerRole')
  ownerChanged(): void {
    if (!this.mounted) return;
    this.resetOwner();
    void this.loadAll();
  }

  @Local private loading: boolean = false;
  @Local private busy: boolean = false;
  @Local private errorText: string = '';
  @Local private approvalRequired: boolean = false;
  @Local private config: WebPublishConfig | undefined = undefined;
  @Local private globallyPaused: boolean = false;
  @Local private artifacts: WebPublishArtifact[] = [];
  @Local private drafts: WebPublishDraft[] = [];
  @Local private filter: FilterKind = 'all';
  @Local private query: string = '';
  @Local private activeDraft: WebPublishDraft | undefined = undefined;
  @Local private draftViewRevision: number = 0;
  @Local private draftLifetime: WebPublishLifetime = '7d';
  @Local private draftAutoUpdate: boolean = false;
  @Local private versionArtifact: WebPublishArtifact | undefined = undefined;
  @Local private versions: WebPublishVersion[] = [];
  @Local private uploadTitle: string = '';
  @Local private uploadSummary: string = '';
  @Local private uploadOpen: boolean = false;
  @Local private uploadTarget: WebPublishArtifact | undefined = undefined;
  @Local private uploadDraft: WebPublishDraft | undefined = undefined;
  @Local private uploadHtml: string = '';
  @Local private pasting: boolean = false;
  private currentOwner: () => boolean = (): boolean => false;
  private reviewSeq: number = 0;
  private actionSeq: number = 0;
  private mounted: boolean = false;
  private reqSeq: number = 0;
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
    void this.loadAll();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.resetOwner();
  }

  private requestGuard(): () => boolean {
    const owner = this.model;
    const seq = this.reqSeq;
    const gen = owner.connectionGeneration();
    const scope = owner.scope();
    const role = owner.viewerRole, connected = owner.connected, demo = owner.demo;
    return (): boolean => this.mounted && seq === this.reqSeq && owner === this.model && owner.owns(gen, scope) &&
      role === owner.viewerRole && connected === owner.connected && demo === owner.demo;
  }

  private canManage(): boolean {
    return this.currentOwner() && this.model.viewerRole === 'full' && this.model.connected && !this.model.demo &&
      !this.busy && !this.loading && !!this.config?.enabled && !this.approvalRequired;
  }

  private showApprovalIfRequired(error: Object): boolean {
    if (mapWebPublishConflict(error) !== 'web_publish_owner_enrollment') return false;
    // Invalidate pending detail reads before hiding the old owner's controls.
    this.resetOwner();
    this.globallyPaused = false;
    this.approvalRequired = true;
    return true;
  }

  private async loadAll(): Promise<void> {
    const owner = this.model;
    ++this.reqSeq;
    const seq = this.reqSeq;
    const fresh = this.requestGuard();
    this.currentOwner = fresh;
    this.approvalRequired = false;
    if (!owner.connected && !owner.demo) {
      this.loading = false;
      this.errorText = tr('offline');
      return;
    }
    this.loading = true;
    this.errorText = '';
    try {
      const cfgRaw = await owner.repo().call('/api/v1/artifacts/config');
      if (!fresh()) return;
      const cfg = parseWebPublishConfig(cfgRaw);
      if (!cfg.enabled) {
        this.config = cfg;
        this.artifacts = [];
        this.drafts = [];
        return;
      }
      const listRaw = await owner.repo().call('/api/v1/artifacts');
      if (!fresh()) return;
      let drafts: WebPublishDraft[] = [];
      try {
        const draftsRaw = await owner.repo().call('/api/v1/artifact-drafts');
        if (!fresh()) return;
        drafts = Wire.rows(draftsRaw, 'drafts')
          .map((row: Record<string, Object>) => parseWebPublishDraft(row as Object))
          .filter((d: WebPublishDraft) => !!d.id && d.status === 'pending');
      } catch (err) {
        // Older servers may lack the optional draft list. An approval refusal covers the whole page.
        if (!fresh() || this.showApprovalIfRequired(err as Object)) return;
      }
      this.config = cfg;
      this.globallyPaused = Wire.bool(listRaw, 'globally_paused');
      this.artifacts = Wire.rows(listRaw, 'artifacts')
        .map((row: Record<string, Object>) => parseWebPublishArtifact(row as Object))
        .filter((item: WebPublishArtifact) => !!item.id);
      this.drafts = drafts;
    } catch (err) {
      if (!fresh() || this.showApprovalIfRequired(err as Object)) return;
      const msgKey = mapWebPublishConflict(err as Object);
      if (msgKey === 'web_publish_not_found' || msgKey === 'web_publish_disabled') {
        this.config = parseWebPublishConfig(Wire.payload(['enabled'], [false]));
      } else {
        if (!this.config?.enabled) this.config = undefined;
        this.errorText = tr(msgKey);
      }
    } finally {
      if (this.mounted && seq === this.reqSeq) {
        this.loading = false;
        if (!fresh() && !this.config) this.errorText = tr('offline');
      }
    }
  }

  private clearUpload(): void {
    this.releaseTextFocus();
    this.uploadOpen = false;
    this.uploadTarget = undefined;
    this.uploadDraft = undefined;
    this.uploadTitle = '';
    this.uploadSummary = '';
    this.uploadHtml = '';
    this.pasting = false;
  }

  private resetOwner(): void {
    this.reqSeq++;
    this.reviewSeq++;
    this.actionSeq++;
    this.busy = false;
    this.loading = false;
    this.clearUpload();
    this.activeDraft = undefined;
    this.versionArtifact = undefined;
    this.versions = [];
    this.artifacts = [];
    this.drafts = [];
    this.config = undefined;
    this.query = '';
    this.errorText = '';
  }

  private startUpload(artifact?: WebPublishArtifact): void {
    if (!this.canManage() || this.activeDraft || this.uploadOpen) return;
    if (artifact && (!canUpdateWebPage(artifact) || !this.artifacts.some((a: WebPublishArtifact) =>
      a.id === artifact.id && a.revision === artifact.revision && canUpdateWebPage(a)))) return;
    this.clearUpload();
    this.versionArtifact = undefined;
    this.versions = [];
    this.uploadTarget = artifact;
    this.uploadTitle = artifact?.title || '';
    this.uploadSummary = artifact?.summary || '';
    this.errorText = '';
    this.uploadOpen = true;
    this.toTop();
  }

  private toTop(): void {
    if (this.pageScroll) this.pageScroll.scrollEdge(Edge.Top);
  }

  private activeTarget(id: string): WebPublishArtifact | undefined {
    return this.artifacts.find((a: WebPublishArtifact) => a.id === id && canUpdateWebPage(a));
  }

  private draftReady(draft: WebPublishDraft): boolean {
    return !!draft.id && draft.status === 'pending' && draft.revision > 0 && !!draft.contentSha256 &&
      (!draft.targetArtifactId || !!this.activeTarget(draft.targetArtifactId));
  }

  private previewAddress(draft: WebPublishDraft): string {
    if (!this.config || !this.currentOwner() || this.model.demo || this.model.viewerRole !== 'full') return '';
    return validatedPreviewURL(draft.previewUrl, this.config, this.model.profile.baseUrl || '') || '';
  }

  private expiryText(draft: WebPublishDraft): string {
    const target = this.activeTarget(draft.targetArtifactId);
    const date = draft.currentExpiresAt || (draft.currentExpiryLongTerm ? '' : target?.expiresAt || '');
    const previous = date ? new Date(date).toLocaleString() :
      draft.currentExpiryLongTerm || target ? tr('web_publish_life_long_term') : tr('web_publish_life_keep');
    if (this.draftLifetime === 'keep') return tr('web_publish_keep_detail').replace('{expiry}', previous);
    return tr('web_publish_change_detail').replace('{expiry}', previous)
      .replace('{duration}', tr('web_publish_life_' + this.draftLifetime));
  }

  private async openDraftReview(draft: WebPublishDraft, uploaded: boolean = false): Promise<void> {
    if (!this.mounted || this.loading || !this.config?.enabled || !this.currentOwner()) return;
    const fresh = this.requestGuard();
    const ticket = ++this.reviewSeq;
    this.activeDraft = draft;
    this.draftViewRevision++;
    this.draftLifetime = initialWebPublishLifetime(draft);
    this.draftAutoUpdate = false;
    this.errorText = '';
    this.toTop();
    if (uploaded && draft.previewUrl) return;
    try {
      const raw = await this.model.repo().call('/api/v1/artifact-drafts/' + encodeURIComponent(draft.id));
      if (!fresh() || this.reviewSeq !== ticket || this.activeDraft?.id !== draft.id) return;
      const next = parseWebPublishDraft(Wire.object(raw, 'draft'), Wire.text(raw, 'preview_url'));
      if (next.id !== draft.id || next.targetArtifactId !== draft.targetArtifactId ||
        next.revision < draft.revision || next.status !== 'pending') return;
      if (next.revision !== draft.revision || next.contentSha256 !== draft.contentSha256) {
        this.draftLifetime = initialWebPublishLifetime(next);
        this.draftAutoUpdate = false;
        this.errorText = tr('web_publish_draft_changed');
        this.clearUpload();
      }
      this.activeDraft = next;
      this.draftViewRevision++;
      if (!next.allowAutoUpdateOptIn) this.draftAutoUpdate = false;
    } catch (err) {
      if (fresh() && this.reviewSeq === ticket) this.showApprovalIfRequired(err as Object);
    }
  }

  private backFromReview(): void {
    if (this.busy) return;
    this.reviewSeq++;
    this.activeDraft = undefined;
    this.errorText = '';
    this.uploadOpen = !!this.uploadDraft;
    this.toTop();
  }

  private async inactivePage(): Promise<void> {
    this.reviewSeq++;
    this.clearUpload();
    this.activeDraft = undefined;
    this.versionArtifact = undefined;
    this.versions = [];
    this.artifacts = [];
    this.drafts = [];
    toastCenter.error(tr('web_publish_not_active'));
    this.toTop();
    await this.loadAll();
    if (this.mounted && this.currentOwner() && !this.approvalRequired && !this.errorText) {
      this.errorText = tr('web_publish_not_active');
    }
  }

  private async publishActiveDraft(): Promise<void> {
    const draft = this.activeDraft;
    if (!draft || !this.canManage() || !this.draftReady(draft)) return;
    const fresh = this.requestGuard();
    this.reviewSeq++;
    const action = ++this.actionSeq;
    this.busy = true;
    this.errorText = '';
    try {
      const body = Wire.payload(
        ['expected_revision', 'content_sha256', 'confirmed', 'expires_in_days', 'auto_update'],
        [draft.revision, draft.contentSha256, true, webPublishLifetimeDays(this.draftLifetime), draft.allowAutoUpdateOptIn && this.draftAutoUpdate]
      );
      const result = await this.model.repo().call(
        '/api/v1/artifact-drafts/' + encodeURIComponent(draft.id) + '/publish',
        'POST', body, util.generateRandomUUID(), fresh
      );
      if (!fresh()) return;
      const published = parseWebPublishArtifact(Wire.object(result, 'artifact'));
      this.activeDraft = undefined;
      this.clearUpload();
      if (!published.id || (draft.targetArtifactId && published.id !== draft.targetArtifactId)) {
        toastCenter.error(tr('web_publish_unconfirmed'));
        await this.loadAll();
        return;
      }
      Haptics.success();
      toastCenter.success(tr(draft.targetArtifactId ? 'web_publish_updated' : 'web_publish_published_toast'));
      await this.loadAll();
      if (action !== this.actionSeq || !this.currentOwner() || this.errorText || !draft.targetArtifactId) return;
      const updated = this.activeTarget(draft.targetArtifactId);
      if (updated) {
        this.busy = false;
        await this.openVersions(updated);
      }
    } catch (err) {
      if (!fresh() || this.showApprovalIfRequired(err as Object)) return;
      Haptics.error();
      const key = mapWebPublishConflict(err as Object);
      if (key === 'web_publish_not_active') {
        await this.inactivePage();
        return;
      }
      if (key === 'web_publish_draft_changed') {
        this.clearUpload();
        this.activeDraft = undefined;
        await this.loadAll();
      }
      if (this.currentOwner() && !this.approvalRequired) {
        this.errorText = tr(key);
        toastCenter.error(this.errorText);
      }
    } finally {
      if (action === this.actionSeq) this.busy = false;
    }
  }

  private async declineActiveDraft(): Promise<void> {
    const draft = this.activeDraft;
    if (!draft || !this.canManage()) return;
    this.reviewSeq++;
    const fresh = this.requestGuard();
    const action = ++this.actionSeq;
    this.busy = true;
    try {
      await this.model.repo().call(
        '/api/v1/artifact-drafts/' + encodeURIComponent(draft.id) + '/decline',
        'POST',
        Wire.payload(['expected_revision'], [draft.revision]),
        util.generateRandomUUID()
      );
      if (!fresh()) return;
      Haptics.selection();
      this.clearUpload();
      this.activeDraft = undefined;
      await this.loadAll();
    } catch (err) {
      if (!fresh() || this.showApprovalIfRequired(err as Object)) return;
      Haptics.error();
      toastCenter.error(tr(mapWebPublishConflict(err as Object)));
    } finally {
      if (action === this.actionSeq) this.busy = false;
    }
  }

  private async cancelUpload(): Promise<void> {
    if (this.busy) return;
    if (this.uploadDraft) {
      this.activeDraft = this.uploadDraft;
      this.uploadOpen = false;
      await this.declineActiveDraft();
    } else {
      this.clearUpload();
      this.errorText = '';
    }
  }

  private async uploadLocalBundle(paste: boolean = false): Promise<void> {
    if (!this.canManage() || !this.uploadOpen || this.activeDraft || (paste && !this.uploadHtml.trim())) return;
    const target = this.uploadTarget;
    const previous = this.uploadDraft;
    const fields: WebPublishUpload = {
      title: this.uploadTitle, summary: this.uploadSummary,
      targetId: target?.id || '', draftId: previous?.id || ''
    };
    if (target && !this.activeTarget(target.id)) {
      await this.inactivePage();
      return;
    }
    const fresh = this.requestGuard();
    const current = (): boolean => fresh() && this.currentOwner() && this.uploadOpen &&
      (this.uploadTarget?.id || '') === fields.targetId && (this.uploadDraft?.id || '') === fields.draftId;
    const action = ++this.actionSeq;
    this.busy = true;
    this.errorText = '';
    try {
      let res: Record<string, Object>;
      if (paste) {
        res = await this.model.repo().call('/api/v1/artifact-drafts', 'POST',
          webPublishHtmlBody(fields, this.uploadHtml), util.generateRandomUUID(), current);
      } else {
        const host = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
        if (!host) return;
        const options = new picker.DocumentSelectOptions();
        options.maxSelectNumber = 1;
        options.fileSuffixFilters = ['HTML (.html)|.html', 'ZIP (.zip)|.zip'];
        const uris = await new picker.DocumentViewPicker(host).select(options);
        if (!current() || !uris.length) return;
        if (target && !this.activeTarget(target.id)) {
          await this.inactivePage();
          return;
        }
        const uri = uris[0];
        const lower = uri.split('?')[0].split('#')[0].toLowerCase();
        const contentType = lower.endsWith('.html') ? 'text/html' : lower.endsWith('.zip') ? 'application/zip' : '';
        if (!contentType) {
          this.errorText = tr('web_publish_unsupported_bundle');
          return;
        }
        const file = fileIo.openSync(uri, fileIo.OpenMode.READ_ONLY);
        let bytes: ArrayBuffer;
        try {
          const size = fileIo.statSync(file.fd).size;
          if (size <= 0 || size > 32 * 1024 * 1024) {
            this.errorText = tr(size <= 0 ? 'web_publish_unsupported_bundle' : 'web_publish_too_large');
            return;
          }
          bytes = new ArrayBuffer(size);
          if (fileIo.readSync(file.fd, bytes) !== size) {
            this.errorText = tr('web_publish_action_failed');
            return;
          }
        } finally {
          fileIo.closeSync(file);
        }
        res = await this.model.repo().uploadArtifactDraft(webPublishUploadPath(fields), bytes, contentType);
      }
      if (!current()) return;
      const draft = parseWebPublishDraft(Wire.object(res, 'draft'), Wire.text(res, 'preview_url'));
      if (!draft.id || draft.targetArtifactId !== fields.targetId || draft.status !== 'pending' ||
        (previous && (draft.id !== previous.id || draft.revision <= previous.revision))) {
        this.errorText = tr('web_publish_unconfirmed');
        return;
      }
      this.releaseTextFocus();
      this.uploadDraft = draft;
      this.uploadOpen = false;
      // Publishing depends on the draft receipt, never on the preview request or web view.
      this.busy = false;
      await this.openDraftReview(draft, true);
    } catch (err) {
      if (!current() || this.showApprovalIfRequired(err as Object)) return;
      Haptics.error();
      const key = mapWebPublishConflict(err as Object);
      if (key === 'web_publish_not_active') {
        await this.inactivePage();
        return;
      }
      this.errorText = tr(key);
      toastCenter.error(this.errorText);
    } finally {
      if (action === this.actionSeq) this.busy = false;
    }
  }

  private openSafeUrl(rawUrl: string, kind: 'preview' | 'published'): void {
    const cfg = this.config;
    if (!cfg) {
      toastCenter.error(tr('web_publish_origin_rejected'));
      return;
    }
    const appOrigin = this.model.profile.baseUrl || '';
    const safe = kind === 'preview'
      ? validatedPreviewURL(rawUrl, cfg, appOrigin)
      : validatedPublishedURL(rawUrl, cfg, appOrigin);
    if (!safe) {
      toastCenter.error(tr('web_publish_origin_rejected'));
      return;
    }
    this.onOpenLink(safe);
  }

  private async copyPublishedLink(artifact: WebPublishArtifact): Promise<void> {
    if (!this.canManage()) return;
    const fresh = this.requestGuard();
    const action = ++this.actionSeq;
    this.busy = true;
    try {
      let url = artifact.url;
      if (!url) {
        const res = await this.model.repo().call('/api/v1/artifacts/' + encodeURIComponent(artifact.id) + '/link');
        if (!fresh()) return;
        url = Wire.text(res, 'url');
      }
      const safe = this.config ? validatedPublishedURL(url, this.config, this.model.profile.baseUrl || '') : undefined;
      if (!safe) {
        toastCenter.error(tr('web_publish_origin_rejected'));
        return;
      }
      await pasteboard.getSystemPasteboard().setData(pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, safe));
      Haptics.success();
      toastCenter.success(tr('share_link_copied'));
    } catch (err) {
      if (!fresh() || this.showApprovalIfRequired(err as Object)) return;
      Haptics.error();
      toastCenter.error(tr(mapWebPublishConflict(err as Object)));
    } finally {
      if (action === this.actionSeq) this.busy = false;
    }
  }

  private async openVersions(artifact: WebPublishArtifact): Promise<void> {
    if (!this.canManage()) return;
    this.toTop();
    this.versionArtifact = artifact;
    this.versions = [];
    const fresh = this.requestGuard();
    const action = ++this.actionSeq;
    this.busy = true;
    try {
      const res = await this.model.repo().call('/api/v1/artifacts/' + encodeURIComponent(artifact.id) + '/versions');
      if (!fresh() || this.versionArtifact?.id !== artifact.id) return;
      this.versions = Wire.rows(res, 'versions').map((v: Record<string, Object>) => parseWebPublishVersion(v as Object));
    } catch (err) {
      if (!fresh() || this.showApprovalIfRequired(err as Object)) return;
      toastCenter.error(tr(mapWebPublishConflict(err as Object)));
    } finally {
      if (action === this.actionSeq) this.busy = false;
    }
  }

  private confirmRestore(artifact: WebPublishArtifact, ver: WebPublishVersion): void {
    if (!this.canManage() || !canUpdateWebPage(artifact) || artifact.currentVersion === ver.version) return;
    const fresh = this.requestGuard();
    this.getUIContext().showAlertDialog({
      title: tr('web_publish_restore_title').replace('{version}', String(ver.version)),
      message: tr('web_publish_restore_detail').replace('{name}', artifact.title || artifact.id),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: { value: tr('web_publish_restore_action'), action: () => {
        if (fresh() && this.versionArtifact === artifact && this.versions.includes(ver)) void this.restoreVersion(artifact, ver);
      } }
    });
  }

  private async restoreVersion(artifact: WebPublishArtifact, ver: WebPublishVersion): Promise<void> {
    if (!this.canManage() || !canUpdateWebPage(artifact) || artifact.currentVersion === ver.version ||
      this.activeTarget(artifact.id)?.revision !== artifact.revision) return;
    const fresh = this.requestGuard();
    const action = ++this.actionSeq;
    this.busy = true;
    try {
      await this.model.repo().call(
        '/api/v1/artifacts/' + encodeURIComponent(artifact.id) + '/restore',
        'POST',
        Wire.payload(['version', 'expected_revision'], [ver.version, artifact.revision]),
        util.generateRandomUUID(), fresh
      );
      if (!fresh()) return;
      Haptics.success();
      toastCenter.success(tr('web_publish_restored_toast'));
      this.versionArtifact = undefined;
      await this.loadAll();
    } catch (err) {
      if (!fresh() || this.showApprovalIfRequired(err as Object)) return;
      Haptics.error();
      const key = mapWebPublishConflict(err as Object);
      if (key === 'web_publish_not_active') await this.inactivePage();
      else toastCenter.error(tr(key));
    } finally {
      if (action === this.actionSeq) this.busy = false;
    }
  }

  private async toggleAutoUpdate(artifact: WebPublishArtifact, nextVal: boolean): Promise<void> {
    if (!this.canManage()) return;
    const fresh = this.requestGuard();
    const action = ++this.actionSeq;
    this.busy = true;
    try {
      await this.model.repo().call(
        '/api/v1/artifacts/' + encodeURIComponent(artifact.id),
        'PATCH',
        Wire.payload(['expected_revision', 'auto_update_enabled'], [artifact.revision, nextVal]),
        util.generateRandomUUID()
      );
      if (!fresh()) return;
      Haptics.selection();
      await this.loadAll();
    } catch (err) {
      if (!fresh() || this.showApprovalIfRequired(err as Object)) return;
      Haptics.error();
      toastCenter.error(tr(mapWebPublishConflict(err as Object)));
    } finally {
      if (action === this.actionSeq) this.busy = false;
    }
  }

  private confirmRevokeArtifact(artifact: WebPublishArtifact): void {
    const fresh = this.requestGuard();
    this.getUIContext().showAlertDialog({
      title: tr('web_publish_revoke_title'),
      message: tr('web_publish_revoke_body').replace('{name}', artifact.title || artifact.id),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('web_publish_revoke_action'),
        fontColor: Colors.danger,
        action: () => { if (fresh()) void this.revokeArtifact(artifact); }
      }
    });
  }

  private async revokeArtifact(artifact: WebPublishArtifact): Promise<void> {
    if (!this.canManage()) return;
    const fresh = this.requestGuard();
    const action = ++this.actionSeq;
    this.busy = true;
    try {
      await this.model.repo().call(
        '/api/v1/artifacts/' + encodeURIComponent(artifact.id),
        'DELETE',
        Wire.payload(['expected_revision'], [artifact.revision]),
        util.generateRandomUUID()
      );
      if (!fresh()) return;
      Haptics.success();
      toastCenter.success(tr('web_publish_revoked_toast'));
      await this.loadAll();
    } catch (err) {
      if (!fresh() || this.showApprovalIfRequired(err as Object)) return;
      Haptics.error();
      toastCenter.error(tr(mapWebPublishConflict(err as Object)));
    } finally {
      if (action === this.actionSeq) this.busy = false;
    }
  }

  private async republishArtifact(artifact: WebPublishArtifact): Promise<void> {
    if (!this.canManage()) return;
    const fresh = this.requestGuard();
    const action = ++this.actionSeq;
    this.busy = true;
    try {
      await this.model.repo().call(
        '/api/v1/artifacts/' + encodeURIComponent(artifact.id) + '/republish',
        'POST',
        Wire.payload(['expected_revision', 'expires_in_days'], [artifact.revision, 7]),
        util.generateRandomUUID()
      );
      if (!fresh()) return;
      Haptics.success();
      toastCenter.success(tr('web_publish_published_toast'));
      await this.loadAll();
    } catch (err) {
      if (!fresh() || this.showApprovalIfRequired(err as Object)) return;
      Haptics.error();
      toastCenter.error(tr(mapWebPublishConflict(err as Object)));
    } finally {
      if (action === this.actionSeq) this.busy = false;
    }
  }

  private confirmPermanentDelete(artifact: WebPublishArtifact): void {
    if (!canPermanentlyDeleteArtifact(artifact)) return;
    const fresh = this.requestGuard();
    this.getUIContext().showAlertDialog({
      title: tr('web_publish_perm_delete_title'),
      message: tr('web_publish_perm_delete_body').replace('{name}', artifact.title || artifact.id),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('web_publish_perm_delete_action'),
        fontColor: Colors.danger,
        action: () => {
          if (!fresh()) return;
          this.getUIContext().showAlertDialog({
            title: tr('web_publish_perm_delete_second_title'),
            message: tr('web_publish_perm_delete_second_body').replace('{name}', artifact.title || artifact.id),
            primaryButton: { value: tr('cancel'), action: () => {} },
            secondaryButton: {
              value: tr('web_publish_perm_delete_confirm_verb'),
              fontColor: Colors.danger,
              action: () => { if (fresh()) void this.executePermanentDelete(artifact); }
            }
          });
        }
      }
    });
  }

  private async executePermanentDelete(artifact: WebPublishArtifact): Promise<void> {
    if (!this.canManage() || !canPermanentlyDeleteArtifact(artifact)) return;
    const fresh = this.requestGuard();
    const action = ++this.actionSeq;
    this.busy = true;
    try {
      await this.model.repo().call(
        permanentDeleteArtifactPath(artifact.id),
        'POST',
        buildPermanentDeletePayload(artifact.revision),
        util.generateRandomUUID()
      );
      if (!fresh()) return;
      this.artifacts = this.artifacts.filter((item: WebPublishArtifact) => item.id !== artifact.id);
      if (this.versionArtifact?.id === artifact.id) {
        this.versionArtifact = undefined;
        this.versions = [];
      }
      Haptics.success();
      toastCenter.success(tr('web_publish_perm_deleted_toast'));
      await this.loadAll();
    } catch (err) {
      if (!fresh() || this.showApprovalIfRequired(err as Object)) return;
      Haptics.error();
      toastCenter.error(tr(mapWebPublishConflict(err as Object)));
      await this.loadAll();
    } finally {
      if (action === this.actionSeq) this.busy = false;
    }
  }

  private statusTone(artifact: WebPublishArtifact): PersonaStatusTone {
    if (artifact.effectiveStatus === 'active') return 'unread';
    if (artifact.effectiveStatus === 'expired') return 'working';
    return 'danger';
  }

  @Builder originBanner(origin: WebPublishOrigin, drafted: boolean) {
    if (origin.isAgentSession) {
      Button({ type: ButtonType.Normal }) {
        Row({ space: Tokens.spaceXs }) {
          SymbolGlyph(Symbols.agents).fontSize('13vp').fontColor([Colors.link]).accessibilityLevel('no')
          Text(tr(drafted ? 'web_publish_origin_drafted' : 'web_publish_origin_published')
            .replace('{session}', origin.sourceSessionTitle || tr('agents'))
            .replace('{computer}', origin.sourceMachineName || tr('machines')))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.link)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
        }
        .width('100%')
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 4, bottom: 4 })
      }
      .width('100%')
      .backgroundColor(Colors.control)
      .borderRadius(Tokens.radiusControl)
      .enabled(!!origin.sourceMachineId && !!origin.sourceSessionId)
      .onClick(() => {
        if (origin.sourceMachineId && origin.sourceSessionId) {
          this.onClose();
          this.onOpenAgentSession(origin.sourceMachineId, origin.sourceSessionId);
        }
      })
    }
  }

  @Builder reviewDraft(draft: WebPublishDraft) {
    Column({ space: Tokens.spaceM }) {
      PersonaSectionLabel({ text: tr(draft.targetArtifactId ? 'web_publish_review_version' : 'web_publish_draft_review') })
      if (draft.targetArtifactId) {
        this.hint(tr('web_publish_same_link'))
      }
      if (this.errorText) {
        this.errorHint()
      }
      Text(draft.title || tr('web_publish_untitled'))
        .fontSize(Tokens.typeSize('pageTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('pageTitle'))
        .maxFontScale(Tokens.typeMaxScale('pageTitle'))
        .fontWeight(FontWeight.Bold)
        .fontColor(Colors.ink)
      if (draft.summary) {
        Text(draft.summary)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
      }
      Text(tr(draft.fileCount === 1 ? 'web_publish_file_meta' : 'web_publish_files_meta')
        .replace('{count}', String(draft.fileCount))
        .replace('{size}', formatWebPublishBytes(draft.totalBytes)) + ' · ' + tr('web_publish_net_' + draft.networkLevel))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.secondary)
      this.originBanner(draft.origin, true)
      ForEach(draft.warnings.slice(), (w: WebPublishWarning, idx: number) => {
        Text((w.file ? w.file + ': ' : '') + (w.message || tr('web_publish_warning_secret')))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
          .padding(Tokens.spaceS)
          .backgroundColor(Colors.dangerWash)
          .borderRadius(Tokens.radiusControl)
          .width('100%')
      }, (w: WebPublishWarning, idx: number) => w.kind + ':' + w.file + ':' + String(idx))
      ForEach(draft.fallbackReasons.slice(), (reason: string, idx: number) => {
        Text(reason)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.working)
          .padding(Tokens.spaceS)
          .backgroundColor(Colors.workingWash)
          .borderRadius(Tokens.radiusControl)
          .width('100%')
      }, (reason: string, idx: number) => reason + ':' + String(idx))
      Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
        ForEach(draft.targetArtifactId ? ['keep', '1d', '7d', '30d', 'long_term'] :
          ['1d', '7d', '30d', 'long_term'], (lt: string) => {
          Button(tr('web_publish_life_' + lt), { type: ButtonType.Capsule })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(this.draftLifetime === lt ? Colors.action : Colors.control)
            .fontColor(this.draftLifetime === lt ? Colors.onAction : Colors.ink)
            .enabled(!this.busy).accessibilitySelected(this.draftLifetime === lt)
            .onClick(() => { this.draftLifetime = lt as WebPublishLifetime; })
            .id('web_publish.draft.life.' + lt)
        }, (lt: string) => lt)
      }.width('100%')
      if (draft.targetArtifactId) {
        Text(this.expiryText(draft)).fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary).width('100%').id('web_publish.draft.expiry')
      }
      if (draft.allowAutoUpdateOptIn) {
        Row({ space: Tokens.spaceS }) {
          Text(tr('web_publish_auto_update_optin')).layoutWeight(1).fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab)).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).fontColor(Colors.ink)
          Toggle({ type: ToggleType.Switch, isOn: this.draftAutoUpdate })
            .onChange((v: boolean) => { this.draftAutoUpdate = v; })
            .id('web_publish.draft.auto_update')
        }.width('100%').constraintSize({ minHeight: Tokens.touch })
      }
      Button(tr(draft.targetArtifactId ? 'web_publish_publish_version' : 'web_publish_confirm_action'),
        { type: ButtonType.Capsule })
        .attributeModifier(ButtonStyles.primary).width('100%')
        .enabled(this.canManage() && this.draftReady(draft))
        .onClick(() => { if (this.activeDraft === draft) void this.publishActiveDraft(); }).id('web_publish.draft.publish')
      if (this.previewAddress(draft)) {
        ForEach([this.previewAddress(draft)], (address: string) => {
          WebPublishPreview({ address: address })
        }, (address: string) => address)
        Button(tr('web_publish_open_preview'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.secondary).width('100%').enabled(!this.busy)
          .onClick(() => { if (this.activeDraft === draft) this.openSafeUrl(draft.previewUrl, 'preview'); })
          .id('web_publish.draft.preview')
      } else {
        this.hint(tr('web_publish_preview_failed'))
      }
      Button(tr('web_publish_decline_action'), { type: ButtonType.Capsule })
        .attributeModifier(ButtonStyles.quiet).fontColor(Colors.danger).width('100%').enabled(this.canManage())
        .onClick(() => { if (this.activeDraft === draft) void this.declineActiveDraft(); }).id('web_publish.draft.decline')
      Button(tr('back'), { type: ButtonType.Capsule })
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .constraintSize({ minHeight: Tokens.controlBar })
        .backgroundColor(Color.Transparent)
        .fontColor(Colors.secondary)
        .enabled(!this.busy).onClick(() => this.backFromReview()).id('web_publish.draft.back')
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
  }

  @Builder uploadForm() {
    Column({ space: Tokens.spaceM }) {
      PersonaSectionLabel({ text: tr(this.uploadTarget ? 'web_publish_new_version' : 'web_publish_upload_action') })
      if (this.uploadTarget) {
        Text(this.uploadTarget?.title || tr('web_publish_untitled'))
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab)).fontWeight(FontWeight.Medium)
          .minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontColor(Colors.ink).id('web_publish.upload.target')
        this.hint(tr('web_publish_same_link'))
      }
      TextInput({ text: this.uploadTitle, placeholder: tr('title') })
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .constraintSize({ minHeight: Tokens.touch }).backgroundColor(Colors.control).borderRadius(Tokens.radiusControl)
        .enabled(!this.busy).accessibilityText(tr('title')).onChange((v: string) => { this.uploadTitle = v; })
        .onFocus(() => this.updateTextFocus(true)).onBlur(() => this.updateTextFocus(false)).id('web_publish.upload.title')
      TextInput({ text: this.uploadSummary, placeholder: tr('web_publish_summary_hint') })
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .constraintSize({ minHeight: Tokens.touch }).backgroundColor(Colors.control).borderRadius(Tokens.radiusControl)
        .enabled(!this.busy).accessibilityText(tr('web_publish_summary_hint'))
        .onChange((v: string) => { this.uploadSummary = v; })
        .onFocus(() => this.updateTextFocus(true)).onBlur(() => this.updateTextFocus(false)).id('web_publish.upload.summary')
      Row({ space: Tokens.spaceS }) {
        this.sourceChoice(false)
        this.sourceChoice(true)
      }.width('100%')
      if (this.pasting) {
        TextArea({ text: this.uploadHtml, placeholder: tr('web_publish_html_hint') })
          .width('100%').height(156).fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .backgroundColor(Colors.control).borderRadius(Tokens.radiusControl)
          .enabled(!this.busy).accessibilityText(tr('web_publish_html_hint'))
          .onChange((v: string) => { this.uploadHtml = v; })
          .onFocus(() => this.updateTextFocus(true)).onBlur(() => this.updateTextFocus(false))
          .id('web_publish.upload.html')
      }
      if (this.errorText) this.errorHint()
      if (this.pasting) {
        Button(tr('web_publish_review_html'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.primary).width('100%')
          .enabled(this.canManage() && !!this.uploadHtml.trim())
          .onClick(() => { void this.uploadLocalBundle(true); }).id('web_publish.upload.review')
      } else {
        Button(tr('web_publish_choose_bundle'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.primary).width('100%')
          .enabled(this.canManage()).onClick(() => { void this.uploadLocalBundle(); }).id('web_publish.upload.pick')
      }
      Button(tr('cancel'), { type: ButtonType.Capsule })
        .attributeModifier(ButtonStyles.quiet).width('100%').enabled(!this.busy)
        .onClick(() => { void this.cancelUpload(); }).id('web_publish.upload.cancel')
    }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.inset)
      .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
  }

  @Builder sourceChoice(paste: boolean) {
    Button(tr(paste ? 'web_publish_paste' : 'web_publish_file'), { type: ButtonType.Normal })
      .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
      .layoutWeight(1).constraintSize({ minHeight: Tokens.touch }).borderRadius(Tokens.radiusControl)
      .fontColor(this.pasting === paste ? Colors.selectedFilterInk : Colors.secondary)
      .backgroundColor(this.pasting === paste ? Colors.selectedFilterFill : Colors.control).enabled(!this.busy)
      .accessibilitySelected(this.pasting === paste).onClick(() => { this.pasting = paste; })
      .id(paste ? 'web_publish.upload.paste' : 'web_publish.upload.file')
  }

  @Builder errorHint() {
    Text(this.errorText).fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
      .fontColor(Colors.danger).width('100%')
  }

  @Builder hint(value: string) {
    Text(value).fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
      .fontColor(Colors.secondary).width('100%')
  }

  build() {
    Column({ space: Tokens.spaceM }) {
      PersonaSheetHeader({
        title: tr('web_publish_title'),
        closeIdentity: 'web_publish.close',
        onClose: () => this.onClose()
      })

      Scroll(this.pageScroll) {
        Column({ space: Tokens.spaceM }) {
          if (this.loading && !this.config?.enabled) {
            Row() { LoadingProgress().width(28).height(28) }.width('100%').justifyContent(FlexAlign.Center).padding(Tokens.spaceXl)
          } else if (this.approvalRequired) {
            PersonaEmptyState({
              symbol: Symbols.device,
              title: tr('web_publish_owner_enrollment_title'),
              message: tr('web_publish_owner_enrollment'),
              identity: 'web_publish.approval',
              actionLabel: tr('retry'),
              onAction: () => { void this.loadAll(); }
            })
          } else if (!this.config && this.errorText) {
            PersonaEmptyState({
              symbol: Symbols.refresh,
              title: this.errorText,
              identity: 'web_publish.error',
              actionLabel: tr('retry'),
              onAction: () => { void this.loadAll(); }
            })
          } else if (this.config && !this.config.enabled) {
            PersonaEmptyState({
              symbol: $r('sys.symbol.globe_badge_heart'),
              title: tr('web_publish_disabled_title'),
              message: tr('web_publish_disabled_body'),
              identity: 'web_publish.disabled',
              actionLabel: tr('retry'),
              onAction: () => { void this.loadAll(); }
            })
          } else if (this.uploadOpen) {
            this.uploadForm()
          } else if (this.activeDraft) {
            // ArkUI may redraw outgoing controls after activeDraft clears. Bind each review to its own receipt.
            ForEach(this.activeDraft ? [this.activeDraft] : [], (draft: WebPublishDraft) => {
              this.reviewDraft(draft)
            }, (draft: WebPublishDraft) => draft.id + ':' + String(this.draftViewRevision))
          } else {
            if (this.errorText) {
              Text(this.errorText).fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.danger).width('100%')
            }
            if (this.globallyPaused) {
              Text(tr('web_publish_paused_notice'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.working)
                .padding(Tokens.spaceM)
                .backgroundColor(Colors.workingWash)
                .borderRadius(Tokens.radiusControl)
                .width('100%')
            }

            Row({ space: Tokens.spaceS }) {
              TextInput({ text: this.query, placeholder: tr('web_publish_search_placeholder') })
                .layoutWeight(1)
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .backgroundColor(Colors.control)
                .borderRadius(Tokens.radiusCapsule)
                .onChange((v: string) => { this.query = v; })
                .onFocus(() => { this.updateTextFocus(true); })
                .onBlur(() => { this.updateTextFocus(false); })
                .id('web_publish.search')
              Button(tr('web_publish_upload_action'), { type: ButtonType.Capsule })
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .backgroundColor(Colors.action)
                .fontColor(Colors.onAction)
                .enabled(this.canManage()).onClick(() => this.startUpload())
                .id('web_publish.upload_toggle')
            }.width('100%')

            Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              ForEach(['all', 'active', 'expired', 'revoked'], (fk: string) => {
                Button(tr('web_publish_filter_' + fk), { type: ButtonType.Capsule })
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(this.filter === fk ? Colors.action : Colors.control)
                  .fontColor(this.filter === fk ? Colors.onAction : Colors.ink)
                  .onClick(() => {
                    this.filter = fk === 'active' ? 'active' : (fk === 'expired' ? 'expired' : (fk === 'revoked' ? 'revoked' : 'all'));
                  })
                  .id('web_publish.filter.' + fk)
              }, (fk: string) => fk)
            }.width('100%')

            if (this.drafts.length > 0) {
              PersonaSectionLabel({ text: tr('web_publish_pending_drafts') })
              ForEach(this.drafts, (d: WebPublishDraft) => {
                Column({ space: Tokens.spaceXs }) {
                  Row({ space: Tokens.spaceS }) {
                    Text(d.title || tr('web_publish_untitled')).fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab)).minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle')).fontWeight(FontWeight.Medium).fontColor(Colors.ink).layoutWeight(1)
                    Button(tr('review'), { type: ButtonType.Capsule })
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                      .backgroundColor(Colors.action)
                      .fontColor(Colors.onAction)
                      .onClick(() => { void this.openDraftReview(d); })
                      .id('web_publish.draft.open.' + d.id)
                  }.width('100%')
                  this.originBanner(d.origin, true)
                }
                .width('100%')
                .padding(Tokens.spaceM)
                .backgroundColor(Colors.surface)
                .borderRadius(PhoneStyle.cardRadius)
              }, (d: WebPublishDraft) => d.id + ':' + String(d.revision))
            }

            if (this.versionArtifact) {
              Column({ space: Tokens.spaceS }) {
                Row({ space: Tokens.spaceS }) {
                  PersonaSectionLabel({ text: tr('web_publish_versions_heading') + ' · ' + (this.versionArtifact?.title || this.versionArtifact?.id || '') }).layoutWeight(1)
                  Button(tr('close'), { type: ButtonType.Capsule })
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                    .backgroundColor(Colors.control)
                    .fontColor(Colors.ink)
                    .onClick(() => { this.versionArtifact = undefined; this.versions = []; })
                }.width('100%')
                if (this.busy && !this.versions.length) {
                  LoadingProgress().width(28).height(28)
                }
                ForEach(this.versions, (ver: WebPublishVersion) => {
                  Row({ space: Tokens.spaceS }) {
                    Column({ space: 2 }) {
                      Text('v' + String(ver.version) + ' · ' + (ver.title || tr('web_publish_untitled')))
                        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab)).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).fontColor(Colors.ink)
                      if (ver.kind === 'owner' || ver.kind === 'restore') {
                        Text(tr(ver.kind === 'owner' ? 'web_publish_version_owner' : 'web_publish_version_restored'))
                          .fontSize(Tokens.caption).minFontScale(Tokens.typeMinScale('caption'))
                          .maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.secondary)
                          .id('web_publish.version.kind.' + String(ver.version))
                      }
                      Text(ver.createdAt + ' · ' + formatWebPublishBytes(ver.totalBytes))
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.secondary)
                    }.layoutWeight(1).alignItems(HorizontalAlign.Start)
                    if (this.versionArtifact && this.versionArtifact.currentVersion === ver.version) {
                      Text(tr('web_publish_current')).fontSize(Tokens.caption).fontColor(Colors.link)
                        .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
                        .id('web_publish.version.current.' + String(ver.version))
                    } else if (this.versionArtifact && canUpdateWebPage(this.versionArtifact)) {
                      Button(tr('web_publish_restore_action'), { type: ButtonType.Capsule })
                        .attributeModifier(ButtonStyles.secondary).enabled(this.canManage())
                        .onClick(() => { if (this.versionArtifact) this.confirmRestore(this.versionArtifact, ver); })
                        .id('web_publish.version.restore.' + String(ver.version))
                    }
                  }.width('100%')
                }, (ver: WebPublishVersion) => (this.versionArtifact?.id || '') + ':' +
                  String(this.versionArtifact?.revision) + ':' + String(ver.version))
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)
            }

            if (filterWebPublishArtifacts(this.artifacts, this.filter, this.query).length === 0) {
              PersonaEmptyState({
                symbol: $r('sys.symbol.globe_badge_heart'),
                title: tr('web_publish_empty_title'),
                message: tr('web_publish_empty_body'),
                identity: 'web_publish.empty'
              })
            } else {
              ForEach(filterWebPublishArtifacts(this.artifacts, this.filter, this.query), (item: WebPublishArtifact) => {
                Column({ space: Tokens.spaceS }) {
                  Row({ space: Tokens.spaceS }) {
                    Text(item.title || tr('web_publish_untitled'))
                      .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('cardTitle'))
                      .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.ink)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .layoutWeight(1)
                    PersonaStatusPill({
                      label: tr('web_publish_status_' + item.effectiveStatus),
                      tone: this.statusTone(item)
                    })
                  }.width('100%')
                  if (item.summary) {
                    Text(item.summary).fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary')).fontColor(Colors.secondary).maxLines(2)
                  }
                  Text(tr(item.fileCount === 1 ? 'web_publish_file_meta' : 'web_publish_files_meta')
                    .replace('{count}', String(item.fileCount))
                    .replace('{size}', formatWebPublishBytes(item.totalBytes)) + ' · ' + tr('web_publish_views_count').replace('{count}', String(item.views)))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                  this.originBanner(item.origin, false)

                  if (canUpdateWebPage(item)) {
                    Button(tr('web_publish_new_version'), { type: ButtonType.Capsule })
                      .attributeModifier(ButtonStyles.primary).width('100%')
                      .enabled(this.canManage()).accessibilityText(tr('web_publish_new_version') + ' · ' + item.title)
                      .onClick(() => this.startUpload(item)).id('web_publish.update.' + item.id)
                  }
                  if (item.autoUpdate && item.effectiveStatus !== 'revoked') {
                    Row({ space: Tokens.spaceS }) {
                      Text(tr('web_publish_auto_update_on')).layoutWeight(1).fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.secondary)
                      Button(tr('web_publish_turn_off_auto'), { type: ButtonType.Capsule })
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .constraintSize({ minHeight: Tokens.controlBar })
                        .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
                        .backgroundColor(Colors.control)
                        .fontColor(Colors.ink)
                        .onClick(() => { void this.toggleAutoUpdate(item, false); })
                        .id('web_publish.auto_off.' + item.id)
                    }.width('100%')
                  }

                  Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                    if (item.effectiveStatus === 'active' && item.url) {
                      Button(tr('open'), { type: ButtonType.Capsule })
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .constraintSize({ minHeight: Tokens.controlBar })
                        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                        .backgroundColor(Colors.control)
                        .fontColor(Colors.link)
                        .onClick(() => this.openSafeUrl(item.url, 'published'))
                        .id('web_publish.open.' + item.id)
                      Button(tr('share_copy_link'), { type: ButtonType.Capsule })
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .constraintSize({ minHeight: Tokens.controlBar })
                        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                        .backgroundColor(Colors.control)
                        .fontColor(Colors.ink)
                        .onClick(() => { void this.copyPublishedLink(item); })
                        .id('web_publish.copy.' + item.id)
                    }
                    Button(tr('web_publish_versions_action'), { type: ButtonType.Capsule })
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                      .backgroundColor(Colors.control)
                      .fontColor(Colors.ink)
                      .onClick(() => { void this.openVersions(item); })
                      .id('web_publish.versions.' + item.id)

                    if (item.effectiveStatus !== 'revoked') {
                      Button(tr('web_publish_revoke_action'), { type: ButtonType.Capsule })
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .constraintSize({ minHeight: Tokens.controlBar })
                        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                        .backgroundColor(Colors.dangerWash)
                        .fontColor(Colors.danger)
                        .onClick(() => this.confirmRevokeArtifact(item))
                        .id('web_publish.revoke.' + item.id)
                    } else {
                      Button(tr('web_publish_republish_action'), { type: ButtonType.Capsule })
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .constraintSize({ minHeight: Tokens.controlBar })
                        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                        .backgroundColor(Colors.control)
                        .fontColor(Colors.link)
                        .onClick(() => { void this.republishArtifact(item); })
                        .id('web_publish.republish.' + item.id)
                    }

                    if (canPermanentlyDeleteArtifact(item)) {
                      Button(tr('web_publish_perm_delete_action'), { type: ButtonType.Capsule })
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .constraintSize({ minHeight: Tokens.controlBar })
                        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                        .backgroundColor(Colors.dangerWash)
                        .fontColor(Colors.danger)
                        .onClick(() => this.confirmPermanentDelete(item))
                        .id('web_publish.perm_delete.' + item.id)
                    }
                  }.width('100%')
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
                .padding(Tokens.spaceL)
                .backgroundColor(Colors.surface)
                .borderRadius(PhoneStyle.cardRadius)
                .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
                .id('web_publish.row.' + item.id)
              }, (item: WebPublishArtifact) => item.id + ':' + String(item.revision) + ':' + item.effectiveStatus + ':' + (item.autoUpdate ? '1' : '0'))
            }
          }
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.spaceXl })
      }
      .attributeModifier(ScrollStyles.form)
      .width('100%')
      .layoutWeight(1)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('web_publish.page')
  }
}
