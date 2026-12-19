import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';

@ComponentV2
export struct LayoutMoveButtons {
  @Require @Param label: string;
  @Require @Param identity: string;
  @Require @Param canMoveUp: boolean;
  @Require @Param canMoveDown: boolean;
  @Event onMove: (delta: -1 | 1) => void = () => {};

  @Builder arrow(up: boolean) {
    Button({ type: ButtonType.Circle }) {
      SymbolGlyph(up ? Symbols.up : Symbols.down).fontSize(Tokens.symbolFont).fontColor([Colors.link])
        .accessibilityLevel('no')
    }
    .attributeModifier(ButtonStyles.icon)
    .enabled(up ? this.canMoveUp : this.canMoveDown)
    .accessibilityText(tr(up ? 'navigation_move_up' : 'navigation_move_down').replace('{name}', this.label))
    .onClick(() => this.onMove(up ? -1 : 1))
    .id(this.identity + (up ? '.up' : '.down'))
  }

  build() {
    Row() {
      this.arrow(true)
      this.arrow(false)
    }
  }
}
