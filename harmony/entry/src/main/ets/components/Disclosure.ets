import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import {
  disclosureAccessibilityStateKey,
  disclosureChevronAngle,
  DisclosureKind,
  disclosureLabel,
  DisclosureUnit
} from '../core/DisclosureModel';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * Leading chevron shared across all unified `Disclosure` rows.
 * Rotates smoothly from 0 deg (pointing right, collapsed) to 90 deg (pointing down, expanded).
 */
@ComponentV2
export struct DisclosureChevron {
  @Require @Param open: boolean;
  @Param tint: ResourceColor = Colors.link;
  @Param chevronSize: string = '11vp';
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    SymbolGlyph(Symbols.expand)
      .fontSize(this.chevronSize.endsWith('vp') ? this.chevronSize : this.chevronSize + 'vp')
      .fontColor([this.tint])
      .rotate({ angle: disclosureChevronAngle(this.open) })
      .animation(Motion.state(this.env.reduceMotion))
      .accessibilityLevel('no')
  }
}

/**
 * Shared progressive-disclosure trigger (`be93ba8813` / `a6cbff698d` / `dd18fb3157` / `9ca1cae640` / `1d5d32c7de`).
 * Places a leading animated right->down chevron BEFORE the localized label, guarantees >=44vp touch
 * area, and exposes state descriptions to screen readers.
 */
@ComponentV2
export struct Disclosure {
  @Param open: boolean = false;
  @Param kind: DisclosureKind = 'full';
  @Param count: number = 0;
  @Param unit: DisclosureUnit = 'items';
  @Param label: string = '';
  @Param accessibleLabel: string = '';
  @Param tint: ResourceColor = Colors.link;
  @Param compact: boolean = true;
  @Param fullWidth: boolean = false;
  @Param disabled: boolean = false;
  @Param horizontalPadding: number = 0;
  @Param chevronSize: string = '11vp';
  @Param viewId: string = '';
  @Event onToggle: () => void = () => {};
  @BuilderParam content?: () => void;
  @Local private env: NativeEnvironment = nativeEnvironment;

  private resolvedLabel(): string {
    return disclosureLabel(
      {
        kind: this.kind,
        open: this.open,
        count: this.count,
        unit: this.unit,
        customLabel: this.label
      },
      tr
    );
  }

  private effectiveAccessibleText(): string {
    return this.accessibleLabel || this.resolvedLabel();
  }

  private handlePress(): void {
    Haptics.tap();
    this.onToggle();
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
        Row({ space: Tokens.spaceXs }) {
          DisclosureChevron({
            open: this.open,
            tint: this.tint,
            chevronSize: this.chevronSize
          })
          Text(this.resolvedLabel())
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(this.compact ? FontWeight.Medium : FontWeight.Normal)
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(this.tint)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .flexShrink(1)
        }
        .width(this.fullWidth ? '100%' : undefined)
        .justifyContent(FlexAlign.Start)
        .alignItems(VerticalAlign.Center)
        .padding({
          left: this.horizontalPadding,
          right: this.horizontalPadding,
          top: Tokens.spaceXs,
          bottom: Tokens.spaceXs
        })
      }
      .width(this.fullWidth ? '100%' : undefined)
      .height('auto')
      .padding(0)
      .backgroundColor(Color.Transparent)
      .constraintSize({ minHeight: Tokens.touch, minWidth: Tokens.touch })
      .responseRegion(ButtonStyles.touchRegion(Tokens.touch))
      .enabled(!this.disabled)
      .accessibilityText(this.effectiveAccessibleText())
      .accessibilityStateDescription(tr(disclosureAccessibilityStateKey(this.open)))
      .onClick(() => this.handlePress())
      .id(this.viewId || 'disclosure.toggle')

      if (this.open && this.content) {
        this.content()
      }
    }
    .width(this.fullWidth ? '100%' : undefined)
    .alignItems(HorizontalAlign.Start)
  }
}
