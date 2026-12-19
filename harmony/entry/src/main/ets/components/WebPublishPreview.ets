import { webview } from '@kit.ArkWeb';
import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';

/** A short-lived, validated preview on the dedicated publishing origin. Keep it separate
 * from the signed-in client. A page load never controls the publish action. */
@ComponentV2
export struct WebPublishPreview {
  @Require @Param address: string;
  @Local private failed: boolean = false;
  @Local private loading: boolean = true;
  private controller: webview.WebviewController = new webview.WebviewController();
  private timer: number = -1;

  private stopWaiting(): void {
    if (this.timer !== -1) clearTimeout(this.timer);
    this.timer = -1;
  }

  private unavailable(): void {
    this.stopWaiting();
    this.failed = true;
  }

  aboutToAppear(): void {
    this.timer = setTimeout(() => this.unavailable(), 12000);
  }

  aboutToDisappear(): void { this.stopWaiting(); }

  build() {
    Stack() {
      if (this.failed) {
        Text(tr('web_publish_preview_failed')).fontSize(Tokens.caption)
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary).padding(Tokens.inset).id('web_publish.preview.error')
      } else {
        Web({ src: this.address, controller: this.controller, incognitoMode: true })
          .javaScriptAccess(false).fileAccess(false).domStorageAccess(false).databaseAccess(false)
          .geolocationAccess(false).multiWindowAccess(false).allowWindowOpenMethod(false)
          .onPermissionRequest((event) => event.request.deny())
          .onLoadIntercept((event): boolean => event.data.isMainFrame() && event.data.getRequestUrl() !== this.address)
          .onSslErrorEventReceive((event) => { event.handler.handleCancel(); this.unavailable(); })
          .onErrorReceive((event) => { if (event.request.isMainFrame()) this.unavailable(); })
          .onHttpErrorReceive((event) => { if (event.request.isMainFrame()) this.unavailable(); })
          .onPageEnd(() => { this.stopWaiting(); this.loading = false; })
          .width('100%').height('100%').id('web_publish.preview.web')
        if (this.loading) {
          LoadingProgress().width(28).height(28)
        }
      }
    }.width('100%').height(188).backgroundColor(Colors.control).borderRadius(Tokens.radiusControl).clip(true)
  }
}
