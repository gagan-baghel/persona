import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { DisclosureChevron } from './Disclosure';

@ComponentV2
export struct SideRequestLabel {
  @Param note: string = '';
  @Param messageId: string = '';
  @Local private open: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;

  private toggle(): void {
    Haptics.tap();
    Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
      this.open = !this.open;
    });
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
        Row({ space: Tokens.spaceXs }) {
          SymbolGlyph(Symbols.persona)
            .fontSize('12vp')
            .fontColor([Colors.link])
            .accessibilityLevel('no')
          Text(tr('chat_side_request_label'))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.link)
            .maxLines(1)
          DisclosureChevron({
            open: this.open,
            tint: Colors.link,
            chevronSize: '10vp'
          })
        }
        .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
        .backgroundColor(this.open ? Colors.selection : Colors.control)
        .borderRadius(Tokens.radiusCapsule)
        .alignItems(VerticalAlign.Center)
      }
      .backgroundColor(Color.Transparent)
      .padding(0)
      .constraintSize({ minHeight: Tokens.controlBar })
      .accessibilityText(tr('chat_side_request_label'))
      .onClick(() => this.toggle())
      .id('chat.side_request.pill.' + (this.messageId || 'msg'))

      if (this.open) {
        Column({ space: Tokens.spaceXs }) {
          Text(tr('chat_side_request_explain'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.ink)
            .wordBreak(WordBreak.BREAK_WORD)
            .width('100%')

          if (this.note.trim().length > 0) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph($r('sys.symbol.info_circle'))
                .fontSize('12vp')
                .fontColor([Colors.secondary])
                .accessibilityLevel('no')
              Text(tr('chat_side_request_sent_note'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.secondary)
                .fontWeight(FontWeight.Medium)
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)

            Text(this.note)
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .wordBreak(WordBreak.BREAK_WORD)
              .width('100%')
              .padding(Tokens.spaceS)
              .backgroundColor(Colors.subtle)
              .borderRadius(Tokens.radiusControl)
              .id('chat.side_request.note.' + (this.messageId || 'msg'))
          }
        }
        .width('100%')
        .padding(Tokens.spaceM)
        .backgroundColor(Colors.surface)
        .borderRadius(Tokens.radiusCard)
        .alignItems(HorizontalAlign.Start)
        .id('chat.side_request.panel.' + (this.messageId || 'msg'))
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.End)
  }
}
