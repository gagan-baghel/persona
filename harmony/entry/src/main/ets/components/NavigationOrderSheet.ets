import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { PersonaSectionLabel, PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import type {
  NavigationPatchOptions,
  NavigationSyncStatus,
  SidebarPagesConfig
} from '../core/SidebarNavigation';
import {
  DEFAULT_HARMONY_SIDEBAR_KEYS,
  canonicalSidebarPageKey,
  hasSidebarPagesChoices,
  normalizeNavigationOrderList,
  orderNavigationKeys
} from '../core/SidebarNavigation';
import { ClientModel } from '../models/ClientModel';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { SidebarLayoutSettings, sidebarPageTitle } from './SidebarLayoutSettings';

@ComponentV2
export struct NavigationOrderSheet {
  @Require @Param model: ClientModel;
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;

  private currentPages(): SidebarPagesConfig {
    return this.model.sidebarPagesConfig();
  }

  private editableKeys(): string[] {
    const pages = this.currentPages();
    const defaults = DEFAULT_HARMONY_SIDEBAR_KEYS.slice();
    return orderNavigationKeys(defaults, normalizeNavigationOrderList(pages.order));
  }

  private isHidden(key: string): boolean {
    const canon = canonicalSidebarPageKey(key);
    if (!canon || canon === 'settings') return false;
    return this.currentPages().hidden.some((item: string) => canonicalSidebarPageKey(item) === canon);
  }

  private syncBadgeText(status: NavigationSyncStatus): string {
    if (status === 'synced') return tr('navigation_sync_synced');
    if (status === 'localOnly') return tr('navigation_sync_local_only');
    if (status === 'readOnly') return tr('navigation_sync_read_only');
    if (status === 'error') return tr('navigation_sync_error');
    return tr('loading');
  }

  private syncBadgeColor(status: NavigationSyncStatus): ResourceColor {
    if (status === 'synced') return Colors.positive;
    if (status === 'readOnly' || status === 'error') return Colors.danger;
    return Colors.secondary;
  }

  private selectStartPage(key: string): void {
    const nextStart = !key || key === 'persona' ? '' : canonicalSidebarPageKey(key);
    if (nextStart === this.model.startPageKey) return;
    Haptics.selection();
    const patch: NavigationPatchOptions = { start: nextStart };
    void this.model.saveNavigationPatch(patch);
  }

  private resetLayout(): void {
    Haptics.tap();
    const patch: NavigationPatchOptions = { resetPages: true };
    void this.model.saveNavigationPatch(patch);
  }

  private startPageOptions(): string[] {
    const pages = this.currentPages();
    const keys = this.editableKeys();
    const out: string[] = [''];
    if (!this.isHidden('home')) {
      out.push('home');
    }
    for (const k of keys) {
      if (k !== 'home' && k !== 'settings' && !this.isHidden(k)) out.push(k);
    }
    for (const pKey of pages.order.concat(pages.shown)) {
      if (pKey.startsWith('p:') && !this.isHidden(pKey) && !out.includes(pKey)) {
        out.push(pKey);
      }
    }
    const curStart = this.model.startPageKey ? canonicalSidebarPageKey(this.model.startPageKey) : '';
    if (curStart && curStart !== 'persona' && !out.includes(curStart)) {
      out.push(curStart);
    }
    return out;
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('navigation_order_title'),
        closeIdentity: 'navigation.order.close',
        showDivider: true,
        onClose: () => this.onClose()
      })

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          Row({ space: Tokens.spaceS }) {
            Text(this.syncBadgeText(this.model.navigationSyncStatus))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(this.syncBadgeColor(this.model.navigationSyncStatus))
              .padding({ left: 10, right: 10, top: 4, bottom: 4 })
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusCapsule)
              .id('navigation.sync.status')

            if (this.model.navigationSaving) {
              LoadingProgress().width(16).height(16).color(Colors.link)
            }
            Blank().layoutWeight(1)
            if (hasSidebarPagesChoices(this.currentPages())) {
              Button(tr('navigation_reset'), { buttonStyle: ButtonStyleMode.TEXTUAL })
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.link)
                .constraintSize({ minHeight: Tokens.controlBar })
                .enabled(!this.model.navigationSaving && !this.model.sidebarVisibilitySaving && this.model.navigationSyncStatus !== 'readOnly')
                .onClick(() => this.resetLayout())
                .id('navigation.order.reset')
            }
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)

          if (this.model.navigationError) {
            Text(trError(this.model.navigationError))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.danger)
              .width('100%')
              .padding(10)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(PhoneStyle.cardRadius)
              .id('navigation.order.error')
          }

          PersonaSectionLabel({ text: tr('navigation_start_page_title') })
          Flex({
            wrap: FlexWrap.Wrap,
            justifyContent: FlexAlign.SpaceBetween,
            alignItems: ItemAlign.Center,
            alignContent: FlexAlign.Center,
            space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
          }) {
            Text(tr('navigation_start_page_label'))
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .flexShrink(1)
            Button({ type: ButtonType.Normal }) {
              Row({ space: 6 }) {
                Text(sidebarPageTitle(this.model.startPageKey))
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.link)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                SymbolGlyph(Symbols.down).fontSize('12vp').fontColor([Colors.secondary])
              }
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: 10, right: 10, top: 6, bottom: 6 })
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusCapsule)
            .flexShrink(0)
            .enabled(!this.model.navigationSaving && !this.model.sidebarVisibilitySaving && this.model.navigationSyncStatus !== 'readOnly')
            .accessibilityText(tr('navigation_start_page_label') + ' · ' + sidebarPageTitle(this.model.startPageKey))
            .bindMenu(this.startPageMenu)
            .id('navigation.start_page.picker')
          }
          .width('100%')
          .constraintSize({ minHeight: PhoneStyle.groupedRowHeight(this.env.fontScale) })
          .padding({ left: 16, right: 16, top: 8, bottom: 8 })
          .backgroundColor(Colors.sheetCard)
          .borderRadius(PhoneStyle.cardRadius)

          SidebarLayoutSettings({ model: this.model })
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceL })
      }
      .layoutWeight(1)
      .width('100%')
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('navigation.order.sheet')
  }

  @Builder startPageMenu() {
    Menu() {
      ForEach(this.startPageOptions(), (key: string) => {
        MenuItem({ content: sidebarPageTitle(key) })
          .selectIcon(true)
          .selected((this.model.startPageKey ? canonicalSidebarPageKey(this.model.startPageKey) : '') === key)
          .onClick(() => this.selectStartPage(key))
          .id('navigation.start_option.' + (key || 'main'))
      }, (key: string) => key)
    }
  }
}
