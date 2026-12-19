import { Colors } from '../design/Colors';
import { ButtonStyles, ScrollStyles } from '../design/Controls';
import { PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct HubDemoVideo {
  @Event onDemo: () => void = () => {};
  @Event onClose: () => void = () => {};
  @Local playing: boolean = false;
  @Local failed: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;
  private finished: boolean = false;
  private controller: VideoController = new VideoController();

  aboutToDisappear(): void { if (this.playing) this.controller.stop(); }

  private togglePlayback(): void {
    if (this.playing) { this.controller.pause(); return; }
    if (this.finished) { this.controller.setCurrentTime(0); this.finished = false; }
    this.controller.start();
  }

  build() {
    Column() {
      PersonaSheetHeader({
        title: tr('hub_tour_title'),
        closeIdentity: 'tour.close',
        onClose: () => this.onClose()
      })
      Scroll() {
        Column() {
          Column() {
            Video({ src: $rawfile('hub_tour.mp4'), previewUri: $r('app.media.hub_tour_cover'), controller: this.controller })
              .width('100%').aspectRatio(2 / 3).objectFit(ImageFit.Contain).controls(true).autoPlay(false).muted(true)
              .borderRadius(Tokens.card).clip(true).onStart(() => this.playing = true).onPause(() => this.playing = false)
              .onFinish(() => { this.playing = false; this.finished = true; }).onError(() => { this.failed = true; this.playing = false; }).id('tour.player')
          }
          .width('100%')
          .borderRadius(Tokens.card)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.divider, radius: Tokens.card })
          .shadow(PhoneStyle.floatingElevation(this.env.dark))

          Text(tr(this.failed ? 'hub_tour_error' : 'hub_tour_note'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)
            .margin({ top: Tokens.page })

          Column({ space: 10 }) {
            if (!this.failed) Button(tr(this.playing ? 'hub_tour_pause' : 'hub_tour_play')).attributeModifier(ButtonStyles.primary)
              .width('100%').onClick(() => this.togglePlayback()).id('tour.play')
            Button(tr('hub_tour_try')).attributeModifier(ButtonStyles.secondary).width('100%').onClick(() => this.onDemo()).id('tour.demo')
          }
          .width('100%')
          .margin({ top: 20 })
        }.width('100%').constraintSize({ maxWidth: Tokens.master }).padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.section })
      }.width('100%').layoutWeight(1).attributeModifier(ScrollStyles.form)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
  }
}
