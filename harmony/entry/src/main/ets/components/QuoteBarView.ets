import { SentQuoteBlock } from '../core/SentQuotes';
import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct QuoteBarView {
  @Require @Param quotes: readonly SentQuoteBlock[];
  @Param messageId: string = '';
  @Param maxWidthVp: number = Tokens.readingMax;
  @Param compact: boolean = false;
  @Local private expandedIndices: number[] = [];
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Monitor('messageId')
  private messageChanged(): void {
    this.expandedIndices = [];
  }

  private isExpanded(index: number): boolean {
    return this.expandedIndices.includes(index);
  }

  private toggle(index: number): void {
    Haptics.tap();
    Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
      this.expandedIndices = this.isExpanded(index)
        ? this.expandedIndices.filter((item: number) => item !== index)
        : this.expandedIndices.concat([index]);
    });
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      ForEach(this.quotes.slice(), (quote: SentQuoteBlock, index: number) => {
        Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
          Row({ space: Tokens.spaceS }) {
            Column()
              .width(3)
              .constraintSize({ minHeight: 20 })
              .backgroundColor(Colors.action)
              .borderRadius(Tokens.radiusCapsule)
            Column({ space: Tokens.spaceXxs }) {
              if (quote.task) {
                Text(quote.task.title)
                  .fontSize(Tokens.typeSize('label', this.compact || this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.link)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              Text(quote.quoted)
                .fontSize(Tokens.typeSize('secondary', this.compact || this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.secondary)
                .maxLines(this.isExpanded(index) ? 100 : 2)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .wordBreak(WordBreak.BREAK_WORD)
            }
            .alignItems(HorizontalAlign.Start)
            .layoutWeight(1)
          }
          .width('100%')
          .padding({ left: Tokens.spaceS, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .alignItems(VerticalAlign.Center)
        }
        .backgroundColor(Color.Transparent)
        .padding(0)
        .constraintSize({ minHeight: Tokens.controlBar, maxWidth: this.maxWidthVp })
        .accessibilityText(tr(this.isExpanded(index) ? 'chat_quote_bar_collapse' : 'chat_quote_bar_expand') + ': ' + quote.quoted)
        .onClick(() => this.toggle(index))
        .id('chat.quote_bar.' + this.messageId + '.' + String(index))
      }, (quote: SentQuoteBlock, index: number) => this.messageId + ':' + String(index) + ':' + quote.quoted.slice(0, 32))
    }
    .constraintSize({ maxWidth: this.maxWidthVp })
    .alignItems(HorizontalAlign.End)
  }
}
