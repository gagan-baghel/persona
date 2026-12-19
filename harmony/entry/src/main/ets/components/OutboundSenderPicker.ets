import { LengthMetrics } from '@kit.ArkUI';
import type { OutboundSenderState, SenderOption } from '../core/OutboundSenders';
import { senderBlockingReasonKey, senderChatScopeKey } from '../core/OutboundSenders';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * Reusable ArkUI V2 outbound sender picker shared across Permission approval cards,
 * Inbox reply/AI draft composers, Connector threads, and Messaging composers.
 *
 * Enforces:
 * - Strict Non-Auto-Promotion (unavailable/disabled options stay visible with `unavailableReason` and cannot be picked).
 * - Independent rendering of personal-send warning (`isPersonalIdentity`) and server `hint` (`hintText`),
 *   never masking one behind the other.
 */
@ComponentV2
export struct OutboundSenderPicker {
  @Require @Param state: OutboundSenderState;
  @Param forApproval: boolean = false;
  @Param disabled: boolean = false;
  @Param compact: boolean = false;
  @Param canRetry: boolean = false;
  @Param identityPrefix: string = 'outbound.sender';
  @Event onSelect: (key: string) => void = (_key: string) => {};
  @Event onRetry: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  private isCompactLayout(): boolean {
    return this.compact || this.env.isCompactSlab;
  }

  private blockingHint(): string {
    const key = senderBlockingReasonKey(this.state, this.forApproval);
    return key ? tr(key) : '';
  }

  private optionSelected(option: SenderOption): boolean {
    return !!option.key && this.state.selectedKey === option.key;
  }

  private optionInteractive(option: SenderOption): boolean {
    return !this.disabled && !this.state.loading && !option.disabled && !!option.key;
  }

  @Builder optionRow(option: SenderOption) {
    Row({ space: Tokens.spaceS }) {
      Column({ space: Tokens.spaceXxs }) {
        Flex({
          wrap: FlexWrap.Wrap,
          justifyContent: FlexAlign.Start,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXxs) }
        }) {
          Text(option.label)
            .fontSize(Tokens.typeSize('secondary', this.isCompactLayout()))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(this.optionSelected(option) ? FontWeight.Medium : FontWeight.Normal)
            .fontColor(option.disabled ? Colors.secondary : Colors.ink)
          if (senderChatScopeKey(option.chatScope)) {
            Text(tr(senderChatScopeKey(option.chatScope)))
              .fontSize(Tokens.typeSize('label', this.isCompactLayout()))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: 2, bottom: 2 })
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusBadge)
          }
          if (option.disabled) {
            Text(tr('outbound_sender_unavailable_badge'))
              .fontSize(Tokens.typeSize('label', this.isCompactLayout()))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.danger)
              .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: 2, bottom: 2 })
              .backgroundColor(Colors.dangerWash)
              .borderRadius(Tokens.radiusBadge)
          }
        }.width('100%')

        if (option.detail) {
          Text(option.detail)
            .fontSize(Tokens.typeSize('caption', this.isCompactLayout()))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')
        }

        if (option.disabled && option.unavailableReason.trim()) {
          Text(option.unavailableReason.trim())
            .fontSize(Tokens.typeSize('caption', this.isCompactLayout()))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .width('100%')
            .id(this.identityPrefix + '.unavailable.' + option.key)
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      if (this.optionSelected(option) && !option.disabled) {
        SymbolGlyph(Symbols.check)
          .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.isCompactLayout()))
          .fontColor([Colors.action])
          .accessibilityLevel('no')
      }
    }
    .width('100%')
    .constraintSize({ minHeight: Tokens.touch })
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
    .backgroundColor(this.optionSelected(option) && !option.disabled ? Colors.control : Colors.subtle)
    .borderRadius(Tokens.radiusControl)
    .border({
      width: this.optionSelected(option) && !option.disabled ? 1 : PhoneStyle.surfaceEdgeWidth(0.5),
      color: this.optionSelected(option) && !option.disabled ? Colors.action : PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusControl
    })
    .opacity(option.disabled ? 0.58 : 1)
    .enabled(this.optionInteractive(option))
    .accessibilityGroup(true)
    .accessibilitySelected(this.optionSelected(option))
    .accessibilityText(option.label + (option.disabled && option.unavailableReason ? ', ' + option.unavailableReason : ''))
    .onClick(() => {
      if (!this.optionInteractive(option)) return;
      Haptics.selection();
      this.onSelect(option.key);
    })
    .id(this.identityPrefix + '.option.' + option.key)
  }

  build() {
    if (this.state.loading || this.state.hasOptions || this.state.loadFailed) {
      Column({ space: Tokens.spaceXs }) {
        Text(tr('outbound_sender_label'))
          .fontSize(Tokens.typeSize('caption', this.isCompactLayout()))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.secondary)
          .width('100%')

        if (this.state.loading) {
          Row({ space: Tokens.spaceS }) {
            LoadingProgress()
              .width(Tokens.symbol)
              .height(Tokens.symbol)
              .color(Colors.link)
            Text(tr('outbound_sender_loading'))
              .fontSize(Tokens.typeSize('caption', this.isCompactLayout()))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .layoutWeight(1)
          }
          .width('100%')
          .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .id(this.identityPrefix + '.loading')
        }

        if (this.state.hasOptions) {
          Column({ space: Tokens.spaceXs }) {
            ForEach(
              this.state.options.slice(),
              (option: SenderOption) => this.optionRow(option),
              (option: SenderOption) =>
                option.key + ':' + option.label + ':' + option.detail + ':' + option.chatScope + ':' +
                (option.disabled ? '1' : '0') + ':' + (this.optionSelected(option) ? '1' : '0') + ':' +
                option.unavailableReason + ':' + option.hint
            )
          }.width('100%')
        }

        // Personal-send warning and server hint render independently (never masked with ?? / ?:).
        if (this.state.isPersonalIdentity) {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph($r('sys.symbol.exclamationmark_triangle'))
              .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.isCompactLayout()))
              .fontColor([Colors.needs])
              .accessibilityLevel('no')
            Text(tr('outbound_sender_personal_warning'))
              .fontSize(Tokens.typeSize('caption', this.isCompactLayout()))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.needs)
              .layoutWeight(1)
          }
          .width('100%')
          .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(Colors.needsWash)
          .borderRadius(Tokens.radiusControl)
          .id(this.identityPrefix + '.personal_warning')
        }

        if (this.state.hintText) {
          Text(this.state.hintText)
            .fontSize(Tokens.typeSize('caption', this.isCompactLayout()))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')
            .id(this.identityPrefix + '.hint')
        }

        if (!this.state.loading && this.blockingHint()) {
          Row({ space: Tokens.spaceS }) {
            Text(this.blockingHint())
              .fontSize(Tokens.typeSize('caption', this.isCompactLayout()))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .layoutWeight(1)
              .id(this.identityPrefix + '.blocked')
            if (this.state.loadFailed && this.canRetry) {
              Button(tr('retry'), { type: ButtonType.Capsule })
                .fontSize(Tokens.typeSize('label', this.isCompactLayout()))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
                .fontColor(Colors.danger)
                .backgroundColor(Colors.dangerWash)
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .enabled(!this.disabled)
                .onClick(() => {
                  Haptics.tap();
                  this.onRetry();
                })
                .id(this.identityPrefix + '.retry')
            }
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)
        }

        if (!this.state.loading && this.state.unavailableReason && this.state.unavailableReason !== this.blockingHint()) {
          Text(this.state.unavailableReason)
            .fontSize(Tokens.typeSize('caption', this.isCompactLayout()))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .width('100%')
            .id(this.identityPrefix + '.unavailable_summary')
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .id(this.identityPrefix)
    }
  }
}
