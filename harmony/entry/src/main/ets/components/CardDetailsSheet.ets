import { LengthMetrics } from '@kit.ArkUI';
import { pasteboard } from '@kit.BasicServicesKit';
import { outwardPlainText, outwardSafeMarkdown } from '../core/CardActions';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Disclosure } from './Disclosure';
import { MarkdownText } from './MarkdownText';

export type CardDetailsFormat = 'text' | 'code' | 'terminal' | 'markdown';

/**
 * Full-text D4 card details sheet (#24195/#24269): shows the whole unfolded message/command/plan/report
 * (using outward-safe Markdown when `outwardWrite` is true) plus a collapsed Original block with Copy.
 */
@ComponentV2
export struct CardDetailsSheet {
  @Require @Param title: string;
  @Param subtitle: string = '';
  @Param senderText: string = '';
  @Param bodyText: string = '';
  @Param bodyFormat: CardDetailsFormat = 'text';
  @Param outwardWrite: boolean = false;
  @Param explanationLabel: string = '';
  @Param explanationText: string = '';
  @Param referencesText: string = '';
  @Param rawLabel: string = '';
  @Param rawText: string = '';
  @Param hideOriginal: boolean = false;
  @Param requestKey: string = '';
  @Event onLink: (address: string) => void = (_address: string) => {};
  @Event onClose: () => void = () => {};

  @Local private originalOpen: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Monitor('requestKey', 'bodyText', 'rawText')
  resetSheetState(): void {
    this.originalOpen = false;
  }

  private displayMarkdown(): string {
    if (!this.bodyText) return '';
    if (!this.outwardWrite) return this.bodyText;
    return outwardSafeMarkdown(this.bodyText, (host: string): string =>
      tr('card_action_outward_picture').replace('{host}', host)
    );
  }

  private displayPlainBody(): string {
    if (!this.bodyText) return '';
    if (!this.outwardWrite) return this.bodyText;
    return outwardPlainText(this.bodyText, (host: string): string =>
      tr('card_action_outward_picture').replace('{host}', host)
    );
  }

  private copyValue(value: string): void {
    if (!value) return;
    try {
      const board = pasteboard.getSystemPasteboard();
      const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, value);
      board.setData(data).then(() => {
        Haptics.selection();
        toastCenter.success(tr('card_action_copied_toast'));
      }).catch(() => {
        toastCenter.error(tr('failed'));
      });
    } catch (_) {
      toastCenter.error(tr('failed'));
    }
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: this.title || tr('disclosure_details'),
        subtitle: this.subtitle,
        closeIdentity: 'card.details.close',
        closeLabel: tr('close'),
        showDivider: true,
        onClose: () => { this.onClose(); }
      })

      Scroll() {
        Column({ space: Tokens.spaceL }) {
          if (this.outwardWrite) {
            Flex({
              wrap: FlexWrap.Wrap,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXxs) }
            }) {
              SymbolGlyph($r('sys.symbol.eye'))
                .fontSize('14vp')
                .fontColor([Colors.needsMark])
                .accessibilityLevel('no')
              Text(tr('card_action_visible_to_others'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.needsMark)
            }
            .width('100%')
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
            .backgroundColor(Colors.needsWash)
            .borderRadius(Tokens.radiusControl)
            .accessibilityGroup(true)
            .accessibilityText(tr('card_action_visible_to_others'))
            .id('card.details.outward_notice')
          }

          if (this.senderText) {
            PersonaStatusPill({
              tone: 'neutral',
              label: this.senderText,
              showDot: true,
              identity: 'card.details.sender'
            })
          }

          if (this.explanationText) {
            Column({ space: Tokens.spaceXs }) {
              if (this.explanationLabel) {
                PersonaSectionLabel({ text: this.explanationLabel })
              }
              Column() {
                Text(this.explanationText)
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.ink)
                  .wordBreak(WordBreak.BREAK_WORD)
                  .width('100%')
              }
              .width('100%')
              .padding(Tokens.spaceL)
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .id('card.details.explanation')
          }

          if (this.referencesText) {
            Text(this.referencesText)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .wordBreak(WordBreak.BREAK_WORD)
              .width('100%')
              .id('card.details.references')
          }

          if (this.bodyText) {
            Column({ space: Tokens.spaceS }) {
              if (this.bodyFormat === 'markdown') {
                Column() {
                  MarkdownText({
                    text: this.displayMarkdown(),
                    chatReply: true,
                    onLink: (address: string) => this.onLink(address)
                  })
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
                .padding(Tokens.spaceL)
                .backgroundColor(Colors.surface)
                .borderRadius(PhoneStyle.cardRadius)
                .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
                .id('card.details.markdown')
              } else if (this.bodyFormat === 'code' || this.bodyFormat === 'terminal') {
                Column({ space: Tokens.spaceS }) {
                  Text(this.displayPlainBody())
                    .fontFamily('monospace')
                    .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('codeBlock'))
                    .maxFontScale(Tokens.typeMaxScale('codeBlock'))
                    .lineHeight(Tokens.typeLineHeightVp('codeBlock', this.env.fontScale, this.env.isCompactSlab))
                    .fontColor(Colors.ink)
                    .wordBreak(WordBreak.BREAK_WORD)
                    .copyOption(CopyOptions.LocalDevice)
                    .width('100%')
                    .id('card.details.code')
                  Flex({ wrap: FlexWrap.Wrap, justifyContent: FlexAlign.End, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
                    Button({ type: ButtonType.Capsule }) {
                      Row({ space: Tokens.spaceXs }) {
                        SymbolGlyph($r('sys.symbol.doc_text_on_doc_text'))
                          .fontSize('14vp')
                          .fontColor([Colors.link])
                          .accessibilityLevel('no')
                        Text(tr('card_action_copy_original'))
                          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('caption'))
                          .maxFontScale(Tokens.typeMaxScale('caption'))
                          .fontWeight(FontWeight.Medium)
                          .fontColor(Colors.link)
                      }
                    }
                    .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
                    .constraintSize({ minHeight: Tokens.touch })
                    .accessibilityText(tr('card_action_copy_original'))
                    .onClick(() => this.copyValue(this.bodyText))
                    .id('card.details.copy_body')
                  }
                  .width('100%')
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
                .padding(Tokens.spaceL)
                .backgroundColor(Colors.codeCanvas)
                .borderRadius(PhoneStyle.cardRadius)
                .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
              } else {
                Column() {
                  Text(this.displayPlainBody())
                    .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyReading'))
                    .maxFontScale(Tokens.typeMaxScale('bodyReading'))
                    .lineHeight(Tokens.typeLineHeightVp('bodyReading', this.env.fontScale, this.env.isCompactSlab))
                    .fontColor(Colors.ink)
                    .wordBreak(WordBreak.BREAK_WORD)
                    .copyOption(CopyOptions.LocalDevice)
                    .width('100%')
                    .id('card.details.text')
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
                .padding(Tokens.spaceL)
                .backgroundColor(Colors.surface)
                .borderRadius(PhoneStyle.cardRadius)
                .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }

          if (!this.hideOriginal && this.rawText) {
            Column({ space: Tokens.spaceS }) {
              Disclosure({
                open: this.originalOpen,
                kind: 'raw',
                label: this.originalOpen ? tr('disclosure_hide') : (this.rawLabel || tr('disclosure_original')),
                viewId: 'card.details.original.toggle',
                onToggle: () => {
                  Haptics.selection();
                  this.originalOpen = !this.originalOpen;
                }
              })

              if (this.originalOpen) {
                Column({ space: Tokens.spaceS }) {
                  Text(this.rawText)
                    .fontFamily('monospace')
                    .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('codeBlock'))
                    .maxFontScale(Tokens.typeMaxScale('codeBlock'))
                    .lineHeight(Tokens.typeLineHeightVp('codeBlock', this.env.fontScale, this.env.isCompactSlab))
                    .fontColor(Colors.secondary)
                    .wordBreak(WordBreak.BREAK_WORD)
                    .copyOption(CopyOptions.LocalDevice)
                    .width('100%')
                    .id('card.details.original.text')

                  Flex({ wrap: FlexWrap.Wrap, justifyContent: FlexAlign.End, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
                    Button({ type: ButtonType.Capsule }) {
                      Row({ space: Tokens.spaceXs }) {
                        SymbolGlyph($r('sys.symbol.doc_text_on_doc_text'))
                          .fontSize('14vp')
                          .fontColor([Colors.link])
                          .accessibilityLevel('no')
                        Text(tr('card_action_copy_original'))
                          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('caption'))
                          .maxFontScale(Tokens.typeMaxScale('caption'))
                          .fontWeight(FontWeight.Medium)
                          .fontColor(Colors.link)
                      }
                    }
                    .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
                    .constraintSize({ minHeight: Tokens.touch })
                    .accessibilityText(tr('card_action_copy_original'))
                    .onClick(() => this.copyValue(this.rawText))
                    .id('card.details.original.copy')
                  }
                  .width('100%')
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
                .padding(Tokens.spaceL)
                .backgroundColor(Colors.codeCanvas)
                .borderRadius(PhoneStyle.cardRadius)
                .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
                .id('card.details.original.box')
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceM, bottom: Tokens.spaceXl })
      }
      .layoutWeight(1)
      .width('100%')
      .scrollBar(BarState.Off)
      .backgroundColor(Colors.sheetBackground)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('card.details.sheet')
  }
}
