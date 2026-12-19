import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { MotionTokens } from '../core/MotionTokens';
import { PhoneStyle } from '../design/PhoneStyle';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Haptics } from '../platform/Haptics';

@ComponentV2
export struct PhoneFirstRun {
  @Param error: string = '';
  @Param pendingCleanup: boolean = false;
  @Event onScan: () => void = () => {};
  @Event onManual: () => void = () => {};
  @Event onDemo: () => void = () => {};
  @Event onCleanup: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private viewportWidth: number = 402;
  @Local private pressedId: string = '';

  private metric(standard: number, largest: number): number {
    return PhoneStyle.formSize(standard, largest, this.env.fontScale);
  }

  private help(): void {
    this.getUIContext().showAlertDialog({
      title: tr('welcome_action_help'),
      message: tr('welcome_action_hint'),
      alignment: DialogAlignment.Center,
      width: Math.min(340, Math.max(0, this.viewportWidth - 32)),
      cornerRadius: 28,
      primaryButton: { value: tr('welcome_action_done'), action: () => {} }
    });
  }

  @Builder
  shortcut(kind: string, image: Resource, action: () => void) {
    Button({ type: ButtonType.Normal }) {
      Column({ space: 6 }) {
        Stack() {
          SymbolGlyph(image).fontSize(Tokens.cappedFontVp('pageTitle', this.env.fontScale, this.env.isCompactSlab))
            .fontColor([Colors.ink]).accessibilityLevel('no')
        }
        .width(this.metric(46, 56))
        .aspectRatio(1)
        .borderRadius(28)
        .backgroundColor(Colors.control)

        Text(tr('welcome_action_' + kind))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.secondary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
    }
    .padding({ left: 4, right: 4, top: 2, bottom: 2 })
    .backgroundColor(Color.Transparent)
    .accessibilityText(tr('welcome_action_' + kind))
    .scale({ x: this.pressedId === kind ? MotionTokens.pressScale : 1, y: this.pressedId === kind ? MotionTokens.pressScale : 1 })
    .animation(Motion.release(this.env.reduceMotion))
    .onTouch((event: TouchEvent) => {
      if (event.type === TouchType.Down) this.pressedId = kind;
      else if (event.type === TouchType.Up || event.type === TouchType.Cancel) this.pressedId = '';
    })
    .onClick(() => { Haptics.tap(); action(); })
    .id('welcome.' + kind)
  }

  @Builder
  actions() {
    this.shortcut('other', $r('sys.symbol.keyboard'), () => this.onManual())
    this.shortcut('help', $r('sys.symbol.questionmark_circle'), () => this.help())
    this.shortcut('demo', $r('sys.symbol.play_circle'), () => this.onDemo())
  }

  @Builder
  heroContent() {
    Column({ space: 28 }) {
      Column({ space: 14 }) {
        Image(this.env.dark ? $r('app.media.welcome_app_icon_dark') : $r('app.media.welcome_app_icon'))
          .width(this.viewportWidth >= 600 ? 88 : 80)
          .height(this.viewportWidth >= 600 ? 88 : 80)
          .borderRadius(this.viewportWidth >= 600 ? 20 : 18)
          .objectFit(ImageFit.Cover)
          .accessibilityLevel('no')

        Column({ space: 6 }) {
          Text(tr('persona'))
            .fontSize(Tokens.typeSize('largeTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('largeTitle'))
            .maxFontScale(Tokens.typeMaxScale('largeTitle'))
            .lineHeight(Tokens.typeLineHeightVp('largeTitle', this.env.fontScale, this.env.isCompactSlab))
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.ink)
          Text(tr('phone_welcome_intro'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)
            .constraintSize({ maxWidth: 264 })
        }.alignItems(HorizontalAlign.Center)
      }.alignItems(HorizontalAlign.Center)

      Button({ type: ButtonType.Capsule }) {
        Row({ space: 9 }) {
          SymbolGlyph($r('sys.symbol.qrcode')).fontSize('18vp')
            .fontColor([Colors.onAction]).accessibilityLevel('no')
          Text(tr('welcome_action_scan'))
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .fontWeight(600)
            .fontColor(Colors.onAction).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
        }
      }
      .width('100%')
      .constraintSize({ minHeight: this.metric(54, 64) })
      .padding({ left: 16, right: 16, top: 8, bottom: 8 })
      .backgroundColor(Colors.action)
      .shadow({ radius: 10, color: Colors.buttonPrimaryShadow, offsetY: 3 })
      .scale({ x: this.pressedId === 'connect' ? MotionTokens.pressScale : 1, y: this.pressedId === 'connect' ? MotionTokens.pressScale : 1 })
      .animation(Motion.release(this.env.reduceMotion))
      .onTouch((event: TouchEvent) => {
        if (event.type === TouchType.Down) this.pressedId = 'connect';
        else if (event.type === TouchType.Up || event.type === TouchType.Cancel) this.pressedId = '';
      })
      .accessibilityText(tr('welcome_action_scan'))
      .onClick(() => { Haptics.tap(); this.onScan(); })
      .id('welcome.connect')

      if (this.viewportWidth >= this.metric(260, 330)) {
        Row({ space: 28 }) { this.actions() }.justifyContent(FlexAlign.Center)
      } else {
        Column({ space: 10 }) { this.actions() }
      }

      if (this.error) {
        Row({ space: 8 }) {
          SymbolGlyph($r('sys.symbol.exclamationmark_triangle')).fontSize('16vp').fontColor([Colors.danger])
          Text(this.error)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.danger).layoutWeight(1)
        }
        .width('100%')
        .padding({ left: 14, right: 14, top: 10, bottom: 10 })
        .backgroundColor(Colors.dangerWash)
        .borderRadius(Tokens.radiusCard)
      }
      if (this.pendingCleanup) {
        Button(tr('retry_cleanup'), { buttonStyle: ButtonStyleMode.TEXTUAL })
          .constraintSize({ minHeight: Tokens.touch })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .onClick(() => { Haptics.tap(); this.onCleanup(); })
      }
    }
    .width('100%')
    .constraintSize({ maxWidth: this.viewportWidth >= 600 ? 380 : 360 })
    .padding({ left: 24, right: 24, top: 40, bottom: 28 })
  }

  build() {
    Scroll() {
      Column() {
        this.heroContent()
      }
      .width('100%')
      .constraintSize({ minHeight: '100%' })
      .justifyContent(FlexAlign.Center)
      .alignItems(HorizontalAlign.Center)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.canvas)
    .scrollBar(BarState.Off)
    .onAreaChange((_: Area, area: Area) => { this.viewportWidth = Number(area.width); })
  }
}
