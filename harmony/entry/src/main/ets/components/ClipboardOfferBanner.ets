import type { ClipboardOfferBannerState } from '../core/ClipboardOffer';
import { clipboardPatternSummaryKey } from '../core/ClipboardOffer';
import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct ClipboardOfferBanner {
  @Require @Param offer: ClipboardOfferBannerState;
  @Param busy: boolean = false;
  @Event onSendToMachine: () => void = () => {};
  @Event onInsertToChat: () => void = () => {};
  @Event onDismiss: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  private headline(): string {
    if (this.offer.machineName) {
      return tr('clipboard_offer_send_prompt').replace('{machine}', this.offer.machineName);
    }
    return tr('clipboard_offer_chat_prompt');
  }

  private patternDetail(): string {
    return tr(clipboardPatternSummaryKey(this.offer.patterns));
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        Stack() {
          SymbolGlyph($r('sys.symbol.doc_text_on_doc_text'))
            .fontSize('16vp')
            .fontColor([Colors.link])
        }
        .width(30)
        .height(30)
        .borderRadius(15)
        .backgroundColor(Colors.selection)
        .accessibilityLevel('no')

        Column({ space: 2 }) {
          Text(this.headline())
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(this.patternDetail())
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        Button({ type: ButtonType.Circle, buttonStyle: ButtonStyleMode.TEXTUAL }) {
          SymbolGlyph($r('sys.symbol.xmark'))
            .fontSize('14vp')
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
        .id('clipboard.offer.dismiss')
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, justifyContent: FlexAlign.End }) {
        if (this.offer.machineId) {
          Button(tr('clipboard_offer_send_action'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: 16, right: 16 })
            .margin({ right: Tokens.spaceS, top: 4 })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.onAction)
            .backgroundColor(Colors.action)
            .enabled(!this.busy)
            .onClick(() => {
              Haptics.tap();
              this.onSendToMachine();
            })
            .id('clipboard.offer.send')
        }
        Button(tr('clipboard_offer_insert_chat'), { type: ButtonType.Capsule, buttonStyle: ButtonStyleMode.TEXTUAL })
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: 14, right: 14 })
          .margin({ top: 4 })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.link)
          .backgroundColor(Colors.selection)
          .enabled(!this.busy)
          .onClick(() => {
            Haptics.tap();
            this.onInsertToChat();
          })
          .id('clipboard.offer.insert')
      }
      .width('100%')
    }
    .width('100%')
    .constraintSize({ maxWidth: 440 })
    .padding({ left: Tokens.spaceM, right: Tokens.spaceS, top: Tokens.spaceS, bottom: Tokens.spaceS })
    .backgroundColor(Colors.toastSurface)
    .backgroundBlurStyle(BlurStyle.COMPONENT_THICK)
    .borderRadius(Tokens.radiusSheetCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.75),
      color: PhoneStyle.floatingBorder(this.env.dark),
      radius: Tokens.radiusSheetCard
    })
    .shadow(PhoneStyle.heroElevation(this.env.dark))
    .transition(Motion.slideFade(this.env.reduceMotion, -14))
    .id('clipboard.offer.banner')
  }
}
