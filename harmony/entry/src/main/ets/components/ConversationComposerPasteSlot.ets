import type { InlinePasteOffer } from '../core/ComposerPastePrompt';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct ConversationComposerPasteSlot {
  @Param @Require offer: InlinePasteOffer;
  @Param placeholder: string = '';
  @Param promptPoints: number = 15;
  @Param minActionHeight: number = Tokens.touch;
  @Param reduceMotion: boolean = false;
  @Event onPaste: (offer: InlinePasteOffer) => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Row({ space: Tokens.spaceS }) {
      Text(this.placeholder)
        .layoutWeight(1)
        .maxLines(1)
        .fontSize(String(this.promptPoints) + 'vp')
        .minFontSize(String(this.promptPoints / 2) + 'vp')
        .maxFontSize(String(this.promptPoints) + 'vp')
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .fontColor(Colors.tertiary)
        .hitTestBehavior(HitTestMode.None)
        .accessibilityLevel('no')

      Button({ type: ButtonType.Capsule, buttonStyle: ButtonStyleMode.NORMAL }) {
        Row({ space: Tokens.spaceXxs }) {
          if (this.offer.kind === 'image') {
            SymbolGlyph($r('sys.symbol.picture'))
              .fontSize('13vp')
              .fontColor([Colors.action])
              .accessibilityLevel('no')
          } else {
            SymbolGlyph($r('sys.symbol.doc_text_on_doc_text'))
              .fontSize('13vp')
              .fontColor([Colors.action])
              .accessibilityLevel('no')
          }
          Text(tr('composer_paste_action'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .padding({ left: Tokens.spaceS + 2, right: Tokens.spaceS + 2, top: 4, bottom: 4 })
      }
      .constraintSize({ minHeight: 28 })
      .backgroundColor(Colors.chip)
      .borderRadius(Tokens.radiusCapsule)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusCapsule })
      .hitTestBehavior(HitTestMode.Block)
      .responseRegion(ButtonStyles.barTouchRegion(28))
      .accessibilityText(tr(this.offer.labelKey))
      .transition(Motion.fadeScale(this.reduceMotion))
      .onClick(() => this.onPaste(this.offer))
      .id(this.offer.kind === 'image' ? 'chat.composer.paste_image' : 'chat.composer.paste_text')
    }
    .width('100%')
    .constraintSize({ minHeight: Math.min(this.minActionHeight, 28) })
    .alignItems(VerticalAlign.Center)
    .hitTestBehavior(HitTestMode.Transparent)
  }
}
