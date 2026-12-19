import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { PhoneStyle } from '../design/PhoneStyle';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { ToastCenter, toastCenter } from '../models/ToastCenter';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Haptics } from '../platform/Haptics';
import { WorkingArcSpinner } from './StatusMotionMarks';

/**
 * Floating frosted-glass toast & connection status overlay matching iOS `Toasts.swift` / `Notice.swift`.
 * Never shifts underlying layout and lets touches pass through everywhere outside the capsule.
 */
@ComponentV2
export struct FloatingToastOverlay {
  @Param reconnecting: boolean = false;
  @Param topOffset: number = 12;
  @Param dockedBottom: boolean = false;
  @Param bottomOffset: number = 16;
  @Local private toasts: ToastCenter = toastCenter;
  @Local private env: NativeEnvironment = nativeEnvironment;

  private iconFor(kind: string): Resource {
    if (kind === 'error') return $r('sys.symbol.exclamationmark_triangle');
    if (kind === 'success') return $r('sys.symbol.checkmark_circle');
    return $r('sys.symbol.info_circle');
  }

  private tintFor(kind: string): ResourceColor {
    if (kind === 'error') return Colors.danger;
    if (kind === 'success') return Colors.positive;
    return Colors.link;
  }

  private iconWellFor(kind: string): ResourceColor {
    if (kind === 'error') return Colors.dangerWash;
    if (kind === 'success') return Colors.unreadWash;
    return Colors.needsWash;
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      if (this.toasts.current) {
        Row({ space: 10 }) {
          Stack() {
            SymbolGlyph(this.iconFor(this.toasts.current.kind))
              .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
              .fontColor([this.tintFor(this.toasts.current.kind)])
          }
          .width(28)
          .height(28)
          .borderRadius(Tokens.radiusCard)
          .backgroundColor(this.iconWellFor(this.toasts.current.kind))
          Text(this.toasts.current.message)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontFeature(Tokens.tabularNumerals)
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(3)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .flexShrink(1)
          if (this.toasts.current.actionTitle && this.toasts.current.onAction) {
            Button(this.toasts.current.actionTitle, { type: ButtonType.Capsule })
              .constraintSize({ minHeight: 30 })
              .padding({ left: 11, right: 11, top: 5, bottom: 5 })
              .responseRegion({ x: 0, y: -7, width: '100%', height: Tokens.controlBar })
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
              .fontWeight(FontWeight.Bold)
              .fontColor(Colors.link)
              .backgroundColor(Colors.selection)
              .onClick(() => {
                Haptics.tap();
                const cb = this.toasts.current?.onAction;
                this.toasts.dismiss();
                if (cb) cb();
              })
              .id('toast.action')
          }
        }
        .padding({ left: Tokens.spaceM, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })
        .constraintSize({ maxWidth: 420 })
        .backgroundColor(Colors.toastSurface)
        .backgroundBlurStyle(BlurStyle.COMPONENT_THICK)
        .borderRadius(Tokens.radiusCapsule)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.75), color: PhoneStyle.floatingBorder(this.env.dark), radius: Tokens.radiusCapsule })
        .shadow(PhoneStyle.heroElevation(this.env.dark))
        .onClick(() => this.toasts.dismiss())
        .transition(Motion.slideFade(this.env.reduceMotion, this.dockedBottom ? 16 : -16))
        .id('floating.toast')
      } else if (this.reconnecting) {
        Row({ space: Tokens.spaceS }) {
          WorkingArcSpinner({ diameter: 14, tint: Colors.working, surface: Color.Transparent, showCoreDot: false })
          Text(tr('work_live_reconnecting'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .padding({ left: 14, right: 14, top: Tokens.spaceS, bottom: Tokens.spaceS })
        .backgroundColor(Colors.toastSurface)
        .backgroundBlurStyle(BlurStyle.COMPONENT_THICK)
        .borderRadius(Tokens.radiusCapsule)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.75), color: PhoneStyle.floatingBorder(this.env.dark), radius: Tokens.radiusCapsule })
        .shadow(PhoneStyle.heroElevation(this.env.dark))
        .hitTestBehavior(HitTestMode.None)
        .transition(Motion.slideFade(this.env.reduceMotion, this.dockedBottom ? 14 : -14))
        .id('floating.connection')
      }
    }
    .width('100%')
    .padding(this.dockedBottom
      ? { left: 20, right: 20, bottom: this.bottomOffset }
      : { left: 20, right: 20, top: this.topOffset })
    .alignItems(HorizontalAlign.Center)
    .hitTestBehavior(HitTestMode.Transparent)
  }
}
