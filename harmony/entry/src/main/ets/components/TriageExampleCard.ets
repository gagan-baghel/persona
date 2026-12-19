import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

export type TriageExampleKind =
  | 'enabled'
  | 'decide'
  | 'auto_continue'
  | 'wake'
  | 'closeout'
  | 'closeout_ask'
  | 'reply_reminder';

@ComponentV2
export struct TriageExampleCard {
  @Require @Param kind: TriageExampleKind;
  @Param replyMinutes: number = 30;
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Builder
  private stateTag(labelKey: string, on: boolean) {
    Text(tr(labelKey))
      .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('label'))
      .maxFontScale(Tokens.typeMaxScale('label'))
      .fontWeight(FontWeight.Medium)
      .fontColor(on ? Colors.positive : Colors.secondary)
      .padding({ left: 7, right: 7, top: 2, bottom: 2 })
      .backgroundColor(on ? Colors.tealWash : Colors.surface)
      .borderRadius(Tokens.radiusCapsule)
  }

  @Builder
  private timelineStep(symbol: Resource, text: string, tint: ResourceColor, dotColor: ResourceColor, showConnector: boolean) {
    Row({ space: Tokens.spaceM }) {
      Column({ space: 2 }) {
        Stack({ alignContent: Alignment.Center }) {
          Circle().width(22).height(22).fill(Colors.surface)
          SymbolGlyph(symbol).fontSize('12vp').fontColor([tint]).accessibilityLevel('no')
        }.width(22).height(22)
        if (showConnector) {
          Rect().width(1.5).height(10).fill(dotColor).opacity(0.4)
        }
      }
      .alignItems(HorizontalAlign.Center)
      Text(text)
        .layoutWeight(1)
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.ink)
        .padding({ top: 3 })
    }
    .width('100%')
    .alignItems(VerticalAlign.Top)
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      if (this.kind === 'enabled') {
        Column({ space: Tokens.spaceS }) {
          Row({ space: Tokens.spaceS }) {
            this.stateTag('triage_example_off_tag', false)
            Text(tr('triage_example_unread_task'))
              .layoutWeight(1)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            PersonaStatusPill({ tone: 'unread', label: tr('triage_example_unread_badge') })
          }.width('100%').alignItems(VerticalAlign.Center)

          Divider().strokeWidth(Tokens.divider).color(Colors.divider)

          Row({ space: Tokens.spaceS }) {
            this.stateTag('triage_example_on_tag', true)
            Text(tr('triage_example_unread_task'))
              .layoutWeight(1)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            PersonaStatusPill({ tone: 'working', label: tr('triage_example_waiting_ci') })
          }.width('100%').alignItems(VerticalAlign.Center)
        }.width('100%')
      } else if (this.kind === 'decide') {
        Column({ space: Tokens.spaceS }) {
          Row({ space: Tokens.spaceS }) {
            this.stateTag('triage_example_off_tag', false)
            Text(tr('triage_example_decide_title'))
              .layoutWeight(1)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            PersonaStatusPill({ tone: 'unread', label: tr('triage_example_unread_badge') })
          }.width('100%').alignItems(VerticalAlign.Center)

          Divider().strokeWidth(Tokens.divider).color(Colors.divider)

          Column({ space: Tokens.spaceXs }) {
            Row({ space: Tokens.spaceS }) {
              this.stateTag('triage_example_on_tag', true)
              Text(tr('triage_example_decide_title'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .layoutWeight(1)
            }.width('100%').alignItems(VerticalAlign.Center)
            Text(tr('triage_example_decide_question'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.ink)
              .width('100%')
            Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              Text(tr('triage_example_decide_yes'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.onAction)
                .padding({ left: 10, right: 10, top: 4, bottom: 4 })
                .backgroundColor(Colors.action)
                .borderRadius(Tokens.radiusCapsule)
              Text(tr('triage_example_decide_no'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .padding({ left: 10, right: 10, top: 4, bottom: 4 })
                .backgroundColor(Colors.surface)
                .borderRadius(Tokens.radiusCapsule)
            }.width('100%')
          }
          .width('100%')
          .padding(Tokens.spaceS)
          .backgroundColor(Colors.surface)
          .borderRadius(Tokens.radiusControl)
        }.width('100%')
      } else if (this.kind === 'auto_continue') {
        Column({ space: 2 }) {
          this.timelineStep($r('sys.symbol.exclamationmark_circle'), tr('triage_example_continue_1'), Colors.danger, Colors.secondary, true)
          this.timelineStep($r('sys.symbol.paperplane'), tr('triage_example_continue_2'), Colors.link, Colors.secondary, true)
          this.timelineStep($r('sys.symbol.play_fill'), tr('triage_example_continue_3'), Colors.working, Colors.working, false)
        }.width('100%')
      } else if (this.kind === 'wake') {
        Column({ space: 2 }) {
          this.timelineStep($r('sys.symbol.clock'), tr('triage_example_wake_1'), Colors.secondary, Colors.secondary, true)
          this.timelineStep($r('sys.symbol.clock_arrow_2_circlepath'), tr('triage_example_wake_2'), Colors.link, Colors.secondary, true)
          this.timelineStep($r('sys.symbol.magnifyingglass'), tr('triage_example_wake_3'), Colors.working, Colors.working, false)
        }.width('100%')
      } else if (this.kind === 'closeout') {
        Column({ space: Tokens.spaceXs }) {
          Row({ space: Tokens.spaceS }) {
            SymbolGlyph($r('sys.symbol.list_checkmark')).fontSize('14vp').fontColor([Colors.positive]).accessibilityLevel('no')
            PersonaStatusPill({ tone: 'teal', label: tr('triage_example_closeout_status') })
            Text(tr('triage_example_closeout_did'))
              .layoutWeight(1)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
          }.width('100%').alignItems(VerticalAlign.Center)
          Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(6), cross: LengthMetrics.vp(4) } }) {
            PersonaStatusPill({ tone: 'teal', label: tr('triage_example_closeout_merged') })
            PersonaStatusPill({ tone: 'neutral', label: tr('triage_example_closeout_deployed') })
          }.width('100%')
          Text(tr('triage_example_closeout_verified'))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .width('100%')
        }
        .width('100%')
        .padding(Tokens.spaceS)
        .backgroundColor(Colors.surface)
        .borderRadius(Tokens.radiusControl)
      } else if (this.kind === 'closeout_ask') {
        Column({ space: 2 }) {
          this.timelineStep($r('sys.symbol.list_checkmark'), tr('triage_example_ask_1'), Colors.secondary, Colors.secondary, true)
          this.timelineStep($r('sys.symbol.paperplane'), tr('triage_example_ask_2'), Colors.link, Colors.secondary, true)
          this.timelineStep($r('sys.symbol.checkmark_circle'), tr('triage_example_ask_3'), Colors.positive, Colors.positive, false)
        }.width('100%')
      } else {
        Column({ space: Tokens.spaceXs }) {
          Row({ space: 6 }) {
            SymbolGlyph($r('sys.symbol.bell')).fontSize('12vp').fontColor([Colors.link]).accessibilityLevel('no')
            Text(tr('triage_example_reminder_chip').replace('{minutes}', String(this.replyMinutes)))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.link)
          }
          .padding({ left: 8, right: 8, top: 3, bottom: 3 })
          .backgroundColor(Colors.accentWell)
          .borderRadius(Tokens.radiusCapsule)

          SymbolGlyph($r('sys.symbol.arrow_down'))
            .fontSize('12vp')
            .fontColor([Colors.tertiary])
            .margin({ left: 8 })
            .accessibilityLevel('no')

          Column({ space: 2 }) {
            Text(tr('triage_example_reminder_title'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .width('100%')
            Text(tr('triage_example_reminder_body'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .width('100%')
          }
          .width('100%')
          .padding(Tokens.spaceS)
          .backgroundColor(Colors.surface)
          .borderRadius(Tokens.radiusControl)
        }.width('100%').alignItems(HorizontalAlign.Start)
      }
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.control)
    .borderRadius(Tokens.radiusControl)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusControl })
    .id('triage.example.' + this.kind)
  }
}
