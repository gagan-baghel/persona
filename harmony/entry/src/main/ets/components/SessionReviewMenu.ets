import { SymbolGlyphModifier } from '@kit.ArkUI';
import { sessionActionsExtraRowHeights } from '../core/CrossModelReview';
import type { SessionReviewReviewer } from '../core/CrossModelReview';
import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { SessionReviewMenuState } from '../models/SessionReviewMenuState';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

export type ChatMenuGroup = 'workspace' | 'controls' | 'chat';

export interface ChatActionEntry extends SheetInfo {
  title: string;
  identity?: string;
  group?: ChatMenuGroup;
  symbol?: Resource;
}

export const CHAT_MENU_GROUPS: ChatMenuGroup[] = ['workspace', 'controls', 'chat'];

export function chatMenuGroupTitle(group: ChatMenuGroup): string {
  if (group === 'workspace') return tr('chat_menu_group_workspace');
  if (group === 'controls') return tr('chat_menu_group_controls');
  return tr('chat_menu_group_chat');
}

export function chatMenuItemsForGroup(entries: ChatActionEntry[], group: ChatMenuGroup): ChatActionEntry[] {
  return entries.filter((item: ChatActionEntry) => item.identity !== 'chat.actions.share' && (item.group || 'chat') === group);
}

export function sessionActionsChooserHeights(
  baseHeights: number[],
  reviewMenu: SessionReviewMenuState,
  model: ClientModel,
  fontScale: number
): number[] {
  const scale = Math.max(1, fontScale);
  const extra = sessionActionsExtraRowHeights(
    reviewMenu.eligible(model),
    reviewMenu.disabledReason(model).length > 0,
    reviewMenu.showPicker(model),
    reviewMenu.reviewers(model).length,
    Tokens.input * scale,
    Tokens.touch * scale
  );
  const combined: number[] = baseHeights.concat(extra);
  return combined.length > 0 ? combined : [Tokens.input * scale];
}

/**
 * Heterogeneous reviewer submenu rendered for "Review with..." in both Index.ets and Conversation.ets.
 */
@ComponentV2
export struct SessionReviewerSubmenu {
  @Require @Param model: ClientModel;
  @Require @Param reviewMenu: SessionReviewMenuState;

  build() {
    Menu() {
      ForEach(this.reviewMenu.reviewers(this.model), (reviewer: SessionReviewReviewer) => {
        MenuItem({
          content: reviewer.label || reviewer.launcher,
          labelInfo: reviewer.launcher === this.reviewMenu.defaultLauncher(this.model) ? tr('session_review_default_tag') : ''
        })
          .constraintSize({ minHeight: Tokens.touch })
          .enabled(this.reviewMenu.canTrigger(this.model))
          .onClick(() => { void this.reviewMenu.startReview(this.model, reviewer.launcher); })
          .id('chat.actions.review_with.' + reviewer.launcher)
      }, (reviewer: SessionReviewReviewer) => reviewer.launcher)
    }
  }
}

@ComponentV2
export struct TitleSessionActionsMenu {
  @Require @Param model: ClientModel;
  @Require @Param reviewMenu: SessionReviewMenuState;
  @Require @Param actions: ChatActionEntry[];
  @Require @Param revision: number;
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Builder chatMenuGroupHeader(group: ChatMenuGroup) {
    Text(chatMenuGroupTitle(group))
      .fontSize(Tokens.typeSize('sectionHeader', this.env.isCompactSlab)).minFontScale(Tokens.typeMinScale('sectionHeader')).maxFontScale(Tokens.typeMaxScale('sectionHeader'))
      .lineHeight(Tokens.typeLineHeightVp('sectionHeader', this.env.fontScale, this.env.isCompactSlab)).fontWeight(600).fontColor(Colors.secondary).padding({ left: 16, right: 16, top: 8, bottom: 4 }).width('100%')
  }
  @Builder sessionReviewSubmenu() { SessionReviewerSubmenu({ model: this.model, reviewMenu: this.reviewMenu }) }

  build() {
    Menu() {
      ForEach(this.actions.filter((item: ChatActionEntry) => item.identity === 'chat.actions.share'), (share: ChatActionEntry) => {
        MenuItem({ content: share.title, symbolStartIcon: new SymbolGlyphModifier($r('sys.symbol.share')) })
          .constraintSize({ minHeight: Tokens.touch }).onClick(() => share.action()).id('chat.actions.share')
      }, (share: ChatActionEntry) => String(this.revision) + ':' + share.title)
      ForEach(CHAT_MENU_GROUPS, (group: ChatMenuGroup) => {
        if (chatMenuItemsForGroup(this.actions, group).length > 0) {
          MenuItemGroup({ header: (): void => this.chatMenuGroupHeader(group) }) {
            ForEach(chatMenuItemsForGroup(this.actions, group), (item: ChatActionEntry) => {
              MenuItem({ content: item.title, symbolStartIcon: item.symbol ? new SymbolGlyphModifier(item.symbol) : undefined })
                .constraintSize({ minHeight: Tokens.touch }).onClick(() => item.action()).id(item.identity || '')
            }, (item: ChatActionEntry, index: number) => String(this.revision) + ':' + group + ':' + String(index) +
              ':' + (item.identity || '') + ':' + item.title + ':' + String(item.symbol?.id))
          }
        }
      }, (group: ChatMenuGroup) => String(this.revision) + ':' + group)
      if (this.reviewMenu.eligible(this.model)) {
        MenuItemGroup() {
          MenuItem({ content: tr('session_review_this_work'), labelInfo: this.reviewMenu.disabledReason(this.model), symbolStartIcon: new SymbolGlyphModifier(Symbols.document) })
            .constraintSize({ minHeight: Tokens.touch }).enabled(this.reviewMenu.canTrigger(this.model)).onClick(() => { void this.reviewMenu.startReview(this.model); }).id('chat.actions.session_review')
          if (this.reviewMenu.showPicker(this.model)) {
            MenuItem({ content: tr('session_review_with'), symbolStartIcon: new SymbolGlyphModifier(Symbols.agents), builder: (): void => this.sessionReviewSubmenu() })
              .constraintSize({ minHeight: Tokens.touch }).enabled(this.reviewMenu.canTrigger(this.model)).id('chat.actions.session_review_with')
          }
        }
      }
    }
  }
}

/**
 * Fallback/inline session actions menu for Conversation.ets with Session Review actions.
 */
@ComponentV2
export struct SessionActionsMenu {
  @Require @Param model: ClientModel;
  @Require @Param reviewMenu: SessionReviewMenuState;
  @Param actionItems: SheetInfo[] = [];
  @Param actionsRequest: number = 0;

  @Builder reviewerSubmenu() {
    SessionReviewerSubmenu({ model: this.model, reviewMenu: this.reviewMenu })
  }

  build() {
    Menu() {
      ForEach(this.actionItems, (item: SheetInfo) => {
        MenuItem({ content: item.title }).constraintSize({ minHeight: Tokens.touch }).onClick(() => item.action())
      }, (_item: SheetInfo, index: number) => String(this.actionsRequest) + ':' + String(index))
      if (this.reviewMenu.eligible(this.model)) {
        MenuItem({
          content: tr('session_review_this_work'),
          labelInfo: this.reviewMenu.disabledReason(this.model),
          symbolStartIcon: new SymbolGlyphModifier(Symbols.document)
        })
          .constraintSize({ minHeight: Tokens.touch })
          .enabled(this.reviewMenu.canTrigger(this.model))
          .onClick(() => { void this.reviewMenu.startReview(this.model); })
          .id('chat.actions.session_review')
        if (this.reviewMenu.showPicker(this.model)) {
          MenuItem({
            content: tr('session_review_with'),
            symbolStartIcon: new SymbolGlyphModifier(Symbols.agents),
            builder: (): void => this.reviewerSubmenu()
          })
            .constraintSize({ minHeight: Tokens.touch })
            .enabled(this.reviewMenu.canTrigger(this.model))
            .id('chat.actions.session_review_with')
        }
      }
    }
  }
}

/**
 * Keyboard-up (`preserveInput === true`) actions popup list for Conversation.ets,
 * ensuring Session Review ("Review this work" and heterogeneous "Review with...") remain
 * accessible while the software keyboard is open.
 */
@ComponentV2
export struct SessionActionsChooserList {
  @Require @Param model: ClientModel;
  @Require @Param reviewMenu: SessionReviewMenuState;
  @Param actionItems: SheetInfo[] = [];
  @Param widthVp: number = 220;
  @Param maxHeightVp: number = 320;
  @Event onDismiss: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private pickerOpen: boolean = false;

  build() {
    List() {
      ForEach(this.actionItems, (item: SheetInfo, index: number) => {
        ListItem() {
          Row({ space: Tokens.inset }) {
            Text(item.title)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .layoutWeight(1)
          }
          .constraintSize({ minHeight: Tokens.input })
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.gap })
          .width('100%')
        }
        .onClick(() => {
          this.onDismiss();
          item.action();
        })
        .id('chat.action.choice.' + String(index))
      }, (_item: SheetInfo, index: number) => 'action:' + String(index))

      if (this.reviewMenu.eligible(this.model)) {
        ListItem() {
          Row({ space: Tokens.inset }) {
            SymbolGlyph(Symbols.document)
              .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
              .fontColor([this.reviewMenu.canTrigger(this.model) ? Colors.link : Colors.secondary])
              .width(Tokens.symbol)
              .accessibilityLevel('no')
            Column({ space: Tokens.spaceXxs }) {
              Text(tr('session_review_this_work'))
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(this.reviewMenu.canTrigger(this.model) ? Colors.ink : Colors.secondary)
                .width('100%')
              if (this.reviewMenu.disabledReason(this.model)) {
                Text(this.reviewMenu.disabledReason(this.model))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .width('100%')
              }
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)
          }
          .constraintSize({ minHeight: Tokens.input })
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.gap })
          .width('100%')
        }
        .enabled(this.reviewMenu.canTrigger(this.model))
        .onClick(() => {
          this.onDismiss();
          void this.reviewMenu.startReview(this.model);
        })
        .id('chat.action.choice.session_review')

        if (this.reviewMenu.showPicker(this.model)) {
          ListItem() {
            Row({ space: Tokens.inset }) {
              SymbolGlyph(Symbols.agents)
                .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
                .fontColor([Colors.link])
                .width(Tokens.symbol)
                .accessibilityLevel('no')
              Text(tr('session_review_with'))
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              SymbolGlyph(this.pickerOpen ? Symbols.up : Symbols.down)
                .fontSize('12vp')
                .fontColor([Colors.secondary])
                .accessibilityLevel('no')
            }
            .constraintSize({ minHeight: Tokens.input })
            .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.gap })
            .width('100%')
          }
          .enabled(this.reviewMenu.canTrigger(this.model))
          .onClick(() => { this.pickerOpen = !this.pickerOpen; })
          .id('chat.action.choice.session_review_with')

          if (this.pickerOpen) {
            ForEach(this.reviewMenu.reviewers(this.model), (reviewer: SessionReviewReviewer) => {
              ListItem() {
                Row({ space: Tokens.spaceXs }) {
                  Text(reviewer.label || reviewer.launcher)
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontColor(Colors.ink)
                    .layoutWeight(1)
                  if (reviewer.launcher === this.reviewMenu.defaultLauncher(this.model)) {
                    Text(tr('session_review_default_tag'))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                  }
                }
                .constraintSize({ minHeight: Tokens.touch })
                .padding({ left: Tokens.page + Tokens.inset, right: Tokens.page, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                .width('100%')
              }
              .enabled(this.reviewMenu.canTrigger(this.model))
              .onClick(() => {
                this.onDismiss();
                void this.reviewMenu.startReview(this.model, reviewer.launcher);
              })
              .id('chat.action.choice.review_with.' + reviewer.launcher)
            }, (reviewer: SessionReviewReviewer) => 'chooser:' + reviewer.launcher)
          }
        }
      }
    }
    .width(this.widthVp)
    .constraintSize({ maxHeight: this.maxHeightVp })
    .scrollBar(BarState.Auto)
    .divider({ strokeWidth: Tokens.divider, startMargin: Tokens.page, endMargin: Tokens.page, color: Colors.divider })
  }
}
