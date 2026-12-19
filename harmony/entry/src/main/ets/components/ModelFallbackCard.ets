import { pasteboard } from '@kit.BasicServicesKit';
import { FallbackView, resolveModelFallbackPresentation } from '../core/ModelFallback';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Disclosure } from './Disclosure';

/**
 * Quiet card rendered above the composer when an upstream refusal triggered automatic model
 * fallback (`f7844dd2e8` / `ModelFallbackCard.tsx`). Uses secondary "Switch back to ..." action
 * plus folded Details and Original `Disclosure` sections.
 */
@ComponentV2
export struct ModelFallbackCard {
  @Require @Param fallback: FallbackView;
  @Param busy: boolean = false;
  @Param working: boolean = false;
  @Param errorMessage: string = '';
  @Param canSwitchBack: boolean = true;
  @Param terminalSession: boolean = false;
  @Event onSwitchBack: () => void = () => {};
  @Event onDismiss: () => void = () => {};
  @Local private detailsOpen: boolean = false;
  @Local private rawOpen: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;

  private rawPayloadText(): string {
    const parts: string[] = [];
    if (this.fallback.category) {
      parts.push(tr('model_fallback_category') + ': ' + (this.fallback.causeKey ? tr(this.fallback.causeKey) : this.fallback.category));
    }
    if (this.fallback.recoveryTried) {
      parts.push(tr('model_fallback_tried') + ': ' + this.fallback.recoveryTried);
    }
    if (this.fallback.recoveryReset) {
      parts.push(tr('model_fallback_reset') + ': ' + this.fallback.recoveryReset);
    }
    if (this.fallback.explanation) {
      parts.push(this.fallback.explanation);
    }
    if (this.fallback.refusalText && this.fallback.refusalText !== this.fallback.explanation) {
      parts.push(this.fallback.refusalText);
    }
    if (this.fallback.error) {
      parts.push(tr('model_fallback_error_words') + ': ' + this.fallback.error);
    }
    return parts.join('\n');
  }

  private async copyOriginal(): Promise<void> {
    const payload = this.rawPayloadText();
    if (!payload) return;
    try {
      await pasteboard.getSystemPasteboard().setData(pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, payload));
      Haptics.selection();
      toastCenter.show(tr('copied'));
    } catch (_) {
      Haptics.error();
      toastCenter.error(tr('failed'));
    }
  }

  @Builder private factRow(label: string, value: string, rowId: string) {
    if (value) {
      Row({ space: Tokens.spaceS }) {
        Text(label)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .constraintSize({ minWidth: 88 })
        Text(value)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.ink)
          .layoutWeight(1)
          .wordBreak(WordBreak.BREAK_WORD)
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)
      .id(rowId)
    }
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        SymbolGlyph(this.fallback.returning ? $r('sys.symbol.checkmark_circle') : $r('sys.symbol.exclamationmark_triangle'))
          .fontSize('16vp')
          .fontColor([this.fallback.returning ? Colors.positive : Colors.working])
          .margin({ top: 2 })
          .accessibilityLevel('no')

        Column({ space: 3 }) {
          Text(
            tr('model_fallback_answering_title')
              .replace('{fallback}', this.fallback.fallbackLabel || this.fallback.fallback)
          )
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .width('100%')

          if (this.fallback.returning) {
            Text(
              tr('model_fallback_returning')
                .replace('{original}', this.fallback.originalLabel || this.fallback.original)
            )
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.positive)
              .width('100%')
          } else if (this.fallback.pending) {
            Text(
              tr('model_fallback_pending')
                .replace('{target}', this.fallback.targetLabel || this.fallback.originalLabel || this.fallback.target)
            )
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.link)
              .width('100%')
          } else if (this.fallback.originalLabel) {
            Text(
              tr('model_fallback_switched_reason')
                .replace('{original}', this.fallback.originalLabel)
                .replace('{fallback}', this.fallback.fallbackLabel || this.fallback.fallback)
            )
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        Button({ type: ButtonType.Circle, buttonStyle: ButtonStyleMode.TEXTUAL }) {
          SymbolGlyph($r('sys.symbol.xmark'))
            .fontSize('13vp')
            .fontColor([Colors.secondary])
        }
        .width(Tokens.touch)
        .height(Tokens.touch)
        .backgroundColor(Color.Transparent)
        .accessibilityText(tr('dismiss'))
        .onClick(() => {
          Haptics.tap();
          this.onDismiss();
        })
        .id('chat.fallback.dismiss')
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)

      if (this.errorMessage) {
        Text(this.errorMessage)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
          .width('100%')
          .id('chat.fallback.error')
      }

      if (!this.fallback.returning && resolveModelFallbackPresentation(this.fallback, this.canSwitchBack, false, this.terminalSession).showSwitchBack) {
        Row({ space: Tokens.spaceS }) {
          Button(
            tr('model_fallback_switch_back')
              .replace('{original}', this.fallback.originalLabel || this.fallback.original),
            { type: ButtonType.Capsule }
          )
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .backgroundColor(Colors.control)
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: Tokens.inset, right: Tokens.inset })
            .enabled(!this.busy && !this.working)
            .onClick(() => {
              Haptics.tap();
              this.onSwitchBack();
            })
            .id('chat.fallback.switch_back')
        }
        .width('100%')
      } else if (resolveModelFallbackPresentation(this.fallback, this.canSwitchBack, false, this.terminalSession).showTerminalManualStep) {
        Text(
          tr('model_fallback_terminal_step')
            .replace('{model}', this.fallback.originalLabel || this.fallback.original)
        )
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .wordBreak(WordBreak.BREAK_WORD)
          .width('100%')
          .id('chat.fallback.terminal_step')
      }

      Disclosure({
        open: this.detailsOpen,
        kind: 'details',
        tint: Colors.secondary,
        compact: true,
        fullWidth: true,
        viewId: 'chat.fallback.details_toggle',
        onToggle: () => {
          Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
            this.detailsOpen = !this.detailsOpen;
          });
        }
      }) {
        Column({ space: Tokens.spaceXs }) {
          this.factRow(
            tr('model_fallback_original_model'),
            this.fallback.originalLabel || this.fallback.original,
            'chat.fallback.fact.original'
          )
          this.factRow(
            tr('model_fallback_answering_now'),
            this.fallback.fallbackLabel || this.fallback.fallback,
            'chat.fallback.fact.answering'
          )
          this.factRow(
            tr('model_fallback_what_happens'),
            tr(this.fallback.pending ? 'model_fallback_what_happens_pending' : 'model_fallback_what_happens_auto'),
            'chat.fallback.fact.behavior'
          )

          if (this.rawPayloadText()) {
            Disclosure({
              open: this.rawOpen,
              kind: 'raw',
              tint: Colors.secondary,
              compact: true,
              fullWidth: true,
              viewId: 'chat.fallback.raw_toggle',
              onToggle: () => {
                Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
                  this.rawOpen = !this.rawOpen;
                });
              }
            }) {
              Column({ space: Tokens.spaceXs }) {
                Text(this.rawPayloadText())
                  .fontFamily('monospace')
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
                  .copyOption(CopyOptions.LocalDevice)
                  .wordBreak(WordBreak.BREAK_WORD)
                  .width('100%')
                  .id('chat.fallback.raw_text')
                Row() {
                  Button(tr('copy'), { type: ButtonType.Capsule })
                    .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.link)
                    .backgroundColor(Colors.selection)
                    .constraintSize({ minHeight: 36 })
                    .responseRegion(ButtonStyles.touchRegion(36))
                    .padding({ left: 12, right: 12 })
                    .onClick(() => { void this.copyOriginal(); })
                    .id('chat.fallback.copy_raw')
                }
                .width('100%')
                .justifyContent(FlexAlign.End)
              }
              .width('100%')
              .padding(Tokens.spaceS)
              .backgroundColor(Colors.surface)
              .borderRadius(Tokens.radiusControl)
              .alignItems(HorizontalAlign.Start)
            }
          }
        }
        .width('100%')
        .padding(Tokens.spaceS)
        .backgroundColor(Colors.subtle)
        .borderRadius(Tokens.radiusControl)
        .alignItems(HorizontalAlign.Start)
        .id('chat.fallback.details')
      }
    }
    .width('100%')
    .padding(Tokens.inset)
    .backgroundColor(Colors.surface)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCard
    })
    .alignItems(HorizontalAlign.Start)
    .id('chat.fallback.card')
  }
}
