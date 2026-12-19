import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { PersonaSectionLabel, PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { groupedShortcutCatalog } from '../core/KeyboardShortcuts';
import type { ShortcutCatalogGroup, ShortcutCatalogItem } from '../core/KeyboardShortcuts';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * Hardware keyboard shortcut cheat-sheet modal HUD (`Ctrl/⌘ + /`) grouping all
 * navigation, pane cycling, command palette, list triage, composer, and workbench
 * bindings with tactile keycap badges.
 */
@ComponentV2
export struct ShortcutCheatSheetHud {
  @Param supportsInspector: boolean = false;
  @Param isWide: boolean = true;
  @Event onClose: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Computed get catalogGroups(): ShortcutCatalogGroup[] {
    return groupedShortcutCatalog(this.supportsInspector);
  }

  @Builder keycapBadge(label: string) {
    Text(label)
      .fontSize(Tokens.cappedFontVp('label', this.env.fontScale, this.env.isCompactSlab))
      .fontFamily('monospace')
      .fontFeature(Tokens.tabularNumerals)
      .fontWeight(FontWeight.Medium)
      .fontColor(Colors.ink)
      .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs + 1, bottom: Tokens.spaceXxs + 1 })
      .backgroundColor(Colors.sheetControl)
      .borderRadius(Tokens.radiusBadge)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: Colors.hairlineGlass,
        radius: Tokens.radiusBadge
      })
      .maxLines(1)
  }

  @Builder shortcutRow(item: ShortcutCatalogItem) {
    Row({ space: Tokens.spaceM }) {
      Text(tr(item.titleKey))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.ink)
        .maxLines(2)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .layoutWeight(1)

      Row({ space: Tokens.spaceXs }) {
        ForEach(item.keys.slice(), (keyLabel: string, index: number) => {
          this.keycapBadge(keyLabel)
        }, (keyLabel: string, index: number) => item.id + ':k:' + String(index) + ':' + keyLabel)
      }
      .alignItems(VerticalAlign.Center)
      .flexShrink(0)
    }
    .width('100%')
    .constraintSize({ minHeight: Tokens.controlCompact })
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceSm, bottom: Tokens.spaceSm })
    .alignItems(VerticalAlign.Center)
    .accessibilityGroup(true)
    .accessibilityText(tr(item.titleKey) + ' · ' + item.keys.join(' + '))
    .id('shortcut.hud.item.' + item.id)
  }

  @Builder groupCard(group: ShortcutCatalogGroup) {
    Column({ space: Tokens.spaceXs }) {
      PersonaSectionLabel({ text: tr(group.titleKey), trailing: String(group.items.length) })
      Column() {
        ForEach(group.items.slice(), (item: ShortcutCatalogItem, index: number) => {
          if (index > 0) {
            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceM })
          }
          this.shortcutRow(item)
        }, (item: ShortcutCatalogItem) => item.id + ':' + item.titleKey)
      }
      .width('100%')
      .backgroundColor(Colors.sheetCard)
      .borderRadius(PhoneStyle.cardRadius)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: this.env.dark ? Colors.hairlineGlass : PhoneStyle.cardBorder(this.env.dark),
        radius: PhoneStyle.cardRadius
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
      .clip(true)
    }
    .width(this.isWide ? '48.5%' : '100%')
    .alignItems(HorizontalAlign.Start)
    .id('shortcut.hud.group.' + group.category)
  }

  build() {
    Stack({ alignContent: Alignment.Center }) {
      Column()
        .width('100%')
        .height('100%')
        .backgroundColor(Colors.subtleScrim)
        .onClick(() => {
          Haptics.tap();
          this.onClose();
        })
        .accessibilityText(tr('close'))
        .id('shortcut.hud.backdrop')

      Column({ space: Tokens.spaceM }) {
        PersonaSheetHeader({
          title: tr('workstation_shortcuts_title'),
          subtitle: tr('workstation_shortcuts_subtitle'),
          trailingShortcut: '⌘/',
          closeIdentity: 'shortcut.hud.close',
          showDivider: true,
          onClose: () => {
            Haptics.tap();
            this.onClose();
          }
        })

        Scroll() {
          Flex({
            wrap: FlexWrap.Wrap,
            alignItems: ItemAlign.Start,
            alignContent: FlexAlign.Start,
            justifyContent: FlexAlign.SpaceBetween,
            space: { main: LengthMetrics.vp(Tokens.spaceM), cross: LengthMetrics.vp(Tokens.spaceM) }
          }) {
            ForEach(this.catalogGroups, (group: ShortcutCatalogGroup) => {
              this.groupCard(group)
            }, (group: ShortcutCatalogGroup) => group.category + ':' + String(group.items.length))
          }
          .width('100%')
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceXl })
        }
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.TopStart)
        .scrollBar(BarState.Auto)
      }
      .width(this.isWide ? '88%' : '94%')
      .height(this.isWide ? '78%' : '82%')
      .constraintSize({ maxWidth: 720, maxHeight: '84%' })
      .backgroundColor(Colors.elevatedGlass)
      .backgroundBlurStyle(BlurStyle.COMPONENT_THICK)
      .borderRadius(Tokens.radiusPanel)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.floatingBorder(this.env.dark),
        radius: Tokens.radiusPanel
      })
      .shadow(PhoneStyle.floatingElevation(this.env.dark))
      .clip(true)
      .transition(Motion.fadeScale(this.env.reduceMotion, 0.94))
      .id('shortcut.hud.card')
    }
    .width('100%')
    .height('100%')
    .id('shortcut.hud.sheet')
  }
}
