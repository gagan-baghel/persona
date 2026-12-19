import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import type { ResourceRow } from '../models/Wire';

@ComponentV2
export struct ConversationAsideProvenanceBanner {
  @Param parentRow: ResourceRow | undefined = undefined;
  @Param compactSlab: boolean = false;
  @Event onOpenParent: (row: ResourceRow) => void = () => {};

  build() {
    Row({ space: Tokens.gap }) {
      SymbolGlyph($r('sys.symbol.lock_shield')).fontSize('15vp').fontColor([Colors.secondary]).accessibilityLevel('no')
      Column({ space: 2 }) {
        Text(tr('side_read_only'))
          .fontSize(Tokens.typeSize('caption', this.compactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
        Text(tr('side_read_only_hint'))
          .fontSize(Tokens.typeSize('label', this.compactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      .alignItems(HorizontalAlign.Start)
      .layoutWeight(1)
      if (this.parentRow) {
        Button(tr('side_back_to_parent'), { type: ButtonType.Capsule })
          .fontSize(Tokens.typeSize('label', this.compactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.link)
          .backgroundColor(Colors.control)
          .constraintSize({ minHeight: Tokens.touch })
          .onClick(() => {
            const parent = this.parentRow;
            if (parent) this.onOpenParent(parent);
          })
          .id('chat.aside.back_to_parent')
      }
    }
    .width('100%')
    .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.gap })
    .backgroundColor(Colors.subtle)
    .border({ width: { bottom: Tokens.divider }, color: Colors.divider })
    .id('chat.aside.provenance')
  }
}
