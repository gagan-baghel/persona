import { LengthMetrics } from '@kit.ArkUI';
import { pasteboard } from '@kit.BasicServicesKit';
import { image } from '@kit.ImageKit';
import { visionImageAnalyzer } from '@kit.VisionKit';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { NativeVisionTools } from '../platform/NativeVisionTools';

@ComponentV2
export struct NativeImageInspectorSheet {
  @Require @Param pixelMap: image.PixelMap;
  @Param ratio: number = 1;
  @Param canEdit: boolean = false;
  @Param showGalleryAction: boolean = false;
  @Event onClose: () => void = () => {};
  @Event onOpenGallery: () => void = () => {};
  @Event onEdit: () => void = () => {};
  @Event onAskPersona: (text: string) => void = (_text: string) => {};
  @Event onQuote: (text: string) => void = (_text: string) => {};
  @Event onCreateTodo: (text: string) => Promise<void> = async (_text: string): Promise<void> => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private analyzerSupported: boolean = false;
  @Local private ocrSupported: boolean = false;
  @Local private ocrBusy: boolean = false;
  @Local private todoBusy: boolean = false;
  @Local private extractedText: string = '';
  @Local private zoomScale: number = 1;
  @Local private pinchBaseScale: number = 1;

  private aiController: visionImageAnalyzer.VisionImageAnalyzerController | undefined = undefined;
  private mounted: boolean = false;

  aboutToAppear(): void {
    this.mounted = true;
    this.ocrSupported = NativeVisionTools.isOcrSupported();
    this.analyzerSupported = NativeVisionTools.isImageAnalyzerSupported();
    if (this.analyzerSupported) {
      try {
        const controller = new visionImageAnalyzer.VisionImageAnalyzerController();
        controller.setCustomTextMenuItems([
          {
            value: tr('knowledge_ask_persona'),
            action: (selected: string | visionImageAnalyzer.Subject[]) => {
              const text = this.extractSelectionText(selected);
              if (text) {
                Haptics.tap();
                this.onAskPersona(text);
                this.onClose();
              }
            }
          },
          {
            value: tr('chat_lift_quote'),
            action: (selected: string | visionImageAnalyzer.Subject[]) => {
              const text = this.extractSelectionText(selected);
              if (text) {
                Haptics.tap();
                this.onQuote(text);
                this.onClose();
              }
            }
          },
          {
            value: tr('create_todo'),
            action: (selected: string | visionImageAnalyzer.Subject[]) => {
              const text = this.extractSelectionText(selected);
              if (text) {
                Haptics.tap();
                void this.triggerCreateTodo(text);
              }
            }
          }
        ]);
        controller.setAIButtonVisibility(true);
        controller.on('analyzerFailed', () => {
          if (this.mounted) {
            this.analyzerSupported = false;
          }
        });
        this.aiController = controller;
      } catch (_) {
        this.aiController = undefined;
        this.analyzerSupported = false;
      }
    }
  }

  aboutToDisappear(): void {
    this.mounted = false;
    if (this.aiController) {
      try { this.aiController.off('analyzerFailed'); } catch (_) {}
      try { this.aiController.off('selectedTextChange'); } catch (_) {}
      this.aiController = undefined;
    }
  }

  private extractSelectionText(selected: string | visionImageAnalyzer.Subject[]): string {
    if (typeof selected === 'string') return selected.trim();
    return '';
  }

  private async triggerCreateTodo(text: string): Promise<void> {
    const clean = (text || '').trim();
    if (!clean || this.todoBusy) return;
    this.todoBusy = true;
    try {
      await this.onCreateTodo(clean);
    } finally {
      if (this.mounted) {
        this.todoBusy = false;
      }
    }
  }

  private async runOcr(): Promise<void> {
    if (!this.ocrSupported || this.ocrBusy) return;
    this.ocrBusy = true;
    try {
      const recognized = await NativeVisionTools.recognizeTextFromPixelMap(this.pixelMap);
      if (!this.mounted) return;
      if (!recognized) {
        toastCenter.show(tr('image_inspector_no_text'));
        return;
      }
      Haptics.success();
      this.extractedText = recognized;
    } catch (_) {
      if (this.mounted) toastCenter.show(tr('vision_unavailable'));
    } finally {
      if (this.mounted) this.ocrBusy = false;
    }
  }

  private copyExtracted(): void {
    if (!this.extractedText) return;
    try {
      const board = pasteboard.getSystemPasteboard();
      const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, this.extractedText);
      void board.setData(data).then(() => {
        if (!this.mounted) return;
        Haptics.success();
        toastCenter.show(tr('copied'));
      }, () => {
        if (!this.mounted) return;
        toastCenter.error(tr('failed'));
      });
    } catch (_) {
      if (this.mounted) toastCenter.error(tr('failed'));
    }
  }

  @Builder imageCanvas() {
    if (this.aiController && this.analyzerSupported) {
      Image(this.pixelMap, {
        types: [
          ImageAnalyzerType.TEXT,
          ImageAnalyzerType.SUBJECT,
          ImageAnalyzerType.OBJECT_LOOKUP
        ],
        aiController: this.aiController
      })
        .enableAnalyzer(true)
        .width('100%')
        .aspectRatio(this.ratio > 0 ? this.ratio : 1)
        .objectFit(ImageFit.Contain)
        .scale({ x: this.zoomScale, y: this.zoomScale })
    } else {
      Image(this.pixelMap)
        .width('100%')
        .aspectRatio(this.ratio > 0 ? this.ratio : 1)
        .objectFit(ImageFit.Contain)
        .scale({ x: this.zoomScale, y: this.zoomScale })
    }
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('image_inspector_title'),
        closeIdentity: 'image.inspector.close',
        trailingLabel: this.showGalleryAction ? tr('photos') : '',
        trailingIdentity: 'image.inspector.gallery',
        showDivider: true,
        onClose: () => this.onClose(),
        onTrailing: () => {
          this.onClose();
          this.onOpenGallery();
        }
      })

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          Column() {
            this.imageCanvas()
          }
          .width('100%')
          .clip(true)
          .borderRadius(Tokens.radiusCard)
          .backgroundColor(Colors.sheetCard)
          .border({
            width: PhoneStyle.surfaceEdgeWidth(0.5),
            color: PhoneStyle.cardBorder(this.env.dark),
            radius: Tokens.radiusCard
          })
          .gesture(
            GestureGroup(GestureMode.Parallel,
              TapGesture({ count: 2 }).onAction(() => {
                Haptics.selection();
                this.zoomScale = this.zoomScale > 1.05 ? 1 : 2.2;
              }),
              PinchGesture({ fingers: 2 }).onActionStart(() => {
                this.pinchBaseScale = this.zoomScale;
              }).onActionUpdate((event: GestureEvent) => {
                const next = Math.max(1, Math.min(4, this.pinchBaseScale * event.scale));
                this.zoomScale = next;
              })
            )
          )
          .id('image.inspector.canvas')

          if (this.extractedText) {
            Column({ space: Tokens.spaceS }) {
              Text(this.extractedText)
                .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyReading'))
                .maxFontScale(Tokens.typeMaxScale('bodyReading'))
                .lineHeight(Tokens.typeLineHeightVp('bodyReading', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.ink)
                .copyOption(CopyOptions.LocalDevice)
                .width('100%')
                .id('image.inspector.ocr.text')

              Flex({
                wrap: FlexWrap.Wrap,
                alignItems: ItemAlign.Center,
                alignContent: FlexAlign.Center,
                space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) }
              }) {
                Button(tr('knowledge_ask_persona'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
                  .fontColor(Colors.onAction)
                  .backgroundColor(Colors.action)
                  .onClick(() => {
                    Haptics.tap();
                    this.onAskPersona(this.extractedText);
                    this.onClose();
                  })
                  .id('image.inspector.ocr.ask')

                Button(tr('chat_lift_quote'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
                  .fontColor(Colors.ink)
                  .backgroundColor(Colors.control)
                  .onClick(() => {
                    Haptics.tap();
                    this.onQuote(this.extractedText);
                    this.onClose();
                  })
                  .id('image.inspector.ocr.quote')

                Button(tr('create_todo'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
                  .fontColor(Colors.ink)
                  .backgroundColor(Colors.control)
                  .enabled(!this.todoBusy)
                  .onClick(() => {
                    Haptics.tap();
                    void this.triggerCreateTodo(this.extractedText);
                  })
                  .id('image.inspector.ocr.todo')

                Button({ type: ButtonType.Circle }) {
                  SymbolGlyph(IconActions.symbol('copy')).fontSize(Tokens.cappedFontVp('buttonSecondary', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.ink])
                }
                .width(Tokens.controlBar)
                .height(Tokens.controlBar)
                .backgroundColor(Colors.control)
                .accessibilityText(tr('copy'))
                .onClick(() => this.copyExtracted())
                .id('image.inspector.ocr.copy')
              }
              .width('100%')
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.sheetCard)
            .borderRadius(Tokens.radiusCard)
            .border({
              width: PhoneStyle.surfaceEdgeWidth(0.5),
              color: PhoneStyle.cardBorder(this.env.dark),
              radius: Tokens.radiusCard
            })
          }

          Row({ space: Tokens.spaceS }) {
            if (this.ocrSupported) {
              Button({ type: ButtonType.Capsule }) {
                Row({ space: Tokens.spaceXs }) {
                  if (this.ocrBusy) {
                    LoadingProgress().width(16).height(16).color(Colors.onAction)
                  } else {
                    SymbolGlyph(Symbols.document).fontSize(Tokens.cappedFontVp('buttonSecondary', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.onAction])
                  }
                  Text(tr('image_inspector_ocr'))
                    .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.onAction)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                }
              }
              .layoutWeight(1)
              .constraintSize({ minHeight: Tokens.controlBar })
              .backgroundColor(Colors.action)
              .enabled(!this.ocrBusy)
              .onClick(() => { void this.runOcr(); })
              .id('image.inspector.ocr')
            }

            if (this.canEdit) {
              Button(tr('edit'), { type: ButtonType.Capsule })
                .layoutWeight(1)
                .constraintSize({ minHeight: Tokens.controlBar })
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .backgroundColor(Colors.control)
                .onClick(() => {
                  Haptics.tap();
                  this.onClose();
                  this.onEdit();
                })
                .id('image.inspector.edit')
            }
          }
          .width('100%')
        }
        .width('100%')
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceXl })
      }
      .width('100%')
      .layoutWeight(1)
      .scrollBar(BarState.Auto)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('image.inspector.sheet')
  }
}
