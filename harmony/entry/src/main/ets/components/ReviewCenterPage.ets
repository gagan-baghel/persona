import { common } from '@kit.AbilityKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { interfaceIntlLocale } from '../core/ClientLocale';
import {
  buildReviewInviteUrl,
  buildReviewThreadGroups,
  extractReviewTokenPath,
  filterReviewSnapshots,
  filterReviewThreadGroups,
  formatReviewTime,
  isResolvedStatus,
  isSafeExternalReviewUrl,
  nextToggleResolutionStatus,
  validateReviewPasscode
} from '../core/ReviewShares';
import type {
  ReviewCommentEvent,
  ReviewCommentResolutionStatus,
  ReviewCommentVisibility,
  ReviewDetailBundle,
  ReviewDetailTab,
  ReviewExternalComment,
  ReviewInviteSummary,
  ReviewListFilter,
  ReviewSnapshotStatus,
  ReviewSnapshotSummary,
  ReviewThreadGroup
} from '../core/ReviewShares';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill, PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneIconButton, PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import type { ClientModel } from '../models/ClientModel';
import { ReviewCenterStore, reviewCenterStore } from '../models/ReviewCenterStore';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { PersonaEmptyState } from './PersonaEmptyState';
import { ReviewDocument } from './ReviewDocument';

const REVIEW_LIST_FILTERS: ReviewListFilter[] = ['all', 'open', 'unread', 'archived'];
const REVIEW_DETAIL_TABS: ReviewDetailTab[] = ['open', 'all', 'resolved', 'invites', 'ledger', 'doc'];
// Bounds native rows in both dimensions (threads and the replies inside each thread).
const REVIEW_PAGE_SIZE: number = 8;

@ComponentV2
export struct ReviewCenterPage {
  @Require @Param model: ClientModel;
  @Param store: ReviewCenterStore = reviewCenterStore;
  @Param initialSnapshotId: string = '';
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private nowMs: number = Date.now();
  @Local private detailTab: ReviewDetailTab = 'open';
  @Local private sectionFilter: string = '';
  @Local private detailPages: Map<string, number> = new Map();
  @Local private baseLinkInput: string = '';
  @Local private editingBaseLink: boolean = false;
  @Local private passcodeDraft: string = '';
  @Local private showPasscodeEditor: boolean = false;
  @Local private revealPasscode: boolean = false;
  @Local private inviteLabelDraft: string = '';
  @Local private inviteBypassPasscode: boolean = true;
  @Local private activeThreadId: string = '';
  @Local private replyDraft: string = '';
  @Local private noteDraft: string = '';
  @Local private replyVisibility: ReviewCommentVisibility = 'public';

  private alive: boolean = false;
  private releaseStore: (() => void) | undefined = undefined;
  private snapshotOnShow: string = '';
  private snapshotOwner: ClientModel | undefined = undefined;
  private snapshotScope: string = '';
  private snapshotPairing: number = -1;
  private snapshotDemo: boolean = false;
  private replyRevision: number = 0;
  private noteRevision: number = 0;
  private passcodeRevision: number = 0;
  private inviteRevision: number = 0;

  private editInvite(label: string, bypass: boolean): void {
    if (this.inviteLabelDraft === label && this.inviteBypassPasscode === bypass) return;
    this.inviteRevision++;
    this.inviteLabelDraft = label;
    this.inviteBypassPasscode = bypass;
  }

  private editPasscode(text: string): void {
    if (this.passcodeDraft !== text) { this.passcodeRevision++; this.passcodeDraft = text; }
  }

  private editReply(text: string): void {
    if (this.replyDraft !== text) { this.replyRevision++; this.replyDraft = text; }
  }

  private editNote(text: string): void {
    if (this.noteDraft !== text) { this.noteRevision++; this.noteDraft = text; }
  }

  private chooseReplyVisibility(value: ReviewCommentVisibility): void {
    if (this.replyVisibility !== value) { this.replyRevision++; this.replyVisibility = value; }
  }

  aboutToAppear(): void {
    this.alive = true;
    this.selectEditor(this.initialSnapshotId);
    this.setPageVisible(true);
  }

  aboutToDisappear(): void {
    this.alive = false;
    this.setPageVisible(false);
  }

  private sameEditorOwner(): boolean {
    return this.snapshotOwner === this.model && this.snapshotScope === this.model.scope() &&
      this.snapshotPairing === this.model.pairingRevision() && this.snapshotDemo === this.model.demo;
  }

  private hasEditor(snapshotId: string): boolean {
    return this.alive && this.sameEditorOwner() && this.store.ownsDetailPage(this.releaseStore) &&
      this.snapshotOnShow === snapshotId && this.store.selectedId === snapshotId;
  }

  private selectEditor(id: string): void {
    if (this.snapshotOnShow === id && this.sameEditorOwner()) return;
    this.snapshotOnShow = id;
    this.replyRevision++;
    this.noteRevision++;
    this.passcodeRevision++;
    this.inviteRevision++;
    this.snapshotOwner = this.model;
    this.snapshotScope = this.model.scope();
    this.snapshotPairing = this.model.pairingRevision();
    this.snapshotDemo = this.model.demo;
    this.sectionFilter = '';
    this.detailPages = new Map();
    this.detailTab = 'open';
    this.activeThreadId = '';
    this.replyDraft = '';
    this.noteDraft = '';
    this.replyVisibility = 'public';
    this.showPasscodeEditor = false;
    this.passcodeDraft = '';
    this.revealPasscode = false;
    this.inviteLabelDraft = '';
    this.inviteBypassPasscode = true;
    this.baseLinkInput = '';
    this.editingBaseLink = false;
  }

  private setPageVisible(visible: boolean): void {
    if (!visible) {
      this.releaseStore?.();
      this.releaseStore = undefined;
      return;
    }
    if (!this.alive || this.releaseStore) return;
    this.nowMs = Date.now();
    this.releaseStore = this.store.attach(this.model, true);
    if (!this.sameEditorOwner()) this.selectEditor('');
    if (this.snapshotOnShow) {
      void this.openSnapshot(this.snapshotOnShow);
    } else {
      void this.store.refreshList(this.model);
    }
  }

  @Monitor('model', 'model.connected', 'model.profile', 'model.profile.manager', 'model.demo')
  syncReviewStore(): void {
    if (!this.sameEditorOwner()) this.selectEditor('');
    if (!this.store.ownsDetailPage(this.releaseStore)) return;
    this.store.configure(this.model);
    if (this.model.connected && this.snapshotOnShow && !this.store.selectedId) void this.openSnapshot(this.snapshotOnShow);
  }

  private async openSnapshot(id: string): Promise<void> {
    if (!this.store.ownsDetailPage(this.releaseStore)) return;
    if (!this.sameEditorOwner()) this.store.configure(this.model);
    const opening = this.snapshotOnShow !== id || !this.store.selectedId;
    this.selectEditor(id);
    this.nowMs = Date.now();
    if (opening && !this.baseLinkInput) {
      this.baseLinkInput = this.store.knownPublicUrl(id);
      this.editingBaseLink = !this.baseLinkInput;
    }
    await this.store.openShare(id, this.model);
  }

  private reloadForVisit(snapshotId: string): () => void {
    const model = this.model, lease = this.releaseStore, visit = this.store.captureSelectedVisit(snapshotId, model);
    return (): void => {
      if (this.model === model && this.releaseStore === lease && this.hasEditor(snapshotId) && visit()) void this.openSnapshot(snapshotId);
    };
  }

  private backToList(): void {
    if (!this.store.ownsDetailPage(this.releaseStore)) return;
    this.selectEditor('');
    this.store.closeShare();
    this.nowMs = Date.now();
    void this.store.refreshList(this.model);
  }

  private copyPlainText(value: string, toastKey: string): void {
    const clean = (value || '').trim();
    if (!clean) return;
    try {
      pasteboard.getSystemPasteboard().setData(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, clean)
      ).then(() => {
        if (!this.alive) return;
        Haptics.success();
        toastCenter.success(tr(toastKey));
      }).catch(() => {});
    } catch (_) {}
  }

  private openExternalUrl(rawUrl: string): void {
    if (!isSafeExternalReviewUrl(rawUrl)) return;
    const host = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
    host?.openLink(rawUrl).catch(() => {});
  }

  private filterLabelKey(filter: ReviewListFilter): string {
    if (filter === 'open') return 'review_center_filter_open';
    if (filter === 'unread') return 'review_center_filter_unread';
    if (filter === 'archived') return 'review_center_filter_archived';
    return 'review_center_filter_all';
  }

  private tabLabelKey(tab: ReviewDetailTab): string {
    if (tab === 'all') return 'review_center_tab_all';
    if (tab === 'resolved') return 'review_center_tab_resolved';
    if (tab === 'invites') return 'review_center_tab_invites';
    if (tab === 'ledger') return 'review_center_tab_ledger';
    if (tab === 'doc') return 'review_center_tab_doc';
    return 'review_center_tab_open';
  }

  private snapshotStatusLabelKey(status: ReviewSnapshotStatus): string {
    if (status === 'locked') return 'review_share_status_locked';
    if (status === 'expired') return 'review_share_status_expired';
    if (status === 'revoked') return 'review_share_status_revoked';
    return 'review_share_status_active';
  }

  private snapshotStatusTone(status: ReviewSnapshotStatus): PersonaStatusTone {
    if (status === 'locked') return 'needs';
    if (status === 'expired') return 'neutral';
    if (status === 'revoked') return 'danger';
    return 'unread';
  }

  private resolutionLabelKey(status: ReviewCommentResolutionStatus): string {
    if (status === 'in_progress') return 'review_share_status_in_progress';
    if (status === 'resolved') return 'review_share_status_resolved';
    if (status === 'wontfix') return 'review_share_status_wontfix';
    return 'review_share_status_open';
  }

  private resolutionTone(status: ReviewCommentResolutionStatus): PersonaStatusTone {
    if (status === 'in_progress') return 'working';
    if (status === 'resolved') return 'unread';
    if (status === 'wontfix') return 'neutral';
    return 'needs';
  }

  private effectiveShareUrl(reviewId: string): string {
    return this.store.knownPublicUrl(reviewId);
  }

  private saveBaseLink(reviewId: string): void {
    const resolved = this.store.rememberPublicUrl(reviewId, this.baseLinkInput);
    if (resolved) {
      this.baseLinkInput = resolved;
      this.editingBaseLink = false;
      Haptics.success();
    }
  }

  private pageIndex(key: string, total: number): number {
    return Math.min(this.detailPages.get(key) ?? 0, Math.max(0, Math.ceil(total / REVIEW_PAGE_SIZE) - 1));
  }

  private pageLabel(index: number, last: number): string {
    return tr('w44c_review_page').replace('{page}', String(index + 1)).replace('{total}', String(last + 1));
  }

  private selectPage(key: string, index: number): void {
    if ((this.detailPages.get(key) ?? 0) === index) return;
    const pages = new Map(this.detailPages);
    if (index > 0) pages.set(key, index);
    else pages.delete(key);
    this.detailPages = pages;
  }

  private pageRows<T>(rows: readonly T[], key: string): T[] {
    const start = this.pageIndex(key, rows.length) * REVIEW_PAGE_SIZE;
    return rows.slice(start, start + REVIEW_PAGE_SIZE);
  }

  @Computed get threadGroups(): ReviewThreadGroup[] {
    const bundle = this.store.detail;
    return bundle ? buildReviewThreadGroups(bundle.comments) : [];
  }

  @Computed get filteredThreads(): ReviewThreadGroup[] {
    const tab = this.detailTab;
    return tab === 'open' || tab === 'all' || tab === 'resolved' ? filterReviewThreadGroups(this.threadGroups, tab, this.sectionFilter) : [];
  }

  private chooseSection(key: string): void {
    if (key === this.sectionFilter) return;
    this.sectionFilter = key;
    this.selectPage('threads', 0);
  }

  @Computed get sectionKeys(): string[] {
    const seen = new Set<string>();
    const keys: string[] = [];
    const bundle = this.store.detail;
    if (!bundle) return keys;
    for (const c of bundle.comments) {
      if (c.section_key && !seen.has(c.section_key)) {
        seen.add(c.section_key);
        keys.push(c.section_key);
      }
    }
    return keys;
  }

  private sectionDisplayName(key: string, fallbackLabel: string = ''): string {
    return this.store.detail?.section_titles[key] || fallbackLabel || key;
  }

  private ledgerIndex(index: number): number {
    return this.pageIndex('ledger', this.store.detail?.events.length ?? 0) * REVIEW_PAGE_SIZE + index;
  }

  private confirmRevoke(id: string): void {
    if (!this.alive || !this.store.ownsDetailPage(this.releaseStore) || this.store.mutating) return;
    const model = this.model, lease = this.releaseStore, visit = this.store.captureDetailVisit(id, model);
    if (!visit()) return;
    try {
      this.getUIContext().showAlertDialog({
        title: tr('review_share_revoke_action'),
        message: tr('review_share_revoke_confirm'),
        autoCancel: true,
        alignment: DialogAlignment.Center,
        primaryButton: {
          value: tr('cancel'),
          action: () => {}
        },
        secondaryButton: {
          value: tr('review_share_revoke_action'),
          fontColor: Colors.danger,
          action: () => {
            if (!this.alive || !this.store.ownsDetailPage(lease) || this.releaseStore !== lease || this.model !== model || !visit()) return;
            void this.store.revokeShare(id, model);
          }
        }
      });
    } catch (_) {
      toastCenter.error(tr('review_share_confirm_required'));
    }
  }

  private async runDigest(snapshotId: string): Promise<void> {
    const res = await this.store.sendDigest(snapshotId, this.model);
    if (!this.alive) return;
    if (res) {
      Haptics.success();
      toastCenter.success(tr('review_share_digest_sent').replace('{count}', String(res.digested_count)));
    }
  }

  private async submitReply(snapshotId: string, root: ReviewExternalComment): Promise<void> {
    const model = this.model, draft = this.replyDraft, revision = this.replyRevision;
    const body = draft.trim(), visibility = this.replyVisibility;
    if (!body || this.store.mutating || !this.hasEditor(snapshotId) || this.activeThreadId !== root.id) return;
    // A write outlives the visibility lease, not the identity of the editor it came from.
    const releaseWrite = this.store.attach(model);
    try {
      const sent = await this.store.replyToComment(snapshotId, root, body, visibility, model);
      if (sent && this.alive && this.model === model && this.sameEditorOwner() && this.snapshotOnShow === snapshotId &&
          this.activeThreadId === root.id && this.replyRevision === revision && this.replyDraft === draft && this.replyVisibility === visibility) {
        this.editReply('');
        if (this.hasEditor(snapshotId)) Haptics.success();
      }
    } finally { releaseWrite(); }
  }

  private async applyResolution(
    snapshotId: string,
    root: ReviewExternalComment,
    nextStatus: ReviewCommentResolutionStatus
  ): Promise<void> {
    const model = this.model, revision = this.noteRevision;
    if (this.store.mutating || !this.hasEditor(snapshotId)) return;
    const note = this.activeThreadId === root.id ? this.noteDraft : '';
    const releaseWrite = this.store.attach(model);
    try {
      const ok = await this.store.updateCommentResolution(snapshotId, root.id, nextStatus, note, model);
      if (ok && this.alive && this.model === model && this.sameEditorOwner() && this.snapshotOnShow === snapshotId) {
        if (this.activeThreadId === root.id && this.noteRevision === revision && this.noteDraft === note) this.editNote('');
        if (this.hasEditor(snapshotId)) Haptics.success();
      }
    } finally { releaseWrite(); }
  }

  private inviteButtonForVisit(snapshotId: string): () => void {
    const visit = this.store.captureDetailVisit(snapshotId, this.model), lease = this.releaseStore;
    return (): void => {
      if (this.releaseStore === lease && visit()) void this.submitCreateInvite(snapshotId);
    };
  }

  private async submitCreateInvite(snapshotId: string): Promise<void> {
    const model = this.model, label = this.inviteLabelDraft.trim(), revision = this.inviteRevision;
    if (!label || this.store.mutating || !this.hasEditor(snapshotId)) return;
    const visit = this.store.captureDetailVisit(snapshotId, model);
    if (!visit()) return;
    const releaseWrite = this.store.attach(model);
    try {
      const created = await this.store.createInvite(snapshotId, label, this.inviteBypassPasscode, 168, model);
      // Hiding a page ends its visit but keeps the draft. A confirmed invite must not become sendable again.
      if (created && this.alive && this.model === model && this.sameEditorOwner() &&
          this.snapshotOnShow === snapshotId && this.inviteRevision === revision) {
        this.editInvite('', this.inviteBypassPasscode);
        if (this.hasEditor(snapshotId) && visit()) Haptics.success();
      }
    } finally { releaseWrite(); }
  }

  private async submitPasscodeUpdate(snapshotId: string): Promise<void> {
    const model = this.model, draft = this.passcodeDraft, revision = this.passcodeRevision;
    if (!this.hasEditor(snapshotId) || !this.showPasscodeEditor || !validateReviewPasscode(draft) || !draft.trim() || this.store.mutating) return;
    const releaseWrite = this.store.attach(model);
    try {
      const ok = await this.store.updateSharePasscode(snapshotId, draft, false, model);
      if (ok && this.alive && this.model === model && this.sameEditorOwner() && this.snapshotOnShow === snapshotId &&
          this.passcodeRevision === revision && this.passcodeDraft === draft) {
        this.editPasscode('');
        this.showPasscodeEditor = false;
        if (this.hasEditor(snapshotId)) Haptics.success();
      }
    } finally { releaseWrite(); }
  }

  @Builder listCard(item: ReviewSnapshotSummary) {
    Column({ space: Tokens.spaceS }) {
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        Text(item.title || item.token_preview || item.id)
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(600)
          .fontColor(Colors.ink)
          .flexGrow(1)
          .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
        PersonaStatusPill({
          tone: this.snapshotStatusTone(item.status),
          label: tr(this.snapshotStatusLabelKey(item.status)),
          identity: 'review_center.card.status.' + item.id
        })
      }.width('100%')

      if (item.source_item_id) {
        Text((item.source_machine ? item.source_machine + ' · ' : '') + item.source_item_id)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .width('100%')
      }

      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        if (item.unread_comment_count > 0 && item.status !== 'revoked' && item.status !== 'expired') {
          Row() {
            PersonaStatusPill({
              tone: 'unread',
              label: tr('review_center_unread_badge').replace('{count}', String(item.unread_comment_count)),
              showDot: true,
              identity: 'review_center.card.unread.' + item.id
            })
          }.margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
        }
        if (item.has_passcode) {
          Row() {
            PersonaStatusPill({
              tone: 'ai',
              label: tr('review_share_passcode_protected'),
              symbol: $r('sys.symbol.lock'),
              identity: 'review_center.card.passcode.' + item.id
            })
          }.margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
        }
        Text(
          tr('review_center_open_threads_count').replace('{count}', String(item.open_comment_count)) +
          ' · ' +
          tr('review_center_resolved_count').replace('{count}', String(item.resolved_comment_count))
        )
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
          .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
        if (item.asset_count > 0) {
          Text(tr('review_center_assets_count').replace('{count}', String(item.asset_count)))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
        }
        if (formatReviewTime(item.updated_at || item.created_at, this.nowMs, interfaceIntlLocale())) {
          Text(formatReviewTime(item.updated_at || item.created_at, this.nowMs, interfaceIntlLocale()))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .margin({ bottom: Tokens.spaceXs })
        }
      }.width('100%')
    }
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.surface)
    .borderRadius(Tokens.radiusCard)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCard })
    .onClick(() => {
      Haptics.tap();
      void this.openSnapshot(item.id);
    })
    .accessibilityText((item.title || item.id) + ', ' + tr(this.snapshotStatusLabelKey(item.status)))
    .id('review_center.card.' + item.id)
  }

  @Builder pageControls(key: string, index: number, last: number) {
    Flex({ wrap: FlexWrap.Wrap, justifyContent: FlexAlign.Center, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
      if (last > 1) {
        Button('1').attributeModifier(ButtonStyles.secondary)
          .accessibilityText(this.pageLabel(0, last)).enabled(index > 0)
          .onClick(() => this.selectPage(key, 0)).id('review_center.page.' + key + '.first')
      }
      PhoneIconButton({ symbol: Symbols.collapse, label: tr('decision_previous'), active: index > 0,
        identity: 'review_center.page.' + key + '.previous', action: () => this.selectPage(key, index - 1) })
      Text(String(index + 1) + ' / ' + String(last + 1))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
        .fontFeature(Tokens.tabularNumerals).fontColor(Colors.secondary)
        .padding({ left: Tokens.spaceS, right: Tokens.spaceS }).accessibilityText(this.pageLabel(index, last))
      PhoneIconButton({ symbol: Symbols.expand, label: tr('decision_next'), active: index < last,
        identity: 'review_center.page.' + key + '.next', action: () => this.selectPage(key, index + 1) })
      if (last > 1) {
        Button(String(last + 1)).attributeModifier(ButtonStyles.secondary)
          .accessibilityText(this.pageLabel(last, last)).enabled(index < last)
          .onClick(() => this.selectPage(key, last)).id('review_center.page.' + key + '.last')
      }
    }.width('100%')
  }

  @Builder pageNavigation(key: string, total: number) {
    if (total > REVIEW_PAGE_SIZE) {
      this.pageControls(key, this.pageIndex(key, total), Math.ceil(total / REVIEW_PAGE_SIZE) - 1)
    }
  }

  @Builder threadCard(snapshotId: string, entry: RepeatItem<ReviewThreadGroup>) {
    Column({ space: Tokens.spaceS }) {
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        Text(entry.item.root.author_name || entry.item.root.invite_label || 'Reviewer')
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(600)
          .fontColor(Colors.ink)
          .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })

        if (entry.item.root.author_role === 'owner') {
          Row() {
            PersonaStatusPill({ tone: 'ai', label: tr('review_share_owner_badge') })
          }.margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
        }
        if (entry.item.root.visibility === 'internal') {
          Row() {
            PersonaStatusPill({ tone: 'neutral', label: tr('review_share_internal_badge') })
          }.margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
        }
        Row() {
          PersonaStatusPill({
            tone: this.resolutionTone(entry.item.resolvedStatus),
            label: tr(this.resolutionLabelKey(entry.item.resolvedStatus)),
            identity: 'review_center.thread.status.' + entry.item.root.id
          })
        }.margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
        if (formatReviewTime(entry.item.root.created_at, this.nowMs, interfaceIntlLocale())) {
          Text(formatReviewTime(entry.item.root.created_at, this.nowMs, interfaceIntlLocale()))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .margin({ bottom: Tokens.spaceXs })
        }
      }.width('100%')

      if (entry.item.root.section_key) {
        Text(this.sectionDisplayName(entry.item.root.section_key, entry.item.root.section_label))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.link)
          .width('100%')
      }

      if (entry.item.root.quote_text) {
        Text('“' + entry.item.root.quote_text + '”')
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .padding({ left: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .border({ width: { left: 2 }, color: Colors.divider })
          .width('100%')
      }

      Text(entry.item.root.body)
        .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyReading'))
        .maxFontScale(Tokens.typeMaxScale('bodyReading'))
        .lineHeight(Tokens.typeLineHeightVp('bodyReading', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.ink)
        .copyOption(CopyOptions.LocalDevice)
        .width('100%')

      if (entry.item.root.resolution_note) {
        Text(entry.item.root.resolution_note)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .padding(Tokens.spaceS)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .width('100%')
      }

      if (entry.item.replies.length > 0) {
        Column({ space: Tokens.spaceS }) {
          this.pageNavigation('replies.' + entry.item.root.id, entry.item.replies.length)
          Repeat<ReviewExternalComment>(this.pageRows(entry.item.replies, 'replies.' + entry.item.root.id)).each((reply: RepeatItem<ReviewExternalComment>) => {
            Column({ space: Tokens.spaceXs }) {
              Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
                Text(reply.item.author_name || tr('review_share_owner_badge'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontWeight(600)
                  .fontColor(Colors.ink)
                  .margin({ right: Tokens.spaceS })
                if (reply.item.author_role === 'owner') {
                  Row() {
                    PersonaStatusPill({ tone: 'ai', label: tr('review_share_owner_badge') })
                  }.margin({ right: Tokens.spaceS })
                }
                if (reply.item.visibility === 'internal') {
                  Row() {
                    PersonaStatusPill({ tone: 'neutral', label: tr('review_share_internal_badge') })
                  }.margin({ right: Tokens.spaceS })
                }
                if (formatReviewTime(reply.item.created_at, this.nowMs, interfaceIntlLocale())) {
                  Text(formatReviewTime(reply.item.created_at, this.nowMs, interfaceIntlLocale()))
                    .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                }
              }.width('100%')

              Text(reply.item.body)
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.ink)
                .copyOption(CopyOptions.LocalDevice)
                .width('100%')
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusControl)
            .id('review_center.reply.' + reply.item.id)
          }).key((row: ReviewExternalComment) => row.id)
        }.width('100%').padding({ left: Tokens.spaceM })
      }

      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        Button({ type: ButtonType.Capsule }) {
          Text(tr(isResolvedStatus(entry.item.resolvedStatus) ? 'review_share_reopen_action' : 'review_share_resolve_action'))
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.link)
        }
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .backgroundColor(Colors.control)
        .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
        .enabled(!this.store.mutating)
        .accessibilityText(tr(isResolvedStatus(entry.item.resolvedStatus) ? 'review_share_reopen_action' : 'review_share_resolve_action'))
        .onClick(() => {
          const targetStatus = nextToggleResolutionStatus(entry.item.resolvedStatus);
          void this.applyResolution(snapshotId, entry.item.root, targetStatus);
        })
        .id('review_center.thread.toggle.' + entry.item.root.id)

        Button({ type: ButtonType.Capsule }) {
          Text(tr('review_share_reply_send'))
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(this.activeThreadId === entry.item.root.id ? Colors.selectedFilterInk : Colors.link)
        }
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .backgroundColor(this.activeThreadId === entry.item.root.id ? Colors.selectedFilterFill : Colors.control)
        .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
        .accessibilityText(tr('review_share_reply_send'))
        .onClick(() => {
          this.replyRevision++;
          this.noteRevision++;
          if (this.activeThreadId === entry.item.root.id) {
            this.activeThreadId = '';
            this.replyDraft = '';
            this.noteDraft = '';
          } else {
            this.activeThreadId = entry.item.root.id;
            this.replyDraft = '';
            this.noteDraft = entry.item.root.resolution_note || '';
          }
        })
        .id('review_center.thread.reply_open.' + entry.item.root.id)

        if (entry.item.resolvedStatus !== 'in_progress') {
          Button({ type: ButtonType.Capsule }) {
            Text(tr('review_share_in_progress_action'))
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontColor(Colors.secondary)
          }
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(Colors.control)
          .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
          .enabled(!this.store.mutating)
          .accessibilityText(tr('review_share_in_progress_action'))
          .onClick(() => { void this.applyResolution(snapshotId, entry.item.root, 'in_progress'); })
          .id('review_center.thread.in_progress.' + entry.item.root.id)
        }

        if (entry.item.resolvedStatus !== 'wontfix') {
          Button({ type: ButtonType.Capsule }) {
            Text(tr('review_share_wontfix_action'))
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontColor(Colors.secondary)
          }
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(Colors.control)
          .margin({ bottom: Tokens.spaceXs })
          .enabled(!this.store.mutating)
          .accessibilityText(tr('review_share_wontfix_action'))
          .onClick(() => { void this.applyResolution(snapshotId, entry.item.root, 'wontfix'); })
          .id('review_center.thread.wontfix.' + entry.item.root.id)
        }
      }.width('100%')

      if (this.activeThreadId === entry.item.root.id) {
        Column({ space: Tokens.spaceS }) {
          TextInput({ text: this.noteDraft, placeholder: tr('review_share_fix_note_placeholder') })
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink)
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusControl)
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .onChange((val: string) => { this.editNote(val); })
            .id('review_center.thread.note.' + entry.item.root.id)

          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
            Button({ type: ButtonType.Capsule }) {
              Text(tr('review_share_visibility_public'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(this.replyVisibility === 'public' ? Colors.selectedFilterInk : Colors.ink)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(this.replyVisibility === 'public' ? Colors.selectedFilterFill : Colors.control)
            .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
            .accessibilityText(tr('review_share_visibility_public'))
            .onClick(() => { this.chooseReplyVisibility('public'); })
            .id('review_center.thread.visibility.public.' + entry.item.root.id)

            Button({ type: ButtonType.Capsule }) {
              Text(tr('review_share_visibility_internal'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(this.replyVisibility === 'internal' ? Colors.selectedFilterInk : Colors.ink)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(this.replyVisibility === 'internal' ? Colors.selectedFilterFill : Colors.control)
            .margin({ bottom: Tokens.spaceXs })
            .accessibilityText(tr('review_share_visibility_internal'))
            .onClick(() => { this.chooseReplyVisibility('internal'); })
            .id('review_center.thread.visibility.internal.' + entry.item.root.id)
          }.width('100%')

          TextArea({ text: this.replyDraft, placeholder: tr('review_share_reply_placeholder') })
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.ink)
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusControl)
            .constraintSize({ minHeight: Tokens.input })
            .padding(Tokens.spaceM)
            .onChange((val: string) => { this.editReply(val); })
            .id('review_center.thread.reply_input.' + entry.item.root.id)

          Button(tr('review_share_reply_send'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.primaryFor(this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .width('100%')
            .accessibilityText(tr('review_share_reply_send'))
            .enabled(!!this.replyDraft.trim() && !this.store.mutating)
            .onClick(() => { void this.submitReply(snapshotId, entry.item.root); })
            .id('review_center.thread.reply_send.' + entry.item.root.id)
        }
        .width('100%')
        .padding({ top: Tokens.spaceS })
      }
    }
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.surface)
    .borderRadius(Tokens.radiusCard)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCard })
    .id('review_center.thread.' + entry.item.root.id)
  }

  @Builder invitesTabContent(snapshotId: string) {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceS }) {
        TextInput({ text: this.inviteLabelDraft, placeholder: tr('review_share_invite_label_placeholder') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .onChange((val: string) => { this.editInvite(val, this.inviteBypassPasscode); })
          .id('review_center.invite.label')

        Row({ space: Tokens.spaceS }) {
          Checkbox({ name: 'review_invite_bypass' })
            .select(this.inviteBypassPasscode)
            .selectedColor(Colors.action)
            .onChange((checked: boolean) => { this.editInvite(this.inviteLabelDraft, checked); })
          Text(tr('review_share_invite_bypass'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink)
            .layoutWeight(1)
        }
        .width('100%')
        .constraintSize({ minHeight: Tokens.controlBar })
        .accessibilityText(tr('review_share_invite_bypass'))
        .onClick(() => { this.editInvite(this.inviteLabelDraft, !this.inviteBypassPasscode); })
        .id('review_center.invite.bypass')

        Button(tr('review_share_invite_create'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.primaryFor(this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .width('100%')
          .accessibilityText(tr('review_share_invite_create'))
          .enabled(!!this.inviteLabelDraft.trim() && !this.store.mutating && this.store.detail!.review.status !== 'revoked' && this.store.detail!.review.status !== 'expired')
          .onClick(this.inviteButtonForVisit(snapshotId))
          .id('review_center.invite.create')
      }
      .width('100%')
      .padding(Tokens.spaceL)
      .backgroundColor(Colors.surface)
      .borderRadius(Tokens.radiusCard)

      if (this.store.detail!.invites.length === 0) {
        Text(tr('review_share_invite_empty'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .width('100%')
      } else {
        ForEach(
          this.store.detail!.invites.slice(),
          (invite: ReviewInviteSummary) => {
            Column({ space: Tokens.spaceS }) {
              Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
                Text(invite.reviewer_label)
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .fontWeight(600)
                  .fontColor(Colors.ink)
                  .flexGrow(1)
                  .margin({ right: Tokens.spaceS })
                PersonaStatusPill({
                  tone: invite.status === 'active' ? 'unread' : invite.status === 'revoked' ? 'danger' : 'neutral',
                  label: tr(invite.status === 'active' ? 'review_share_status_active' : invite.status === 'revoked' ? 'review_share_status_revoked' : 'review_share_status_expired')
                })
              }.width('100%')

              if (formatReviewTime(invite.expires_at, this.nowMs, interfaceIntlLocale(), true) || formatReviewTime(invite.last_used_at, this.nowMs, interfaceIntlLocale())) {
                Text(
                  [
                    formatReviewTime(invite.last_used_at, this.nowMs, interfaceIntlLocale()),
                    formatReviewTime(invite.expires_at, this.nowMs, interfaceIntlLocale(), true)
                  ].filter((s: string) => s.length > 0).join(' · ')
                )
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .width('100%')
              }

              if (invite.status === 'active' && invite.signed_token) {
                Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
                  Button({ type: ButtonType.Capsule }) {
                    Text(tr(this.effectiveShareUrl(snapshotId) ? 'review_share_invite_copy_url' : 'review_share_invite_copy_token'))
                      .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                      .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                      .fontColor(Colors.link)
                  }
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(Colors.control)
                  .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
                  .accessibilityText(tr(this.effectiveShareUrl(snapshotId) ? 'review_share_invite_copy_url' : 'review_share_invite_copy_token'))
                  .onClick(() => {
                    const built = buildReviewInviteUrl(this.effectiveShareUrl(snapshotId), invite.signed_token);
                    this.copyPlainText(built, 'review_share_link_copied');
                  })
                  .id('review_center.invite.copy.' + invite.id)

                  Button({ type: ButtonType.Capsule }) {
                    Text(tr('review_share_invite_revoke'))
                      .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                      .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                      .fontColor(Colors.danger)
                  }
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(Colors.dangerWash)
                  .margin({ bottom: Tokens.spaceXs })
                  .enabled(!this.store.mutating)
                  .accessibilityText(tr('review_share_invite_revoke'))
                  .onClick(() => { void this.store.revokeInvite(snapshotId, invite.id, this.model); })
                  .id('review_center.invite.revoke.' + invite.id)
                }.width('100%')
              }
            }
            .width('100%')
            .padding(Tokens.spaceL)
            .backgroundColor(Colors.surface)
            .borderRadius(Tokens.radiusCard)
          },
          (invite: ReviewInviteSummary) =>
            invite.id + ':' + invite.status + ':' + invite.last_used_at + ':' + invite.revoked_at + ':' + invite.reviewer_label
        )
      }
    }.width('100%')
  }

  @Builder detailContent(snapshotId: string) {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceS }) {
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
          Row() {
            PersonaStatusPill({
              tone: this.snapshotStatusTone(this.store.detail!.review.status),
              label: tr(this.snapshotStatusLabelKey(this.store.detail!.review.status))
            })
          }.margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })

          if (this.store.detail!.review.has_passcode) {
            Row() {
              PersonaStatusPill({
                tone: 'ai',
                label: tr('review_share_passcode_protected'),
                symbol: $r('sys.symbol.lock')
              })
            }.margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
          }
          if (formatReviewTime(this.store.detail!.review.created_at, this.nowMs, interfaceIntlLocale())) {
            Text(formatReviewTime(this.store.detail!.review.created_at, this.nowMs, interfaceIntlLocale()))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
          }
          if (formatReviewTime(this.store.detail!.review.expires_at, this.nowMs, interfaceIntlLocale(), true)) {
            Text(formatReviewTime(this.store.detail!.review.expires_at, this.nowMs, interfaceIntlLocale(), true))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .margin({ bottom: Tokens.spaceXs })
          }
        }.width('100%')

        if (this.effectiveShareUrl(snapshotId) && !this.editingBaseLink) {
          if (extractReviewTokenPath(this.effectiveShareUrl(snapshotId))) {
            Text(extractReviewTokenPath(this.effectiveShareUrl(snapshotId)))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFamily('monospace')
              .fontColor(Colors.link)
              .width('100%')
          }
          Text(this.effectiveShareUrl(snapshotId))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontFamily('monospace')
            .fontColor(Colors.ink)
            .copyOption(CopyOptions.LocalDevice)
            .wordBreak(WordBreak.BREAK_ALL)
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusControl)
        } else {
          Text(tr('review_share_link_unavailable_reopen'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .width('100%')
          Row({ space: Tokens.spaceS }) {
            TextInput({ text: this.baseLinkInput, placeholder: tr('review_share_base_link_placeholder') })
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.ink)
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .layoutWeight(1)
              .onChange((val: string) => {
                this.baseLinkInput = val;
              })
              .id('review_center.detail.base_link')

            Button({ type: ButtonType.Capsule }) {
              Text(tr('save'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.onAction)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.action)
            .accessibilityText(tr('save'))
            .enabled(!!this.baseLinkInput.trim())
            .onClick(() => { this.saveBaseLink(snapshotId); })
            .id('review_center.detail.base_link.save')

            if (this.effectiveShareUrl(snapshotId)) {
              Button({ type: ButtonType.Capsule }) {
                Text(tr('cancel'))
                  .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                  .fontColor(Colors.ink)
              }
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.control)
              .accessibilityText(tr('cancel'))
              .onClick(() => {
                this.baseLinkInput = this.effectiveShareUrl(snapshotId);
                this.editingBaseLink = false;
              })
              .id('review_center.detail.base_link.cancel')
            }
          }.width('100%').alignItems(VerticalAlign.Center)
        }

        if (this.store.lastCreatedPasscode && this.store.lastCreatedSnapshotId === snapshotId) {
          Row({ space: Tokens.spaceS }) {
            Text(this.revealPasscode ? this.store.lastCreatedPasscode : '••••••••')
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFamily('monospace')
              .fontColor(Colors.ink)
              .layoutWeight(1)
            Button({ type: ButtonType.Capsule }) {
              Text(tr(this.revealPasscode ? 'review_share_passcode_hide' : 'review_share_passcode_reveal'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.link)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .accessibilityText(tr(this.revealPasscode ? 'review_share_passcode_hide' : 'review_share_passcode_reveal'))
            .onClick(() => { this.revealPasscode = !this.revealPasscode; })
            .id('review_center.detail.passcode_reveal')

            Button({ type: ButtonType.Capsule }) {
              Text(tr('review_share_passcode_copy'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.link)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .accessibilityText(tr('review_share_passcode_copy'))
            .onClick(() => this.copyPlainText(this.store.lastCreatedPasscode, 'review_share_passcode_copied'))
            .id('review_center.detail.passcode_copy')
          }.width('100%').alignItems(VerticalAlign.Center)
        }

        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
          if (this.effectiveShareUrl(snapshotId)) {
            Button({ type: ButtonType.Capsule }) {
              Text(tr('review_share_copy_link'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.link)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
            .accessibilityText(tr('review_share_copy_link'))
            .onClick(() => this.copyPlainText(this.effectiveShareUrl(snapshotId), 'review_share_link_copied'))
            .id('review_center.detail.copy_link')

            if (isSafeExternalReviewUrl(this.effectiveShareUrl(snapshotId))) {
              Button({ type: ButtonType.Capsule }) {
                Text(tr('review_share_open_link'))
                  .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                  .fontColor(Colors.link)
              }
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.control)
              .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
              .accessibilityText(tr('review_share_open_link'))
              .onClick(() => this.openExternalUrl(this.effectiveShareUrl(snapshotId)))
              .id('review_center.detail.open_link')
            }

            if (!this.editingBaseLink) {
              Button({ type: ButtonType.Capsule }) {
                Text(tr('edit'))
                  .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                  .fontColor(Colors.secondary)
              }
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.control)
              .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
              .accessibilityText(tr('edit'))
              .onClick(() => {
                this.baseLinkInput = this.effectiveShareUrl(snapshotId);
                this.editingBaseLink = true;
              })
              .id('review_center.detail.edit_link')
            }
          }

          if (this.store.detail!.review.unread_comment_count > 0) {
            Button(tr('w44c_review_mark_all_read'))
              .attributeModifier(ButtonStyles.secondary)
              .enabled(!this.store.mutating)
              .accessibilityText(tr('w44c_review_mark_all_read'))
              .onClick(() => {
                if (this.hasEditor(snapshotId)) void this.store.markAllCommentsRead(snapshotId, this.model);
              })
              .id('review_center.detail.mark_all_read')
          }
          if (this.store.detail!.review.status !== 'revoked' && this.store.detail!.review.status !== 'expired') {
            Button({ type: ButtonType.Capsule }) {
              Text(tr(this.store.detail!.review.locked ? 'review_share_unlock_action' : 'review_share_lock_action'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.link)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
            .enabled(!this.store.mutating)
            .accessibilityText(tr(this.store.detail!.review.locked ? 'review_share_unlock_action' : 'review_share_lock_action'))
            .onClick(() => { void this.store.setShareLocked(snapshotId, !this.store.detail!.review.locked, this.model); })
            .id('review_center.detail.lock')

            Button({ type: ButtonType.Capsule }) {
              Text(tr('review_share_passcode_update'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.link)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
            .accessibilityText(tr('review_share_passcode_update'))
            .onClick(() => { this.showPasscodeEditor = !this.showPasscodeEditor; })
            .id('review_center.detail.passcode_open')

            Button({ type: ButtonType.Capsule }) {
              Text(tr('review_share_digest_action'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.link)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
            .enabled(!this.store.digestBusy)
            .accessibilityText(tr('review_share_digest_action'))
            .onClick(() => { void this.runDigest(snapshotId); })
            .id('review_center.detail.digest')

            Button({ type: ButtonType.Capsule }) {
              Text(tr('review_share_revoke_action'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.danger)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.dangerWash)
            .margin({ bottom: Tokens.spaceXs })
            .enabled(!this.store.mutating)
            .accessibilityText(tr('review_share_revoke_action'))
            .onClick(() => this.confirmRevoke(snapshotId))
            .id('review_center.detail.revoke')
          }
        }.width('100%')

        if (this.showPasscodeEditor) {
          Column({ space: Tokens.spaceS }) {
            TextInput({ text: this.passcodeDraft, placeholder: tr('review_share_passcode_placeholder') })
              .type(InputType.Password)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
              .constraintSize({ minHeight: Tokens.touch })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .onChange((val: string) => { this.editPasscode(val); })
              .id('review_center.detail.passcode_input')

            Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
              Button({ type: ButtonType.Capsule }) {
                Text(tr('review_share_passcode_update'))
                  .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                  .fontColor(Colors.onAction)
              }
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.action)
              .margin({ right: Tokens.spaceS, bottom: Tokens.spaceXs })
              .accessibilityText(tr('review_share_passcode_update'))
              .enabled(!!this.passcodeDraft.trim() && validateReviewPasscode(this.passcodeDraft) && !this.store.mutating)
              .onClick(() => { void this.submitPasscodeUpdate(snapshotId); })
              .id('review_center.detail.passcode_save')

              if (this.store.detail!.review.has_passcode) {
                Button({ type: ButtonType.Capsule }) {
                  Text(tr('review_share_passcode_clear'))
                    .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                    .fontColor(Colors.danger)
                }
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .backgroundColor(Colors.dangerWash)
                .margin({ bottom: Tokens.spaceXs })
                .accessibilityText(tr('review_share_passcode_clear'))
                .enabled(!this.store.mutating)
                .onClick(() => { void this.store.updateSharePasscode(snapshotId, '', true, this.model); })
                .id('review_center.detail.passcode_clear')
              }
            }.width('100%')
          }.width('100%').padding({ top: Tokens.spaceXs })
        }

        if (this.store.savingSettingsId === snapshotId) {
          Text(tr('saving'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .id('review_center.detail.saving')
        }
        if (this.store.mutationError) {
          Text(tr(this.store.mutationError))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.danger)
            .width('100%')
        }
      }
      .width('100%')
      .padding(Tokens.spaceL)
      .backgroundColor(Colors.surface)
      .borderRadius(Tokens.radiusCard)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCard })

      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        ForEach(REVIEW_DETAIL_TABS, (tab: ReviewDetailTab) => {
          Button({ type: ButtonType.Capsule }) {
            Text(tr(this.tabLabelKey(tab)))
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(this.detailTab === tab ? Colors.selectedFilterInk : Colors.ink)
          }
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(this.detailTab === tab ? Colors.selectedFilterFill : Colors.surface)
          .margin({ right: Tokens.spaceS, bottom: Tokens.spaceS })
          .accessibilityText(tr(this.tabLabelKey(tab)))
          .onClick(() => {
            Haptics.tap();
            if (this.detailTab !== tab) this.selectPage('threads', 0);
            this.detailTab = tab;
            if (tab === 'invites') void this.store.refreshInvites(snapshotId, this.model);
          })
          .id('review_center.tab.' + tab)
        }, (tab: ReviewDetailTab) => tab)
      }.width('100%')

      if (this.detailTab === 'open' || this.detailTab === 'all' || this.detailTab === 'resolved') {
        Row({ space: Tokens.spaceS }) {
          SymbolGlyph($r('sys.symbol.lock_shield')).fontSize(Tokens.cappedFontVp('secondary', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.needs]).accessibilityLevel('no')
          Text(tr('review_share_untrusted_warning'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .layoutWeight(1)
        }
        .width('100%')
        .padding(Tokens.spaceM)
        .backgroundColor(Colors.needsWash)
        .borderRadius(Tokens.radiusControl)

        if (this.sectionKeys.length > 0) {
          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
            Button({ type: ButtonType.Capsule }) {
              Text(tr('review_center_section_all'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(!this.sectionFilter ? Colors.selectedFilterInk : Colors.ink)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(!this.sectionFilter ? Colors.selectedFilterFill : Colors.surface)
            .margin({ right: Tokens.spaceS, bottom: Tokens.spaceS })
            .accessibilityText(tr('review_center_section_all'))
            .onClick(() => { this.chooseSection(''); })
            .id('review_center.section.all')

            ForEach(
              this.pageRows(this.sectionKeys, 'sections'),
              (secKey: string) => {
                Button({ type: ButtonType.Capsule }) {
                  Text(this.sectionDisplayName(secKey))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(this.sectionFilter === secKey ? Colors.selectedFilterInk : Colors.ink)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                }
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .backgroundColor(this.sectionFilter === secKey ? Colors.selectedFilterFill : Colors.surface)
                .margin({ right: Tokens.spaceS, bottom: Tokens.spaceS })
                .accessibilityText(this.sectionDisplayName(secKey))
                .onClick(() => { this.chooseSection(secKey); })
                .id('review_center.section.' + secKey)
              },
              (secKey: string) => secKey + ':' + this.sectionDisplayName(secKey)
            )
          }.width('100%')
          this.pageNavigation('sections', this.sectionKeys.length)
        }

        if (this.filteredThreads.length === 0) {
          Text(tr('review_center_no_threads'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .padding(Tokens.spaceL)
            .width('100%')
        } else {
          Repeat<ReviewThreadGroup>(this.pageRows(this.filteredThreads, 'threads')).each((thread: RepeatItem<ReviewThreadGroup>) => {
            this.threadCard(snapshotId, thread)
          }).key((row: ReviewThreadGroup) => row.root.id)
          this.pageNavigation('threads', this.filteredThreads.length)
        }
      } else if (this.detailTab === 'invites') {
        this.invitesTabContent(snapshotId)
      } else if (this.detailTab === 'ledger') {
        if (this.store.detail!.events.length === 0) {
          Text(tr('review_center_no_ledger'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .width('100%')
        } else {
          this.pageNavigation('ledger', this.store.detail!.events.length)
          Repeat<ReviewCommentEvent>(this.pageRows(this.store.detail!.events, 'ledger')).each((ev: RepeatItem<ReviewCommentEvent>) => {
            Column({ space: Tokens.spaceXs }) {
              Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
                Text((ev.item.actor_name || ev.item.actor_role || 'owner') + ' · ' + ev.item.event_kind)
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .fontWeight(600)
                  .fontColor(Colors.ink)
                  .flexGrow(1)
                if (formatReviewTime(ev.item.created_at, this.nowMs, interfaceIntlLocale())) {
                  Text(formatReviewTime(ev.item.created_at, this.nowMs, interfaceIntlLocale()))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                }
              }.width('100%')
              if (ev.item.from_status || ev.item.to_status) {
                Text((ev.item.from_status || 'open') + ' → ' + (ev.item.to_status || 'open'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.link)
                  .width('100%')
              }
              if (ev.item.note) {
                Text(ev.item.note)
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.ink)
                  .width('100%')
              }
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.surface)
            .borderRadius(Tokens.radiusCard)
            .id('review_center.ledger.' + (ev.item.id || String(this.ledgerIndex(ev.index))))
          }).key((row: ReviewCommentEvent, index: number) => row.id ? 'id:' + row.id : 'index:' + this.ledgerIndex(index))
        }
      } else {
        Column() {
          ReviewDocument({
            detail: this.store.detail!,
            onLink: (url: string) => this.openExternalUrl(url)
          })
        }
        .width('100%')
        .padding(Tokens.spaceL)
        .backgroundColor(Colors.surface)
        .borderRadius(Tokens.radiusCard)
      }
    }.width('100%')
  }

  @Builder selectedPane(snapshotId: string) {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: this.store.detail?.review.title || tr('review_center_title'),
        subtitle: tr('review_center_title'),
        leadingMark: 'navigationBack',
        closeLabel: tr('back'),
        closeIdentity: 'review_center.detail.back',
        trailingLabel: tr('refresh'),
        trailingIdentity: 'review_center.detail.refresh',
        onClose: (): void => this.backToList(),
        onTrailing: this.reloadForVisit(snapshotId),
        showDivider: true
      })
      Scroll() {
        Column({ space: Tokens.spaceM }) {
          if (this.store.loadingDetail && !this.store.detail) {
            Row() {
              LoadingProgress().width(Tokens.touch).height(Tokens.touch)
            }.width('100%').justifyContent(FlexAlign.Center).padding(Tokens.spaceXl)
          } else if (this.store.detailError && !this.store.detail) {
            PersonaEmptyState({
              symbol: Symbols.document,
              title: tr(this.store.detailError),
              actionLabel: tr('retry'),
              onAction: this.reloadForVisit(snapshotId)
            })
          } else if (this.store.detail) {
            this.detailContent(snapshotId)
          }
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceM, bottom: Tokens.spaceXl })
        .alignItems(HorizontalAlign.Start)
      }
      .layoutWeight(1)
      .width('100%')
      .scrollable(ScrollDirection.Vertical)
      .scrollBar(BarState.Auto)
    }.width('100%').layoutWeight(1)
  }

  build() {
    Column({ space: 0 }) {
      if (this.store.selectedId) {
        ForEach([this.store.selectedVisit], (visit: number) => {
          this.selectedPane(this.store.selectedId)
        }, (visit: number) => String(visit))
      } else {
        PersonaSheetHeader({
          title: tr('review_center_title'),
          subtitle: this.store.unreadTotal > 0
            ? tr('review_center_unread_badge').replace('{count}', String(this.store.unreadTotal))
            : tr('review_center_subtitle'),
          closeIdentity: 'review_center.close',
          trailingLabel: tr('refresh'),
          trailingIdentity: 'review_center.refresh',
          onClose: (): void => this.onClose(),
          onTrailing: (): void => {
            this.nowMs = Date.now();
            void this.store.refreshList(this.model);
          },
          showDivider: true
        })

        Scroll() {
          Column({ space: Tokens.spaceM }) {
            TextInput({ text: this.store.query, placeholder: tr('review_center_search_placeholder') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .backgroundColor(Colors.surface)
              .borderRadius(Tokens.radiusControl)
              .constraintSize({ minHeight: Tokens.touch })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .onChange((val: string) => { this.store.query = val; })
              .id('review_center.search')

            Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
              ForEach(REVIEW_LIST_FILTERS, (filter: ReviewListFilter) => {
                Button({ type: ButtonType.Capsule }) {
                  Text(tr(this.filterLabelKey(filter)))
                    .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.store.filter === filter ? Colors.selectedFilterInk : Colors.ink)
                }
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .backgroundColor(this.store.filter === filter ? Colors.selectedFilterFill : Colors.surface)
                .margin({ right: Tokens.spaceS, bottom: Tokens.spaceS })
                .accessibilityText(tr(this.filterLabelKey(filter)))
                .onClick(() => {
                  Haptics.tap();
                  this.store.filter = filter;
                })
                .id('review_center.filter.' + filter)
              }, (filter: ReviewListFilter) => filter)
            }.width('100%')

            if (this.store.loadingList && this.store.reviews.length === 0) {
              Row() {
                LoadingProgress().width(Tokens.touch).height(Tokens.touch)
              }.width('100%').justifyContent(FlexAlign.Center).padding(Tokens.spaceXl)
            } else if (this.store.unsupported) {
              PersonaEmptyState({
                symbol: Symbols.document,
                title: tr('review_center_title'),
                message: tr('review_center_unsupported'),
                identity: 'review_center.unsupported'
              })
            } else if (this.store.listError && this.store.reviews.length === 0) {
              PersonaEmptyState({
                symbol: Symbols.document,
                title: tr(this.store.listError),
                actionLabel: tr('retry'),
                onAction: () => { void this.store.refreshList(this.model); },
                identity: 'review_center.error'
              })
            } else if (filterReviewSnapshots(this.store.reviews, this.store.filter, this.store.query).length === 0) {
              PersonaEmptyState({
                symbol: Symbols.document,
                title: tr('review_center_empty_title'),
                message: tr('review_center_empty_hint'),
                actionLabel: tr('refresh'),
                onAction: () => { void this.store.refreshList(this.model); },
                identity: 'review_center.empty'
              })
            } else {
              ForEach(
                filterReviewSnapshots(this.store.reviews, this.store.filter, this.store.query),
                (item: ReviewSnapshotSummary) => {
                  this.listCard(item)
                },
                (item: ReviewSnapshotSummary) =>
                  item.id +
                  ':' + item.status +
                  ':' + String(item.locked) +
                  ':' + String(item.has_passcode) +
                  ':' + item.title +
                  ':' + item.updated_at +
                  ':' + String(item.unread_comment_count) +
                  ':' + String(item.open_comment_count) +
                  ':' + String(item.resolved_comment_count) +
                  ':' + String(item.asset_count)
              )
            }
          }
          .width('100%')
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceM, bottom: Tokens.spaceXl })
          .alignItems(HorizontalAlign.Start)
        }
        .layoutWeight(1)
        .width('100%')
        .scrollable(ScrollDirection.Vertical)
        .scrollBar(BarState.Auto)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .onVisibleAreaChange([0.0], (visible: boolean, ratio: number) => this.setPageVisible(visible && ratio > 0))
    .id('page.review_center')
  }
}
