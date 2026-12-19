import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { SessionRevision } from '../models/SessionRevision';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct InPlaceEditBubble {
  @Require @Param revisions: SessionRevision;
  @Require @Param noticeText: string;
  @Param maxBubbleWidth: number = Tokens.readingMax;
  @Param inputId: string = 'chat.inline_edit.input';
  @Param cancelId: string = 'chat.inline_edit.cancel';
  @Param sendId: string = 'chat.inline_edit.send';
  @Event onSubmit: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceXs }) {
        SymbolGlyph(Symbols.edit)
          .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor([Colors.secondary])
          .accessibilityLevel('no')
        Text(tr('edit_message_placeholder'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.secondary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)
      .id('chat.inline_edit.header')

      TextArea({ text: this.revisions.editText, placeholder: tr('edit_message_placeholder') })
        .keyboardAppearance(this.env.dark ? KeyboardAppearance.DARK_IMMERSIVE : KeyboardAppearance.LIGHT_IMMERSIVE)
        .maxLength(Tokens.maxMessage)
        .width('100%')
        .constraintSize({ minHeight: Tokens.controlTouch })
        .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyReading'))
        .maxFontScale(Tokens.typeMaxScale('bodyReading'))
        .lineHeight(Tokens.typeLineHeightVp('bodyReading', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.ink)
        .placeholderColor(Colors.tertiary)
        .caretColor(Colors.link)
        .backgroundColor(Colors.surface)
        .borderRadius(Tokens.radiusControl)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.divider, radius: Tokens.radiusControl })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
        .onChange((value: string) => this.revisions.updateEditText(value))
        .id(this.inputId)

      if (this.revisions.editBranchChanged) {
        Row({ space: Tokens.spaceS }) {
          Text(tr('edit_branch_changed_notice'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.working)
            .layoutWeight(1)
          Button(tr('edit_review_again'), { type: ButtonType.Capsule })
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.link)
            .backgroundColor(Colors.control)
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .labelStyle({
              maxLines: 1,
              minFontSize: 10,
              maxFontSize: Tokens.typeSize('label', this.env.isCompactSlab),
              overflow: TextOverflow.Ellipsis,
            })
            .onClick(() => {
              this.revisions.acknowledgeEditBranchChange();
            })
            .id('chat.inline_edit.review_again')
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      } else if (this.revisions.editError) {
        Text(trError(this.revisions.editError))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
          .width('100%')
          .id('chat.inline_edit.error')
      }

      Text(this.noticeText)
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.secondary)
        .width('100%')
        .id('chat.inline_edit.notice')

      if (this.revisions.editHasImages) {
        Text(tr('edit_images_kept'))
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .width('100%')
          .id('chat.inline_edit.images_kept')
      }

      Row({ space: Tokens.spaceS }) {
        Blank().layoutWeight(1)
        Button(tr('cancel'), { type: ButtonType.Capsule })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .fontColor(Colors.ink)
          .backgroundColor(Colors.control)
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
          .labelStyle({
            maxLines: 1,
            minFontSize: 11,
            maxFontSize: Tokens.typeSize('buttonSecondary', this.env.isCompactSlab),
            overflow: TextOverflow.Ellipsis,
          })
          .onClick(() => {
            Haptics.tap();
            this.revisions.cancelEdit();
          })
          .id(this.cancelId)
        Button(tr('send'), { type: ButtonType.Capsule })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
          .labelStyle({
            maxLines: 1,
            minFontSize: 11,
            maxFontSize: Tokens.typeSize('buttonSecondary', this.env.isCompactSlab),
            overflow: TextOverflow.Ellipsis,
          })
          .enabled(this.revisions.canSubmitEdit())
          .onClick(() => {
            Haptics.tap();
            this.onSubmit();
          })
          .id(this.sendId)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .constraintSize({ maxWidth: this.maxBubbleWidth })
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.surface)
    .borderRadius(Tokens.radiusCard)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.divider, radius: Tokens.radiusCard })
    .id('chat.inline_edit.bubble')
  }
}
