import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { CraftDualShadowUnderlay, CraftSpecularTopRim, PhoneStyle } from '../design/PhoneStyle';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * Rich empty state matching iOS `BUIEmptyState` & `SpacesSheet.emptyState`:
 * raised 44vp symbol tile + title + contextual hint + optional 1-tap recovery CTA.
 */
@ComponentV2
export struct PersonaEmptyState {
  @Require @Param symbol: Resource;
  @Require @Param title: string;
  @Param message: string = '';
  @Param actionLabel: string = '';
  @Param actionIdentity: string = '';
  @Param prominentAction: boolean = false;
  @Param compact: boolean = false;
  @Param identity: string = 'persona.empty_state';
  @Event onAction: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private actionPressed: boolean = false;

  @Computed get tileSide(): number {
    const base = this.compact ? 44 : 48;
    return Math.round(PhoneStyle.scaledMetric(base, base + 8, this.env.fontScale));
  }

  @Builder tileDualShadowUnderlay() {
    CraftDualShadowUnderlay({
      radius: Tokens.radiusControl + 2,
      fillColor: Colors.surface,
      tier: 'button'
    })
  }

  @Builder tileSpecularTopRim() {
    CraftSpecularTopRim({ radius: Tokens.radiusControl + 2 })
  }

  build() {
    Column({ space: this.compact ? Tokens.spaceS : 10 }) {
      Stack({ alignContent: Alignment.Center }) {
        SymbolGlyph(this.symbol)
          .fontSize(this.compact ? '20vp' : '22vp')
          .fontColor([Colors.secondary])
          .accessibilityLevel('no')
      }
      .width(this.tileSide)
      .height(this.tileSide)
      .borderRadius(Tokens.radiusControl + 2)
      .backgroundColor(Colors.surface)
      .background(this.tileDualShadowUnderlay)
      .overlay(this.tileSpecularTopRim(), { align: Alignment.Top })
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.floatingBorder(this.env.dark),
        radius: Tokens.radiusControl + 2
      })
      .shadow(PhoneStyle.surfaceShadow(
        { radius: this.env.dark ? 10 : 8, color: Colors.floatingShadow, offsetY: 2 },
        this.env.dark,
        'button'
      ))
      .margin({ bottom: Tokens.spaceXs })

      Text(this.title)
        .fontSize(Tokens.typeSize(this.compact ? 'secondary' : 'cardTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale(this.compact ? 'secondary' : 'cardTitle'))
        .maxFontScale(Tokens.typeMaxScale(this.compact ? 'secondary' : 'cardTitle'))
        .lineHeight(Tokens.typeLineHeightVp(this.compact ? 'secondary' : 'cardTitle', this.env.fontScale, this.env.isCompactSlab))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.ink)
        .textAlign(TextAlign.Center)
        .constraintSize({ maxWidth: 320 })

      if (this.message) {
        Text(this.message)
          .fontSize(Tokens.typeSize(this.compact ? 'caption' : 'secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale(this.compact ? 'caption' : 'secondary'))
          .maxFontScale(Tokens.typeMaxScale(this.compact ? 'caption' : 'secondary'))
          .lineHeight(Tokens.typeLineHeightVp(this.compact ? 'caption' : 'secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .textAlign(TextAlign.Center)
          .constraintSize({ maxWidth: 320 })
      }

      if (this.actionLabel) {
        Button({ type: ButtonType.Capsule }) {
          Text(this.actionLabel)
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(this.prominentAction ? Colors.onAction : Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .constraintSize({ minWidth: 104, minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })
        .backgroundColor(this.prominentAction ? Colors.action : Colors.surface)
        .border({
          width: PhoneStyle.surfaceEdgeWidth(0.5),
          color: this.prominentAction ? PhoneStyle.specularTopRimColor(true) : PhoneStyle.floatingBorder(this.env.dark),
          radius: Tokens.radiusCapsule
        })
        .shadow(PhoneStyle.surfaceShadow(
          { radius: 6, color: Colors.floatingShadow, offsetY: 2 },
          this.env.dark,
          'button'
        ))
        .scale(ButtonStyles.springScale(this.actionPressed))
        .animation(Motion.release(this.env.reduceMotion))
        .onTouch((event: TouchEvent) => {
          ButtonStyles.handlePressTouch(event, (pressed: boolean) => { this.actionPressed = pressed; });
        })
        .margin({ top: Tokens.spaceXs })
        .accessibilityText(this.actionLabel)
        .onClick(() => {
          Haptics.tap();
          this.onAction();
        })
        .id(this.actionIdentity || (this.identity + '.action'))
      }
    }
    .width('100%')
    .padding(this.compact
      ? { left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceL, bottom: Tokens.spaceL }
      : { left: Tokens.spaceXl, right: Tokens.spaceXl, top: 28, bottom: 28 })
    .justifyContent(FlexAlign.Center)
    .alignItems(HorizontalAlign.Center)
    .id(this.identity)
  }
}
