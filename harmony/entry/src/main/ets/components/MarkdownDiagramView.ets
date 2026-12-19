import { ColorMetrics, LengthMetrics, promptAction } from '@kit.ArkUI';
import { drawing } from '@kit.ArkGraphics2D';
import { image } from '@kit.ImageKit';
import {
  extractMermaidSummary,
  formatMathFallback
} from '../core/MarkdownRenderCache';
import type {
  MarkdownRenderEntry,
  MarkdownRenderKind
} from '../core/MarkdownRenderCache';
import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import {
  createMarkdownRenderCancelHandle,
  MarkdownRenderQueue,
  markdownRenderQueue
} from '../platform/MarkdownRenderQueue';
import type { MarkdownRenderRequestHandle } from '../platform/MarkdownRenderQueue';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

function makeTintFilter(ink: ResourceColor): DrawingColorFilter {
  const color = ColorMetrics.resourceColor(ink);
  return drawing.ColorFilter.createBlendModeColorFilter(
    { alpha: 255, red: color.red, green: color.green, blue: color.blue },
    drawing.BlendMode.SRC_IN
  );
}

@ComponentV2
struct MarkdownDiagramZoomViewer {
  @Require @Param kind: MarkdownRenderKind;
  @Require @Param source: string;
  @Param pixelMap: image.PixelMap | undefined = undefined;
  @Param naturalWidthVp: number = 320;
  @Param naturalHeightVp: number = 180;
  @Param dark: boolean = false;
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private zoom: number = 1;
  @Local private shiftX: number = 0;
  @Local private shiftY: number = 0;
  @Local private viewportW: number = 360;
  @Local private viewportH: number = 560;
  private startZoom: number = 1;
  private startX: number = 0;
  private startY: number = 0;

  private resetZoom(): void {
    this.zoom = 1;
    this.shiftX = 0;
    this.shiftY = 0;
  }

  private fitWidthVp(): number {
    const ratio = this.naturalWidthVp > 0 && this.naturalHeightVp > 0 ? this.naturalWidthVp / this.naturalHeightVp : 1.5;
    return Math.max(120, Math.min(this.viewportW - 32, (this.viewportH - 96) * ratio));
  }

  private fitHeightVp(): number {
    const ratio = this.naturalWidthVp > 0 && this.naturalHeightVp > 0 ? this.naturalWidthVp / this.naturalHeightVp : 1.5;
    return Math.max(48, this.fitWidthVp() / ratio);
  }

  private constrain(): void {
    const maxX = Math.max(0, (this.fitWidthVp() * this.zoom - this.viewportW) / 2);
    const maxY = Math.max(0, (this.fitHeightVp() * this.zoom - this.viewportH) / 2);
    this.shiftX = Math.min(maxX, Math.max(-maxX, this.shiftX));
    this.shiftY = Math.min(maxY, Math.max(-maxY, this.shiftY));
  }

  @Computed get titleText(): string {
    return tr(this.kind === 'mermaid' ? 'diagram_chart_title' : 'diagram_formula_title');
  }

  build() {
    Column({ space: 0 }) {
      Row({ space: Tokens.spaceS }) {
        Text(this.titleText)
          .fontSize(Tokens.typeSize('navTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('navTitle'))
          .maxFontScale(Tokens.typeMaxScale('navTitle'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Color.White)
          .layoutWeight(1)
        if (this.zoom > 1.01) {
          Button(tr('diagram_reset_zoom'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Color.White)
            .backgroundColor(Colors.photoViewerControl)
            .onClick((): void => this.resetZoom())
            .id('diagram.zoom.reset')
        }
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.xmark')).fontSize('18vp').fontColor([Color.White])
        }
        .width(Tokens.controlBar)
        .height(Tokens.controlBar)
        .padding(0)
        .backgroundColor(Colors.photoViewerControl)
        .accessibilityText(tr('close'))
        .onClick((): void => this.onClose())
        .id('diagram.zoom.close')
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceM, bottom: Tokens.spaceS })
      .alignItems(VerticalAlign.Center)

      Stack() {
        if (this.pixelMap) {
          Column() {
            Image(this.pixelMap)
              .width(this.fitWidthVp())
              .height(this.fitHeightVp())
              .objectFit(ImageFit.Contain)
              .colorFilter(this.kind !== 'mermaid' ? makeTintFilter(this.dark ? Colors.exportCardDarkInk : Colors.exportCardLightInk) : undefined)
          }
          .padding(Tokens.spaceL)
          .backgroundColor(
            this.kind === 'mermaid'
              ? Colors.surface
              : (this.dark ? Colors.exportCardDarkBg : Colors.exportCardLightBg)
          )
          .borderRadius(Tokens.radiusCard)
          .scale({ x: this.zoom, y: this.zoom })
          .translate({ x: this.shiftX, y: this.shiftY })
        } else {
          Column({ space: Tokens.spaceS }) {
            if (this.kind === 'displayMath') {
              Text(formatMathFallback(this.source))
                .fontSize(Tokens.typeSize('pageTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('pageTitle'))
                .maxFontScale(Tokens.typeMaxScale('pageTitle'))
                .fontColor(Colors.ink)
                .copyOption(CopyOptions.LocalDevice)
                .wordBreak(WordBreak.BREAK_WORD)
            } else {
              Text(extractMermaidSummary(this.source))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
            }
            Scroll() {
              Text(this.source)
                .fontFamily('monospace')
                .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('codeBlock'))
                .maxFontScale(Tokens.typeMaxScale('codeBlock'))
                .fontColor(Colors.secondary)
                .copyOption(CopyOptions.LocalDevice)
                .width('100%')
            }
            .constraintSize({ maxHeight: 360 })
          }
          .width('90%')
          .padding(Tokens.page)
          .backgroundColor(Colors.surface)
          .borderRadius(Tokens.radiusCard)
          .scale({ x: this.zoom, y: this.zoom })
          .translate({ x: this.shiftX, y: this.shiftY })
        }
      }
      .width('100%')
      .layoutWeight(1)
      .clip(true)
      .onSizeChange((_old: SizeOptions, size: SizeOptions): void => {
        const w = Number(size.width);
        const h = Number(size.height);
        if (w > 0) this.viewportW = w;
        if (h > 0) this.viewportH = h;
        this.constrain();
      })
      .gesture(GestureGroup(GestureMode.Parallel,
        PinchGesture({ fingers: 2 })
          .onActionStart((): void => { this.startZoom = this.zoom; })
          .onActionUpdate((e: GestureEvent): void => {
            this.zoom = Math.min(5, Math.max(1, this.startZoom * e.scale));
            this.constrain();
          }),
        PanGesture({ fingers: 1 })
          .onActionStart((): void => { this.startX = this.shiftX; this.startY = this.shiftY; })
          .onActionUpdate((e: GestureEvent): void => {
            if (this.zoom > 1) {
              this.shiftX = this.startX + e.offsetX;
              this.shiftY = this.startY + e.offsetY;
              this.constrain();
            }
          }),
        GestureGroup(GestureMode.Exclusive,
          TapGesture({ count: 2 }).onAction((): void => {
            if (this.zoom > 1) this.resetZoom();
            else { this.zoom = 2.5; this.constrain(); }
          }),
          TapGesture().onAction((): void => this.onClose())
        )
      ))
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.photoViewerBackdrop)
    .id('diagram.zoom.viewer')
  }
}

/**
 * Displays a rendered display math formula (`$$...$$` / ```` ```math ````) or Mermaid diagram
 * (` ```mermaid `) via the sandboxed ArkWeb render queue, with clean dark/light fallback and
 * tap-to-zoom full-screen viewer.
 */
@ComponentV2
export struct MarkdownDiagramView {
  @Require @Param kind: 'displayMath' | 'mermaid';
  @Require @Param source: string;
  @Param points: number = 17;
  @Param forceTheme: 'auto' | 'light' | 'dark' = 'auto';
  @Param inkColor: ResourceColor | undefined = undefined;
  @Param queue: MarkdownRenderQueue = markdownRenderQueue;

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private entry: MarkdownRenderEntry | undefined = undefined;
  @Local private pixelMap: image.PixelMap | undefined = undefined;
  @Local private failedReason: string = '';
  @Local private loading: boolean = true;

  private cancelHandle: MarkdownRenderRequestHandle | undefined = undefined;
  private ticket: number = 0;
  private zoomDialog: promptAction.DialogController | undefined = undefined;

  private isDarkTheme(): boolean {
    return this.forceTheme === 'auto' ? this.env.dark : this.forceTheme === 'dark';
  }

  private effectiveInk(): ResourceColor {
    if (this.inkColor !== undefined) return this.inkColor;
    return this.isDarkTheme() ? Colors.exportCardDarkInk : Colors.exportCardLightInk;
  }

  private effectiveSecondary(): ResourceColor {
    if (this.forceTheme === 'light') return Colors.exportCardLightSecondary;
    if (this.forceTheme === 'dark') return Colors.exportCardDarkSecondary;
    return Colors.secondary;
  }

  private effectiveCanvas(): ResourceColor {
    if (this.forceTheme === 'light') return Colors.exportCardLightSurface;
    if (this.forceTheme === 'dark') return Colors.exportCardDarkSurface;
    return Colors.codeCanvas;
  }

  private effectiveBorder(): ResourceColor {
    if (this.forceTheme === 'light') return Colors.exportCardLightBorder;
    if (this.forceTheme === 'dark') return Colors.exportCardDarkBorder;
    return PhoneStyle.cardBorder(this.isDarkTheme());
  }

  aboutToAppear(): void {
    void this.loadDiagram();
  }

  aboutToDisappear(): void {
    this.ticket++;
    this.cancelHandle?.cancel();
    this.cancelHandle = undefined;
    this.releasePixelMap();
    this.closeZoomViewer();
  }

  @Monitor('kind', 'source', 'points', 'forceTheme', 'env.dark')
  sourceChanged(): void {
    void this.loadDiagram();
  }

  private releasePixelMap(): void {
    const pm = this.pixelMap;
    this.pixelMap = undefined;
    try { void pm?.release(); } catch (_) {}
  }

  private closeZoomViewer(): void {
    const dialog = this.zoomDialog;
    this.zoomDialog = undefined;
    if (dialog) {
      try { dialog.close(); } catch (_) {}
    }
  }

  private async loadDiagram(): Promise<void> {
    const ticket = ++this.ticket;
    this.cancelHandle?.cancel();
    const handle = createMarkdownRenderCancelHandle();
    this.cancelHandle = handle;
    this.loading = true;
    this.failedReason = '';
    try {
      const result = await this.queue.render(
        this.kind,
        this.source,
        this.isDarkTheme(),
        this.points,
        this.getUIContext().getHostContext(),
        handle
      );
      if (ticket !== this.ticket || handle.cancelled) return;
      const pm = await this.queue.decodePixelMap(result);
      if (ticket !== this.ticket || handle.cancelled) {
        try { await pm?.release(); } catch (_) {}
        return;
      }
      this.releasePixelMap();
      this.entry = result;
      this.pixelMap = pm;
      this.loading = false;
    } catch (err) {
      if (ticket !== this.ticket || handle.cancelled) return;
      const msg = err instanceof Error ? err.message : '';
      this.failedReason = msg === 'renderer_unavailable' || msg === 'render_cancelled' ? '' : msg;
      this.entry = undefined;
      this.releasePixelMap();
      this.loading = false;
    }
  }

  @Builder zoomContent(dialog: promptAction.DialogController) {
    MarkdownDiagramZoomViewer({
      kind: this.kind,
      source: this.source,
      pixelMap: this.pixelMap,
      naturalWidthVp: this.entry?.widthVp ?? 320,
      naturalHeightVp: this.entry?.heightVp ?? 180,
      dark: this.isDarkTheme(),
      onClose: (): void => dialog.close()
    })
  }

  private openZoomViewer(): void {
    if (this.zoomDialog) return;
    const dialog = new promptAction.DialogController();
    this.zoomDialog = dialog;
    this.getUIContext().getPromptAction().presentCustomDialog(() => this.zoomContent(dialog), dialog, {
      width: '100%',
      height: '100%',
      alignment: DialogAlignment.Center,
      cornerRadius: 0,
      maskColor: Color.Transparent,
      backgroundColor: Color.Transparent,
      backgroundBlurStyle: BlurStyle.NONE,
      transition: this.env.reduceMotion
        ? TransitionEffect.IDENTITY
        : TransitionEffect.OPACITY.combine(TransitionEffect.scale({ x: 0.94, y: 0.94 })).animation(Motion.reveal(this.env.reduceMotion)),
      onDidDisappear: (): void => {
        if (this.zoomDialog === dialog) this.zoomDialog = undefined;
      }
    }).catch((): void => {
      if (this.zoomDialog === dialog) this.zoomDialog = undefined;
    });
  }

  @Computed get titleLabel(): string {
    return tr(this.kind === 'mermaid' ? 'diagram_chart_title' : 'diagram_formula_title');
  }

  @Computed get previewText(): string {
    return this.kind === 'mermaid' ? extractMermaidSummary(this.source) : formatMathFallback(this.source);
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      if (this.pixelMap && this.entry) {
        Column({ space: Tokens.spaceXs }) {
          Scroll() {
            Image(this.pixelMap)
              .width(this.entry!.widthVp)
              .height(this.entry!.heightVp)
              .objectFit(ImageFit.Contain)
              .colorFilter(this.kind !== 'mermaid' ? makeTintFilter(this.effectiveInk()) : undefined)
              .id(this.kind === 'mermaid' ? 'diagram.rendered.mermaid' : 'diagram.rendered.math')
          }
          .scrollable(ScrollDirection.Horizontal)
          .scrollBar(BarState.Auto)
          .align(Alignment.Center)
          .width('100%')

          Row({ space: Tokens.spaceXs }) {
            Text(this.titleLabel)
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(this.effectiveSecondary())
            Text(tr('diagram_zoom_hint'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(this.effectiveSecondary())
              .layoutWeight(1)
            SymbolGlyph($r('sys.symbol.arrow_up_left_and_arrow_down_right'))
              .fontSize('12vp')
              .fontColor([this.effectiveSecondary()])
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)
        }
        .width('100%')
        .padding(Tokens.spaceM)
        .backgroundColor(this.effectiveCanvas())
        .borderRadius(Tokens.radiusCard)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.effectiveBorder(), radius: Tokens.radiusCard })
        .onClick((): void => this.openZoomViewer())
        .accessibilityText(this.titleLabel + ' · ' + tr('diagram_zoom_hint'))
        .id('markdown.diagram.card')
      } else {
        Column({ space: Tokens.spaceSm }) {
          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph(this.kind === 'mermaid' ? $r('sys.symbol.arrow_triangle_divide') : $r('sys.symbol.code'))
                .fontSize('13vp')
                .fontColor([Colors.link])
              Text(this.titleLabel)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(this.effectiveInk())
            }
            if (this.loading) {
              LoadingProgress().width(13).height(13).color(this.effectiveSecondary())
            } else {
              Text(this.failedReason
                ? tr('diagram_render_failed').replace('{reason}', this.failedReason)
                : tr('diagram_render_fallback'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(this.failedReason ? Colors.danger : this.effectiveSecondary())
            }
            Blank()
            SymbolGlyph(Symbols.expand).fontSize('12vp').fontColor([this.effectiveSecondary()])
          }
          .width('100%')

          if (this.kind === 'displayMath') {
            Text(this.previewText || this.source)
              .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyReading'))
              .maxFontScale(Tokens.typeMaxScale('bodyReading'))
              .fontFamily('monospace')
              .fontColor(this.effectiveInk())
              .wordBreak(WordBreak.BREAK_WORD)
              .copyOption(CopyOptions.LocalDevice)
              .width('100%')
          } else {
            Text(this.previewText)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(this.effectiveInk())
              .wordBreak(WordBreak.BREAK_WORD)
              .width('100%')
            Text(this.source)
              .fontFamily('monospace')
              .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('codeBlock'))
              .maxFontScale(Tokens.typeMaxScale('codeBlock'))
              .fontColor(this.effectiveSecondary())
              .wordBreak(WordBreak.BREAK_WORD)
              .copyOption(CopyOptions.LocalDevice)
              .maxLines(8)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .width('100%')
          }
        }
        .width('100%')
        .padding(Tokens.spaceM)
        .backgroundColor(this.effectiveCanvas())
        .borderRadius(Tokens.radiusCard)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.effectiveBorder(), radius: Tokens.radiusCard })
        .onClick((): void => this.openZoomViewer())
        .accessibilityText(this.titleLabel + ' · ' + tr('diagram_zoom_hint'))
        .id('markdown.diagram.fallback')
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }
}
