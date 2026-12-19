import { image } from '@kit.ImageKit';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { ComputerScreenPipCoordinator, computerScreenPip } from '../models/ComputerScreenPip';
import { ResourceRow } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { ScreenPresenter } from '../platform/ScreenPresenter';

const PIP_CARD_WIDTH: number = 188;
const PIP_PREVIEW_HEIGHT: number = 108;

/**
 * Compact draggable floating Picture-in-Picture overlay for a minimized remote desktop
 * session (`apple/Modules/ScreenShare/VNCPiP.swift`).
 * Tap the preview card to restore full screen; tap Close to disconnect cleanly.
 */
@ComponentV2
export struct ComputerScreenPipOverlay {
  @Param topOffset: number = 72;
  @Param bottomOffset: number = 96;
  @Event onRestore: (row: ResourceRow) => void = (_row: ResourceRow): void => {};
  @Local private pip: ComputerScreenPipCoordinator = computerScreenPip;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private containerWidth: number = 360;
  @Local private containerHeight: number = 720;
  @Local private livePreview: image.PixelMap | undefined = undefined;

  private presenter: ScreenPresenter = new ScreenPresenter();
  private dragBaseX: number = 0;
  private dragBaseY: number = 0;
  private pollTimer: number = -1;
  private lastRevision: number = -1;
  private rendering: boolean = false;

  aboutToAppear(): void {
    if (this.pip.active) {
      this.startSyncLoop();
      this.syncNow();
    }
  }

  aboutToDisappear(): void {
    this.stopSyncLoop();
    this.livePreview = undefined;
    this.presenter.clear();
  }

  @Monitor('pip.active')
  onPipActiveChanged(): void {
    if (this.pip.active) {
      this.livePreview = undefined;
      this.lastRevision = -1;
      this.startSyncLoop();
      this.syncNow();
    } else {
      this.stopSyncLoop();
      this.livePreview = undefined;
      this.presenter.clear();
    }
  }

  private syncNow(): void {
    if (!this.pip.active) {
      this.stopSyncLoop();
      return;
    }
    const screen = this.pip.dockedScreen();
    if (!screen || !screen.validateOwner()) {
      this.pip.close();
      return;
    }
    if (screen.phase !== this.pip.phase) {
      this.pip.syncFrame(this.livePreview);
    }
    if (screen.isLive() && screen.hasFrame && screen.frameRevision !== this.lastRevision && !this.rendering) {
      this.lastRevision = screen.frameRevision;
      void this.renderThumbnail();
    }
  }

  private startSyncLoop(): void {
    if (this.pollTimer !== -1) return;
    this.pollTimer = setInterval((): void => {
      this.syncNow();
    }, 250);
  }

  private stopSyncLoop(): void {
    if (this.pollTimer !== -1) {
      clearInterval(this.pollTimer);
      this.pollTimer = -1;
    }
  }

  private async renderThumbnail(): Promise<void> {
    const screen = this.pip.dockedScreen();
    const source = screen?.presentationSource();
    if (!source) return;
    this.rendering = true;
    try {
      const next = await this.presenter.update(source, 2);
      if (next && this.pip.active) {
        this.livePreview = next;
        this.pip.syncFrame(next);
      }
    } catch (_) {
      // Keep last valid preview frame if thumbnail decode fails transiently.
    } finally {
      this.rendering = false;
    }
  }

  private statusDotColor(): ResourceColor {
    if (this.pip.phase === 'live') return Colors.positive;
    if (this.pip.phase === 'failed' || this.pip.phase === 'auth_failed' || this.pip.phase === 'closed') return Colors.danger;
    return Colors.working;
  }

  private restore(): void {
    const row = this.pip.row;
    if (!row) return;
    Haptics.tap();
    this.onRestore(row);
  }

  private dismiss(): void {
    Haptics.tap();
    this.pip.close();
  }

  build() {
    if (this.pip.active && this.pip.row) {
      Stack({ alignContent: Alignment.BottomEnd }) {
        Column({ space: 0 }) {
          Stack({ alignContent: Alignment.TopEnd }) {
            if (this.livePreview || this.pip.previewPixels) {
              Image(this.livePreview || this.pip.previewPixels)
                .width('100%')
                .height(PIP_PREVIEW_HEIGHT)
                .objectFit(ImageFit.Cover)
                .draggable(false)
                .id('screen.pip.preview')
            } else {
              Column({ space: Tokens.spaceXs }) {
                SymbolGlyph(Symbols.machine).fontSize('22vp').fontColor([Colors.secondaryGlassInk])
                Text(tr(this.pip.phase === 'live' ? 'screen_pip_live' : 'voice_connecting'))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondaryGlassInk)
              }
              .width('100%')
              .height(PIP_PREVIEW_HEIGHT)
              .justifyContent(FlexAlign.Center)
              .alignItems(HorizontalAlign.Center)
              .backgroundColor(Colors.photoViewerBackdrop)
            }

            Button({ type: ButtonType.Circle, stateEffect: true }) {
              SymbolGlyph($r('sys.symbol.xmark'))
                .fontSize('12vp')
                .fontColor([Colors.onAction])
            }
            .width(28)
            .height(28)
            .margin(Tokens.spaceXs)
            .padding(0)
            .responseRegion({ x: -8, y: -8, width: Tokens.touch, height: Tokens.touch })
            .backgroundColor(Colors.viewerControl)
            .accessibilityText(tr('screen_pip_close'))
            .id('screen.pip.close')
            .onClick((): void => this.dismiss())
          }
          .width('100%')
          .height(PIP_PREVIEW_HEIGHT)
          .backgroundColor(Colors.photoViewerBackdrop)
          .onClick((): void => this.restore())

          Row({ space: Tokens.spaceXs }) {
            Circle().width(7).height(7).fill(this.statusDotColor()).flexShrink(0)
            Column({ space: 1 }) {
              Text(this.pip.title || tr('machine'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
              Text(tr('screen_pip_tap_restore'))
                .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('badge'))
                .maxFontScale(Tokens.typeMaxScale('badge'))
                .fontColor(Colors.secondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)
            SymbolGlyph($r('sys.symbol.arrow_up_left_and_arrow_down_right'))
              .fontSize('13vp')
              .fontColor([Colors.link])
              .flexShrink(0)
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(Colors.toastSurface)
          .onClick((): void => this.restore())
          .id('screen.pip.restore')
        }
        .width(PIP_CARD_WIDTH)
        .borderRadius(Tokens.radiusCard)
        .clip(true)
        .border({
          width: PhoneStyle.surfaceEdgeWidth(0.75),
          color: PhoneStyle.floatingBorder(this.env.dark),
          radius: Tokens.radiusCard
        })
        .shadow(PhoneStyle.heroElevation(this.env.dark))
        .margin({ right: Tokens.spaceM, bottom: this.bottomOffset })
        .translate({ x: this.pip.offsetX, y: this.pip.offsetY })
        .gesture(
          PanGesture({ direction: PanDirection.All, distance: 4 })
            .onActionStart((): void => {
              this.dragBaseX = this.pip.offsetX;
              this.dragBaseY = this.pip.offsetY;
            })
            .onActionUpdate((event: GestureEvent): void => {
              const maxX = Math.max(0, this.containerWidth - PIP_CARD_WIDTH - Tokens.spaceM * 2);
              const maxY = Math.max(0, this.containerHeight - PIP_PREVIEW_HEIGHT - Tokens.touch - this.topOffset - this.bottomOffset);
              this.pip.offsetX = Math.max(-maxX, Math.min(0, this.dragBaseX + event.offsetX));
              this.pip.offsetY = Math.max(-maxY, Math.min(0, this.dragBaseY + event.offsetY));
            })
        )
        .id('screen.pip.card')
      }
      .width('100%')
      .height('100%')
      .hitTestBehavior(HitTestMode.Transparent)
      .onAreaChange((_old: Area, area: Area): void => {
        const w = Number(area.width), h = Number(area.height);
        if (Number.isFinite(w) && w > 0) this.containerWidth = w;
        if (Number.isFinite(h) && h > 0) this.containerHeight = h;
      })
      .id('screen.pip.overlay')
    }
  }
}
