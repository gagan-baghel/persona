import { LengthMetrics } from '@kit.ArkUI';
import type {
  OnboardingReadinessState,
  OnboardingStepAction
} from '../core/OnboardingReadiness';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { PersonaStatusPill } from '../design/NormalizedPrimitives';
import { CraftDualShadowUnderlay, CraftSpecularTopRim, PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { onboardingStepDetail } from './OnboardingChecklist';

/**
 * Compact home readiness card shown in AssistantWelcome while setup steps remain.
 * Surfaces the next actionable step, progress ratio, 1-tap fix CTA, and checklist/dismiss controls.
 */
@ComponentV2
export struct ReadinessHomeCard {
  @Require @Param state: OnboardingReadinessState;
  @Event onAction: (action: OnboardingStepAction) => void = (_action: OnboardingStepAction) => {};
  @Event onOpenChecklist: () => void = () => {};
  @Event onDismiss: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private primaryPressed: boolean = false;
  @Local private checklistPressed: boolean = false;

  @Builder cardDualShadowUnderlay() {
    CraftDualShadowUnderlay({
      radius: Tokens.radiusCard,
      fillColor: Colors.readinessSurface,
      tier: 'card'
    })
  }

  @Builder cardSpecularTopRim() {
    CraftSpecularTopRim({ radius: Tokens.radiusCard })
  }

  build() {
    if (this.state.showHomeCard && this.state.primaryNextStep) {
      Column({ space: Tokens.spaceM }) {
        Row({ space: Tokens.spaceS }) {
          Stack({ alignContent: Alignment.Center }) {
            SymbolGlyph(this.state.primaryNextStep!.status === 'problem'
              ? $r('sys.symbol.exclamationmark_triangle_fill')
              : $r('sys.symbol.list_checkmark'))
              .fontSize('16vp')
              .fontColor([this.state.primaryNextStep!.status === 'problem' ? Colors.danger : Colors.working])
              .accessibilityLevel('no')
          }
          .width(32)
          .height(32)
          .borderRadius(Tokens.radiusControl)
          .backgroundColor(this.state.primaryNextStep!.status === 'problem' ? Colors.dangerWash : Colors.workingWash)
          .flexShrink(0)

          Column({ space: Tokens.spaceXxs }) {
            Text(tr(this.state.primaryNextStep!.titleKey))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontWeight(600)
              .fontColor(Colors.ink)
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            Text(onboardingStepDetail(this.state.primaryNextStep!))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          PersonaStatusPill({
            tone: this.state.primaryNextStep!.status === 'problem' ? 'danger' : 'working',
            label: String(this.state.completedCount) + '/' + String(this.state.totalCount)
          })
        }
        .width('100%')
        .alignItems(VerticalAlign.Top)

        Row({ space: Tokens.spaceS }) {
          Flex({
            wrap: FlexWrap.Wrap,
            alignItems: ItemAlign.Center,
            alignContent: FlexAlign.Center,
            space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
          }) {
            if (this.state.primaryNextStep!.action !== null) {
              Button({ type: ButtonType.Capsule }) {
                Text(tr(this.state.primaryNextStep!.actionLabelKey))
                  .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.onAction)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
              .backgroundColor(Colors.action)
              .border({
                width: PhoneStyle.hasSpecularTopRim() ? 1 : 0,
                color: PhoneStyle.specularTopRimColor(true),
                radius: Tokens.radiusCapsule
              })
              .scale(ButtonStyles.springScale(this.primaryPressed))
              .animation(Motion.release(this.env.reduceMotion))
              .onTouch((event: TouchEvent) => {
                ButtonStyles.handlePressTouch(event, (pressed: boolean) => { this.primaryPressed = pressed; });
              })
              .onClick(() => {
                Haptics.tap();
                if (this.state.primaryNextStep?.action !== null && this.state.primaryNextStep?.action !== undefined) {
                  this.onAction(this.state.primaryNextStep.action);
                }
              })
              .id('welcome.readiness.primary')
            }

            Button({ type: ButtonType.Capsule }) {
              Text(tr('craft_onboarding_open_checklist'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.readinessControl)
            .border({
              width: PhoneStyle.surfaceEdgeWidth(0.5),
              color: Colors.readinessEdge,
              radius: Tokens.radiusCapsule
            })
            .scale(ButtonStyles.springScale(this.checklistPressed))
            .animation(Motion.release(this.env.reduceMotion))
            .onTouch((event: TouchEvent) => {
              ButtonStyles.handlePressTouch(event, (pressed: boolean) => { this.checklistPressed = pressed; });
            })
            .onClick(() => {
              Haptics.tap();
              this.onOpenChecklist();
            })
            .id('welcome.readiness.checklist')
          }
          .layoutWeight(1)

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.xmark'))
              .fontSize('14vp')
              .fontColor([Colors.secondary])
              .accessibilityLevel('no')
          }
          .width(Tokens.controlBar)
          .height(Tokens.controlBar)
          .padding(0)
          .flexShrink(0)
          .backgroundColor(Color.Transparent)
          .accessibilityText(tr('craft_onboarding_later'))
          .onClick(() => {
            Haptics.tap();
            this.onDismiss();
          })
          .id('welcome.readiness.dismiss')
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')
      .padding(14)
      .backgroundColor(Colors.readinessSurface)
      .background(this.cardDualShadowUnderlay)
      .overlay(this.cardSpecularTopRim(), { align: Alignment.Top })
      .borderRadius(Tokens.radiusCard)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: Colors.readinessEdge,
        radius: Tokens.radiusCard
      })
      .shadow(PhoneStyle.surfaceShadow(
        { radius: 10, color: Colors.readinessShadow, offsetY: 3 },
        this.env.dark,
        'card'
      ))
      .id('welcome.readiness.card')
    }
  }
}
