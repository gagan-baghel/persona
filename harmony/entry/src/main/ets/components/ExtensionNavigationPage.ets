import { IconActions } from '../design/IconActions';
import { ButtonStyles } from '../design/Controls';
import { ExtensionNavigation, ExtensionNavigationEntry } from '../models/ExtensionNavigation';
import { extensionIcon } from '../design/ExtensionIcons';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct ExtensionNavigationPage {
  @Require @Param directory: ExtensionNavigation;
  @Event onOpen: (entry: ExtensionNavigationEntry) => void = (_entry: ExtensionNavigationEntry): void => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private paneWidth: number = 0;

  private isCompact(): boolean {
    return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth);
  }

  build() {
    Column() {
      if (this.directory.loading) LoadingProgress().width(Tokens.touch).height(Tokens.touch)
      if (this.directory.error) Row({ space: Tokens.gap }) {
        Text(tr(this.directory.error))
          .fontSize(Tokens.typeSize('secondary', this.isCompact()))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
          .fontColor($r('sys.color.font_secondary'))
          .layoutWeight(1)
        Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('retry')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('retry', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('retry')).bindTips(tr('retry')).enabled(!this.directory.loading).onClick(() => this.directory.refresh())
      }.padding(Tokens.page).width('100%').constraintSize({ minHeight: Tokens.touch }).alignItems(VerticalAlign.Center)
      if (this.directory.ready && !this.directory.entries.length) {
        Text(tr('no_applications'))
          .fontSize(Tokens.typeSize('bodyUi', this.isCompact()))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.isCompact()))
          .fontColor($r('sys.color.font_secondary'))
          .padding(Tokens.page)
      }
      List() {
        Repeat<ExtensionNavigationEntry>(this.directory.entries).each((row: RepeatItem<ExtensionNavigationEntry>) => {
          ListItem() {
            Row({ space: Tokens.page }) {
              SymbolGlyph(extensionIcon(row.item.icon))
                .fontSize(Tokens.cappedFontVp('pageTitle', this.env.fontScale, this.isCompact()))
                .fontColor([$r('sys.color.font_emphasize')])
              Text(row.item.title)
                .fontSize(Tokens.typeSize('bodyUi', this.isCompact()))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.isCompact()))
                .maxLines(2)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)
              if (row.item.badge) {
                Text(row.item.badge)
                  .fontSize(Tokens.typeSize('badge', this.isCompact()))
                  .minFontScale(Tokens.typeMinScale('badge'))
                  .maxFontScale(Tokens.typeMaxScale('badge'))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontWeight(FontWeight.Medium)
                  .fontColor($r('sys.color.font_primary'))
                  .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs + 1, bottom: Tokens.spaceXxs + 1 })
                  .backgroundColor($r('sys.color.comp_background_tertiary'))
                  .borderRadius(Tokens.radiusCapsule)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
            }.width('100%').constraintSize({ minHeight: Tokens.touch }).padding(Tokens.page).alignItems(VerticalAlign.Center)
          }.enabled(this.directory.accepts(row.item)).onClick(() => { if (this.directory.accepts(row.item)) this.onOpen(row.item); })
            .accessibilityGroup(true).accessibilityText(row.item.title + (row.item.badge ? ', ' + row.item.badge : ''))
            .id('applications.entry.' + row.item.extensionId + '.' + row.item.uiId)
        }).key((entry: ExtensionNavigationEntry): string => entry.key).virtualScroll({ totalCount: this.directory.entries.length })
      }.layoutWeight(1).width('100%').scrollBar(BarState.Auto)
    }.width('100%').height('100%').backgroundColor($r('app.color.persona_canvas'))
      .id('applications.page')
      .onAreaChange((_old: Area, area: Area) => {
        const w = Number(area.width);
        if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) this.paneWidth = w;
      })
  }
}
