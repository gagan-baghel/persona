import type {
  HubReadinessStepInput,
  OnboardingChecklistStep,
  OnboardingPersistenceState,
  OnboardingReadinessSnapshot,
  OnboardingReadinessState,
  OnboardingStepAction
} from '../core/OnboardingReadiness';
import {
  computeOnboardingReadiness,
  defaultOnboardingPersistence,
  ONBOARDING_VIEW_STORAGE_KEY,
  parseOnboardingPersistence,
  resetOnboardingChecklistForUnpair,
  serializeOnboardingPersistence
} from '../core/OnboardingReadiness';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { CraftDualShadowUnderlay, CraftSpecularTopRim, PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { machineOnline } from '../models/MachineDashboard';
import { ResourceRow } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * Builds a live OnboardingReadinessSnapshot from real ClientModel state (zero fake progress).
 */
export function buildOnboardingSnapshot(
  model: ClientModel,
  hubSteps?: readonly HubReadinessStepInput[],
  hubDismissed: boolean = false,
  hubReady: boolean = false
): OnboardingReadinessSnapshot {
  const profile = model.profile;
  const roster = model.directoryMachines.filter((r: ResourceRow) =>
    r.group === profile.id && (!profile.manager || r.manager === profile.manager)
  );
  const machines = roster.length > 0 ? roster : model.machines;
  const onlineMachines = machines.filter((r: ResourceRow) => machineOnline(r));
  const firstMachineName = machines.length > 0 ? (machines[0].title || machines[0].id) : '';
  const hasSentMessage = model.messages.some((m) => m.role === 'user');
  const legacyConfiguredHub = !model.demo &&
    model.connected &&
    Array.isArray(model.features) &&
    !model.features.includes('assistant_readiness') &&
    onlineMachines.length > 0 &&
    (model.sessions.length > 0 || model.conversations.length > 1 || hasSentMessage);
  return {
    connected: model.connected,
    demo: model.demo,
    profileId: profile.id,
    onlineMachineCount: onlineMachines.length,
    totalMachineCount: machines.length,
    firstMachineName,
    alertsEnabled: model.alerts,
    pushRegistered: model.pushRegistered,
    conversationCount: model.conversations.length,
    sessionCount: model.sessions.length,
    hasSentMessage,
    hubSteps,
    hubDismissed,
    hubReady: hubReady || legacyConfiguredHub
  };
}

/** Resolves localized step detail text with real arguments (e.g. machine name). */
export function onboardingStepDetail(step: OnboardingChecklistStep): string {
  if (step.customDetail) return step.customDetail;
  const template = tr(step.detailKey);
  if (step.detailArg) {
    return template.replace('{name}', step.detailArg);
  }
  return template;
}

/**
 * Post-pairing guided onboarding checklist matching iOS `OnboardingChecklistView`:
 * works both as an inline docked card (wide foldable/tablet welcome) and as a Settings sheet.
 */
@ComponentV2
export struct OnboardingChecklist {
  @Require @Param model: ClientModel;
  @Param hubSteps: readonly HubReadinessStepInput[] = [];
  @Param fromSettings: boolean = false;
  @Param inlineDocked: boolean = false;
  @Param persistence: OnboardingPersistenceState = defaultOnboardingPersistence();
  @Event onStepAction: (action: OnboardingStepAction) => void = (_action: OnboardingStepAction) => {};
  @Event onDismiss: () => void = () => {};
  @Event onComplete: () => void = () => {};
  @Event onClose: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private pressedActionId: string = '';
  @Local private footerPressed: boolean = false;

  @Computed get state(): OnboardingReadinessState {
    return computeOnboardingReadiness(buildOnboardingSnapshot(this.model, this.hubSteps), this.persistence);
  }

  private stepSymbol(step: OnboardingChecklistStep): Resource {
    if (step.status === 'done') return $r('sys.symbol.checkmark_circle_fill');
    if (step.status === 'problem') return $r('sys.symbol.exclamationmark_circle_fill');
    if (step.status === 'checking') return $r('sys.symbol.clock');
    return $r('sys.symbol.circle');
  }

  private stepTint(step: OnboardingChecklistStep): ResourceColor {
    if (step.status === 'done') return Colors.positive;
    if (step.status === 'problem') return Colors.danger;
    if (step.status === 'checking') return Colors.secondary;
    return Colors.working;
  }

  @Builder stepDualShadowUnderlay() {
    CraftDualShadowUnderlay({
      radius: Tokens.radiusCard,
      fillColor: Colors.card(this.fromSettings),
      tier: 'card'
    })
  }

  @Builder stepSpecularTopRim() {
    CraftSpecularTopRim({ radius: Tokens.radiusCard })
  }

  @Builder stepRow(step: OnboardingChecklistStep) {
    Row({ space: Tokens.spaceM }) {
      Stack({ alignContent: Alignment.Center }) {
        SymbolGlyph(this.stepSymbol(step))
          .fontSize('20vp')
          .fontColor([this.stepTint(step)])
          .accessibilityLevel('no')
      }
      .width(28)
      .height(28)
      .flexShrink(0)

      Column({ space: Tokens.spaceXs }) {
        Text(tr(step.titleKey))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontWeight(600)
          .fontColor(Colors.ink)
          .width('100%')

        Text(onboardingStepDetail(step))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(step.status === 'problem' ? Colors.danger : Colors.secondary)
          .width('100%')

        if (step.action !== null && step.status !== 'done') {
          Button({ type: ButtonType.Capsule }) {
            Text(tr(step.actionLabelKey))
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(step.blocking ? Colors.onAction : Colors.link)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(step.blocking ? Colors.action : Colors.control)
          .border({
            width: PhoneStyle.surfaceEdgeWidth(0.5),
            color: step.blocking ? PhoneStyle.specularTopRimColor(true) : PhoneStyle.floatingBorder(this.env.dark),
            radius: Tokens.radiusCapsule
          })
          .scale(ButtonStyles.springScale(this.pressedActionId === step.id))
          .animation(Motion.release(this.env.reduceMotion))
          .onTouch((event: TouchEvent) => {
            ButtonStyles.handlePressTouch(event, (pressed: boolean) => {
              this.pressedActionId = pressed ? step.id : '';
            });
          })
          .margin({ top: Tokens.spaceXs })
          .accessibilityText(tr(step.titleKey) + ' · ' + tr(step.actionLabelKey))
          .onClick(() => {
            Haptics.tap();
            if (step.action !== null) {
              this.onStepAction(step.action);
            }
          })
          .id('onboarding.step.action.' + step.id)
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .alignItems(VerticalAlign.Top)
    .backgroundColor(Colors.card(this.fromSettings))
    .background(this.stepDualShadowUnderlay)
    .overlay(this.stepSpecularTopRim(), { align: Alignment.Top })
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCard
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .id('onboarding.step.' + step.id)
  }

  @Builder checklistBody() {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceSm }) {
        Row({ space: Tokens.spaceS }) {
          Text(tr(this.state.allDone ? 'craft_onboarding_all_ready' : 'craft_onboarding_title'))
            .fontSize(Tokens.typeSize(this.inlineDocked ? 'cardTitle' : 'pageTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale(this.inlineDocked ? 'cardTitle' : 'pageTitle'))
            .maxFontScale(Tokens.typeMaxScale(this.inlineDocked ? 'cardTitle' : 'pageTitle'))
            .lineHeight(Tokens.typeLineHeightVp(this.inlineDocked ? 'cardTitle' : 'pageTitle', this.env.fontScale, this.env.isCompactSlab))
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.ink)
            .layoutWeight(1)
          PersonaStatusPill({
            tone: this.state.allDone ? 'unread' : 'working',
            label: tr('craft_onboarding_progress')
              .replace('{done}', String(this.state.completedCount))
              .replace('{total}', String(this.state.totalCount))
          })
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)

        Text(tr(this.state.allDone ? 'craft_onboarding_all_ready_detail' : 'craft_onboarding_subtitle'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)

      Column({ space: Tokens.spaceS }) {
        ForEach(this.state.steps.slice(), (step: OnboardingChecklistStep) => {
          this.stepRow(step)
        }, (step: OnboardingChecklistStep) => step.id + ':' + step.status + ':' + step.detailArg + ':' + step.customDetail)
      }
      .width('100%')

      if (this.state.allDone) {
        Button({ type: ButtonType.Capsule }) {
          Text(tr('craft_onboarding_get_started'))
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.onAction)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .width('100%')
        .constraintSize({ minHeight: Tokens.touch })
        .backgroundColor(Colors.action)
        .border({
          width: PhoneStyle.hasSpecularTopRim() ? 1 : 0,
          color: PhoneStyle.specularTopRimColor(true),
          radius: Tokens.radiusCapsule
        })
        .scale(ButtonStyles.springScale(this.footerPressed))
        .animation(Motion.release(this.env.reduceMotion))
        .onTouch((event: TouchEvent) => {
          ButtonStyles.handlePressTouch(event, (pressed: boolean) => { this.footerPressed = pressed; });
        })
        .onClick(() => {
          Haptics.success();
          this.onComplete();
        })
        .id('onboarding.checklist.done')
      } else if (!this.fromSettings) {
        Column({ space: Tokens.spaceXs }) {
          Button({ type: ButtonType.Capsule }) {
            Text(tr('craft_onboarding_later'))
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlBar })
          .backgroundColor(Colors.control)
          .border({
            width: PhoneStyle.surfaceEdgeWidth(0.5),
            color: PhoneStyle.floatingBorder(this.env.dark),
            radius: Tokens.radiusCapsule
          })
          .scale(ButtonStyles.springScale(this.footerPressed))
          .animation(Motion.release(this.env.reduceMotion))
          .onTouch((event: TouchEvent) => {
            ButtonStyles.handlePressTouch(event, (pressed: boolean) => { this.footerPressed = pressed; });
          })
          .onClick(() => {
            Haptics.tap();
            this.onDismiss();
          })
          .id('onboarding.checklist.later')

          Text(tr('craft_onboarding_later_hint'))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)
            .width('100%')
        }
        .width('100%')
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  build() {
    if (this.inlineDocked) {
      Column() {
        this.checklistBody()
      }
      .width('100%')
      .padding(Tokens.spaceL)
      .backgroundColor(Colors.sheetBackground)
      .borderRadius(Tokens.radiusSheetCard)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.cardBorder(this.env.dark),
        radius: Tokens.radiusSheetCard
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
      .id('onboarding.checklist.inline')
    } else {
      Column() {
        PersonaSheetHeader({
          title: tr('craft_onboarding_open_checklist'),
          closeIdentity: 'onboarding.checklist.close',
          onClose: () => this.onClose()
        })
        Scroll() {
          Column() {
            this.checklistBody()
          }
          .width('100%')
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceM, bottom: 32 })
        }
        .layoutWeight(1)
        .width('100%')
        .align(Alignment.TopStart)
      }
      .width('100%')
      .height('100%')
      .backgroundColor(Colors.sheetBackground)
      .id('onboarding.checklist.sheet')
    }
  }
}

/**
 * Top Settings row mirroring iOS `ChecklistSettingsRow`: visible while setup steps remain,
 * opening the guided OnboardingChecklist sheet on tap.
 */
@ComponentV2
export struct ChecklistSettingsRow {
  @Require @Param model: ClientModel;
  @Param elevated: boolean = false;
  @Param refreshRevision: number = 0;
  @Event onOpen: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private pressed: boolean = false;
  @Local private persistence: OnboardingPersistenceState = defaultOnboardingPersistence();
  private loadRevision: number = 0;

  aboutToAppear(): void { this.loadPersistence(); }

  @Monitor('model.profile', 'model.connected', 'refreshRevision')
  scopeChanged(): void { this.loadPersistence(); }

  private loadPersistence(): void {
    const rev = ++this.loadRevision;
    this.persistence = resetOnboardingChecklistForUnpair();
    if (!this.model.profile?.id || typeof this.model.captureView !== 'function') {
      return;
    }
    const lease = this.model.captureView(ONBOARDING_VIEW_STORAGE_KEY);
    lease.read().then((raw: string) => {
      if (rev !== this.loadRevision) return;
      this.persistence = parseOnboardingPersistence(raw);
    }).catch(() => {});
  }

  @Computed get state(): OnboardingReadinessState {
    return computeOnboardingReadiness(buildOnboardingSnapshot(this.model), this.persistence);
  }

  private summaryText(): string {
    const next = this.state.primaryNextStep;
    if (next) return onboardingStepDetail(next);
    return tr('craft_onboarding_settings_summary');
  }

  @Builder rowDualShadowUnderlay() {
    CraftDualShadowUnderlay({
      radius: PhoneStyle.cardRadius,
      fillColor: Colors.card(this.elevated),
      tier: 'card'
    })
  }

  @Builder rowSpecularTopRim() {
    CraftSpecularTopRim({ radius: PhoneStyle.cardRadius })
  }

  build() {
    if (this.state.showSettingsRow) {
      Button({ type: ButtonType.Normal }) {
        Row({ space: Tokens.spaceM }) {
          Stack({ alignContent: Alignment.Center }) {
            SymbolGlyph($r('sys.symbol.list_checkmark'))
              .fontSize('18vp')
              .fontColor([Colors.working])
              .accessibilityLevel('no')
          }
          .width(34)
          .height(34)
          .borderRadius(Tokens.radiusControl)
          .backgroundColor(Colors.workingWash)
          .flexShrink(0)

          Column({ space: Tokens.spaceXxs }) {
            Text(tr('craft_onboarding_steps_left').replace('{count}', String(this.state.remainingCount)))
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(600)
              .fontColor(Colors.ink)
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            Text(this.summaryText())
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          SymbolGlyph(Symbols.expand)
            .fontSize('13vp')
            .fontColor([Colors.tertiary])
            .accessibilityLevel('no')
        }
        .width('100%')
        .padding({ left: 14, right: 14, top: 12, bottom: 12 })
        .constraintSize({ minHeight: PhoneStyle.groupedRowHeight(this.env.fontScale) })
      }
      .width('100%')
      .padding(0)
      .margin({ bottom: 12 })
      .backgroundColor(this.pressed ? Colors.pressOverlay : Colors.card(this.elevated))
      .background(this.rowDualShadowUnderlay)
      .overlay(this.rowSpecularTopRim(), { align: Alignment.Top })
      .borderRadius(PhoneStyle.cardRadius)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.cardBorder(this.env.dark),
        radius: PhoneStyle.cardRadius
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
      .scale(ButtonStyles.springScale(this.pressed))
      .animation(Motion.release(this.env.reduceMotion))
      .onTouch((event: TouchEvent) => {
        ButtonStyles.handlePressTouch(event, (pressed: boolean) => { this.pressed = pressed; });
      })
      .accessibilityGroup(true)
      .accessibilityText(tr('craft_onboarding_steps_left').replace('{count}', String(this.state.remainingCount)) + ' · ' + this.summaryText())
      .onClick(() => {
        Haptics.tap();
        this.onOpen();
      })
      .id('settings.checklist')
    }
  }
}

/** Saves updated OnboardingPersistenceState cleanly into scoped LocalStore via ClientModel. */
export async function saveOnboardingPersistence(
  model: ClientModel,
  state: OnboardingPersistenceState
): Promise<void> {
  if (!model.profile.id) return;
  const lease = model.captureView(ONBOARDING_VIEW_STORAGE_KEY);
  await lease.write(serializeOnboardingPersistence(state));
}

/** Clears local onboarding persistence cleanly when a Hub is unpaired. */
export async function clearOnboardingPersistence(model: ClientModel): Promise<void> {
  if (!model.profile?.id || typeof model.captureView !== 'function') return;
  const lease = model.captureView(ONBOARDING_VIEW_STORAGE_KEY);
  await lease.write(serializeOnboardingPersistence(resetOnboardingChecklistForUnpair()));
}
