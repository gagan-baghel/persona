import { DocumentScanner, DocType, SaveOption } from '@kit.VisionKit';

@ComponentV2
export struct ConversationDocScannerSheet {
  @Event onScanResult: (code: number, uris: string[]) => void = () => {};

  build() {
    Column() {
      DocumentScanner({
        scannerConfig: {
          supportType: [DocType.DOC, DocType.SHEET],
          saveOptions: [SaveOption.PDF, SaveOption.JPG, SaveOption.EXCEL],
          isGallerySupported: true,
          maxShotCount: 10
        },
        onResult: (code: number, _saveType: SaveOption, uris: string[]) => {
          this.onScanResult(code, uris);
        }
      })
    }
    .width('100%')
    .height('100%')
    .id('chat.doc_scanner.sheet')
  }
}
