import { secondaryAction } from '../core/SecondaryPlacements';
import type { SecondaryAction } from '../core/SecondaryPlacements';
import type { UIPlacementVisibility } from '../models/UIPlacementsWire';
import { SecondaryMore } from './SecondaryPlacementActions';
import { image } from '@kit.ImageKit';
import { HTMLResourceFetcher, parentDirectoryOf } from '../core/HTMLFileResources';
import { detectRichFileKind, RichFileKind } from '../core/RichFileTypes';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { AudioFileView } from './AudioFileView';
import { HTMLFileView } from './HTMLFileView';
import { MarkdownText } from './MarkdownText';
import { NotebookFileView } from './NotebookFileView';
import { TableFileView } from './TableFileView';

@ComponentV2
struct RichImageFileView {
  @Require @Param fileName: string;
  @Require @Param mime: string;
  @Require @Param bytes: ArrayBuffer;
  @Param canAnnotate: boolean = false;
  @Event onAnnotate: (bytes: ArrayBuffer, name: string, mime: string) => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private pixels: image.PixelMap | undefined = undefined;
  @Local private ratio: number = 1.5;
  @Local private loading: boolean = true;
  @Local private failed: boolean = false;
  private ticket: number = 0;

  aboutToAppear(): void {
    void this.decode();
  }

  aboutToDisappear(): void {
    this.ticket++;
    this.pixels?.release();
    this.pixels = undefined;
  }

  @Monitor('bytes')
  bytesChanged(): void {
    void this.decode();
  }

  private async decode(): Promise<void> {
    const ticket = ++this.ticket;
    this.loading = true;
    this.failed = false;
    this.pixels?.release();
    this.pixels = undefined;
    if (!this.bytes || this.bytes.byteLength === 0) {
      this.loading = false;
      this.failed = true;
      return;
    }
    let source: image.ImageSource | undefined;
    try {
      source = image.createImageSource(this.bytes);
      const info = await source.getImageInfo();
      if (ticket !== this.ticket) return;
      const w = info.size.width;
      const h = info.size.height;
      if (w <= 0 || h <= 0 || w * h > 40000000) {
        this.failed = true;
        return;
      }
      const next = await source.createPixelMap({ desiredSize: { width: Math.min(w, 2048), height: Math.min(h, 2048) } });
      if (ticket !== this.ticket) {
        await next.release();
        return;
      }
      this.ratio = w / h;
      this.pixels = next;
    } catch (_) {
      if (ticket === this.ticket) this.failed = true;
    } finally {
      if (source) await source.release();
      if (ticket === this.ticket) this.loading = false;
    }
  }

  build() {
    Column({ space: Tokens.gap }) {
      if (this.canAnnotate && this.pixels) {
        Row() {
          Blank()
          Button(tr('rich_media_image_annotate'), { buttonStyle: ButtonStyleMode.NORMAL })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .constraintSize({ minHeight: Tokens.touch })
            .onClick((): void => {
              this.onAnnotate(this.bytes, this.fileName, this.mime);
            })
            .id('file.image.annotate')
        }
        .width('100%')
      }

      if (this.loading) {
        Column() {
          LoadingProgress().width(Tokens.touch).height(Tokens.touch)
        }
        .layoutWeight(1)
        .width('100%')
        .justifyContent(FlexAlign.Center)
      } else if (this.pixels) {
        Scroll() {
          Image(this.pixels)
            .width('100%')
            .aspectRatio(this.ratio)
            .objectFit(ImageFit.Contain)
            .borderRadius(Tokens.radiusControl)
        }
        .layoutWeight(1)
        .width('100%')
      } else {
        Column({ space: Tokens.gap }) {
          Text(tr('rich_media_image_unavailable'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .layoutWeight(1)
        .width('100%')
        .justifyContent(FlexAlign.Center)
      }
    }
    .width('100%')
    .height('100%')
  }
}

/** Unified file content viewer dispatching CSV/TSV, Jupyter notebooks, audio, HTML, images, markdown, and source text. */
@ComponentV2
export struct RichFileContentView {
  @Require @Param fileName: string;
  @Param filePath: string = '';
  @Param modePlacement: UIPlacementVisibility = 'pinned';
  @Param mime: string = '';
  @Param text: string = '';
  @Param isText: boolean = false;
  @Param bytes: ArrayBuffer | undefined = undefined;
  @Param loadingBytes: boolean = false;
  @Param hasMoreText: boolean = false;
  @Param loadingMoreText: boolean = false;
  @Param truncatedText: boolean = false;
  @Param renderMarkdownForMd: boolean = false;
  @Param hasAnnotateCallback: boolean = false;
  @Param fetchResource: HTMLResourceFetcher = async (_path: string): Promise<Uint8Array | undefined> => undefined;
  @Event onLoadMoreText: () => void = (): void => {};
  @Event onOpenLink: (address: string) => void = (_address: string): void => {};
  @Event onAnnotateImage: (bytes: ArrayBuffer, name: string, mime: string) => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private showSource: boolean = false;

  @Monitor('filePath', 'fileName')
  fileChanged(): void {
    this.showSource = false;
  }

  @Monitor('modePlacement')
  modePlacementChanged(): void {
    if (this.modePlacement === 'hidden') this.showSource = false;
  }

  private kind(): RichFileKind {
    return detectRichFileKind(this.fileName, this.mime, this.isText);
  }

  private supportsModeToggle(kind: RichFileKind): boolean {
    return (kind === 'table' || kind === 'notebook' || kind === 'html') && (this.isText || this.text.length > 0);
  }

  private isMarkdownFile(): boolean {
    return /\.(md|markdown)$/i.test(this.fileName) || this.mime.toLowerCase().includes('markdown');
  }

  @Builder
  private sourceTextView() {
    Column({ space: Tokens.gap }) {
      Scroll() {
        Text(this.text)
          .fontFamily('monospace')
          .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('codeBlock'))
          .maxFontScale(Tokens.typeMaxScale('inlineCode'))
          .lineHeight(Tokens.typeLineHeightVp('codeBlock', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.ink)
          .copyOption(CopyOptions.LocalDevice)
          .width('100%')
          .textAlign(TextAlign.Start)
          .padding(14)
      }
      .layoutWeight(1)
      .width('100%')
      .align(Alignment.TopStart)
      .backgroundColor(Colors.codeCanvas)
      .borderRadius(Tokens.radiusCard)
      .clip(true)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.cardBorder(this.env.dark),
        radius: Tokens.radiusCard
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))

      if (this.hasMoreText) {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(IconActions.symbol('load_more')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('load_more', false)])
        }
        .attributeModifier(ButtonStyles.icon)
        .accessibilityText(tr('load_more'))
        .bindTips(tr('load_more'))
        .onClick((): void => this.onLoadMoreText())
      }
      if (this.truncatedText && !this.hasMoreText) {
        Text(tr('session_tools_truncated'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
      }
    }
    .width('100%')
    .layoutWeight(1)
  }

  build() {
    Column({ space: Tokens.gap }) {
      if (this.supportsModeToggle(this.kind()) && this.modePlacement !== 'hidden') {
        Row() {
          Blank()
          if (this.modePlacement === 'pinned') Button(tr(this.showSource ? 'rich_media_mode_rendered' : 'rich_media_mode_source'),
            { buttonStyle: ButtonStyleMode.NORMAL })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .constraintSize({ minHeight: 34 })
            .onClick((): void => {
              this.showSource = !this.showSource;
            })
            .id('file.viewer.mode_toggle')
          else SecondaryMore({
            items: [secondaryAction('core/files.view-mode', tr(this.showSource ? 'rich_media_mode_rendered' : 'rich_media_mode_source'),
              true, this.filePath)],
            run: (item: SecondaryAction) => {
              if (item.identity === this.filePath && this.modePlacement === 'more' && this.supportsModeToggle(this.kind())) {
                this.showSource = !this.showSource;
              }
            }
          })
        }
        .width('100%')
      }

      if (this.showSource) {
        this.sourceTextView()
      } else if (this.kind() === 'table' && (this.isText || this.text.length > 0)) {
        Column() {
          TableFileView({
            text: this.text,
            fileName: this.fileName,
            hasMore: this.hasMoreText,
            loadingMore: this.loadingMoreText,
            onLoadMore: (): void => this.onLoadMoreText()
          })
        }
        .width('100%')
        .layoutWeight(1)
      } else if (this.kind() === 'notebook' && (this.isText || this.text.length > 0)) {
        Column() {
          NotebookFileView({
            rawJson: this.text,
            onOpenLink: (address: string): void => this.onOpenLink(address)
          })
        }
        .width('100%')
        .layoutWeight(1)
      } else if (this.kind() === 'html' && (this.isText || this.text.length > 0)) {
        Column() {
          HTMLFileView({
            html: this.text,
            dir: parentDirectoryOf(this.filePath || ('/' + this.fileName)),
            fetchResource: this.fetchResource,
            onOpenLink: (address: string): void => this.onOpenLink(address)
          })
        }
        .width('100%')
        .layoutWeight(1)
      } else if (this.kind() === 'audio') {
        if (this.loadingBytes || !this.bytes) {
          Column({ space: Tokens.gap }) {
            LoadingProgress().width(Tokens.touch).height(Tokens.touch)
            Text(tr('rich_media_audio_loading'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
          }
          .layoutWeight(1)
          .width('100%')
          .justifyContent(FlexAlign.Center)
        } else {
          Column() {
            AudioFileView({
              fileName: this.fileName,
              bytes: this.bytes,
              mime: this.mime
            })
          }
          .width('100%')
          .layoutWeight(1)
        }
      } else if (this.kind() === 'image') {
        if (this.loadingBytes || !this.bytes) {
          Column() {
            LoadingProgress().width(Tokens.touch).height(Tokens.touch)
          }
          .layoutWeight(1)
          .width('100%')
          .justifyContent(FlexAlign.Center)
        } else {
          Column() {
            RichImageFileView({
              fileName: this.fileName,
              mime: this.mime,
              bytes: this.bytes,
              canAnnotate: this.hasAnnotateCallback,
              onAnnotate: (bytes: ArrayBuffer, name: string, mime: string): void => {
                this.onAnnotateImage(bytes, name, mime);
              }
            })
          }
          .width('100%')
          .layoutWeight(1)
        }
      } else if (this.isText) {
        if (this.renderMarkdownForMd && this.isMarkdownFile()) {
          Scroll() {
            MarkdownText({
              text: this.text,
              onLink: (address: string): void => this.onOpenLink(address)
            })
          }
          .layoutWeight(1)
          .width('100%')
        } else {
          this.sourceTextView()
        }
      } else {
        Column({ space: Tokens.gap }) {
          Text(tr('session_tools_binary_file'))
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          if (this.mime) {
            Text(this.mime)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
          }
        }
        .layoutWeight(1)
        .width('100%')
        .justifyContent(FlexAlign.Center)
      }
    }
    .width('100%')
    .layoutWeight(1)
  }
}
