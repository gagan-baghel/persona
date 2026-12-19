import { canonicalSidebarPageKey, moveSidebarPage, sidebarLayoutRows } from '../core/SidebarNavigation';
import type { SidebarLayoutRows } from '../core/SidebarNavigation';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel } from '../design/NormalizedPrimitives';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { Haptics } from '../platform/Haptics';
import { nativeEnvironment } from '../platform/NativeEnvironment';
import { LayoutMoveButtons } from './LayoutMoveButtons';

export function sidebarPageTitle(key: string): string {
  if (key.startsWith('p:')) return key.slice(2).replace('/', ' / ');
  const page = canonicalSidebarPageKey(key);
  if (!page || page === 'persona') return tr('main_chat');
  if (page === 'home') return tr('overview');
  if (page === 'health') return tr('phone_drawer_health');
  if (page === 'routines') return tr('phone_drawer_schedules');
  if (page === 'kb') return tr('knowledge');
  if (page === 'machines') return tr('resources');
  if (page === 'notifications') return tr('notif_center_title');
  if (page === 'recordings') return tr('knowledge_kind_meetings');
  return tr(page);
}

@ComponentV2
export struct SidebarLayoutSettings {
  @Require @Param model: ClientModel;
  @Param active: boolean = true;
  @Param collapsible: boolean = false;
  @Local private expanded: boolean = false;

  @Computed get rows(): SidebarLayoutRows {
    return sidebarLayoutRows(this.model.sidebarPagesConfig(), this.model.sidebarOmitted());
  }

  private canMove(): boolean {
    return this.active && !this.model.sidebarVisibilitySaving && !this.model.navigationSaving &&
      this.model.viewerRole === 'full' && this.model.navigationSyncStatus !== 'readOnly';
  }

  private move(key: string, delta: -1 | 1): void {
    if (!this.canMove()) return;
    const pages = moveSidebarPage(this.model.sidebarPagesConfig(), this.rows, key, delta);
    if (!pages) return;
    Haptics.selection();
    void this.model.saveNavigationPatch({ pages });
  }

  @Builder detail(key: string) {
    Text(tr(key)).fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
      .fontColor(Colors.secondary).width('100%')
  }

  @Builder pageList(keys: string[], omitted: boolean) {
    Column() {
      ForEach(keys, (key: string, index: number) => {
        if (index > 0) Divider().strokeWidth(Tokens.divider).color(Colors.divider)
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, justifyContent: FlexAlign.SpaceBetween }) {
          Text(sidebarPageTitle(key)).fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.ink).constraintSize({ maxWidth: '100%' })
          Row() {
            if (!omitted) {
              LayoutMoveButtons({ label: sidebarPageTitle(key), identity: 'navigation.page.' + key,
                canMoveUp: this.canMove() && index > 0, canMoveDown: this.canMove() && index + 1 < this.rows.pages.length,
                onMove: (delta: -1 | 1) => this.move(key, delta) })
            }
            if (key === 'settings') {
              Text(tr('navigation_always_shown')).fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary).flexShrink(1).id('navigation.page.locked.settings')
            } else if (this.model.supportsSidebarVisibility() && this.model.viewerRole === 'full') {
              Button(tr(omitted ? 'navigation_restore_entry' : 'navigation_hide_entry'))
                .attributeModifier(ButtonStyles.quiet)
                .enabled(this.active && this.model.canEditSidebarVisibility())
                .accessibilityText(tr(omitted ? 'navigation_restore_named' : 'navigation_hide_named').replace('{name}', sidebarPageTitle(key)))
                .accessibilityDescription(tr('navigation_sidebar_scope'))
                .onClick(() => { if (this.active) void this.model.setSidebarOmitted(key, !omitted); })
                .id((omitted ? 'navigation.page.restore.' : 'navigation.page.hide.') + key)
            }
          }
        }.width('100%').constraintSize({ minHeight: Tokens.touch }).padding({ left: Tokens.inset, right: Tokens.inset })
          .id('navigation.page.row.' + key)
      }, (key: string, index: number) => key + ':' + String(index))
    }.width('100%').backgroundColor(Colors.surface).borderRadius(Tokens.card)
  }

  build() {
    Column({ space: Tokens.gap }) {
      this.detail('navigation_sidebar_scope')
      if (this.model.sidebarVisibilitySaving || this.model.navigationSaving) this.detail('saving')
      if (this.model.sidebarVisibilityError) this.detail(this.model.sidebarVisibilityError)
      if (this.collapsible && this.model.navigationError) this.detail('conversation_layout_unconfirmed')
      if (this.collapsible) {
        Button(tr('navigation_pages_section') + ' · ' + tr(this.expanded ? 'agent_collapse' : 'agent_expand'))
          .attributeModifier(ButtonStyles.secondary).width('100%')
          .accessibilityDescription(tr(this.expanded ? 'control_expanded' : 'control_collapsed'))
          .onClick(() => { this.expanded = !this.expanded; }).id('navigation.pages.expand')
      } else {
        PersonaSectionLabel({ text: tr('navigation_pages_section') })
      }
      if (!this.collapsible || this.expanded) this.pageList(this.rows.pages, false)
      if (this.model.supportsSidebarVisibility() || this.rows.omitted.length > 0) {
        PersonaSectionLabel({ text: tr('navigation_hidden_entries') })
        if (this.rows.omitted.length > 0) this.pageList(this.rows.omitted, true)
        else this.detail('navigation_no_hidden_entries')
        if (!this.model.supportsSidebarVisibility()) this.detail('conversation_layout_legacy')
        else if (!this.model.connected) this.detail('conversation_layout_offline')
        else if (this.model.viewerRole !== 'full') this.detail('navigation_read_only')
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }
}
