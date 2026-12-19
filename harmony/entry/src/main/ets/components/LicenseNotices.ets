import { webview } from '@kit.ArkWeb';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct LicenseNotices {
  private controller: webview.WebviewController = new webview.WebviewController();
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Web({ src: $rawfile('native-ssh-licenses.html'), controller: this.controller })
      .javaScriptAccess(false)
      .domStorageAccess(false)
      .fileAccess(false)
      .textZoomRatio(Math.round(Math.max(0.85, Math.min(3.0, this.env.fontScale)) * 100))
      .width('100%').height('100%')
  }
}
