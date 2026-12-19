import { IconActions } from '../design/IconActions';
import { ButtonStyles } from '../design/Controls';
import { webview } from '@kit.ArkWeb';
import { readerLink, readerHost } from '../platform/ReaderLink';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct LinkReader {
  @Require @Param address: string;
  @Event onHost: (host: string) => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private paneWidth: number = 0;
  @Local loading: boolean = true;
  @Local failed: boolean = false;
  @Local progress: number = 0;
  @Local backward: boolean = false;
  private controller: webview.WebviewController = new webview.WebviewController();
  private attached: boolean = false;
  private loadedAddress: string = '';
  private timeout: number = -1;
  private isCompact(): boolean { return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth); }
  @Monitor('address') addressChanged(): void { this.loadAddress(); }
  private clearTimeout(): void { if (this.timeout !== -1) clearTimeout(this.timeout); this.timeout = -1; }
  private armTimeout(): void {
    this.clearTimeout(); this.timeout = setTimeout(() => { this.timeout = -1; this.loading = false; this.failed = true; try { this.controller.stop(); } catch (_) {} }, 30000);
  }
  private loadAddress(): void {
    const address = readerLink(this.address);
    if (!this.attached || !address || address === this.loadedAddress) return;
    this.loadedAddress = address; this.loading = true; this.failed = false; this.armTimeout();
    try { this.controller.loadUrl(address); } catch (_) { this.loading = false; this.failed = true; this.clearTimeout(); }
  }
  aboutToDisappear(): void { this.clearTimeout(); this.attached = false; try { this.controller.stop(); } catch (_) {} }
  build() {
    Column() {
      if (this.loading) Progress({ value: this.progress, total: 100, type: ProgressType.Linear }).width('100%')
      if (this.backward || this.failed) {
        Row({ space: Tokens.gap }) {
          if (this.backward) Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('back')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('back', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('back')).bindTips(tr('back')).onClick(() => this.controller.backward())
          if (this.failed) {
            Text(tr('connection_failed'))
              .fontSize(Tokens.typeSize('secondary', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
              .fontColor($r('sys.color.font_secondary'))
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
            Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('retry')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('retry', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('retry')).bindTips(tr('retry')).onClick(() => { this.failed = false; this.controller.refresh(); })
          }
        }.padding(Tokens.inset).width('100%').constraintSize({ minHeight: Tokens.touch }).alignItems(VerticalAlign.Center)
      }
      if (readerLink(this.address)) {
      Web({ src: readerLink(this.address), controller: this.controller, incognitoMode: true })
        .javaScriptAccess(true).fileAccess(false).domStorageAccess(false)
        .onControllerAttached(() => { this.attached = true; this.loadedAddress = readerLink(this.address); })
        .onLoadIntercept((event) => !readerLink(event.data.getRequestUrl()))
        .onPermissionRequest((event) => event.request.deny())
        .onSslErrorEventReceive((event) => { event.handler.handleCancel(); this.loading = false; this.failed = true; this.clearTimeout(); })
        .onProgressChange((event) => this.progress = event.newProgress)
        .onPageBegin((event) => { this.progress = 0; this.loading = true; this.failed = false; this.armTimeout(); const host = readerHost(event.url); if (host) this.onHost(host); })
        .onPageEnd(() => { this.clearTimeout(); this.loading = false; this.backward = this.controller.accessBackward(); })
        .onErrorReceive((event) => { if (event.request.isMainFrame()) { this.clearTimeout(); this.loading = false; this.failed = true; } })
        .width('100%').layoutWeight(1)
      }
    }.width('100%').height('100%')
      .onAreaChange((_old: Area, area: Area) => {
        const w = Number(area.width);
        if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) this.paneWidth = w;
      })
  }
}
