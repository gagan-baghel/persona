import { LengthMetrics } from '@kit.ArkUI';
import type { ExtensionConversationFeedback } from '../core/ExtensionConversationPresentation';
import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import type { ExtensionConversationState } from '../models/ExtensionConversationState';
import type { ClientModel } from '../models/ClientModel';
import type { DeviceLook } from '../models/DeviceLook';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { nativeSheetInset } from '../platform/NativeInsets';
import { LookSheetScope } from './RemovalActions';

/**
 * Native HarmonyOS extension collaboration presentation (C24).
 *
 * Renders either inside a native bottom Sheet (`presentation === 'sheet'`) or as a
 * full-screen fallback page (`presentation === 'page'`), presenting a collapsible
 * everyday-user context summary and five plain-language states without inheriting
 * parent-child side-question permissions or exposing internal engineering terms.
 */
@ComponentV2
export struct ExtensionConversationSheet {
  @Require @Param state: ExtensionConversationState;
  @Param showHandle: boolean = false;
  @Event onClose: () => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private paneWidth: number = 0;
  @Local private bottomInset: number = 0;

  private isCompact(): boolean {
    return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth);
  }

  private isPageMode(): boolean {
    return this.state.presentation === 'page';
  }

  private surfaceBackground(): ResourceColor {
    return this.isPageMode() ? Colors.canvas : Colors.sheetBackground;
  }

  private cardBackground(): ResourceColor {
    return this.isPageMode() ? Colors.surface : Colors.sheetCard;
  }

  private cardBorderColor(): ResourceColor {
    return this.isPageMode() ? PhoneStyle.cardBorder(this.env.dark) : Colors.hairlineGlass;
  }

  private topSafeInsetVp(): number {
    if (!this.isPageMode() || this.env.safeTopPx <= 0) return 0;
    try {
      return Math.max(0, this.getUIContext().px2vp(this.env.safeTopPx));
    } catch (_) {
      return 0;
    }
  }

  private refreshBottomInset(): void {
    if (this.env.keyboardHeightPx > 0) {
      this.bottomInset = 0;
      return;
    }
    try {
      const ui = this.getUIContext();
      if (this.isPageMode()) {
        if (this.env.safeBottomPx > 0 && this.env.windowHeightPx > 0) {
          this.bottomInset = Math.max(0, ui.px2vp(this.env.windowHeightPx - this.env.safeBottomPx));
        } else {
          this.bottomInset = 0;
        }
      } else {
        this.bottomInset = nativeSheetInset(ui, 'ext.collab.root', this.env.safeBottomPx);
      }
    } catch (_) {
      this.bottomInset = 0;
    }
  }

  @Monitor('env.safeBottomPx', 'env.windowHeightPx', 'env.keyboardHeightPx', 'state.presentation')
  insetsChanged(): void {
    this.refreshBottomInset();
  }

  private includedItems(): string[] {
    return this.state.includedItems.length > 0
      ? this.state.includedItems
      : [tr('ext_collab_scope_included_default')];
  }

  private excludedItems(): string[] {
    return this.state.excludedItems.length > 0
      ? this.state.excludedItems
      : [tr('ext_collab_scope_excluded_default')];
  }

  private scopeSummaryText(): string {
    const selectedOnly = tr('ext_collab_scope_selected_only');
    return this.state.scopeFocusLead ? this.state.scopeFocusLead + ' · ' + selectedOnly : selectedOnly;
  }

  private isErrorVariant(): boolean {
    return this.state.binding.status === 'unsupported' && Boolean(this.state.binding.reason);
  }

  private runAsyncAction(task: Promise<boolean>): void {
    void task.then((ok: boolean) => {
      if (ok) Haptics.success();
    });
  }

  @Builder inlineFeedback(feedback: ExtensionConversationFeedback) {
    Row({ space: Tokens.spaceS }) {
      SymbolGlyph(feedback.tone === 'error' ? $r('sys.symbol.exclamationmark_circle') : $r('sys.symbol.info_circle'))
        .fontSize('15vp')
        .fontColor([feedback.tone === 'error' ? Colors.danger : Colors.link])
        .accessibilityLevel('no')
      Text(tr(feedback.messageKey))
        .fontSize(Tokens.typeSize('caption', this.isCompact()))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact()))
        .fontColor(feedback.tone === 'error' ? Colors.danger : Colors.ink)
        .layoutWeight(1)
    }
    .width('100%')
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
    .backgroundColor(feedback.tone === 'error' ? Colors.dangerWash : Colors.needsWash)
    .borderRadius(Tokens.radiusControl)
    .alignItems(VerticalAlign.Center)
    .id('ext.collab.feedback')
  }

  @Builder medallion(symbol: Resource, ink: ResourceColor, wash: ResourceColor) {
    Stack({ alignContent: Alignment.Center }) {
      SymbolGlyph(symbol)
        .fontSize('20vp')
        .fontColor([ink])
        .accessibilityLevel('no')
    }
    .width(Tokens.controlBar)
    .height(Tokens.controlBar)
    .borderRadius(Tokens.radiusCard)
    .backgroundColor(wash)
    .flexShrink(0)
  }

  @Builder primaryActionButton(label: string, busy: boolean, disabled: boolean, identity: string, onPress: () => void) {
    Button({ type: ButtonType.Capsule }) {
      Row({ space: Tokens.spaceXs }) {
        if (busy) {
          LoadingProgress().width(16).height(16).color(Colors.onAction)
        }
        Text(label)
          .fontSize(Tokens.typeSize('buttonPrimary', this.isCompact()))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.onAction)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      .padding({ left: Tokens.page, right: Tokens.page })
    }
    .constraintSize({ minHeight: Tokens.controlBar })
    .backgroundColor(Colors.action)
    .enabled(!disabled)
    .opacity(disabled ? Tokens.mutedOpacity : 1)
    .onClick(() => {
      Haptics.tap();
      onPress();
    })
    .id(identity)
  }

  @Builder secondaryActionButton(label: string, busy: boolean, disabled: boolean, identity: string, onPress: () => void) {
    Button({ type: ButtonType.Capsule }) {
      Row({ space: Tokens.spaceXs }) {
        if (busy) {
          LoadingProgress().width(16).height(16).color(Colors.link)
        }
        Text(label)
          .fontSize(Tokens.typeSize('buttonSecondary', this.isCompact()))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.link)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      .padding({ left: Tokens.page, right: Tokens.page })
    }
    .constraintSize({ minHeight: Tokens.controlBar })
    .backgroundColor(Colors.control)
    .border({ width: Tokens.divider, color: Colors.divider, radius: Tokens.radiusCapsule })
    .enabled(!disabled)
    .opacity(disabled ? Tokens.mutedOpacity : 1)
    .onClick(() => {
      Haptics.tap();
      onPress();
    })
    .id(identity)
  }

  @Builder scopeSummaryBar() {
    Column({ space: 0 }) {
      Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
        Row({ space: Tokens.spaceS }) {
          SymbolGlyph($r('sys.symbol.lock_shield'))
            .fontSize('15vp')
            .fontColor([Colors.link])
            .accessibilityLevel('no')
          Text(this.scopeSummaryText())
            .fontSize(Tokens.typeSize('caption', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact()))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
          Row({ space: Tokens.spaceXs }) {
            Text(tr('ext_collab_scope_toggle'))
              .fontSize(Tokens.typeSize('label', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .maxLines(1)
            SymbolGlyph(this.state.scopeExpanded ? Symbols.up : Symbols.down)
              .fontSize('12vp')
              .fontColor([Colors.secondary])
              .accessibilityLevel('no')
          }
          .alignItems(VerticalAlign.Center)
          .flexShrink(0)
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceS })
        .alignItems(VerticalAlign.Center)
      }
      .padding(0)
      .backgroundColor(Colors.subtle)
      .constraintSize({ minHeight: Tokens.controlBar })
      .width('100%')
      .accessibilityText(tr('ext_collab_scope_region') + ' · ' + this.scopeSummaryText() + ' · ' + tr('ext_collab_scope_toggle'))
      .onClick(() => {
        Haptics.selection();
        Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
          this.state.toggleScopeDetails();
        });
      })
      .id('ext.collab.scope.toggle')

      if (this.state.scopeExpanded) {
        Column({ space: Tokens.spaceS }) {
          Column({ space: Tokens.spaceXs }) {
            Text(tr('ext_collab_scope_included_label'))
              .fontSize(Tokens.typeSize('label', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.secondary)
            Flex({
              wrap: FlexWrap.Wrap,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.spaceSm), cross: LengthMetrics.vp(Tokens.spaceSm) }
            }) {
              ForEach(this.includedItems(), (item: string, idx: number) => {
                Text(item)
                  .fontSize(Tokens.typeSize('label', this.isCompact()))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.ink)
                  .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                  .backgroundColor(Colors.selection)
                  .borderRadius(Tokens.radiusCapsule)
              }, (item: string, idx: number) => 'inc:' + String(idx) + ':' + item)
            }
            .width('100%')
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          Column({ space: Tokens.spaceXs }) {
            Text(tr('ext_collab_scope_excluded_label'))
              .fontSize(Tokens.typeSize('label', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.secondary)
            Flex({
              wrap: FlexWrap.Wrap,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.spaceSm), cross: LengthMetrics.vp(Tokens.spaceSm) }
            }) {
              ForEach(this.excludedItems(), (item: string, idx: number) => {
                Text(item)
                  .fontSize(Tokens.typeSize('label', this.isCompact()))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
                  .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                  .backgroundColor(Colors.control)
                  .borderRadius(Tokens.radiusCapsule)
              }, (item: string, idx: number) => 'exc:' + String(idx) + ':' + item)
            }
            .width('100%')
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)

          Text(tr('ext_collab_scope_reassurance'))
            .fontSize(Tokens.typeSize('label', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .lineHeight(Tokens.typeLineHeightVp('label', this.env.fontScale, this.isCompact()))
            .fontColor(Colors.secondary)
            .width('100%')
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceM })
        .backgroundColor(Colors.subtle)
        .alignItems(HorizontalAlign.Start)
        .transition(Motion.slideFade(this.env.reduceMotion, -6))
        .id('ext.collab.scope.details')
      }

      Divider().strokeWidth(Tokens.divider).color(Colors.hairlineGlass)
    }
    .width('100%')
    .id('ext.collab.scope')
  }

  @Builder activeStateCard() {
    Column({ space: Tokens.spaceM }) {
      Row({ space: Tokens.spaceM }) {
        this.medallion($r('sys.symbol.message_fill'), Colors.link, Colors.needsWash)
        Column({ space: Tokens.spaceXs }) {
          PersonaStatusPill({
            tone: 'unread',
            label: tr('ext_collab_status_active'),
            showDot: true,
            identity: 'ext.collab.active.pill'
          })
          Text(tr('ext_collab_active_title'))
            .fontSize(Tokens.typeSize('cardTitle', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.isCompact()))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .width('100%')
        }
        .alignItems(HorizontalAlign.Start)
        .layoutWeight(1)
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)

      Text(tr('ext_collab_active_body'))
        .fontSize(Tokens.typeSize('secondary', this.isCompact()))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
        .fontColor(Colors.secondary)
        .width('100%')

      Flex({
        wrap: FlexWrap.Wrap,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) }
      }) {
        this.primaryActionButton(
          tr('ext_collab_open_full'),
          this.state.busyAction === 'openFull',
          this.state.busyAction !== '' && this.state.busyAction !== 'openFull',
          'ext.collab.open_full',
          () => this.runAsyncAction(this.state.openBoundSession())
        )
      }
      .width('100%')

      if (this.state.feedback) {
        this.inlineFeedback(this.state.feedback)
      }
    }
    .width('100%')
    .padding(Tokens.page)
    .backgroundColor(this.cardBackground())
    .borderRadius(Tokens.radiusCard)
    .border({ width: Tokens.divider, color: this.cardBorderColor(), radius: Tokens.radiusCard })
    .alignItems(HorizontalAlign.Start)
    .id('ext.collab.state.active')
  }

  @Builder archivedStateCard() {
    Column({ space: Tokens.spaceM }) {
      Row({ space: Tokens.spaceM }) {
        this.medallion($r('sys.symbol.archivebox'), Colors.secondary, Colors.control)
        Column({ space: Tokens.spaceXs }) {
          PersonaStatusPill({
            tone: 'neutral',
            label: tr('ext_collab_archived_title'),
            symbol: $r('sys.symbol.archivebox'),
            identity: 'ext.collab.archived.pill'
          })
          Text(tr('ext_collab_archived_notice'))
            .fontSize(Tokens.typeSize('secondary', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
            .fontColor(Colors.secondary)
            .width('100%')
        }
        .alignItems(HorizontalAlign.Start)
        .layoutWeight(1)
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)

      Flex({
        wrap: FlexWrap.Wrap,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) }
      }) {
        if (this.state.bound) {
          this.secondaryActionButton(
            tr('ext_collab_view_history'),
            this.state.busyAction === 'openFull',
            this.state.busyAction !== '' && this.state.busyAction !== 'openFull',
            'ext.collab.view_history',
            () => this.runAsyncAction(this.state.openBoundSession())
          )
        }
        this.primaryActionButton(
          tr('ext_collab_start_new'),
          this.state.busyAction === 'startNew',
          this.state.busyAction !== '' && this.state.busyAction !== 'startNew',
          'ext.collab.start_new',
          () => this.runAsyncAction(this.state.startNew())
        )
      }
      .width('100%')

      if (this.state.feedback) {
        this.inlineFeedback(this.state.feedback)
      }
    }
    .width('100%')
    .padding(Tokens.page)
    .backgroundColor(this.cardBackground())
    .borderRadius(Tokens.radiusCard)
    .border({ width: Tokens.divider, color: this.cardBorderColor(), radius: Tokens.radiusCard })
    .alignItems(HorizontalAlign.Start)
    .id('ext.collab.state.archived')
  }

  @Builder unboundStateStage() {
    Column({ space: Tokens.spaceM }) {
      this.medallion(Symbols.persona, Colors.link, Colors.needsWash)

      Text(tr('ext_collab_unbound_title'))
        .fontSize(Tokens.typeSize('cardTitle', this.isCompact()))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.isCompact()))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.ink)
        .textAlign(TextAlign.Center)

      Text(tr('ext_collab_unbound_body'))
        .fontSize(Tokens.typeSize('secondary', this.isCompact()))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
        .fontColor(Colors.secondary)
        .textAlign(TextAlign.Center)
        .constraintSize({ maxWidth: 360 })

      if (this.state.binding.suggestedPrompt) {
        Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
          Column({ space: Tokens.spaceXs }) {
            Row({ space: Tokens.spaceS }) {
              Text(tr('ext_collab_suggestion_label'))
                .fontSize(Tokens.typeSize('label', this.isCompact()))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.secondary)
                .layoutWeight(1)
              Text(tr('ext_collab_suggestion_use'))
                .fontSize(Tokens.typeSize('label', this.isCompact()))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.link)
            }
            .width('100%')

            Text(this.state.binding.suggestedPrompt)
              .fontSize(Tokens.typeSize('bodyUi', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.isCompact()))
              .fontColor(Colors.ink)
              .width('100%')
          }
          .width('100%')
          .padding(Tokens.inset)
          .backgroundColor(this.cardBackground())
          .borderRadius(Tokens.radiusCard)
          .border({ width: Tokens.divider, color: this.cardBorderColor(), radius: Tokens.radiusCard })
          .alignItems(HorizontalAlign.Start)
        }
        .padding(0)
        .backgroundColor(Color.Transparent)
        .constraintSize({ minHeight: Tokens.touch })
        .width('100%')
        .onClick(() => {
          Haptics.selection();
          if (this.state.binding.suggestedPrompt) {
            this.state.useSuggestedStarter(this.state.binding.suggestedPrompt);
          }
        })
        .id('ext.collab.suggestion')
      }
    }
    .width('100%')
    .padding({ top: Tokens.spaceM, bottom: Tokens.spaceM })
    .alignItems(HorizontalAlign.Center)
    .id('ext.collab.state.unbound')
  }

  @Builder invalidatedStateCard() {
    Column({ space: Tokens.spaceM }) {
      Row({ space: Tokens.spaceM }) {
        this.medallion($r('sys.symbol.link'), Colors.working, Colors.workingWash)
        Column({ space: Tokens.spaceXs }) {
          Text(tr('ext_collab_invalidated_title'))
            .fontSize(Tokens.typeSize('cardTitle', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.isCompact()))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .width('100%')
          Text(tr('ext_collab_invalidated_body'))
            .fontSize(Tokens.typeSize('secondary', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
            .fontColor(Colors.secondary)
            .width('100%')
          if (this.state.binding.reason) {
            Text(this.state.binding.reason)
              .fontSize(Tokens.typeSize('caption', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact()))
              .fontColor(Colors.working)
              .width('100%')
          }
        }
        .alignItems(HorizontalAlign.Start)
        .layoutWeight(1)
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)

      Flex({
        wrap: FlexWrap.Wrap,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) }
      }) {
        this.primaryActionButton(
          tr('ext_collab_reconnect'),
          this.state.busyAction === 'reconnect',
          this.state.busyAction !== '' && this.state.busyAction !== 'reconnect',
          'ext.collab.reconnect',
          () => this.runAsyncAction(this.state.reconnect())
        )
        this.secondaryActionButton(
          tr('ext_collab_start_new'),
          this.state.busyAction === 'startNew',
          this.state.busyAction !== '' && this.state.busyAction !== 'startNew',
          'ext.collab.start_new',
          () => this.runAsyncAction(this.state.startNew())
        )
      }
      .width('100%')

      if (this.state.feedback) {
        this.inlineFeedback(this.state.feedback)
      }
    }
    .width('100%')
    .padding(Tokens.page)
    .backgroundColor(this.cardBackground())
    .borderRadius(Tokens.radiusCard)
    .border({ width: Tokens.divider, color: this.cardBorderColor(), radius: Tokens.radiusCard })
    .alignItems(HorizontalAlign.Start)
    .id('ext.collab.state.invalidated')
  }

  @Builder unsupportedStateCard() {
    Column({ space: Tokens.spaceM }) {
      Row({ space: Tokens.spaceM }) {
        this.medallion(
          this.isErrorVariant() ? $r('sys.symbol.exclamationmark_circle') : $r('sys.symbol.info_circle'),
          this.isErrorVariant() ? Colors.danger : Colors.secondary,
          this.isErrorVariant() ? Colors.dangerWash : Colors.control
        )
        Column({ space: Tokens.spaceXs }) {
          Text(tr(this.isErrorVariant() ? 'ext_collab_error_title' : 'ext_collab_unsupported_title'))
            .fontSize(Tokens.typeSize('cardTitle', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.isCompact()))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .width('100%')
          Text(this.state.binding.reason || tr('ext_collab_local_draft'))
            .fontSize(Tokens.typeSize('secondary', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
            .fontColor(Colors.secondary)
            .width('100%')
        }
        .alignItems(HorizontalAlign.Start)
        .layoutWeight(1)
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)

      Flex({
        wrap: FlexWrap.Wrap,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) }
      }) {
        this.secondaryActionButton(
          tr('ext_collab_retry'),
          this.state.busyAction === 'retry',
          this.state.busyAction !== '' && this.state.busyAction !== 'retry',
          'ext.collab.retry',
          () => this.runAsyncAction(this.state.retry())
        )
      }
      .width('100%')

      if (this.state.feedback) {
        this.inlineFeedback(this.state.feedback)
      }
    }
    .width('100%')
    .padding(Tokens.page)
    .backgroundColor(this.cardBackground())
    .borderRadius(Tokens.radiusCard)
    .border({ width: Tokens.divider, color: this.cardBorderColor(), radius: Tokens.radiusCard })
    .alignItems(HorizontalAlign.Start)
    .id('ext.collab.state.unsupported')
  }

  @Builder composerDock() {
    Column({ space: Tokens.spaceS }) {
      Divider().strokeWidth(Tokens.divider).color(Colors.hairlineGlass)

      Column({ space: Tokens.spaceS }) {
        if (this.state.binding.status === 'unbound' && this.state.feedback) {
          this.inlineFeedback(this.state.feedback)
        }

        if (this.state.binding.status !== 'unbound') {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph(Symbols.edit)
              .fontSize('12vp')
              .fontColor([Colors.secondary])
              .accessibilityLevel('no')
            Text(tr('ext_collab_draft_preserved'))
              .fontSize(Tokens.typeSize('label', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .layoutWeight(1)
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)
          .id('ext.collab.draft.preserved')
        }

        Column({ space: Tokens.spaceS }) {
          TextArea({ text: this.state.draft, placeholder: tr('ext_collab_draft_placeholder') })
            .maxLength(Tokens.maxMessage)
            .width('100%')
            .constraintSize({ minHeight: 84, maxHeight: 168 })
            .fontSize(Tokens.typeSize('bodyUi', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.isCompact()))
            .fontColor(Colors.ink)
            .placeholderColor(Colors.secondary)
            .backgroundColor(Color.Transparent)
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceS, bottom: Tokens.spaceS })
            .enabled(this.state.busyAction !== 'sendDraft')
            .accessibilityText(tr('ext_collab_draft_label'))
            .onChange((value: string) => {
              this.state.setDraft(value);
            })
            .id('ext.collab.draft.input')

          if (this.state.binding.status === 'unbound') {
            Flex({
              wrap: FlexWrap.Wrap,
              justifyContent: FlexAlign.SpaceBetween,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) }
            }) {
              Text(tr(this.state.canSendDraft ? 'ext_collab_draft_ready' : 'ext_collab_draft_saved_local'))
                .fontSize(Tokens.typeSize('label', this.isCompact()))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .lineHeight(Tokens.typeLineHeightVp('label', this.env.fontScale, this.isCompact()))
                .fontColor(Colors.secondary)
                .flexShrink(1)
                .id('ext.collab.draft.status')

              this.primaryActionButton(
                tr('ext_collab_send'),
                this.state.busyAction === 'sendDraft',
                !this.state.draft.trim() || this.state.busyAction !== '',
                'ext.collab.send',
                () => this.runAsyncAction(this.state.sendDraft())
              )
            }
            .width('100%')
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS, bottom: Tokens.spaceS })
          }
        }
        .width('100%')
        .backgroundColor(this.cardBackground())
        .borderRadius(Tokens.radiusCard)
        .border({ width: Tokens.divider, color: this.cardBorderColor(), radius: Tokens.radiusCard })
      }
      .width('100%')
      .padding({
        left: Tokens.page,
        right: Tokens.page,
        top: Tokens.spaceS,
        bottom: Tokens.spaceM + this.bottomInset
      })
    }
    .width('100%')
    .backgroundColor(this.surfaceBackground())
    .id('ext.collab.dock')
  }

  build() {
    Column({ space: 0 }) {
      if (this.topSafeInsetVp() > 0) {
        Blank().height(this.topSafeInsetVp()).width('100%')
      }

      if (this.showHandle && !this.isPageMode()) {
        Row() {
          Rect()
            .width(36)
            .height(4)
            .radius(Tokens.radiusCapsule)
            .fill(Colors.divider)
        }
        .width('100%')
        .justifyContent(FlexAlign.Center)
        .padding({ top: Tokens.spaceS, bottom: Tokens.spaceXs })
        .accessibilityLevel('no')
        .id('ext.collab.handle')
      }

      PersonaSheetHeader({
        title: this.state.headerTitle || tr('ext_collab_title'),
        subtitle: this.state.subtitle,
        leadingMark: this.isPageMode() ? 'navigationBack' : 'navigationClose',
        closeIdentity: 'ext.collab.close',
        closeLabel: tr(this.isPageMode() ? 'back' : 'close'),
        showDivider: true,
        onClose: () => {
          this.state.dismiss();
          this.onClose();
        }
      })

      this.scopeSummaryBar()

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          if (this.state.binding.status === 'active' && this.state.bound) {
            this.activeStateCard()
          } else if (this.state.binding.status === 'archived') {
            this.archivedStateCard()
          } else if (this.state.binding.status === 'unbound') {
            this.unboundStateStage()
          } else if (this.state.binding.status === 'invalidated') {
            this.invalidatedStateCard()
          } else {
            this.unsupportedStateCard()
          }
        }
        .width('100%')
        .constraintSize({ maxWidth: Tokens.readingMax })
        .padding({
          left: Tokens.page,
          right: Tokens.page,
          top: Tokens.page,
          bottom: this.state.showComposerDock ? Tokens.page : Tokens.section + this.bottomInset
        })
      }
      .layoutWeight(1)
      .width('100%')
      .align(Alignment.Top)
      .scrollBar(BarState.Auto)

      if (this.state.showComposerDock) {
        this.composerDock()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.surfaceBackground())
    .id('ext.collab.root')
    .onAppear(() => {
      this.refreshBottomInset();
    })
    .onAreaChange((_old: Area, area: Area) => {
      const w = Number(area.width);
      if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) {
        this.paneWidth = w;
      }
      this.refreshBottomInset();
    })
  }
}

/**
 * Shell host overlay for `ExtensionConversationSheet` managing native Sheet presentation
 * on narrow viewports and full-screen page fallback when Sheet is unavailable or wide.
 */
@ComponentV2
export struct ExtensionConversationHostOverlay {
  @Require @Param state: ExtensionConversationState;
  @Require @Param model: ClientModel;
  @Require @Param look: DeviceLook;
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Builder sheetContent() {
    LookSheetScope({ model: this.model, look: this.look, env: this.env }) {
      ExtensionConversationSheet({
        state: this.state,
        onClose: () => { this.state.dismiss(); }
      })
    }
  }

  private isFullscreenPage(): boolean {
    return this.state.visible && this.state.presentation === 'page';
  }

  build() {
    Stack() {
      Column().width(0).height(0).bindSheet(
        this.state.visible && this.state.presentation === 'sheet',
        this.sheetContent(),
        {
          height: SheetSize.LARGE,
          preferType: SheetType.BOTTOM,
          dragBar: true,
          keyboardAvoidMode: SheetKeyboardAvoidMode.RESIZE_ONLY,
          showClose: false,
          backgroundColor: Colors.sheetBackground,
          onWillDismiss: (dismiss: DismissSheetAction) => { this.state.dismiss(); dismiss.dismiss(); },
          onDisappear: () => {
            if (this.state.visible && this.state.presentation === 'sheet') {
              this.state.dismiss();
            }
          }
        }
      )
      if (this.isFullscreenPage()) {
        Column() {
          this.sheetContent()
        }
        .width('100%')
        .height('100%')
        .backgroundColor(Colors.canvas)
        .id('ext.collab.fullscreen')
      }
    }
    .width(this.isFullscreenPage() ? '100%' : 0)
    .height(this.isFullscreenPage() ? '100%' : 0)
    .hitTestBehavior(this.isFullscreenPage() ? HitTestMode.Default : HitTestMode.None)
  }
}
