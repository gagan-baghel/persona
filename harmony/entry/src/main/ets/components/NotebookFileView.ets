import { image } from '@kit.ImageKit';
import { util } from '@kit.ArkTS';
import { webview } from '@kit.ArkWeb';
import { encodeHtmlUtf8Base64, isSandboxInitialLoadUrl } from '../core/AssistantHTMLCard';
import {
  buildNotebookHtmlSnippet,
  foldNotebookOutputLines,
  NotebookCell,
  NotebookDocument,
  NotebookOutput,
  parseNotebook
} from '../core/NotebookFile';
import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { ConversationCodeText } from './ConversationCode';
import { MarkdownText } from './MarkdownText';

@ComponentV2
struct NotebookImageOutput {
  @Require @Param base64: string;
  @Local private pixels: image.PixelMap | undefined = undefined;
  @Local private ratio: number = 1.5;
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

  @Monitor('base64')
  sourceChanged(): void {
    void this.decode();
  }

  private async decode(): Promise<void> {
    const ticket = ++this.ticket;
    this.failed = false;
    this.pixels?.release();
    this.pixels = undefined;
    if (!this.base64) {
      this.failed = true;
      return;
    }
    let source: image.ImageSource | undefined;
    try {
      const bytes = new util.Base64Helper().decodeSync(this.base64);
      if (ticket !== this.ticket) return;
      source = image.createImageSource(bytes.buffer as ArrayBuffer);
      const info = await source.getImageInfo();
      if (ticket !== this.ticket) return;
      const w = info.size.width;
      const h = info.size.height;
      if (w <= 0 || h <= 0 || w * h > 40000000) {
        this.failed = true;
        return;
      }
      const nextPixels = await source.createPixelMap({ desiredSize: { width: Math.min(w, 1600), height: Math.min(h, 1600) } });
      if (ticket !== this.ticket) {
        await nextPixels.release();
        return;
      }
      this.ratio = w / h;
      this.pixels = nextPixels;
    } catch (_) {
      if (ticket === this.ticket) this.failed = true;
    } finally {
      if (source) await source.release();
    }
  }

  build() {
    if (this.pixels) {
      Image(this.pixels)
        .width('100%')
        .aspectRatio(this.ratio)
        .objectFit(ImageFit.Contain)
        .borderRadius(Tokens.radiusControl)
    } else if (this.failed) {
      Text(tr('rich_media_image_unavailable'))
        .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.secondary)
    }
  }
}

@ComponentV2
struct NotebookHtmlOutput {
  @Require @Param html: string;
  @Require @Param plainText: string;
  @Require @Param outputKey: number;
  @Param dark: boolean = false;
  @Local private showText: boolean = false;
  private controller: webview.WebviewController = new webview.WebviewController();
  private attached: boolean = false;
  private allowBlankLoad: boolean = true;
  private docPending: boolean = false;

  aboutToDisappear(): void {
    this.attached = false;
    try {
      this.controller.stop();
    } catch (_) {}
  }

  @Monitor('html', 'dark')
  contentChanged(): void {
    if (this.attached && !this.showText) {
      this.loadSnippet();
    }
  }

  private loadSnippet(): void {
    if (!this.attached) return;
    this.allowBlankLoad = true;
    this.docPending = true;
    try {
      const doc = buildNotebookHtmlSnippet(this.html, this.dark);
      this.controller.loadData(encodeHtmlUtf8Base64(doc), 'text/html', 'base64');
    } catch (_) {
      this.showText = true;
    }
  }

  build() {
    Column({ space: Tokens.fine }) {
      if (this.showText) {
        Scroll() {
          Text(this.plainText)
            .fontFamily('monospace')
            .fontSize(Tokens.typeSize('codeBlock', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('codeBlock'))
            .maxFontScale(Tokens.typeMaxScale('codeBlock'))
            .fontColor(Colors.ink)
            .copyOption(CopyOptions.LocalDevice)
            .padding(Tokens.inset)
        }
        .scrollable(ScrollDirection.Horizontal)
        .width('100%')
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusControl)
      } else {
        Web({ src: '', controller: this.controller, incognitoMode: true })
          .javaScriptAccess(false)
          .fileAccess(false)
          .domStorageAccess(false)
          .databaseAccess(false)
          .geolocationAccess(false)
          .onlineImageAccess(false)
          .blockNetwork(true)
          .multiWindowAccess(false)
          .allowWindowOpenMethod(false)
          .onControllerAttached((): void => {
            this.attached = true;
            this.loadSnippet();
          })
          .onLoadIntercept((event): boolean => {
            if (event.data.isMainFrame() && this.allowBlankLoad && isSandboxInitialLoadUrl(event.data.getRequestUrl())) {
              return false;
            }
            return true;
          })
          .onPageEnd((event): void => {
            const url = (event?.url || '').trim().toLowerCase();
            if (!url || url === 'about:blank') return;
            if (this.docPending) {
              this.docPending = false;
              this.allowBlankLoad = false;
            }
          })
          .onErrorReceive((event): void => {
            if (event.request.isMainFrame()) {
              this.showText = true;
            }
          })
          .width('100%')
          .height(140)
          .borderRadius(Tokens.radiusControl)
          .clip(true)
      }

      Button(tr(this.showText ? 'rich_media_notebook_show_rendered' : 'rich_media_notebook_show_text'),
        { buttonStyle: ButtonStyleMode.TEXTUAL })
        .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .onClick((): void => {
          this.showText = !this.showText;
          if (!this.showText && this.attached) {
            this.loadSnippet();
          }
        })
        .id('file.notebook.html.toggle.' + String(this.outputKey))
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }
}

@ComponentV2
struct NotebookFoldedTextOutput {
  @Require @Param text: string;
  @Require @Param outputKey: number;
  @Param isError: boolean = false;
  @Local private expanded: boolean = false;

  build() {
    Column({ space: Tokens.fine }) {
      Scroll() {
        Text(this.expanded ? this.text : foldNotebookOutputLines(this.text).text)
          .fontFamily('monospace')
          .fontSize(Tokens.typeSize('codeBlock', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('codeBlock'))
          .maxFontScale(Tokens.typeMaxScale('codeBlock'))
          .fontColor(this.isError ? Colors.danger : Colors.ink)
          .copyOption(CopyOptions.LocalDevice)
          .padding(Tokens.inset)
      }
      .scrollable(ScrollDirection.Horizontal)
      .width('100%')
      .backgroundColor(Colors.control)
      .borderRadius(Tokens.radiusControl)

      if (foldNotebookOutputLines(this.text).folded) {
        Button(
          this.expanded
            ? tr('rich_media_notebook_collapse_lines')
            : tr('rich_media_notebook_expand_lines').replace('{1}', String(foldNotebookOutputLines(this.text).totalLines)),
          { buttonStyle: ButtonStyleMode.TEXTUAL }
        )
          .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .onClick((): void => {
            this.expanded = !this.expanded;
          })
          .id('file.notebook.output.expand.' + String(this.outputKey))
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }
}

/** Native Jupyter notebook (.ipynb) viewer rendering markdown, code cells, folded streams, images, HTML tables, and errors. */
@ComponentV2
export struct NotebookFileView {
  @Require @Param rawJson: string;
  @Event onOpenLink: (address: string) => void = (_address: string): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private doc: NotebookDocument | undefined = undefined;
  @Local private parseFailed: boolean = false;

  aboutToAppear(): void {
    this.parseSource();
  }

  @Monitor('rawJson')
  sourceChanged(): void {
    this.parseSource();
  }

  private parseSource(): void {
    try {
      this.doc = parseNotebook(this.rawJson);
      this.parseFailed = false;
    } catch (_) {
      this.doc = undefined;
      this.parseFailed = true;
    }
  }

  private outputOrdinal(cellIndex: number, outputIndex: number): number {
    return cellIndex * 100 + outputIndex;
  }

  @Builder
  private renderOutput(output: NotebookOutput, outputKey: number) {
    if (output.kind === 'stream') {
      NotebookFoldedTextOutput({
        text: output.text,
        outputKey: outputKey,
        isError: output.streamName === 'stderr'
      })
    } else if (output.kind === 'text') {
      NotebookFoldedTextOutput({
        text: output.text,
        outputKey: outputKey,
        isError: false
      })
    } else if (output.kind === 'html') {
      NotebookHtmlOutput({
        html: output.html,
        plainText: output.plainText,
        outputKey: outputKey,
        dark: this.env.dark
      })
    } else if (output.kind === 'image') {
      NotebookImageOutput({ base64: output.base64 })
    } else if (output.kind === 'error') {
      Column({ space: Tokens.fine }) {
        Text(output.errorValue ? output.errorName + ': ' + output.errorValue : output.errorName)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.danger)
          .width('100%')
        if (output.traceback) {
          NotebookFoldedTextOutput({
            text: output.traceback,
            outputKey: outputKey,
            isError: true
          })
        }
      }
      .width('100%')
      .padding(Tokens.inset)
      .backgroundColor(Colors.dangerWash)
      .borderRadius(Tokens.radiusControl)
    }
  }

  build() {
    Column({ space: Tokens.gap }) {
      if (this.parseFailed || !this.doc) {
        Column({ space: Tokens.gap }) {
          Text(tr('rich_media_notebook_invalid'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .width('100%')
          Scroll() {
            Text(this.rawJson)
              .fontFamily('monospace')
              .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('codeBlock'))
              .maxFontScale(Tokens.typeMaxScale('codeBlock'))
              .fontColor(Colors.ink)
              .copyOption(CopyOptions.LocalDevice)
              .padding(Tokens.inset)
          }
          .layoutWeight(1)
          .width('100%')
          .backgroundColor(Colors.codeCanvas)
          .borderRadius(Tokens.radiusControl)
        }
        .width('100%')
        .layoutWeight(1)
      } else {
        List({ space: Tokens.page }) {
          ForEach(this.doc.cells, (cell: NotebookCell) => {
            ListItem() {
              Column({ space: Tokens.gap }) {
                if (cell.kind === 'markdown') {
                  MarkdownText({
                    text: cell.source,
                    onLink: (address: string): void => this.onOpenLink(address)
                  })
                } else if (cell.kind === 'raw') {
                  Text(cell.source)
                    .fontFamily('monospace')
                    .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('codeBlock'))
                    .maxFontScale(Tokens.typeMaxScale('codeBlock'))
                    .fontColor(Colors.secondary)
                    .copyOption(CopyOptions.LocalDevice)
                    .width('100%')
                } else {
                  Text(tr('rich_media_notebook_input').replace('{1}', cell.executionCount !== undefined ? String(cell.executionCount) : ' '))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontFeature(Tokens.tabularNumerals)
                    .fontColor(Colors.secondary)
                    .width('100%')

                  Column() {
                    ConversationCodeText({
                      code: cell.source,
                      language: this.doc ? this.doc.language : 'python'
                    })
                  }
                  .width('100%')
                  .padding(Tokens.inset)
                  .backgroundColor(Colors.codeCanvas)
                  .borderRadius(Tokens.radiusControl)

                  ForEach(cell.outputs, (output: NotebookOutput, outputIndex: number) => {
                    this.renderOutput(output, this.outputOrdinal(cell.id, outputIndex))
                  }, (_output: NotebookOutput, outputIndex: number) => String(cell.id) + ':' + String(outputIndex))
                }
              }
              .width('100%')
              .alignItems(HorizontalAlign.Start)
              .id('file.notebook.cell.' + String(cell.id))
            }
          }, (cell: NotebookCell) => String(cell.id) + ':' + cell.kind)
        }
        .width('100%')
        .layoutWeight(1)
      }
    }
    .width('100%')
    .height('100%')
    .id('file.notebook.root')
  }
}
