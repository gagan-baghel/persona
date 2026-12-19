import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct ComposerModelLabel {
  @Require @Param compact: boolean;
  @Require @Param name: string;
  @Require @Param effort: string;

  private pickerLabel(): string {
    return this.compact ? tr('model') : this.name;
  }

  private effortLabel(): string {
    return this.compact ? '' : this.effort;
  }

  build() {
    Row({ space: Tokens.fine }) {
      if (this.pickerLabel()) {
        Text(this.pickerLabel())
          .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .flexShrink(1)
      }
      if (this.effortLabel()) {
        Text(this.effortLabel())
          .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .maxLines(1)
      }
    }.constraintSize({ maxWidth: '100%' })
  }
}
