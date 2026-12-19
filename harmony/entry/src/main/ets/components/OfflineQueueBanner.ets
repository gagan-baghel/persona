import { LengthMetrics } from '@kit.ArkUI';
import { canManualSendOfflineItem } from '../core/OfflineOutboxQueue';
import type { OfflineOutboxItem } from '../core/OfflineOutboxQueue';
import { Colors } from '../design/Colors';
import { PersonaStatusPill } from '../design/NormalizedPrimitives';
import type { PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct OfflineQueueBanner {
  @Require @Param items: OfflineOutboxItem[] = [];
  @Param connected: boolean = false;
  @Param canSendOnline: boolean = false;
  @Param optIn: boolean = false;
  @Param canStageDraft: boolean = false;
  @Param busy: boolean = false;
  @Event onToggleOptIn: (enabled: boolean) => void = () => {};
  @Event onStageDraft: () => void = () => {};
  @Event onEditItem: (id: string) => void = () => {};
  @Event onRemoveItem: (id: string) => void = () => {};
  @Event onSendNow: (id: string) => void = () => {};
  @Event onToggleAutoSend: (id: string, enabled: boolean) => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;

  private headerTitle(): string {
    if (this.items.length > 0) {
      return tr('offline_queue_banner_count').replace('{count}', String(this.items.length));
    }
    return tr('offline_queue_banner_title');
  }

  private statusTone(item: OfflineOutboxItem): PersonaStatusTone {
    if (item.receiptState === 'unknown' || item.status === 'paused' || item.status === 'failed') {
      return 'needs';
    }
    if (item.status === 'sending') {
      return 'working';
    }
    return 'neutral';
  }

  private statusLabel(item: OfflineOutboxItem): string {
    if (item.receiptState === 'unknown') return tr('result_unknown');
    if (item.status === 'sending') return tr('offline_queue_status_sending');
    if (item.status === 'paused') return tr('offline_queue_status_paused');
    if (item.status === 'failed') return tr('offline_queue_status_failed');
    return tr('offline_queue_status_pending');
  }

  private canAutoToggle(item: OfflineOutboxItem): boolean {
    return item.status !== 'sending' && item.receiptState !== 'unknown' && !item.dispatchedBefore;
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      Flex({
        wrap: FlexWrap.Wrap,
        justifyContent: FlexAlign.SpaceBetween,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
      }) {
        Row({ space: Tokens.spaceS }) {
          SymbolGlyph($r('sys.symbol.clock'))
            .fontSize('14vp')
            .fontColor([this.connected ? Colors.link : Colors.secondary])

          Text(this.headerTitle())
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .constraintSize({ minHeight: Tokens.controlBar })
        .alignItems(VerticalAlign.Center)

        if (!this.connected) {
          Flex({
            wrap: FlexWrap.Wrap,
            justifyContent: FlexAlign.End,
            alignItems: ItemAlign.Center,
            alignContent: FlexAlign.Center,
            space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
          }) {
            if (this.canStageDraft) {
              Button(tr('offline_queue_stage_button'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.onAction)
                .backgroundColor(Colors.action)
                .enabled(!this.busy)
                .onClick(() => {
                  Haptics.tap();
                  this.onStageDraft();
                })
                .id('chat.offlineQueue.stage')
            }

            Button({ type: ButtonType.Capsule }) {
              Text(tr('offline_queue_opt_in_toggle'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(this.optIn ? Colors.link : Colors.secondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(this.optIn ? Colors.selection : Colors.control)
            .border({
              width: 0.5,
              color: this.optIn ? Colors.link : Colors.divider,
              radius: Tokens.radiusCapsule
            })
            .accessibilityText(tr('offline_queue_opt_in_toggle'))
            .onClick(() => {
              Haptics.selection();
              this.onToggleOptIn(!this.optIn);
            })
            .id('chat.offlineQueue.optIn')
          }
          .constraintSize({ minHeight: Tokens.controlBar })
        }
      }
      .width('100%')

      if (this.items.length > 0) {
        Column({ space: Tokens.spaceXs }) {
          ForEach(this.items, (item: OfflineOutboxItem) => {
            Column({ space: Tokens.spaceXs }) {
              Row({ space: Tokens.spaceS }) {
                Text(item.text)
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.ink)
                  .maxLines(2)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .layoutWeight(1)

                PersonaStatusPill({
                  tone: this.statusTone(item),
                  label: this.statusLabel(item)
                })
              }
              .width('100%')
              .alignItems(VerticalAlign.Top)

              if (item.receiptState === 'unknown') {
                Text(tr('offline_queue_unknown_warning'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.needs)
                  .maxLines(2)
              }

              Flex({
                wrap: FlexWrap.Wrap,
                justifyContent: FlexAlign.SpaceBetween,
                alignItems: ItemAlign.Center,
                alignContent: FlexAlign.Center,
                space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
              }) {
                Row({ space: Tokens.spaceXs }) {
                  Toggle({ type: ToggleType.Switch, isOn: item.autoSendOnReconnect })
                    .width(44)
                    .height(26)
                    .responseRegion({ x: 0, y: -9, width: Tokens.controlBar, height: Tokens.controlBar })
                    .accessibilityText(tr('offline_queue_auto_send'))
                    .enabled(this.canAutoToggle(item) && !this.busy)
                    .onChange((isOn: boolean) => {
                      if (isOn !== item.autoSendOnReconnect) {
                        Haptics.selection();
                        this.onToggleAutoSend(item.id, isOn);
                      }
                    })
                    .id('chat.offlineQueue.auto.' + item.id)

                  Text(tr('offline_queue_auto_send'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                    .maxLines(2)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                }
                .constraintSize({ minHeight: Tokens.controlBar })
                .alignItems(VerticalAlign.Center)

                Flex({
                  wrap: FlexWrap.Wrap,
                  justifyContent: FlexAlign.End,
                  alignItems: ItemAlign.Center,
                  alignContent: FlexAlign.Center,
                  space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
                }) {
                  if (item.status !== 'sending' && item.receiptState !== 'unknown' && !item.dispatchedBefore) {
                    Button(tr('edit'), { type: ButtonType.Capsule })
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.link)
                      .backgroundColor(Colors.control)
                      .enabled(!this.busy)
                      .onClick(() => {
                        Haptics.tap();
                        this.onEditItem(item.id);
                      })
                      .id('chat.offlineQueue.edit.' + item.id)
                  }

                  if (item.status !== 'sending') {
                    Button(tr('remove'), { type: ButtonType.Capsule })
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.danger)
                      .backgroundColor(Colors.control)
                      .enabled(!this.busy)
                      .onClick(() => {
                        Haptics.tap();
                        this.onRemoveItem(item.id);
                      })
                      .id('chat.offlineQueue.remove.' + item.id)
                  }

                  if (canManualSendOfflineItem(item, this.connected) && this.canSendOnline) {
                    Button(tr('offline_queue_send_now'), { type: ButtonType.Capsule })
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.onAction)
                      .backgroundColor(Colors.action)
                      .enabled(!this.busy)
                      .onClick(() => {
                        Haptics.impactMedium();
                        this.onSendNow(item.id);
                      })
                      .id('chat.offlineQueue.send.' + item.id)
                  }
                }
                .constraintSize({ minHeight: Tokens.controlBar })
              }
              .width('100%')
            }
            .width('100%')
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.surface)
            .borderRadius(Tokens.radiusControl)
            .border({
              width: PhoneStyle.surfaceEdgeWidth(0.5),
              color: item.receiptState === 'unknown' ? Colors.needs : PhoneStyle.cardBorder(this.env.dark),
              radius: Tokens.radiusControl
            })
            .id('chat.offlineQueue.item.' + item.id)
          }, (item: OfflineOutboxItem) => [
            item.id,
            item.status,
            item.autoSendOnReconnect ? '1' : '0',
            item.receiptState,
            item.text
          ].join(':'))
        }
        .width('100%')
      }
    }
    .width('100%')
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
    .backgroundColor(Colors.sheetCard)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCard
    })
    .id('chat.offlineQueue.banner')
  }
}
