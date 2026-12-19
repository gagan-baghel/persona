import type { MentionRowItem } from '../core/MentionMenu';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { MentionMenuModel } from '../models/MentionMenuModel';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct MentionMenuOverlay {
  @Require @Param state: MentionMenuModel;
  @Event onPick: (row: MentionRowItem) => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  private rowSymbol(row: MentionRowItem): Resource {
    if (row.kind === 'direction') return Symbols.spaces;
    if (row.kind === 'role') return Symbols.agents;
    if (row.kind === 'workspace') return Symbols.apps;
    if (row.kind === 'session') return Symbols.agents;
    return row.dir ? Symbols.folder : Symbols.document;
  }

  private rowTint(row: MentionRowItem): ResourceColor {
    if (row.kind === 'direction') return Colors.link;
    if (row.kind === 'role') return Colors.ai;
    if (row.kind === 'workspace') return Colors.ai;
    if (row.kind === 'session') return Colors.teal;
    return row.dir ? Colors.link : Colors.secondary;
  }

  @Builder emptyView() {
    Row({ space: Tokens.spaceS }) {
      if (this.state.emptyState === 'reading' || this.state.emptyState === 'reading_roles') {
        LoadingProgress()
          .width(Tokens.spaceL)
          .height(Tokens.spaceL)
          .color(Colors.secondary)
        Text(tr(this.state.emptyState === 'reading_roles' ? 'collaboration_role_mentions_loading' : 'mention_reading_folder'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .maxLines(2)
          .layoutWeight(1)
          .id('mention.menu.empty.reading')
      } else {
        Text(tr(this.state.emptyState === 'no_match_in_folder' ? 'mention_no_match_in_folder' : 'mention_no_match'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .maxLines(2)
          .layoutWeight(1)
          .id(this.state.emptyState === 'no_match_in_folder' ? 'mention.menu.empty.no_match_in_folder' : 'mention.menu.empty.no_match')
      }
    }
    .width('100%')
    .constraintSize({ minHeight: Tokens.controlTouch })
    .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
    .alignItems(VerticalAlign.Center)
  }

  @Builder rowItem(row: MentionRowItem, index: number) {
    Column({ space: 0 }) {
      if ((row.group === 'directions' || row.group === 'sessions') && (!index || row.group !== this.state.rows[index - 1]?.group)) {
        Text(tr(row.group === 'directions' ? 'directions_title' : 'mention_section_sessions'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.secondary)
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .padding({ left: Tokens.spaceM, top: Tokens.spaceS }).width('100%').textAlign(TextAlign.Start)
          .id('mention.menu.group.' + row.group)
      } else if (index > 0 && row.group !== this.state.rows[index - 1]?.group) {
        Divider()
          .strokeWidth(Tokens.divider)
          .color(Colors.hairlineGlass)
          .id('mention.menu.group_divider.' + row.group)
      } else if (index > 0) {
        Divider()
          .strokeWidth(Tokens.divider)
          .color(Colors.divider)
          .margin({ left: Tokens.controlBar, right: Tokens.spaceM })
      }

      Row({ space: Tokens.spaceM }) {
        SymbolGlyph(this.rowSymbol(row))
          .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
          .fontColor([this.rowTint(row)])
          .width(Tokens.symbol)
          .accessibilityLevel('no')

        Column({ space: Tokens.spaceXxs }) {
          Text(row.title)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          if (row.detail) {
            Text(row.detail)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .ellipsisMode(EllipsisMode.CENTER)
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        if (row.badge) {
          Text(row.badge)
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.link)
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.selection)
            .borderRadius(Tokens.radiusCapsule)
            .maxLines(1)
            .id('mention.menu.as_context.' + String(index))
        } else if (row.dir) {
          SymbolGlyph(Symbols.expand)
            .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor([Colors.tertiary])
            .accessibilityLevel('no')
        }
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.controlTouch })
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .onClick(() => {
      Haptics.tap();
      this.onPick(row);
    })
    .accessibilityGroup(true)
    .accessibilityText((row.kind === 'direction' ? tr('directions_title') + ', ' : '') + row.title + (row.badge ? ', ' + row.badge : '') + (row.detail ? ', ' + row.detail : ''))
    .id('mention.menu.row.' + String(index))
  }

  build() {
    if (this.state.open) {
      Column() {
        if (this.state.rows.length === 0) {
          this.emptyView()
        } else {
          List() {
            ForEach(this.state.rows, (row: MentionRowItem, index: number) => {
              ListItem() {
                this.rowItem(row, index)
              }
            }, (row: MentionRowItem, index: number) =>
              row.id + ':' + String(index) + ':' + row.title + ':' + row.detail + ':' + (this.state.rows[index - 1]?.group || ''))
          }
          .width('100%')
          .constraintSize({ maxHeight: 264 })
          .cachedCount(6)
          .scrollBar(BarState.Auto)
        }
      }
      .width('100%')
      .constraintSize({ maxHeight: 264 })
      .backgroundColor(Colors.styleID === 'glass' ? Colors.elevatedGlass : Colors.surface)
      .backgroundBlurStyle(Colors.styleID === 'glass' ? BlurStyle.COMPONENT_THICK : BlurStyle.NONE)
      .borderRadius(Tokens.radiusCard)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.floatingBorder(this.env.dark),
        radius: Tokens.radiusCard,
      })
      .shadow(PhoneStyle.floatingElevation(this.env.dark))
      .clip(true)
      .accessibilityText(tr('mention_menu_title'))
      .id('mention.menu')
    }
  }
}
