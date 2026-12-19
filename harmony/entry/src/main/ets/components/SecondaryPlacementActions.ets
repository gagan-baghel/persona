import { secondaryActionKey } from '../core/SecondaryPlacements';
import type { SecondaryAction } from '../core/SecondaryPlacements';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';

@Builder
export function SecondaryMenuItems(items: SecondaryAction[], run: (item: SecondaryAction) => void) {
  ForEach(items, (item: SecondaryAction) => {
    MenuItem({ content: item.label })
      .constraintSize({ minHeight: Tokens.touch })
      .enabled(item.enabled)
      .selectIcon(item.selected !== undefined)
      .selected(item.selected === true)
      .contentFontColor(item.danger ? Colors.danger : Colors.ink)
      .onClick(() => { if (item.enabled) run(item); })
  }, (item: SecondaryAction) => secondaryActionKey(item))
}

@ComponentV2
export struct SecondaryPinned {
  @Require @Param items: SecondaryAction[];
  @Event run: (item: SecondaryAction) => void = (_item: SecondaryAction) => {};

  build() {
    if (this.items.length > 0) {
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        ForEach(this.items, (item: SecondaryAction) => {
          Button(item.label, { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.quiet)
            .constraintSize({ minHeight: Tokens.touch })
            .fontColor(item.danger ? Colors.danger : Colors.link)
            .enabled(item.enabled)
            .onTouch((event: TouchEvent) => { event.stopPropagation(); })
            .onClick(() => { if (item.enabled) this.run(item); })
        }, (item: SecondaryAction) => secondaryActionKey(item))
      }
    }
  }
}

@ComponentV2
export struct SecondaryMore {
  @Require @Param items: SecondaryAction[];
  @Param label: string = '';
  @Event run: (item: SecondaryAction) => void = (_item: SecondaryAction) => {};

  @Builder menu() {
    Menu() {
      SecondaryMenuItems(this.items, (item: SecondaryAction) => this.run(item))
    }
  }

  build() {
    if (this.items.length > 0) {
      Button({ type: ButtonType.Circle }) {
        Image(Symbols.more).width(Tokens.symbol).height(Tokens.symbol).fillColor(Colors.link)
      }
      .attributeModifier(ButtonStyles.chrome)
      .accessibilityText(this.label || tr('more'))
      .bindMenu(this.menu)
    }
  }
}
