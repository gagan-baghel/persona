import { Colors } from '../design/Colors';
import { Tokens } from '../design/Tokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct SshEndpointRow {
  @Require @Param label: string;
  @Require @Param value: string;
  @Require @Param prompt: string;
  @Require @Param fieldId: string;
  @Param spokenLabel: string = '';
  @Param maxLength: number = 253;
  @Param numeric: boolean = false;
  @Event onValue: (value: string) => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Row({space:10}) {
      Text(this.label)
        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .fontColor(Colors.ink)
      TextInput({text:this.value,placeholder:this.prompt}).type(this.numeric ? InputType.Number : InputType.Normal)
        .maxLength(this.maxLength)
        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .placeholderFont({size:Tokens.cappedFontVp('cardTitle', this.env.fontScale, this.env.isCompactSlab)})
        .fontFeature(Tokens.tabularNumerals)
        .textAlign(TextAlign.End)
        .padding(0).backgroundColor(Color.Transparent).layoutWeight(1)
        .onChange(this.onValue).accessibilityText(this.spokenLabel || this.label).id(this.fieldId)
    }.width('100%').constraintSize({minHeight:52}).padding({left:18,right:18,top:6,bottom:6})
  }
}
