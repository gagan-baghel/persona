import { common } from '@kit.AbilityKit';
import type { Want } from '@kit.AbilityKit';
import type { HarmonySpeechSetupOffer, HarmonySpeechSetupStep } from '../core/SpeechSetup';
import {
  isSecureSpeechSetupUrl,
  resolveSpeechSetupError
} from '../core/SpeechSetup';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct SpeechSetupSheet {
  @Require @Param offer: HarmonySpeechSetupOffer;
  @Event onSubmit: (key: string) => Promise<void> = async (_key: string): Promise<void> => {};
  @Event onDone: () => void = (): void => {};
  @Event onClose: () => void = (): void => {};
  @Event onOpenUrl: (url: string) => void = (_url: string): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private asking: boolean = false;
  @Local private apiKey: string = '';
  @Local private busy: boolean = false;
  @Local private failureText: string = '';

  @Computed get asksKey(): boolean {
    return this.offer.asks_key === true;
  }

  private openExternalStepUrl(rawUrl: string): void {
    const clean = (rawUrl || '').trim();
    if (!isSecureSpeechSetupUrl(clean)) return;
    Haptics.tap();
    this.onOpenUrl(clean);
    try {
      const host = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
      if (host) {
        const want: Want = {
          action: 'ohos.want.action.viewData',
          entities: ['entity.system.browsable'],
          uri: clean
        };
        host.startAbility(want).catch(() => {});
      }
    } catch (_) {}
  }

  private canSubmit(): boolean {
    if (this.busy) return false;
    if (this.asksKey && this.asking && !this.apiKey.trim()) return false;
    return true;
  }

  private async submitAction(): Promise<void> {
    if (this.busy) return;
    if (this.asksKey && !this.asking) {
      Haptics.tap();
      this.asking = true;
      return;
    }
    const trimmed = this.apiKey.trim();
    if (this.asksKey && !trimmed) return;
    this.busy = true;
    this.failureText = '';
    try {
      await this.onSubmit(this.asksKey ? trimmed : '');
      this.apiKey = '';
      Haptics.success();
      this.onDone();
      this.onClose();
    } catch (error) {
      Haptics.error();
      const resolved = resolveSpeechSetupError(error as Object);
      this.failureText = resolved.directMessage || (resolved.translationKey ? tr(resolved.translationKey) : tr('failed'));
    } finally {
      this.busy = false;
    }
  }

  @Builder stepRow(index: number, step: HarmonySpeechSetupStep) {
    Row({ space: Tokens.spaceM }) {
      Stack({ alignContent: Alignment.Center }) {
        Text(String(index + 1))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.link)
      }
      .width(26)
      .height(26)
      .borderRadius(13)
      .backgroundColor(Colors.selection)
      .accessibilityLevel('no')

      Column({ space: Tokens.spaceXxs }) {
        Text(step.title)
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .width('100%')

        if (step.description) {
          Text(step.description)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .width('100%')
        }

        if (isSecureSpeechSetupUrl(step.url)) {
          Button({ type: ButtonType.Normal }) {
            Row({ space: Tokens.spaceXs }) {
              Text(step.link_label || step.url || tr('speech_setup_open_link'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.link)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
              SymbolGlyph($r('sys.symbol.chevron_right'))
                .fontSize('14vp')
                .fontColor([Colors.link])
            }
          }
          .buttonStyle(ButtonStyleMode.TEXTUAL)
          .backgroundColor(Color.Transparent)
          .padding({ top: 4, bottom: 4, left: 0, right: 0 })
          .constraintSize({ minHeight: 34 })
          .responseRegion(ButtonStyles.barTouchRegion(34))
          .accessibilityText(step.link_label || step.url || tr('speech_setup_open_link'))
          .onClick(() => this.openExternalStepUrl(step.url || ''))
          .id('speech_setup.link.' + String(index))
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
    .alignItems(VerticalAlign.Top)
    .id('speech_setup.step.' + String(index))
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: this.offer.name,
        closeIdentity: 'speech_setup.close',
        onClose: () => {
          if (!this.busy) this.onClose();
        }
      })

      Scroll() {
        Column({ space: Tokens.spaceL }) {
          Column({ space: Tokens.spaceS }) {
            Stack({ alignContent: Alignment.Center }) {
              SymbolGlyph($r('sys.symbol.waveform_circle'))
                .fontSize('22vp')
                .fontColor([Colors.link])
            }
            .width(42)
            .height(42)
            .borderRadius(Tokens.radiusControl)
            .backgroundColor(Colors.selection)
            .accessibilityLevel('no')

            Text(this.offer.title)
              .fontSize(Tokens.typeSize('pageTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('pageTitle'))
              .maxFontScale(Tokens.typeMaxScale('pageTitle'))
              .fontWeight(FontWeight.Bold)
              .fontColor(Colors.ink)
              .width('100%')

            Text(this.offer.summary)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .width('100%')
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          if (this.offer.steps.length > 0) {
            Column() {
              ForEach(this.offer.steps.slice(), (step: HarmonySpeechSetupStep, index: number) => {
                if (index > 0) {
                  Divider()
                    .strokeWidth(Tokens.divider)
                    .color(PhoneStyle.settingsSeparator)
                    .margin({ left: Tokens.spaceL + 26 + Tokens.spaceM, right: Tokens.spaceL })
                }
                this.stepRow(index, step)
              }, (step: HarmonySpeechSetupStep, index: number) => String(index) + ':' + step.title)
            }
            .width('100%')
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
            .shadow(PhoneStyle.cardElevation(this.env.dark))
          }

          if (this.asking) {
            Column({ space: Tokens.spaceS }) {
              Text(this.offer.key_title || this.offer.name)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.secondary)
                .width('100%')

              TextInput({ text: this.apiKey, placeholder: tr('speech_setup_paste_key') })
                .type(InputType.Password)
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
                .constraintSize({ minHeight: Tokens.controlTouch })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .backgroundColor(Colors.surface)
                .borderRadius(PhoneStyle.cardRadius)
                .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
                .enabled(!this.busy)
                .accessibilityText(this.offer.key_title || tr('speech_setup_paste_key'))
                .onChange((val: string) => { this.apiKey = val; })
                .onSubmit(() => { void this.submitAction(); })
                .id('speech_setup.key_input')

              if (this.failureText) {
                Row({ space: Tokens.spaceXs }) {
                  SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
                    .fontSize('14vp')
                    .fontColor([Colors.danger])
                    .accessibilityLevel('no')
                  Text(this.failureText)
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.danger)
                    .layoutWeight(1)
                }
                .width('100%')
                .id('speech_setup.failure')
              }

              if (this.offer.note) {
                Text(this.offer.note)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.secondary)
                  .width('100%')
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          } else if (!this.asksKey) {
            if (this.failureText) {
              Row({ space: Tokens.spaceXs }) {
                SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
                  .fontSize('14vp')
                  .fontColor([Colors.danger])
                  .accessibilityLevel('no')
                Text(this.failureText)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.danger)
                  .layoutWeight(1)
              }
              .width('100%')
              .id('speech_setup.failure')
            }
            if (this.offer.note) {
              Text(this.offer.note)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
                .width('100%')
            }
          }
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceM, bottom: Tokens.spaceL })
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.TopStart)

      Column() {
        Button({ type: ButtonType.Capsule }) {
          Row({ space: Tokens.spaceS }) {
            Text(this.asking ? tr('speech_setup_action_save') : this.offer.action)
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(this.canSubmit() ? Colors.onAction : Colors.secondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            if (this.busy) {
              LoadingProgress()
                .width(18)
                .height(18)
                .color(this.canSubmit() ? Colors.onAction : Colors.secondary)
            }
          }
          .justifyContent(FlexAlign.Center)
        }
        .buttonStyle(this.canSubmit() ? ButtonStyleMode.EMPHASIZED : ButtonStyleMode.NORMAL)
        .width('100%')
        .constraintSize({ minHeight: Tokens.controlTouch })
        .backgroundColor(this.canSubmit() ? Colors.action : Colors.control)
        .enabled(this.canSubmit())
        .onClick(() => { void this.submitAction(); })
        .id('speech_setup.action')
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceL })
      .backgroundColor(Colors.sheetBackground)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('speech_setup.sheet')
  }
}
