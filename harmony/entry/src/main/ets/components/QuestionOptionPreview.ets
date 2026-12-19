import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { questionBodyDisclosure, questionOptionText } from '../models/InteractionDecision';
import type { QuestionBodyDisclosure } from '../models/InteractionDecision';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Disclosure } from './Disclosure';

const PREVIEW_LINES: number = 6;

/** A sibling of the choice. Only the disclosure is interactive, even on one-tap cards. */
@ComponentV2
export struct QuestionOptionPreview {
  @Require @Param preview: string;
  @Require @Param label: string;
  @Require @Param identity: string;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private naturalHeight: number = 0;
  @Local private expanded: boolean = false;

  @Computed get content(): string { return questionOptionText(this.preview); }

  @Computed get disclosure(): QuestionBodyDisclosure {
    const lineHeight = Tokens.typeLineHeightVp('codeBlock', this.env.fontScale, this.env.isCompactSlab);
    return questionBodyDisclosure(this.naturalHeight, Number.parseFloat(lineHeight) * PREVIEW_LINES, this.expanded);
  }

  build() {
    if (this.content) {
      Column({ space: Tokens.spaceXs }) {
        // Measure one extra line when folded. The outer card owns every scroll gesture.
        Scroll() {
          Text(this.content)
            .fontFamily('monospace').fontColor(Colors.ink)
            .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('codeBlock'))
            .maxFontScale(Tokens.typeMaxScale('codeBlock'))
            .lineHeight(Tokens.typeLineHeightVp('codeBlock', this.env.fontScale, this.env.isCompactSlab))
            .wordBreak(WordBreak.BREAK_ALL)
            .maxLines(this.expanded ? undefined : PREVIEW_LINES + 1)
            .width('100%')
            .onSizeChange((_old: SizeOptions, size: SizeOptions) => {
              this.naturalHeight = Number(size.height);
            })
            .id(this.identity + '.text')
        }.width('100%').height(this.disclosure.height).align(Alignment.TopStart).clip(true)
          .scrollBar(BarState.Off).edgeEffect(EdgeEffect.None).enableScrollInteraction(false)
        if (this.disclosure.action) {
          Disclosure({
            open: this.expanded,
            label: tr(this.disclosure.action!),
            accessibleLabel: tr(this.disclosure.action!) + ' · ' + this.label,
            viewId: this.identity + '.toggle',
            onToggle: () => { this.expanded = !this.expanded; }
          })
        }
      }.width('100%').alignItems(HorizontalAlign.Start)
        .padding(Tokens.spaceS).backgroundColor(Colors.subtle).borderRadius(Tokens.radiusControl)
        .margin({ bottom: Tokens.spaceS }).id(this.identity)
    }
  }
}
