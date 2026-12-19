import { LengthMetrics } from '@kit.ArkUI';
import { CardReplyPlacementItem, CardReplyValueEntry } from '../core/CardReplyPlace';
import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { DisclosureChevron } from './Disclosure';

@ComponentV2
export struct CardReplyAttachedList {
  @Require @Param items: readonly CardReplyPlacementItem[];
  @Param cardId: string = '';
  @Local private expandedIds: string[] = [];
  @Local private env: NativeEnvironment = nativeEnvironment;

  private isExpanded(id: string): boolean {
    return this.expandedIds.includes(id);
  }

  private toggle(id: string): void {
    Haptics.tap();
    Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
      this.expandedIds = this.isExpanded(id)
        ? this.expandedIds.filter((entry: string) => entry !== id)
        : this.expandedIds.concat([id]);
    });
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      ForEach(this.items.slice(), (item: CardReplyPlacementItem) => {
        Column({ space: Tokens.spaceXs }) {
          Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
            Row({ space: Tokens.spaceXs }) {
              DisclosureChevron({
                open: this.isExpanded(item.messageId),
                tint: Colors.secondary,
                chevronSize: '11vp'
              })
              Text(tr(this.isExpanded(item.messageId) ? 'card_reply_hide' : 'card_reply_show_full_text'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)
          }
          .backgroundColor(Color.Transparent)
          .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
          .constraintSize({ minHeight: Tokens.controlBar })
          .accessibilityText(tr(this.isExpanded(item.messageId) ? 'card_reply_hide' : 'card_reply_show_full_text'))
          .onClick(() => this.toggle(item.messageId))
          .id('chat.card_reply.attached.' + item.messageId)

          if (this.isExpanded(item.messageId)) {
            CardReplyDetailBody({ item })
          }
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      }, (item: CardReplyPlacementItem) => 'card-reply-att:' + item.messageId + ':' + item.viewId)
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .id('chat.card_reply.list.' + (this.cardId || 'card'))
  }
}

@ComponentV2
export struct CardReplyReceiptRow {
  @Require @Param item: CardReplyPlacementItem;
  @Event onJumpToCard: (lineId: string) => void = (_lineId: string) => {};
  @Local private expanded: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;

  private summaryLabel(): string {
    const summary = this.item.parsed.summary.trim();
    if (!summary) return tr('card_reply_answered_bare');
    return tr('card_reply_answered_on_card').replace('{summary}', summary);
  }

  private toggle(): void {
    Haptics.tap();
    Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
      this.expanded = !this.expanded;
    });
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      Flex({
        wrap: FlexWrap.Wrap,
        justifyContent: FlexAlign.End,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
      }) {
        Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
          Row({ space: Tokens.spaceXs }) {
            DisclosureChevron({
              open: this.expanded,
              tint: Colors.secondary,
              chevronSize: '11vp'
            })
            Text(this.summaryLabel())
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .constraintSize({ maxWidth: 260 })
          }
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusCapsule)
          .alignItems(VerticalAlign.Center)
        }
        .backgroundColor(Color.Transparent)
        .padding(0)
        .constraintSize({ minHeight: Tokens.controlBar })
        .accessibilityText(this.summaryLabel())
        .onClick(() => this.toggle())
        .id('chat.card_reply.receipt.' + this.item.messageId)

        if (this.item.targetLineId) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.up)
              .fontSize('13vp')
              .fontColor([Colors.link])
              .accessibilityLevel('no')
          }
          .width(Tokens.controlBar)
          .height(Tokens.controlBar)
          .backgroundColor(Colors.control)
          .accessibilityText(tr('card_reply_jump_to_card'))
          .onClick(() => {
            Haptics.tap();
            this.onJumpToCard(this.item.targetLineId);
          })
          .id('chat.card_reply.jump.' + this.item.messageId)
        }
      }
      .width('100%')

      if (this.expanded) {
        CardReplyDetailBody({ item: this.item })
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.End)
  }
}

@ComponentV2
export struct CardReplyOutboxLabel {
  @Param messageId: string = '';
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Row({ space: Tokens.spaceXs }) {
      SymbolGlyph(Symbols.check)
        .fontSize('11vp')
        .fontColor([Colors.secondary])
        .accessibilityLevel('no')
      Text(tr('card_reply_from_a_card'))
        .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontColor(Colors.secondary)
        .maxLines(1)
    }
    .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
    .backgroundColor(Colors.control)
    .borderRadius(Tokens.radiusCapsule)
    .accessibilityText(tr('card_reply_from_a_card'))
    .id('chat.card_reply.outbox_label.' + (this.messageId || 'pending'))
  }
}

@ComponentV2
struct CardReplyDetailBody {
  @Require @Param item: CardReplyPlacementItem;
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Column({ space: Tokens.spaceXs }) {
      if (this.item.parsed.text.trim().length > 0) {
        Text(this.item.parsed.text)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.ink)
          .wordBreak(WordBreak.BREAK_WORD)
          .width('100%')
          .id('chat.card_reply.detail.text.' + this.item.messageId)
      }
      if (this.item.parsed.sortedValues.length > 0) {
        Column({ space: Tokens.spaceXxs }) {
          ForEach(this.item.parsed.sortedValues.slice(), (entry: CardReplyValueEntry) => {
            Row({ space: Tokens.spaceS }) {
              Text(entry.key)
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.secondary)
                .fontWeight(FontWeight.Medium)
              Text(entry.value)
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.ink)
                .wordBreak(WordBreak.BREAK_WORD)
                .layoutWeight(1)
            }
            .width('100%')
            .alignItems(VerticalAlign.Top)
          }, (entry: CardReplyValueEntry) => entry.key + ':' + entry.value)
        }
        .width('100%')
        .padding({ top: Tokens.spaceXs })
      }
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.subtle)
    .borderRadius(Tokens.radiusControl)
    .alignItems(HorizontalAlign.Start)
    .id('chat.card_reply.detail.' + this.item.messageId)
  }
}
