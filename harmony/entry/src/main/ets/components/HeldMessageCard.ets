import { LengthMetrics } from '@kit.ArkUI';
import {
  heldBodyText,
  heldDisplaySender,
  type HeldMessageData,
  heldMessagePreview,
  heldWhy
} from '../core/HeldMessage';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Disclosure } from './Disclosure';

@ComponentV2
export struct HeldMessageCard {
  @Require @Param held: HeldMessageData;
  @Param canRespond: boolean = true;
  @Param busy: boolean = false;
  @Param readOnly: boolean = false;
  @Param resolved: boolean = false;
  @Param canHandBack: boolean = false;
  @Param errorText: string = '';

  @Event onDeliver: () => void = () => {};
  @Event onDeny: () => void = () => {};
  @Event onHandBack: () => void = () => {};
  @Event onOpenDetails: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;

  private titleText(): string {
    if (this.held.from) {
      return tr('held_title').replace('{from}', this.held.from);
    }
    return tr('held_title_unknown');
  }

  private whyText(): string {
    const why = heldWhy(this.held.cause, this.held.from);
    if (!why.key) return '';
    const template = tr(why.key);
    return why.from ? template.replace('{from}', why.from) : template;
  }

  private senderLabel(): string {
    return heldDisplaySender(this.held);
  }

  private fullBody(): string {
    return heldBodyText(this.held);
  }

  build() {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceXs }) {
        Row({ space: Tokens.spaceXs }) {
          Circle().width(7).height(7).fill(Colors.needsMark).accessibilityLevel('no')
          Text(tr('held_kicker'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.needsMark)
        }
        .alignItems(VerticalAlign.Center)

        Text(this.titleText())
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .wordBreak(WordBreak.BREAK_WORD)
          .width('100%')
          .id('held.message.title')
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)

      if (this.held.from && this.senderLabel()) {
        Row({ space: Tokens.spaceXs }) {
          PersonaStatusPill({
            tone: 'neutral',
            label: this.senderLabel(),
            showDot: true,
            identity: 'held.message.sender'
          })
        }
        .width('100%')
      }

      if (this.fullBody()) {
        Column({ space: Tokens.spaceXs }) {
          Text(heldMessagePreview(this.fullBody(), 6).text)
            .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyReading'))
            .maxFontScale(Tokens.typeMaxScale('bodyReading'))
            .lineHeight(Tokens.typeLineHeightVp('bodyReading', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.ink)
            .maxLines(6)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .wordBreak(WordBreak.BREAK_WORD)
            .width('100%')
            .id('held.message.body')

          if (heldMessagePreview(this.fullBody(), 6).truncated || this.fullBody().length > 200) {
            Disclosure({
              open: false,
              kind: 'details',
              label: tr('disclosure_details'),
              viewId: 'held.message.details',
              onToggle: () => {
                Haptics.selection();
                this.onOpenDetails();
              }
            })
          }
        }
        .width('100%')
        .padding(Tokens.spaceM)
        .backgroundColor(Colors.subtle)
        .borderRadius(PhoneStyle.cardRadius)
        .border({
          width: PhoneStyle.surfaceEdgeWidth(0.5),
          color: PhoneStyle.cardBorder(this.env.dark),
          radius: PhoneStyle.cardRadius
        })
        .alignItems(HorizontalAlign.Start)
      } else {
        Text(tr('held_no_body'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .width('100%')
          .id('held.message.no_body')
      }

      if (this.whyText()) {
        Text(this.whyText())
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .wordBreak(WordBreak.BREAK_WORD)
          .width('100%')
          .id('held.message.why')
      }

      if (!this.readOnly && !this.resolved) {
        if (this.held.pressable) {
          Flex({
            wrap: FlexWrap.Wrap,
            alignItems: ItemAlign.Center,
            alignContent: FlexAlign.Center,
            space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) }
          }) {
            Button(tr('held_deny'), { type: ButtonType.Capsule })
              .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
              .constraintSize({ minHeight: Tokens.touch, minWidth: 112 })
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
              .accessibilityText(tr('held_deny'))
              .enabled(this.canRespond && !this.busy)
              .onClick(() => {
                Haptics.tap();
                this.onDeny();
              })
              .id('held.message.deny')

            Button(tr('held_deliver'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.touch, minWidth: 112 })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .fontWeight(FontWeight.Medium)
              .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
              .backgroundColor(Colors.action)
              .fontColor(Colors.onAction)
              .accessibilityText(tr('held_deliver'))
              .enabled(this.canRespond && !this.busy)
              .onClick(() => {
                Haptics.impactMedium();
                this.onDeliver();
              })
              .id('held.message.deliver')
          }
          .width('100%')
        } else {
          Column({ space: Tokens.spaceXs }) {
            Text(tr('held_no_keys'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.needsMark)
              .wordBreak(WordBreak.BREAK_WORD)
              .width('100%')
          }
          .width('100%')
          .padding(Tokens.spaceS)
          .backgroundColor(Colors.needsWash)
          .borderRadius(Tokens.radiusControl)
          .id('held.message.no_keys')
        }

        if (this.canHandBack) {
          Button(tr('held_hand_back'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
            .constraintSize({ minHeight: Tokens.touch })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.link)
            .backgroundColor(Color.Transparent)
            .accessibilityText(tr('held_hand_back'))
            .enabled(this.canRespond && !this.busy)
            .onClick(() => {
              Haptics.tap();
              this.onHandBack();
            })
            .id('held.message.hand_back')
        }
      }

      if (this.errorText) {
        Text(trError(this.errorText))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
          .width('100%')
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .id('held.message.card')
  }
}
