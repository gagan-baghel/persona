import { catalogModelName, formatModelSourceDetail, modelDisplayName, modelRowDescription, explicitEffort } from '../core/ModelDisplay';
import { LengthMetrics } from '@kit.ArkUI';
import type { ClientModel } from '../models/ClientModel';
import { ResourceRow, Wire } from '../models/Wire';
import { AssistantModelSwitchController } from '../models/AssistantModelSwitch';
import type { AssistantLauncherOption, AssistantModelOption, SegmentCarryMode } from '../core/AssistantModelSwitchLogic';
import {
  ASSISTANT_NEW_SEGMENT_FEATURE,
  canStartNewSegment,
  configuredFallback,
  isNewSegmentBusy
} from '../core/AssistantModelSwitchLogic';
import type { AssistantLaunchComputer } from '../core/MultiComputerLaunch';
import { validComposerModelID } from '../models/SessionComposerModes';
import { Colors } from '../design/Colors';
import { Tokens } from '../design/Tokens';
import { Symbols } from '../design/Symbols';
import { ButtonStyles } from '../design/Controls';
import { tr, trError } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { nativeEnvironment } from '../platform/NativeEnvironment';
import { toastCenter } from '../models/ToastCenter';

@ComponentV2
export struct AssistantModelSheet {
  @Require @Param model: ClientModel;
  @Require @Param conversationRow: ResourceRow;
  @Param startOnSwitch: boolean = false;
  @Event onClose: () => void = () => {};

  @Local controller: AssistantModelSwitchController = new AssistantModelSwitchController();
  @Local private otherOpen: boolean = false;
  @Local private typedModelId: string = '';
  private lastNewSegmentDoneRev: number = 0;
  private lastNewSegmentConversationKey: string = '';

  aboutToAppear(): void {
    this.lastNewSegmentConversationKey = this.conversationRow.key();
    this.lastNewSegmentDoneRev = this.controller.newSegmentDoneRevision;
    void this.controller.load(this.model, this.conversationRow, false, this.startOnSwitch);
  }

  aboutToDisappear(): void {
    this.controller.dispose();
  }

  @Monitor('conversationRow', 'model', 'model.connected', 'model.profile', 'model.mainMachineId', 'model.demo')
  conversationChanged(): void {
    if (!this.controller.sameConversation(this.model, this.conversationRow)) {
      this.otherOpen = false;
      this.typedModelId = '';
      this.lastNewSegmentConversationKey = this.conversationRow.key();
      this.lastNewSegmentDoneRev = this.controller.newSegmentDoneRevision;
    }
    void this.controller.load(this.model, this.conversationRow, false, this.startOnSwitch);
  }

  @Monitor('controller.newSegmentDoneRevision')
  newSegmentCompleted(): void {
    if (!this.controller.sameConversation(this.model, this.conversationRow) ||
      this.conversationRow.key() !== this.lastNewSegmentConversationKey) {
      return;
    }
    if (this.controller.newSegmentDoneRevision > this.lastNewSegmentDoneRev) {
      this.lastNewSegmentDoneRev = this.controller.newSegmentDoneRevision;
      Haptics.success();
      toastCenter.success(tr('assistant_new_segment_done'));
    }
  }

  private canOfferNewSegment(): boolean {
    const row = this.conversationRow;
    const data = row.data();
    const sid = (row.session || row.id || '').trim();
    const isMain = !!sid && !!this.model.mainId && sid === this.model.mainId &&
      (!this.model.mainMachineId || row.machine === this.model.mainMachineId);
    const sidebar = Wire.parse(this.model.sidebarConfig);
    const bgSupervisor = Wire.text(sidebar, 'background_supervisor');
    const isSupervisor = (!!bgSupervisor && sid === bgSupervisor) || Wire.bool(data, 'supervisor') || Wire.text(data, 'origin') === 'supervisor';
    const isSubagent = sid.includes('@') || Wire.bool(data, 'is_subagent') || Wire.text(data, 'source_kind') === 'subagent_transcript';
    return canStartNewSegment({
      supportsNewSegment: Array.isArray(this.model.features) && this.model.features.includes(ASSISTANT_NEW_SEGMENT_FEATURE),
      demo: this.model.demo,
      isAssistantConversation: row.kind === 'conversation' || Wire.bool(data, 'assistant'),
      isMainChat: isMain,
      isBackgroundSupervisor: isSupervisor,
      archived: Wire.bool(data, 'archived'),
      guest: Wire.bool(data, 'guest'),
      paneId: Wire.text(data, 'pane_id'),
      isSubagent,
      viewerRole: this.model.viewerRole
    });
  }

  private isSegmentRotationBlocked(): boolean {
    const data = this.conversationRow.data();
    const compaction = Wire.object(data, 'compaction');
    return isNewSegmentBusy({
      starting: Wire.bool(data, 'starting'),
      status: Wire.text(data, 'status') || this.conversationRow.state,
      compactionRunning: Wire.text(compaction, 'state') === 'running',
      switchPending: this.controller.switchPending
    });
  }

  private isDirectionRow(): boolean {
    const sid = (this.conversationRow.session || this.conversationRow.id || '').trim();
    return !!sid && Wire.strings(Wire.parse(this.model.sidebarConfig), 'leaders').includes(sid);
  }

  private confirm(carry: SegmentCarryMode): void {
    if (!this.canOfferNewSegment() || this.isSegmentRotationBlocked() || this.controller.newSegmentBusy) return;
    Haptics.tap();
    void this.controller.startNewSegment(this.model, this.conversationRow, carry, this.isSegmentRotationBlocked());
  }

  private headerSubtitle(): string {
    const setup = this.controller.effectiveSetup;
    const parts = [setup.launcher, modelDisplayName(setup.model) || tr('rm_default_row'),
      explicitEffort(setup.effort) ? this.effortName(setup.effort) : ''].filter((v: string) => !!v);
    const value = parts.join(' · ');
    if (setup.source === 'pick') return tr('assistant_model_header_picked').replace('{value}', value);
    if (setup.source === 'default') return tr('assistant_model_header_default').replace('{value}', value);
    if (setup.source === 'own') return tr('assistant_model_header_own').replace('{value}', value);
    return tr('assistant_model_header_running').replace('{value}', value);
  }

  private footerText(): string {
    if (this.controller.defaultRule === 'supervise') return tr('assistant_model_footer_supervise');
    if (this.controller.defaultRule === 'own') return tr('assistant_model_footer_own');
    return tr('assistant_model_footer_main');
  }

  private undoButtonLabel(): string {
    return this.controller.defaultRule === 'own' ? tr('assistant_model_undo_pick') : tr('assistant_model_follow_default');
  }

  private canReadCatalog(): boolean {
    return (this.model.connected || this.model.demo) && !this.controller.loading &&
      !this.controller.modelsLoading && !this.controller.saving;
  }

  private catalogMessage(): string {
    if (!this.model.connected && !this.model.demo) return 'offline';
    return this.controller.error || this.controller.modelsError;
  }

  private activeLauncherEligible(): boolean {
    if (!this.controller.sameConversation(this.model, this.conversationRow) || !this.controller.canPickFromCatalog()) return false;
    const opt = this.activeLauncherOption();
    return !opt || this.controller.launcherEligibleForRule(opt);
  }

  private effortName(key: string): string {
    if (!explicitEffort(key)) return tr('rm_effort_default');
    return ['low','medium','high','xhigh','max'].includes(key) ? tr(key) : key;
  }

  private rowTitle(entry: AssistantModelOption): string {
    return entry.isDefault ? tr('rm_default_row') : catalogModelName(entry.id, entry.name);
  }

  private rowDescription(entry: AssistantModelOption): string {
    if (entry.isDefault && entry.resolved) {
      return tr('rm_default_row_runs').replace('{model}', () => modelDisplayName(entry.resolved));
    }
    const base = modelRowDescription(entry.description, entry.id, entry.efforts, tr);
    return formatModelSourceDetail(entry.ownedBy, base, (owner: string) => tr('wave61_model_source').replace('{owner}', () => owner));
  }

  private handleModelPick(launcherName: string, modelId: string): void {
    if (!this.controller.sameConversation(this.model, this.conversationRow) ||
      !this.controller.canPickFromCatalog() || this.controller.saving) return;
    const opt = this.controller.launchers.find((l: AssistantLauncherOption) => l.name === launcherName);
    if (opt && !this.controller.launcherEligibleForRule(opt)) {
      this.controller.error = 'assistant_supervision_unavailable';
      return;
    }
    Haptics.selection();
    const previous = this.controller.currentEffortForSheet();
    const lost = previous && !this.controller.carriedEffort(modelId, this.conversationRow);
    const target = modelDisplayName(modelId) || tr('rm_default_row');
    void this.controller.chooseModelOrStageSwitch(this.model, this.conversationRow, launcherName, modelId)
      .then((saved: boolean) => {
        if (lost && (saved || this.controller.pendingSwitchTargetLauncher === launcherName)) {
          toastCenter.show(tr('rm_effort_not_kept').replace('{model}', () => target)
            .replace('{effort}', () => this.effortName(previous)));
        }
        if (saved && this.controller.notice) {
          if (!lost) toastCenter.success(tr(this.controller.notice));
          this.onClose();
        }
      });
  }

  private handleEffortPick(level: string): void {
    if (!this.activeLauncherEligible() || this.controller.saving) return;
    if (!this.controller.canSwitchEffortOnRow(this.conversationRow)) {
      this.controller.error = 'pi_effort_default_mode_required';
      return;
    }
    Haptics.selection();
    void this.controller.chooseEffort(this.model, this.conversationRow, level)
      .then((saved: boolean) => {
        if (saved && this.controller.notice) {
          toastCenter.success(tr(this.controller.notice));
        }
      });
  }

  private handleUndoPick(): void {
    Haptics.tap();
    void this.controller.clearPick(this.model, this.conversationRow)
      .then((ok: boolean) => {
        if (ok) {
          toastCenter.success(tr('assistant_model_picked_notice'));
        }
      });
  }

  private submitTypedModel(): void {
    const clean = this.typedModelId.trim();
    if (!clean || !validComposerModelID(clean) || !this.controller.inspectedLauncher) return;
    this.otherOpen = false;
    this.typedModelId = '';
    this.handleModelPick(this.controller.inspectedLauncher, clean);
  }

  private activeLauncherOption(): AssistantLauncherOption | undefined {
    return this.controller.launchers.find((l: AssistantLauncherOption) => l.name === this.controller.inspectedLauncher);
  }

  build() {
    Stack() {
      Column({ space: 0 }) {
        Row({ space: Tokens.gap }) {
          Column({ space: Tokens.spaceXxs }) {
            Text(tr(this.startOnSwitch ? 'assistant_model_switch_action' : 'model'))
              .fontSize(Tokens.typeSize('pageTitle', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('pageTitle'))
              .maxFontScale(Tokens.typeMaxScale('pageTitle'))
              .fontWeight(FontWeight.Bold)
              .fontColor(Colors.ink)
            Text(this.headerSubtitle())
              .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .maxLines(2)
          }
          .alignItems(HorizontalAlign.Start)
          .layoutWeight(1)

          Button({ type: ButtonType.Circle }) {
            if (this.controller.hasModelCatalog && (this.controller.loading || this.controller.modelsLoading)) {
              LoadingProgress().width(18).height(18).color(Colors.secondary)
            } else {
              SymbolGlyph(Symbols.refresh).fontSize('16vp').fontColor([Colors.ink])
            }
          }
          .attributeModifier(ButtonStyles.icon)
          .width(Tokens.touch)
          .height(Tokens.touch)
          .enabled(this.canReadCatalog())
          .accessibilityText(tr('agent_refresh_models'))
          .onClick(() => {
            Haptics.tap();
            void this.controller.load(this.model, this.conversationRow, true);
          })
          .id('assistant.model.refresh')

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.xmark')).fontSize('15vp').fontColor([Colors.ink])
          }
          .attributeModifier(ButtonStyles.icon)
          .width(Tokens.touch)
          .height(Tokens.touch)
          .accessibilityText(tr('close'))
          .onClick(() => this.onClose())
          .id('assistant.model.close')
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.page, bottom: Tokens.gap })

        Scroll() {
          Column({ space: Tokens.inset }) {
            if (this.controller.effectiveSetup.picked) {
              Row() {
                Button(this.undoButtonLabel(), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
                  .fontSize(Tokens.typeSize('buttonSecondary', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                  .fontColor(Colors.link)
                  .constraintSize({ minHeight: Tokens.touch })
                  .enabled(this.canReadCatalog())
                  .onClick(() => this.handleUndoPick())
                  .id('assistant.model.undo_pick')
              }.width('100%')
            }

            if (this.controller.effectiveSetup.picked && this.controller.pickPinned) {
              Row({ space: Tokens.gap }) {
                SymbolGlyph($r('sys.symbol.pin'))
                  .fontSize('15vp')
                  .fontColor([Colors.link])
                  .accessibilityLevel('no')
                Column({ space: 2 }) {
                  Text(tr('wave61_pick_pin_status_pinned'))
                    .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                  Text(tr('wave61_pick_pin_hint'))
                    .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                }.alignItems(HorizontalAlign.Start).layoutWeight(1)
              }
              .width('100%')
              .padding(Tokens.inset)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusControl)
              .id('assistant.model.pinned_badge')
            }

            if (this.controller.missingSavedLauncher) {
              Row({ space: Tokens.gap }) {
                Column({ space: 2 }) {
                  Text(tr('assistant_model_missing_recovery').replace('{launcher}', this.controller.missingSavedLauncher))
                    .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontColor(Colors.danger)
                }.layoutWeight(1)
                Button(this.undoButtonLabel(), { type: ButtonType.Capsule })
                  .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .backgroundColor(Colors.control)
                  .fontColor(Colors.ink)
                  .constraintSize({ minHeight: Tokens.touch })
                  .enabled(this.canReadCatalog())
                  .onClick(() => this.handleUndoPick())
              }
              .width('100%')
              .padding(Tokens.inset)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusControl)
            }

            if (this.controller.supervisionRequired) {
              Row({ space: Tokens.gap }) {
                SymbolGlyph($r('sys.symbol.clock')).fontSize('15vp').fontColor([Colors.needs])
                Text(tr('assistant_model_switch_supervision_blocked'))
                  .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.needs)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding(Tokens.inset)
              .backgroundColor(Colors.selection)
              .borderRadius(Tokens.radiusControl)
            }

            if (this.controller.switchPending) {
              Row({ space: Tokens.gap }) {
                LoadingProgress().width(16).height(16).color(Colors.link)
                Text(tr('assistant_model_switch_preparing').replace('{target}', this.controller.pendingSwitchTargetLabel || this.controller.inspectedLauncher))
                  .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding(Tokens.inset)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusControl)
            }

            if (this.controller.switchUncertain) {
              Column({ space: Tokens.spaceS }) {
                Text(tr(this.controller.canRetrySwitch() ? 'assistant_model_switch_uncertain' : 'inbox_write_pending'))
                  .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.danger)
                  .width('100%')
                Button(tr(this.controller.canRetrySwitch() ? 'retry' : 'check_status'), { type: ButtonType.Capsule })
                  .fontSize(Tokens.typeSize('buttonPrimary', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                  .backgroundColor(Colors.action)
                  .fontColor(Colors.onAction)
                  .constraintSize({ minHeight: Tokens.touch })
                  .enabled(this.canReadCatalog())
                  .onClick(() => {
                    if (this.controller.canRetrySwitch()) {
                      void this.controller.submitSwitch(this.model, this.conversationRow, true);
                    } else {
                      void this.controller.load(this.model, this.conversationRow, true);
                    }
                  })
                  .id('assistant.model.retry_switch')
              }
              .width('100%')
              .padding(Tokens.inset)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusControl)
            }

            if (this.controller.segmentsSupported) {
              Row({ space: Tokens.gap }) {
                Column({ space: 2 }) {
                  Text(tr('assistant_model_segments_label'))
                    .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                  Text(tr('assistant_model_segments_hint'))
                    .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                }
                .alignItems(HorizontalAlign.Start)
                .layoutWeight(1)

                Button(tr(this.controller.segmentsEnabled ? 'assistant_model_segments_disable' : 'assistant_model_segments_enable'),
                  { type: ButtonType.Capsule })
                  .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(this.controller.segmentsEnabled ? Colors.ink : Colors.onAction)
                  .backgroundColor(this.controller.segmentsEnabled ? Colors.control : Colors.action)
                  .constraintSize({ minHeight: Tokens.touch })
                  .enabled(this.canReadCatalog())
                  .onClick(() => {
                    void this.controller.toggleSegments(this.model, this.conversationRow, !this.controller.segmentsEnabled);
                  })
                  .id('assistant.model.segments.toggle')
              }
              .width('100%')
              .padding(Tokens.inset)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusCard)
            }

            if (this.canOfferNewSegment() && this.controller.segmentsEnabled) {
              Column({ space: Tokens.spaceS }) {
                Text(tr('assistant_new_segment_title'))
                  .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                  .width('100%')
                Text(tr(this.isDirectionRow() ? 'assistant_new_segment_direction_body' : 'assistant_new_segment_body'))
                  .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
                  .width('100%')
                Column({ space: Tokens.spaceXxs }) {
                  Button(
                    this.controller.newSegmentOpId && !this.controller.newSegmentBusy && this.controller.newSegmentCarry === 'summary'
                      ? tr('retry')
                      : tr('assistant_new_segment_summary'),
                    { type: ButtonType.Capsule }
                  )
                    .attributeModifier(ButtonStyles.primaryFor(nativeEnvironment.isCompactSlab))
                    .fontSize(Tokens.typeSize('buttonPrimary', nativeEnvironment.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                    .width('100%')
                    .constraintSize({ minHeight: Tokens.touch })
                    .enabled(
                      !this.isSegmentRotationBlocked() &&
                      !this.controller.newSegmentBusy &&
                      !this.controller.newSegmentEpochInvalidated &&
                      this.controller.segmentEpoch >= 1 &&
                      (!this.controller.newSegmentCarry || this.controller.newSegmentCarry === 'summary')
                    )
                    .onClick(() => this.confirm('summary'))
                    .id('assistant.model.new_segment.summary')
                  Text(tr('assistant_new_segment_summary_hint'))
                    .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                    .textAlign(TextAlign.Center)
                    .width('100%')
                }.width('100%')
                Column({ space: Tokens.spaceXxs }) {
                  Button(
                    this.controller.newSegmentOpId && !this.controller.newSegmentBusy && this.controller.newSegmentCarry === 'none'
                      ? tr('retry')
                      : tr('assistant_new_segment_none'),
                    { type: ButtonType.Capsule }
                  )
                    .attributeModifier(ButtonStyles.secondaryFor(nativeEnvironment.isCompactSlab))
                    .fontSize(Tokens.typeSize('buttonSecondary', nativeEnvironment.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                    .width('100%')
                    .constraintSize({ minHeight: Tokens.touch })
                    .enabled(
                      !this.isSegmentRotationBlocked() &&
                      !this.controller.newSegmentBusy &&
                      !this.controller.newSegmentEpochInvalidated &&
                      this.controller.segmentEpoch >= 1 &&
                      (!this.controller.newSegmentCarry || this.controller.newSegmentCarry === 'none')
                    )
                    .onClick(() => this.confirm('none'))
                    .id('assistant.model.new_segment.none')
                  Text(tr('assistant_new_segment_none_hint'))
                    .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                    .textAlign(TextAlign.Center)
                    .width('100%')
                }.width('100%')
                if (this.controller.newSegmentBusy ||
                  this.controller.newSegmentError ||
                  this.isSegmentRotationBlocked() ||
                  this.controller.newSegmentEpochInvalidated ||
                  this.controller.segmentEpoch < 1) {
                  Text(this.controller.newSegmentBusy
                    ? tr('assistant_new_segment_busy')
                    : (this.controller.newSegmentError
                      ? trError(this.controller.newSegmentError)
                      : (this.controller.segmentEpoch < 1
                        ? tr('assistant_new_segment_unavailable')
                        : tr('assistant_new_segment_busy'))))
                    .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(this.controller.newSegmentError ? Colors.danger : Colors.secondary)
                    .width('100%')
                    .id('assistant.model.new_segment.error')
                }
              }
              .width('100%')
              .padding(Tokens.inset)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusCard)
              .alignItems(HorizontalAlign.Start)
              .id('assistant.model.new_segment')
            }

            if (this.model.eligibleLaunchComputers().length > 1 || this.controller.launchers.length > 1) {
              Text(tr('rm_advanced_routing')).fontSize(Tokens.caption)
                .minFontScale(Tokens.typeMinScaleFor(Tokens.caption)).maxFontScale(Tokens.interfaceScaleFor(Tokens.caption))
                .fontColor(Colors.secondary).width('100%').id('assistant.model.advanced')
            }
            if (this.model.eligibleLaunchComputers().length > 1) {
              Column({ space: Tokens.spaceXs }) {
                Text(tr('launch_computer_target_label'))
                  .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontWeight(600)
                  .fontColor(Colors.ink)
                Text(tr('launch_computer_switch_hint'))
                  .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
                Flex({
                  wrap: FlexWrap.Wrap,
                  alignItems: ItemAlign.Center,
                  alignContent: FlexAlign.Center,
                  space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
                }) {
                  ForEach(this.model.eligibleLaunchComputers(), (comp: AssistantLaunchComputer) => {
                    Button(comp.name + (comp.isDefault ? ' · ' + tr('launch_computer_default_badge') : ''), { type: ButtonType.Capsule })
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                      .backgroundColor((this.controller.targetMachineId || this.conversationRow.machine || this.model.mainMachineId) === comp.id ? Colors.action : Colors.control)
                      .fontColor((this.controller.targetMachineId || this.conversationRow.machine || this.model.mainMachineId) === comp.id ? Colors.onAction : Colors.ink)
                      .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .enabled(this.canReadCatalog())
                      .onClick(() => {
                        Haptics.selection();
                        this.controller.setTargetMachine(comp.id, this.model, this.conversationRow);
                      })
                      .id('assistant.model.machine.' + comp.id)
                  }, (comp: AssistantLaunchComputer) => comp.id + ':' + (comp.isDefault ? '1' : '0'))
                }
                .width('100%')
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
              .padding(Tokens.inset)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusCard)
              .id('assistant.model.machine_picker')
            }

            if (this.controller.launchers.length > 0) {
              Flex({
                wrap: FlexWrap.Wrap,
                alignItems: ItemAlign.Center,
                alignContent: FlexAlign.Center,
                space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.gap) }
              }) {
                ForEach(this.controller.launchers, (opt: AssistantLauncherOption) => {
                  Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
                    Row({ space: Tokens.spaceXs }) {
                      Text(opt.displayName || opt.name)
                        .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .fontWeight(this.controller.inspectedLauncher === opt.name ? FontWeight.Bold : FontWeight.Medium)
                        .fontColor(!this.controller.launcherEligibleForRule(opt) ? Colors.tertiary
                          : this.controller.inspectedLauncher === opt.name ? Colors.onAction : Colors.ink)
                      if (!this.controller.launcherEligibleForRule(opt)) {
                        SymbolGlyph($r('sys.symbol.lock_shield'))
                          .fontSize('11vp')
                          .fontColor([Colors.tertiary])
                      } else if (this.controller.requiresExplicitSwitch(this.conversationRow, opt)) {
                        SymbolGlyph($r('sys.symbol.arrow_left_arrow_right'))
                          .fontSize('11vp')
                          .fontColor([this.controller.inspectedLauncher === opt.name ? Colors.onAction : Colors.secondary])
                      }
                    }
                    .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                    .backgroundColor(this.controller.inspectedLauncher === opt.name ? Colors.action : Colors.sheetCard)
                    .borderRadius(Tokens.radiusCapsule)
                    .opacity(this.controller.launcherEligibleForRule(opt) ? 1 : 0.6)
                  }
                  .padding(0)
                  .backgroundColor(Color.Transparent)
                  .constraintSize({ minHeight: Tokens.touch })
                  .enabled(this.canReadCatalog() && this.controller.launchersFresh && this.controller.launcherEligibleForRule(opt))
                  .bindTips(this.controller.launcherEligibleForRule(opt) ? (opt.displayName || opt.name) : tr('assistant_supervision_unavailable'))
                  .onClick(() => {
                    if (!this.canReadCatalog() || !this.controller.launchersFresh || !this.controller.launcherEligibleForRule(opt)) return;
                    Haptics.selection();
                    void this.controller.loadModelsForLauncher(this.model, this.conversationRow, opt.name);
                  })
                  .id('assistant.model.launcher.' + opt.name)
                }, (opt: AssistantLauncherOption) => opt.name + ':' + opt.displayName + ':' + (this.controller.inspectedLauncher === opt.name ? '1' : '0') + ':' + (this.controller.launcherEligibleForRule(opt) ? 'e' : 'd'))
              }
              .width('100%')
            }

            if ((this.controller.loading || this.controller.modelsLoading) && !this.controller.hasModelCatalog) {
              Row({ space: Tokens.gap }) {
                LoadingProgress().width(18).height(18).color(Colors.secondary)
                Text(tr('loading'))
                  .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.secondary)
              }
              .width('100%')
              .padding(Tokens.inset)
            } else {
              if (this.activeLauncherOption() && this.controller.requiresExplicitSwitch(this.conversationRow, this.activeLauncherOption()!)) {
                Text(tr('assistant_model_other_engine').replace('{engine}', this.controller.otherEngineDisplay(this.activeLauncherOption()!)))
                  .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.link)
                  .width('100%')
              }

              Column({ space: Tokens.spaceS }) {
                ForEach(this.controller.visibleModels, (entry: AssistantModelOption) => {
                  Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
                    Row({ space: Tokens.gap }) {
                      Column({ space: 2 }) {
                        Text(this.rowTitle(entry))
                          .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('bodyUi'))
                          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                          .fontWeight(FontWeight.Medium)
                          .fontColor(Colors.ink)
                        Text(this.rowDescription(entry))
                          .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('label')).maxFontScale(Tokens.typeMaxScale('label'))
                          .fontColor(Colors.secondary).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
                        if (!entry.isDefault || entry.resolved) {
                          Text(entry.isDefault ? entry.resolved : entry.id).fontFamily('monospace')
                            .fontSize(Tokens.caption).minFontScale(Tokens.typeMinScaleFor(Tokens.caption))
                            .maxFontScale(Tokens.interfaceScaleFor(Tokens.caption))
                            .fontColor(Colors.secondary).wordBreak(WordBreak.BREAK_ALL)
                        }
                      }
                      .alignItems(HorizontalAlign.Start)
                      .layoutWeight(1)

                      if (this.controller.selectedModelIdFor(this.controller.inspectedLauncher) === (entry.isDefault ? '' : entry.id)) {
                        SymbolGlyph(Symbols.check).fontSize('16vp').fontColor([Colors.link])
                      }
                    }
                    .width('100%')
                    .padding(Tokens.inset)
                    .backgroundColor(Colors.sheetCard)
                    .borderRadius(Tokens.radiusControl)
                  }
                  .padding(0)
                  .backgroundColor(Color.Transparent)
                  .constraintSize({ minHeight: Tokens.touch })
                  .enabled(!this.controller.saving && !this.controller.unavailableModelMap[entry.id] && this.activeLauncherEligible())
                  .width('100%')
                  .onClick(() => this.handleModelPick(this.controller.inspectedLauncher, entry.isDefault ? '' : entry.id))
                  .id('assistant.model.item.' + entry.id)
                }, (entry: AssistantModelOption) => this.controller.inspectedLauncher + ':' + entry.id + ':' + entry.name + ':' + entry.efforts.join(',') + ':' + entry.description + ':' + (entry.ownedBy || '') + ':' + entry.resolved + ':' + (this.controller.selectedModelIdFor(this.controller.inspectedLauncher) === (entry.isDefault ? '' : entry.id) ? '1' : '0') + ':' + (this.controller.unavailableModelMap[entry.id] ? 'u' : 'a'))

                if (this.activeLauncherOption() && configuredFallback(this.activeLauncherOption()!, this.controller.visibleModels, this.controller.modelsLocked)) {
                  Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
                    Row({ space: Tokens.gap }) {
                      Text(modelDisplayName(configuredFallback(this.activeLauncherOption()!, this.controller.visibleModels, this.controller.modelsLocked)!.id))
                        .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('bodyUi'))
                        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                        .fontColor(Colors.ink)
                        .layoutWeight(1)
                      if (this.controller.selectedModelIdFor(this.controller.inspectedLauncher) !== undefined) {
                        SymbolGlyph(Symbols.check).fontSize('16vp').fontColor([Colors.link])
                      }
                    }
                    .width('100%')
                    .padding(Tokens.inset)
                    .backgroundColor(Colors.sheetCard)
                    .borderRadius(Tokens.radiusControl)
                  }
                  .padding(0)
                  .backgroundColor(Color.Transparent)
                  .constraintSize({ minHeight: Tokens.touch })
                  .enabled(!this.controller.saving && this.activeLauncherEligible())
                  .onClick(() => {
                    if (this.controller.saving || !this.activeLauncherEligible()) return;
                    const fb = configuredFallback(this.activeLauncherOption()!, this.controller.visibleModels, this.controller.modelsLocked)!;
                    this.handleModelPick(this.controller.inspectedLauncher, fb.sendsDefault ? '' : fb.id);
                  })
                  .id('assistant.model.fallback')
                }

                if (this.controller.effortChoices().length > 0) {
                  Column({ space: Tokens.spaceXs }) {
                    Text(tr('effort'))
                      .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                      .width('100%')
                    Flex({
                      wrap: FlexWrap.Wrap,
                      alignItems: ItemAlign.Center,
                      alignContent: FlexAlign.Center,
                      space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.gap) }
                    }) {
                      ForEach(this.controller.effortChoices(), (level: string) => {
                        Button(this.effortName(level), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
                          .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('caption'))
                          .maxFontScale(Tokens.typeMaxScale('caption'))
                          .fontWeight(this.controller.currentEffortForSheet() === level ? FontWeight.Bold : FontWeight.Medium)
                          .fontColor(this.controller.currentEffortForSheet() === level ? Colors.onAction : Colors.ink)
                          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                          .backgroundColor(this.controller.currentEffortForSheet() === level ? Colors.action : Colors.sheetCard)
                          .borderRadius(Tokens.radiusCapsule)
                          .constraintSize({ minHeight: Tokens.touch })
                          .enabled(!this.controller.saving && this.activeLauncherEligible() && this.controller.canSwitchEffortOnRow(this.conversationRow))
                          .onClick(() => this.handleEffortPick(level))
                          .id('assistant.model.effort.' + (level || 'default'))
                      }, (level: string) => level + ':' + (this.controller.currentEffortForSheet() === level ? '1' : '0'))
                    }
                    .width('100%')
                    if (!this.controller.canSwitchEffortOnRow(this.conversationRow)) {
                      Text(tr('pi_effort_default_mode_required'))
                        .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .fontColor(Colors.secondary)
                        .width('100%')
                        .id('assistant.model.effort.pi_mode_hint')
                    }
                  }
                  .width('100%')
                  .padding({ top: Tokens.spaceXs })
                }

                if (!this.controller.modelsLocked) {
                  Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
                    Row({ space: Tokens.gap }) {
                      Text(tr('flow_other_model'))
                        .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('bodyUi'))
                        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                        .fontColor(Colors.link)
                        .layoutWeight(1)
                      SymbolGlyph(this.otherOpen ? Symbols.down : Symbols.expand).fontSize('12vp').fontColor([Colors.link])
                    }
                    .width('100%')
                    .padding(Tokens.inset)
                    .backgroundColor(Colors.sheetCard)
                    .borderRadius(Tokens.radiusControl)
                  }
                  .padding(0)
                  .backgroundColor(Color.Transparent)
                  .constraintSize({ minHeight: Tokens.touch })
                  .enabled(this.controller.canPickFromCatalog())
                  .onClick(() => this.otherOpen = !this.otherOpen)
                  .id('assistant.model.other_toggle')

                  if (this.otherOpen) {
                    Row({ space: Tokens.gap }) {
                      TextInput({ text: this.typedModelId, placeholder: tr('flow_enter_model_id') })
                        .layoutWeight(1)
                        .constraintSize({ minHeight: Tokens.touch })
                        .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('bodyUi'))
                        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                        .backgroundColor(Colors.sheetCard)
                        .borderRadius(Tokens.radiusControl)
                        .padding({ left: Tokens.inset, right: Tokens.inset })
                        .onChange((v: string) => this.typedModelId = v)
                        .id('assistant.model.other.input')
                      Button(tr('apply'), { type: ButtonType.Capsule })
                        .fontSize(Tokens.typeSize('buttonPrimary', nativeEnvironment.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                        .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                        .backgroundColor(Colors.action)
                        .fontColor(Colors.onAction)
                        .constraintSize({ minHeight: Tokens.touch })
                        .enabled(validComposerModelID(this.typedModelId.trim()) && !this.controller.saving && this.activeLauncherEligible())
                        .onClick(() => this.submitTypedModel())
                        .id('assistant.model.other.apply')
                    }.width('100%')
                  }
                }
              }
              .width('100%')
            }

            if (this.controller.unavailableLaunchers.length > 0) {
              Column({ space: Tokens.spaceXs }) {
                ForEach(this.controller.unavailableLaunchers, (unavail: AssistantLauncherOption) => {
                  Row({ space: Tokens.gap }) {
                    Text(unavail.displayName || unavail.name)
                      .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                      .layoutWeight(1)
                    Text(unavail.unavailableReason || tr('assistant_model_unavailable_here'))
                      .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('label'))
                      .maxFontScale(Tokens.typeMaxScale('label'))
                      .fontColor(Colors.tertiary)
                  }.width('100%')
                }, (unavail: AssistantLauncherOption) => 'unavail:' + unavail.name + ':' + unavail.displayName + ':' + unavail.unavailableReason)
              }
              .width('100%')
              .padding(Tokens.inset)
              .backgroundColor(Colors.subtle)
              .borderRadius(Tokens.radiusControl)
            }

            Text(this.footerText())
              .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .width('100%')
          }
          .width('100%')
          .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.section })
        }
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.Top)
        .id('assistant.model.list')

        if (this.catalogMessage()) {
          Text(tr(this.catalogMessage()))
            .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .width('100%')
            .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.gap })
            .id('assistant.model.error')
        }
      }
      .width('100%')
      .height('100%')

      if (this.controller.confirmSwitchOpen) {
        Column() {
          Column({ space: Tokens.inset }) {
            Text(tr('assistant_model_switch_title'))
              .fontSize(Tokens.typeSize('cardTitle', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Bold)
              .fontColor(Colors.ink)
              .width('100%')
            Text(tr('assistant_model_switch_message').replace('{target}', this.controller.pendingSwitchTargetReason))
              .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
              .width('100%')
            Flex({
              wrap: FlexWrap.Wrap,
              justifyContent: FlexAlign.End,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.gap) }
            }) {
              Button(tr('cancel'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
                .fontSize(Tokens.typeSize('buttonSecondary', nativeEnvironment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.secondary)
                .constraintSize({ minHeight: Tokens.touch })
                .onClick(() => this.controller.confirmSwitchOpen = false)
                .id('assistant.switch.cancel')
              Button(tr('assistant_model_switch_confirm'), { type: ButtonType.Capsule })
                .fontSize(Tokens.typeSize('buttonPrimary', nativeEnvironment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                .backgroundColor(Colors.action)
                .fontColor(Colors.onAction)
                .constraintSize({ minHeight: Tokens.touch })
                .enabled(this.canReadCatalog() && this.controller.canPickFromCatalog())
                .onClick(() => {
                  void this.controller.submitSwitch(this.model, this.conversationRow, false)
                    .then((switched: boolean) => {
                      if (switched) {
                        toastCenter.success(tr('assistant_model_switched_notice'));
                        this.onClose();
                      }
                    });
                })
                .id('assistant.switch.confirm')
            }.width('100%')
          }
          .width('90%')
          .constraintSize({ maxWidth: 420 })
          .padding(Tokens.page)
          .backgroundColor(Colors.sheetBackground)
          .borderRadius(Tokens.radiusCard)
          .border({ width: Tokens.divider, color: Colors.divider })
        }
        .width('100%')
        .height('100%')
        .backgroundColor(Colors.subtleScrim)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
  }
}
