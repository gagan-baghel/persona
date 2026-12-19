import { LengthMetrics } from '@kit.ArkUI';
import {
  assistantProfilePathForManager,
  buildOwnerWordsTriageTogglePayload,
  buildTodosV2AttentionPatchPayload,
  isOwnerWordsTriageSupported,
  isValidTodosV2QuietHours,
  LAB_ID_INTELLIGENT_UI_V1,
  LAB_ID_SIDEBAR_DERIVED_NAV,
  LAB_ID_TIMELINE_HIGHLIGHTS,
  managerHeader,
  notifyVerifyDrawerChange,
  parseSidebarDerivedNavEnabled,
  parseVerifyDrawerEnabled,
  resolveOwnerWordsTriageEnabled,
  serializeSidebarDerivedNavEnabled,
  serializeVerifyDrawerEnabled,
  setSidebarDerivedNavEnabled,
  SIDEBAR_DERIVED_NAV_STORAGE_KEY,
  TODOS_V2_AUTO_SEEN_OPTIONS,
  TODOS_V2_CAN_WAIT_SLA_OPTIONS,
  TODOS_V2_DIGEST_WINDOW_OPTIONS,
  TODOS_V2_PENDING_REVIEW_SLA_OPTIONS,
  TodosV2AutoSeen,
  VERIFY_DRAWER_STORAGE_KEY,
  VISUAL_ANSWERS_DENSITY_OPTIONS,
  VisualAnswersDensity,
  visualAnswersDensityLabelKey
} from '../core/LabsSettings';
import { Colors } from '../design/Colors';
import { PersonaSectionLabel } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { settingsV2StateStore } from '../models/SettingsV2State';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { HttpFailure } from '../platform/HubTransport';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct LabsSettingsPage {
  @Require @Param model: ClientModel;
  @Param active: boolean = true;

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private loading: boolean = false;
  @Local private loadError: string = '';
  @Local private quietHoursDraft: string = '';
  @Local private quietHoursDirty: boolean = false;
  @Local private quietHoursError: string = '';
  @Local private ownerWordsTriageSupported: boolean = false;
  @Local private ownerWordsTriageEnabled: boolean = false;
  @Local private ownerWordsTriageSaving: boolean = false;
  @Local private ownerWordsTriageError: string = '';
  @Local private verifyDrawerEnabled: boolean = false;
  @Local private verifyDrawerSaving: boolean = false;
  @Local private sidebarDerivedNavEnabled: boolean = false;
  @Local private sidebarDerivedNavSaving: boolean = false;

  private mounted: boolean = false;
  private loadSeq: number = 0;
  private inFlightLoadKey: string = '';
  private inFlightLoadPromise: Promise<void> | undefined = undefined;

  aboutToAppear(): void {
    this.mounted = true;
    this.syncQuietHoursFromModel();
    this.loadAndMarkSeen();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.loadSeq++;
    this.inFlightLoadKey = '';
    this.inFlightLoadPromise = undefined;
  }

  @Monitor('active', 'model.connected', 'model.profile')
  onScopeChanged(): void {
    if (!this.mounted || !this.active) return;
    this.quietHoursDirty = false;
    this.syncQuietHoursFromModel();
    this.loadAndMarkSeen();
  }

  @Monitor('model.assistantSettingsRevision')
  onAssistantSettingsUpdated(): void {
    if (!this.mounted || !this.active) return;
    if (!this.quietHoursDirty) this.syncQuietHoursFromModel();
  }

  private syncQuietHoursFromModel(): void {
    this.quietHoursDraft = this.model.todosV2Prefs.todos_v2_quiet_hours;
    this.quietHoursError = '';
  }

  private loadAndMarkSeen(): void {
    if (!this.model.connected && !this.model.demo) {
      this.loadError = tr('offline');
      this.loading = false;
      this.inFlightLoadKey = '';
      this.inFlightLoadPromise = undefined;
      return;
    }
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const manager = this.activeManagerId();
    const loadKey = String(generation) + '|' + scope + '|' + manager;
    if (this.inFlightLoadPromise && this.inFlightLoadKey === loadKey) {
      return;
    }
    const seq = ++this.loadSeq;
    this.loading = true;
    this.loadError = '';
    this.readVerifyDrawerPref(owner, seq, generation, scope);
    this.readSidebarDerivedNavPref(owner, seq, generation, scope);
    const work = owner.refreshAssistantSettings().then((assistant: Record<string, Object>) => {
      if (!this.mounted || seq !== this.loadSeq || owner !== this.model || !owner.owns(generation, scope)) return;
      this.loading = false;
      this.loadError = '';
      if (!this.quietHoursDirty) this.syncQuietHoursFromModel();
      this.applyExtendedAssistantMetadata(assistant);
      const seenToMark: string[] = [];
      if (owner.timelineHighlightsSupported) seenToMark.push(LAB_ID_TIMELINE_HIGHLIGHTS);
      if (owner.intelligentUIV1Supported) seenToMark.push(LAB_ID_INTELLIGENT_UI_V1);
      if (seenToMark.length > 0) {
        owner.markLabsSeen(seenToMark).catch(() => undefined);
      }
    }).catch(() => {
      if (!this.mounted || seq !== this.loadSeq || owner !== this.model || !owner.owns(generation, scope)) return;
      this.loading = false;
      this.loadError = tr('failed');
    }).finally(() => {
      if (this.inFlightLoadKey === loadKey && seq === this.loadSeq) {
        this.inFlightLoadKey = '';
        this.inFlightLoadPromise = undefined;
      }
    });
    this.inFlightLoadKey = loadKey;
    this.inFlightLoadPromise = work;
  }

  private activeManagerId(): string {
    return (this.model.profile.manager || this.model.rosterDefaultId || '').trim();
  }

  private readVerifyDrawerPref(owner: ClientModel, seq: number, generation: number, scope: string): void {
    if (owner.profile?.id && typeof owner.captureView === 'function') {
      owner.captureView(VERIFY_DRAWER_STORAGE_KEY).read().then((raw: string) => {
        if (!this.mounted || seq !== this.loadSeq || owner !== this.model || !owner.owns(generation, scope)) return;
        this.verifyDrawerEnabled = parseVerifyDrawerEnabled(raw);
      }).catch(() => {});
    }
  }

  private readSidebarDerivedNavPref(owner: ClientModel, seq: number, generation: number, scope: string): void {
    if (owner.profile?.id && typeof owner.captureView === 'function') {
      owner.captureView(SIDEBAR_DERIVED_NAV_STORAGE_KEY).read().then((raw: string) => {
        if (!this.mounted || seq !== this.loadSeq || owner !== this.model || !owner.owns(generation, scope)) return;
        const enabled = parseSidebarDerivedNavEnabled(raw);
        this.sidebarDerivedNavEnabled = enabled;
        setSidebarDerivedNavEnabled(enabled);
      }).catch(() => {});
    }
  }

  private applyExtendedAssistantMetadata(assistant: Record<string, Object> | undefined): void {
    if (!assistant || Object.keys(assistant).length === 0) return;
    settingsV2StateStore.ingestAssistantRecord(this.model, assistant);
    this.ownerWordsTriageSupported = isOwnerWordsTriageSupported(assistant);
    this.ownerWordsTriageEnabled = resolveOwnerWordsTriageEnabled(assistant, false);
    this.ownerWordsTriageError = '';
  }

  private async toggleTimelineHighlights(nextValue: boolean): Promise<void> {
    if (!this.model.timelineHighlightsSupported || this.model.timelineHighlightsSaving || nextValue === this.model.timelineHighlights) return;
    Haptics.tap();
    const ok = await this.model.setTimelineHighlights(nextValue);
    if (!this.mounted) return;
    if (ok) {
      toastCenter.success(tr('labs_timeline_highlights_saved'));
    } else if (!this.model.timelineHighlightsConflict) {
      toastCenter.error(trError(this.model.timelineHighlightsError || 'failed'));
    }
  }

  private async toggleCollaborationRoles(enabled: boolean): Promise<void> {
    const owner = this.model;
    const generation = owner.connectionGeneration(), scope = owner.scope();
    if (!owner.collaborationRolesSupported || owner.collaborationRolesSaving || enabled === owner.collaborationRolesEnabled) return;
    Haptics.tap();
    const ok = await owner.setCollaborationRoles(enabled);
    if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
    if (ok) toastCenter.success(tr('labs_collaboration_roles_saved'));
    else if (!owner.collaborationRolesConflict) toastCenter.error(trError(owner.collaborationRolesError || 'failed'));
  }

  private async toggleIntelligentUIV1(nextValue: boolean): Promise<void> {
    if (!this.model.intelligentUIV1Supported || this.model.intelligentUIV1Saving || nextValue === this.model.intelligentUIV1) return;
    Haptics.tap();
    const ok = await this.model.setIntelligentUIV1(nextValue);
    if (!this.mounted) return;
    if (ok) {
      toastCenter.success(tr('labs_visual_answers_saved'));
    } else if (!this.model.intelligentUIV1Conflict) {
      toastCenter.error(trError(this.model.intelligentUIV1Error || 'failed'));
    }
  }

  private async selectVisualAnswersDensity(density: VisualAnswersDensity): Promise<void> {
    if (!this.model.visualAnswersDensitySupported || this.model.visualAnswersDensitySaving || density === this.model.visualAnswersDensity) return;
    Haptics.selection();
    const ok = await this.model.setVisualAnswersDensity(density);
    if (!this.mounted) return;
    if (ok) {
      toastCenter.success(tr('labs_visual_answers_saved'));
    } else if (!this.model.visualAnswersDensityConflict) {
      toastCenter.error(trError(this.model.visualAnswersDensityError || 'failed'));
    }
  }

  private async toggleOwnerWordsTriage(nextValue: boolean): Promise<void> {
    if (!this.ownerWordsTriageSupported || this.ownerWordsTriageSaving || nextValue === this.ownerWordsTriageEnabled) return;
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const manager = this.activeManagerId();
    const prev = this.ownerWordsTriageEnabled;

    Haptics.tap();
    this.ownerWordsTriageSaving = true;
    this.ownerWordsTriageError = '';
    this.ownerWordsTriageEnabled = nextValue;
    try {
      const repo = owner.repo();
      const result = await repo.call(
        assistantProfilePathForManager(manager),
        'PATCH',
        buildOwnerWordsTriageTogglePayload(nextValue),
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        managerHeader(manager)
      );
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      const confirmed = typeof result['owner_words_triage_enabled'] === 'boolean'
        ? result['owner_words_triage_enabled'] === true
        : nextValue;
      this.ownerWordsTriageEnabled = confirmed;
      settingsV2StateStore.ingestAssistantRecord(owner, result);
      toastCenter.success(tr('labs_owner_words_triage_saved'));
      owner.refreshAssistantSettings().catch(() => undefined);
    } catch (error) {
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      this.ownerWordsTriageEnabled = prev;
      const msg = error instanceof HttpFailure ? (error.userMessage || error.code) : (error instanceof Error ? error.message : 'failed');
      this.ownerWordsTriageError = msg || 'failed';
      toastCenter.error(trError(this.ownerWordsTriageError));
    } finally {
      if (this.mounted && owner === this.model && owner.owns(generation, scope)) {
        this.ownerWordsTriageSaving = false;
      }
    }
  }

  private async toggleVerifyDrawer(nextValue: boolean): Promise<void> {
    if (this.verifyDrawerSaving || nextValue === this.verifyDrawerEnabled) return;
    const prev = this.verifyDrawerEnabled;
    Haptics.selection();
    this.verifyDrawerSaving = true;
    this.verifyDrawerEnabled = nextValue;
    notifyVerifyDrawerChange(nextValue);
    try {
      if (this.model.profile?.id && typeof this.model.captureView === 'function') {
        await this.model.captureView(VERIFY_DRAWER_STORAGE_KEY).write(serializeVerifyDrawerEnabled(nextValue));
      }
    } catch (_) {
      notifyVerifyDrawerChange(prev);
      if (this.mounted) {
        this.verifyDrawerEnabled = prev;
        toastCenter.error(tr('failed'));
      }
    } finally {
      if (this.mounted) {
        this.verifyDrawerSaving = false;
      }
    }
  }

  private async toggleSidebarDerivedNav(nextValue: boolean): Promise<void> {
    if (this.sidebarDerivedNavSaving || nextValue === this.sidebarDerivedNavEnabled) return;
    const prev = this.sidebarDerivedNavEnabled;
    Haptics.selection();
    this.sidebarDerivedNavSaving = true;
    this.sidebarDerivedNavEnabled = nextValue;
    setSidebarDerivedNavEnabled(nextValue);
    try {
      if (this.model.profile?.id && typeof this.model.captureView === 'function') {
        await this.model.captureView(SIDEBAR_DERIVED_NAV_STORAGE_KEY).write(serializeSidebarDerivedNavEnabled(nextValue));
      }
    } catch (_) {
      setSidebarDerivedNavEnabled(prev);
      if (this.mounted) {
        this.sidebarDerivedNavEnabled = prev;
        toastCenter.error(tr('failed'));
      }
    } finally {
      if (this.mounted) {
        this.sidebarDerivedNavSaving = false;
      }
    }
  }

  @Builder visualDensityMenu() {
    Menu() {
      ForEach(VISUAL_ANSWERS_DENSITY_OPTIONS.slice(), (density: VisualAnswersDensity) => {
        MenuItem({ content: tr(visualAnswersDensityLabelKey(density)) })
          .selected(this.model.visualAnswersDensity === density)
          .selectIcon(true)
          .onClick(() => {
            void this.selectVisualAnswersDensity(density);
          })
          .id('settings.labs.visual_answers_density.' + density)
      }, (density: VisualAnswersDensity) => density)
    }
  }

  private async applyAttentionPatch(patch: Record<string, Object>): Promise<void> {
    if (this.model.todosV2Saving) return;
    Haptics.selection();
    const ok = await this.model.saveTodosV2AttentionPrefs(patch);
    if (!this.mounted) return;
    if (ok) {
      toastCenter.success(tr('labs_todos_v2_saved'));
    } else {
      toastCenter.error(trError(this.model.todosV2Error || 'failed'));
    }
  }

  private async saveQuietHours(clear: boolean = false): Promise<void> {
    const candidate = clear ? '' : this.quietHoursDraft.trim();
    if (!isValidTodosV2QuietHours(candidate)) {
      this.quietHoursError = tr('labs_todos_v2_quiet_hours_invalid');
      return;
    }
    this.quietHoursError = '';
    const patch = buildTodosV2AttentionPatchPayload({ todos_v2_quiet_hours: candidate });
    await this.applyAttentionPatch(patch);
    if (this.mounted) {
      this.quietHoursDraft = this.model.todosV2Prefs.todos_v2_quiet_hours;
      this.quietHoursDirty = false;
    }
  }

  private autoSeenLabel(mode: string): string {
    return tr('labs_todos_v2_auto_seen_' + mode);
  }

  private pendingReviewLabel(hours: number): string {
    return hours === 0
      ? tr('labs_todos_v2_pending_review_sla_off')
      : tr('labs_todos_v2_hours').replace('{hours}', String(hours));
  }

  private canWaitLabel(hours: number): string {
    return hours === 0
      ? tr('labs_todos_v2_can_wait_sla_off')
      : tr('labs_todos_v2_hours').replace('{hours}', String(hours));
  }

  private digestLabel(minutes: number): string {
    return minutes === 0
      ? tr('labs_todos_v2_digest_window_off')
      : tr('labs_todos_v2_minutes').replace('{minutes}', String(minutes));
  }

  @Builder detailLine(label: string, value: string) {
    Column({ space: Tokens.spaceXxs }) {
      Text(label)
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontWeight(600)
        .fontColor(Colors.ink)
      Text(value)
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.secondary)
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder pickerMenu(kind: string) {
    Menu() {
      if (kind === 'auto_seen') {
        ForEach(TODOS_V2_AUTO_SEEN_OPTIONS.slice(), (mode: string) => {
          MenuItem({ content: this.autoSeenLabel(mode) })
            .selected(this.model.todosV2Prefs.todos_v2_auto_seen === mode)
            .selectIcon(true)
            .onClick(() => {
              void this.applyAttentionPatch(buildTodosV2AttentionPatchPayload({ todos_v2_auto_seen: mode as TodosV2AutoSeen }));
            })
            .id('settings.labs.auto_seen.' + mode)
        }, (mode: string) => mode)
      } else if (kind === 'pending_review') {
        ForEach(TODOS_V2_PENDING_REVIEW_SLA_OPTIONS.slice(), (hours: number) => {
          MenuItem({ content: this.pendingReviewLabel(hours) })
            .selected(this.model.todosV2Prefs.todos_v2_pending_review_sla_hours === hours)
            .selectIcon(true)
            .onClick(() => {
              void this.applyAttentionPatch(buildTodosV2AttentionPatchPayload({ todos_v2_pending_review_sla_hours: hours }));
            })
            .id('settings.labs.pending_review_sla.' + String(hours))
        }, (hours: number) => String(hours))
      } else if (kind === 'wait_sla') {
        ForEach(TODOS_V2_CAN_WAIT_SLA_OPTIONS.slice(), (hours: number) => {
          MenuItem({ content: this.canWaitLabel(hours) })
            .selected(this.model.todosV2Prefs.todos_v2_can_wait_sla_hours === hours)
            .selectIcon(true)
            .onClick(() => {
              void this.applyAttentionPatch(buildTodosV2AttentionPatchPayload({ todos_v2_can_wait_sla_hours: hours }));
            })
            .id('settings.labs.can_wait_sla.' + String(hours))
        }, (hours: number) => String(hours))
      } else {
        ForEach(TODOS_V2_DIGEST_WINDOW_OPTIONS.slice(), (minutes: number) => {
          MenuItem({ content: this.digestLabel(minutes) })
            .selected(this.model.todosV2Prefs.todos_v2_digest_window_minutes === minutes)
            .selectIcon(true)
            .onClick(() => {
              void this.applyAttentionPatch(buildTodosV2AttentionPatchPayload({ todos_v2_digest_window_minutes: minutes }));
            })
            .id('settings.labs.digest_window.' + String(minutes))
        }, (minutes: number) => String(minutes))
      }
    }
  }

  @Builder pickerRow(title: string, hint: string, valueText: string, identity: string, kind: string) {
    Column({ space: Tokens.spaceXs }) {
      Button({ type: ButtonType.Normal }) {
        Row({ space: Tokens.spaceS }) {
          Column({ space: Tokens.spaceXxs }) {
            Text(title)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .textAlign(TextAlign.Start)
            Text(hint)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .textAlign(TextAlign.Start)
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          Row({ space: Tokens.spaceXs }) {
            Text(valueText)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.link)
              .maxLines(1)
            SymbolGlyph(Symbols.down).fontSize('12vp').fontColor([Colors.secondary]).accessibilityLevel('no')
          }
          .flexShrink(0)
        }
        .width('100%')
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
      }
      .width('100%')
      .padding(0)
      .backgroundColor(Color.Transparent)
      .enabled(!this.model.todosV2Saving)
      .bindMenu(this.pickerMenu(kind))
      .id(identity)
    }
    .width('100%')
  }

  build() {
    List({ space: Tokens.spaceL }) {
      ListItem() {
        Text(tr('labs_intro'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
          .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
      }

      if (this.model.timelineHighlightsConflict ||
        this.model.intelligentUIV1Conflict || this.model.visualAnswersDensityConflict || this.model.collaborationRolesConflict) {
        ListItem() {
          Column({ space: Tokens.spaceS }) {
            Row({ space: Tokens.spaceS }) {
              SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
                .fontSize('18vp')
                .fontColor([$r('app.color.persona_dock_warning')])
                .accessibilityLevel('no')
              Text(tr('labs_conflict_notice'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
            }
            .width('100%')
            .alignItems(VerticalAlign.Top)

            Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
              Button(tr('labs_reload'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .backgroundColor(Colors.action)
                .fontColor(Colors.onAction)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .onClick(() => {
                  Haptics.tap();
                  this.model.clearTimelineHighlightsConflict();
                  this.model.clearCollaborationRolesConflict();
                  this.model.clearIntelligentUIV1Conflict();
                  this.model.clearVisualAnswersDensityConflict();
                  this.loadAndMarkSeen();
                })
                .id('settings.labs.conflict.reload')

              Button(tr('close'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .backgroundColor(Colors.control)
                .fontColor(Colors.ink)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .onClick(() => {
                  Haptics.selection();
                  this.model.clearTimelineHighlightsConflict();
                  this.model.clearCollaborationRolesConflict();
                  this.model.clearIntelligentUIV1Conflict();
                  this.model.clearVisualAnswersDensityConflict();
                })
                .id('settings.labs.conflict.dismiss')
            }
          }
          .width('100%')
          .padding(Tokens.spaceL)
          .backgroundColor($r('app.color.todo_review_caution_fill'))
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          .id('settings.labs.conflict')
        }
      }

      if (this.model.todosV2Error ||
        (this.model.timelineHighlightsError && !this.model.timelineHighlightsConflict) ||
        (this.model.intelligentUIV1Error && !this.model.intelligentUIV1Conflict) ||
        (this.model.visualAnswersDensityError && !this.model.visualAnswersDensityConflict) ||
        this.ownerWordsTriageError) {
        ListItem() {
          Row({ space: Tokens.spaceS }) {
            SymbolGlyph($r('sys.symbol.exclamationmark_circle_fill'))
              .fontSize('18vp')
              .fontColor([Colors.danger])
              .accessibilityLevel('no')
            Text(trError(
              this.model.todosV2Error ||
              (!this.model.timelineHighlightsConflict && this.model.timelineHighlightsError) ||
              (!this.model.intelligentUIV1Conflict && this.model.intelligentUIV1Error) ||
              (!this.model.visualAnswersDensityConflict && this.model.visualAnswersDensityError) ||
              this.ownerWordsTriageError
            ))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.danger)
              .layoutWeight(1)
          }
          .width('100%')
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .id('settings.labs.error')
        }
      }

      if (this.loadError) {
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
              .onClick(() => {
                Haptics.tap();
                this.loadAndMarkSeen();
              })
              .id('settings.labs.retry')
          }
          .width('100%')
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
        }
      }

      if (!this.loading && !this.loadError) {
        ListItem() {
          Column({ space: 0 }) {
            PersonaSectionLabel({ text: tr('labs_todos_v2_prefs_title') })
            Column({ space: 0 }) {
              this.pickerRow(
                tr('labs_todos_v2_auto_seen_label'),
                tr('labs_todos_v2_auto_seen_hint'),
                this.autoSeenLabel(this.model.todosV2Prefs.todos_v2_auto_seen),
                'settings.labs.auto_seen',
                'auto_seen'
              )
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              this.pickerRow(
                tr('labs_todos_v2_pending_review_sla_label'),
                tr('labs_todos_v2_pending_review_sla_hint'),
                this.pendingReviewLabel(this.model.todosV2Prefs.todos_v2_pending_review_sla_hours),
                'settings.labs.pending_review_sla',
                'pending_review'
              )
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              this.pickerRow(
                tr('labs_todos_v2_can_wait_sla_label'),
                tr('labs_todos_v2_can_wait_sla_hint'),
                this.canWaitLabel(this.model.todosV2Prefs.todos_v2_can_wait_sla_hours),
                'settings.labs.can_wait_sla',
                'wait_sla'
              )
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              this.pickerRow(
                tr('labs_todos_v2_digest_window_label'),
                tr('labs_todos_v2_digest_window_hint'),
                this.digestLabel(this.model.todosV2Prefs.todos_v2_digest_window_minutes),
                'settings.labs.digest_window',
                'digest'
              )
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              Row({ space: Tokens.spaceM }) {
                Column({ space: Tokens.spaceXxs }) {
                  Text(tr('labs_todos_v2_fold_children_label'))
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontColor(Colors.ink)
                  Text(tr('labs_todos_v2_fold_children_hint'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                Toggle({ type: ToggleType.Switch, isOn: this.model.todosV2Prefs.todos_v2_fold_children })
                  .selectedColor(Colors.positive)
                  .enabled(!this.model.todosV2Saving)
                  .accessibilityText(tr('labs_todos_v2_fold_children_label'))
                  .onChange((isOn: boolean) => {
                    if (isOn !== this.model.todosV2Prefs.todos_v2_fold_children) {
                      void this.applyAttentionPatch(buildTodosV2AttentionPatchPayload({ todos_v2_fold_children: isOn }));
                    }
                  })
                  .id('settings.labs.fold_children')
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding(Tokens.spaceL)

              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              Column({ space: Tokens.spaceS }) {
                Text(tr('labs_todos_v2_quiet_hours_label'))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontColor(Colors.ink)
                Text(tr('labs_todos_v2_quiet_hours_hint'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
                  TextInput({
                    text: this.quietHoursDraft,
                    placeholder: tr('labs_todos_v2_quiet_hours_placeholder')
                  })
                    .constraintSize({ minWidth: 132, minHeight: Tokens.controlBar })
                    .flexGrow(1)
                    .flexShrink(1)
                    .backgroundColor(Colors.control)
                    .borderRadius(Tokens.radiusControl)
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontFeature(Tokens.tabularNumerals)
                    .fontColor(Colors.ink)
                    .onChange((value: string) => {
                      this.quietHoursDraft = value;
                      this.quietHoursDirty = true;
                      this.quietHoursError = '';
                    })
                    .id('settings.labs.quiet_hours.input')

                  Button(tr('save'), { type: ButtonType.Capsule })
                    .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
                    .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                    .backgroundColor(Colors.action)
                    .fontColor(Colors.onAction)
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .enabled(!this.model.todosV2Saving)
                    .onClick(() => {
                      void this.saveQuietHours(false);
                    })
                    .id('settings.labs.quiet_hours.save')

                  if (this.model.todosV2Prefs.todos_v2_quiet_hours || this.quietHoursDraft) {
                    Button(tr('clear'), { type: ButtonType.Capsule })
                      .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                      .backgroundColor(Colors.control)
                      .fontColor(Colors.ink)
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .enabled(!this.model.todosV2Saving)
                      .onClick(() => {
                        void this.saveQuietHours(true);
                      })
                      .id('settings.labs.quiet_hours.clear')
                  }
                }
                .width('100%')

                if (this.quietHoursError) {
                  Text(this.quietHoursError)
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.danger)
                    .id('settings.labs.quiet_hours.error')
                }
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
              .padding(Tokens.spaceL)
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

      ListItem() {
        Column({ space: 0 }) {
          PersonaSectionLabel({ text: tr('important_turns_title') })
          Column({ space: 0 }) {
            Row({ space: Tokens.spaceM }) {
              Column({ space: Tokens.spaceXxs }) {
                Row({ space: Tokens.spaceS }) {
                  Text(tr('labs_timeline_highlights_title'))
                    .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .fontWeight(600)
                    .fontColor(Colors.ink)
                  if (this.model.timelineHighlightsSupported && this.model.labsSeen !== null && !this.model.labsSeen.includes(LAB_ID_TIMELINE_HIGHLIGHTS)) {
                    Text(tr('labs_new_badge'))
                      .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('badge'))
                      .maxFontScale(Tokens.typeMaxScale('badge'))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.ai)
                      .padding({ left: Tokens.spaceSm, right: Tokens.spaceSm, top: 2, bottom: 2 })
                      .backgroundColor(Colors.aiWash)
                      .borderRadius(Tokens.radiusCapsule)
                  }
                }
                Text(tr('labs_timeline_highlights_hint'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              if (this.loading && !this.model.timelineHighlightsSupported) {
                LoadingProgress().width(24).height(24)
              } else {
                Toggle({ type: ToggleType.Switch, isOn: this.model.timelineHighlights })
                  .selectedColor(Colors.positive)
                  .enabled(this.model.timelineHighlightsSupported && !this.model.timelineHighlightsSaving)
                  .accessibilityText(tr('labs_timeline_highlights_title'))
                  .onChange((isOn: boolean) => {
                    void this.toggleTimelineHighlights(isOn);
                  })
                  .id('settings.labs.timeline_highlights')
              }
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding(Tokens.spaceL)

            if (!this.model.timelineHighlightsSupported && !this.loading) {
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              Row({ space: Tokens.spaceS }) {
                SymbolGlyph($r('sys.symbol.info_circle'))
                  .fontSize('15vp')
                  .fontColor([Colors.secondary])
                  .accessibilityLevel('no')
                Text(tr('labs_timeline_highlights_unsupported'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
              .id('settings.labs.timeline_highlights.unsupported')
            }

            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
            Column({ space: Tokens.spaceS }) {
              this.detailLine(tr('labs_scope_label'), tr('labs_timeline_highlights_scope'))
              this.detailLine(tr('labs_activation_label'), tr('labs_timeline_highlights_activation'))
              this.detailLine(tr('labs_rollback_label'), tr('labs_timeline_highlights_rollback'))
            }
            .width('100%')
            .padding(Tokens.spaceL)
          }
          .width('100%')
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))
        }
        .width('100%')
      }

      ListItem() {
        Row({ space: Tokens.spaceM }) {
          Column({ space: Tokens.spaceXs }) {
            Text(tr('labs_collaboration_roles_title'))
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
            Text(tr(!this.model.collaborationRolesSupported && !this.loading ?
              'labs_collaboration_roles_unsupported' : 'labs_collaboration_roles_hint'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)
          if (this.model.collaborationRolesSaving || (this.loading && !this.model.collaborationRolesSupported)) {
            LoadingProgress()
              .width(Tokens.spaceL)
              .height(Tokens.spaceL)
              .accessibilityText(tr(this.model.collaborationRolesSaving ? 'labs_collaboration_roles_saving' : 'loading'))
          } else {
            Toggle({ type: ToggleType.Switch, isOn: this.model.collaborationRolesEnabled })
              .selectedColor(Colors.positive)
              .enabled(this.model.collaborationRolesSupported && this.model.viewerRole === 'full' && this.model.connected)
              .accessibilityText(tr('labs_collaboration_roles_title'))
              .onChange((enabled: boolean) => { void this.toggleCollaborationRoles(enabled); })
              .id('settings.labs.collaboration_roles')
          }
        }
        .width('100%')
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding(Tokens.spaceL)
        .backgroundColor(Colors.surface)
        .borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
      }

      ListItem() {
        Column({ space: 0 }) {
          PersonaSectionLabel({ text: tr('labs_visual_answers_group') })
          Column({ space: 0 }) {
            Row({ space: Tokens.spaceM }) {
              Column({ space: Tokens.spaceXxs }) {
                Row({ space: Tokens.spaceS }) {
                  Text(tr('labs_intelligent_ui_v1_title'))
                    .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .fontWeight(600)
                    .fontColor(Colors.ink)
                  if (this.model.intelligentUIV1Supported && this.model.labsSeen !== null && !this.model.labsSeen.includes(LAB_ID_INTELLIGENT_UI_V1)) {
                    Text(tr('labs_new_badge'))
                      .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('badge'))
                      .maxFontScale(Tokens.typeMaxScale('badge'))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.ai)
                      .padding({ left: Tokens.spaceSm, right: Tokens.spaceSm, top: 2, bottom: 2 })
                      .backgroundColor(Colors.aiWash)
                      .borderRadius(Tokens.radiusCapsule)
                  }
                }
                Text(tr('labs_intelligent_ui_v1_hint'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              if (this.loading && !this.model.intelligentUIV1Supported) {
                LoadingProgress().width(24).height(24)
              } else {
                Toggle({ type: ToggleType.Switch, isOn: this.model.intelligentUIV1 })
                  .selectedColor(Colors.positive)
                  .enabled(this.model.intelligentUIV1Supported && !this.model.intelligentUIV1Saving)
                  .accessibilityText(tr('labs_intelligent_ui_v1_title'))
                  .onChange((isOn: boolean) => {
                    void this.toggleIntelligentUIV1(isOn);
                  })
                  .id('settings.labs.intelligent_ui_v1')
              }
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding(Tokens.spaceL)

            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })

            Button({ type: ButtonType.Normal }) {
              Row({ space: Tokens.spaceS }) {
                Column({ space: Tokens.spaceXxs }) {
                  Text(tr('labs_visual_answers_density_title'))
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontColor(Colors.ink)
                    .textAlign(TextAlign.Start)
                  Text(tr('labs_visual_answers_density_hint'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                    .textAlign(TextAlign.Start)
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                Row({ space: Tokens.spaceXs }) {
                  Text(tr(visualAnswersDensityLabelKey(this.model.visualAnswersDensity)))
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontColor(Colors.link)
                    .maxLines(1)
                  SymbolGlyph(Symbols.down).fontSize('12vp').fontColor([Colors.secondary]).accessibilityLevel('no')
                }
                .flexShrink(0)
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
            }
            .width('100%')
            .padding(0)
            .backgroundColor(Color.Transparent)
            .enabled(this.model.visualAnswersDensitySupported && !this.model.visualAnswersDensitySaving)
            .accessibilityGroup(true)
            .accessibilityText(tr('labs_visual_answers_density_title') + ', ' + tr(visualAnswersDensityLabelKey(this.model.visualAnswersDensity)))
            .bindMenu(this.visualDensityMenu())
            .id('settings.labs.visual_answers_density')

            if ((!this.model.intelligentUIV1Supported || !this.model.visualAnswersDensitySupported) && !this.loading) {
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              Row({ space: Tokens.spaceS }) {
                SymbolGlyph($r('sys.symbol.info_circle'))
                  .fontSize('15vp')
                  .fontColor([Colors.secondary])
                  .accessibilityLevel('no')
                Text(tr('labs_visual_answers_unsupported'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
              .id('settings.labs.visual_answers.unsupported')
            }

            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
            Column({ space: Tokens.spaceS }) {
              this.detailLine(tr('labs_scope_label'), tr('labs_visual_answers_scope'))
              this.detailLine(tr('labs_activation_label'), tr('labs_visual_answers_activation'))
              this.detailLine(tr('labs_rollback_label'), tr('labs_intelligent_ui_v1_rollback') + ' ' + tr('labs_visual_answers_density_rollback'))
            }
            .width('100%')
            .padding(Tokens.spaceL)
          }
          .width('100%')
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))
        }
        .width('100%')
      }

      ListItem() {
        Column({ space: 0 }) {
          PersonaSectionLabel({ text: tr('labs_area_task_reviews') })
          Column({ space: 0 }) {
            Row({ space: Tokens.spaceM }) {
              Column({ space: Tokens.spaceXxs }) {
                Text(tr('labs_verify_drawer_title'))
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .fontWeight(600)
                  .fontColor(Colors.ink)
                Text(tr('labs_verify_drawer_hint'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Toggle({ type: ToggleType.Switch, isOn: this.verifyDrawerEnabled })
                .selectedColor(Colors.positive)
                .enabled(!this.verifyDrawerSaving)
                .accessibilityText(tr('labs_verify_drawer_title'))
                .onChange((isOn: boolean) => {
                  void this.toggleVerifyDrawer(isOn);
                })
                .id('settings.labs.verify_drawer')
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding(Tokens.spaceL)

            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })

            Row({ space: Tokens.spaceM }) {
              Column({ space: Tokens.spaceXxs }) {
                Text(tr('labs_owner_words_triage_title'))
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .fontWeight(600)
                  .fontColor(Colors.ink)
                Text(tr('labs_owner_words_triage_hint'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              if (this.loading && !this.ownerWordsTriageSupported) {
                LoadingProgress().width(24).height(24)
              } else {
                Toggle({ type: ToggleType.Switch, isOn: this.ownerWordsTriageEnabled })
                  .selectedColor(Colors.positive)
                  .enabled(this.ownerWordsTriageSupported && !this.ownerWordsTriageSaving)
                  .accessibilityText(tr('labs_owner_words_triage_title'))
                  .onChange((isOn: boolean) => {
                    void this.toggleOwnerWordsTriage(isOn);
                  })
                  .id('settings.labs.owner_words_triage')
              }
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding(Tokens.spaceL)

            if (!this.ownerWordsTriageSupported && !this.loading) {
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              Row({ space: Tokens.spaceS }) {
                SymbolGlyph($r('sys.symbol.info_circle'))
                  .fontSize('15vp')
                  .fontColor([Colors.secondary])
                  .accessibilityLevel('no')
                Text(tr('labs_owner_words_triage_unsupported'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
              .id('settings.labs.owner_words_triage.unsupported')
            }

            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
            Column({ space: Tokens.spaceS }) {
              this.detailLine(tr('labs_activation_label'), tr('labs_verify_drawer_activation'))
              this.detailLine(tr('labs_rollback_label'), tr('labs_verify_drawer_rollback'))
            }
            .width('100%')
            .padding(Tokens.spaceL)
          }
          .width('100%')
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))
        }
        .width('100%')
      }

      ListItem() {
        Column({ space: 0 }) {
          PersonaSectionLabel({ text: tr('labs_sidebar_derived_nav_area') })
          Column({ space: 0 }) {
            Row({ space: Tokens.spaceM }) {
              Column({ space: Tokens.spaceXxs }) {
                Text(tr('labs_sidebar_derived_nav_title'))
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .fontWeight(600)
                  .fontColor(Colors.ink)
                Text(tr('labs_sidebar_derived_nav_hint'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Toggle({ type: ToggleType.Switch, isOn: this.sidebarDerivedNavEnabled })
                .selectedColor(Colors.positive)
                .enabled(!this.sidebarDerivedNavSaving)
                .accessibilityText(tr('labs_sidebar_derived_nav_title'))
                .onChange((isOn: boolean) => {
                  void this.toggleSidebarDerivedNav(isOn);
                })
                .id('settings.labs.sidebar_derived_nav')
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding(Tokens.spaceL)

            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
            Column({ space: Tokens.spaceS }) {
              this.detailLine(tr('labs_scope_label'), tr('labs_scope_this_device'))
              this.detailLine(tr('labs_activation_label'), tr('labs_sidebar_derived_nav_activation'))
              this.detailLine(tr('labs_rollback_label'), tr('labs_sidebar_derived_nav_rollback'))
            }
            .width('100%')
            .padding(Tokens.spaceL)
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
    .cachedCount(5)
    .width('100%')
    .height('100%')
    .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.spaceXl })
    .backgroundColor(Colors.grouped)
    .id('settings-labs-list')
  }
}
