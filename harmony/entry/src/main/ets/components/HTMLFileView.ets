import { webview } from '@kit.ArkWeb';
import {
  encodeHtmlUtf8Base64,
  isAllowedSandboxSubresourceUrl,
  isSandboxInitialLoadUrl
} from '../core/AssistantHTMLCard';
import {
  HTMLInlineResult,
  HTMLResourceFetcher,
  inlineHTMLFileResources,
  wrapIsolatedHTMLFile
} from '../core/HTMLFileResources';
import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/** Isolated local/remote HTML file preview with sibling resource inlining and off-by-default scripts & network. */
@ComponentV2
export struct HTMLFileView {
  @Require @Param html: string;
  @Require @Param dir: string;
  @Require @Param fetchResource: HTMLResourceFetcher;
  @Event onOpenLink: (address: string) => void = (_address: string): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private scriptsEnabled: boolean = false;
  @Local private networkEnabled: boolean = false;
  @Local private inlined: HTMLInlineResult | undefined = undefined;
  @Local private webGeneration: number = 0;

  private controller: webview.WebviewController = new webview.WebviewController();
  private attached: boolean = false;
  private allowBlankLoad: boolean = true;
  private docPending: boolean = false;
  private ticket: number = 0;

  aboutToAppear(): void {
    void this.prepareHTML();
  }

  aboutToDisappear(): void {
    this.ticket++;
    this.attached = false;
    try {
      this.controller.stop();
    } catch (_) {}
  }

  @Monitor('html', 'dir')
  sourceChanged(): void {
    void this.prepareHTML();
  }

  @Monitor('env.dark')
  themeChanged(): void {
    this.webGeneration++;
    this.loadDocument();
  }

  private async prepareHTML(): Promise<void> {
    const ticket = ++this.ticket;
    this.inlined = undefined;
    try {
      const result = await inlineHTMLFileResources(this.html, this.dir, this.fetchResource);
      if (ticket !== this.ticket) return;
      this.inlined = result;
      this.webGeneration++;
      this.loadDocument();
    } catch (_) {
      if (ticket !== this.ticket) return;
      this.inlined = { html: this.html, loaded: 0, missing: 0 };
      this.webGeneration++;
      this.loadDocument();
    }
  }

  private loadDocument(): void {
    if (!this.attached || !this.inlined) return;
    this.allowBlankLoad = true;
    this.docPending = true;
    const doc = wrapIsolatedHTMLFile(this.inlined.html, this.scriptsEnabled, this.networkEnabled, this.env.dark);
    try {
      this.controller.loadData(encodeHtmlUtf8Base64(doc), 'text/html', 'base64');
    } catch (_) {}
  }

  private statusText(): string {
    let base = tr('rich_media_html_isolated');
    if (this.scriptsEnabled && this.networkEnabled) base = tr('rich_media_html_both_on');
    else if (this.scriptsEnabled) base = tr('rich_media_html_scripts_on');
    else if (this.networkEnabled) base = tr('rich_media_html_network_on');

    const res = this.inlined;
    if (!res || res.loaded + res.missing === 0) return base;
    if (res.missing > 0) {
      return tr('rich_media_html_siblings_missing')
        .replace('{1}', base)
        .replace('{2}', String(res.loaded))
        .replace('{3}', String(res.missing));
    }
    return tr('rich_media_html_siblings_loaded')
      .replace('{1}', base)
      .replace('{2}', String(res.loaded));
  }

  private handleInterceptRequest(reqUrl: string): WebResourceResponse {
    if (this.networkEnabled || isAllowedSandboxSubresourceUrl(reqUrl)) {
      const pass: WebResourceResponse | null = null;
      return pass!;
    }
    const blocked = new WebResourceResponse();
    blocked.setResponseCode(403);
    blocked.setReasonMessage('Forbidden');
    blocked.setResponseData('');
    blocked.setResponseEncoding('utf-8');
    blocked.setResponseMimeType('text/plain');
    blocked.setResponseIsReady(true);
    return blocked;
  }

  private handleLoadIntercept(reqUrl: string, isMainFrame: boolean): boolean {
    if (isMainFrame && this.allowBlankLoad && isSandboxInitialLoadUrl(reqUrl)) {
      return false;
    }
    const lower = reqUrl.toLowerCase();
    if (lower.startsWith('http://') || lower.startsWith('https://') || lower.startsWith('persona://')) {
      this.onOpenLink(reqUrl);
      return true;
    }
    return true;
  }

  build() {
    Column({ space: Tokens.gap }) {
      Row({ space: Tokens.gap }) {
        Text(this.statusText())
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(this.scriptsEnabled || this.networkEnabled ? Colors.working : Colors.secondary)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
          .id('file.html.status')

        Button(tr('rich_media_html_scripts_label'), {
          buttonStyle: this.scriptsEnabled ? ButtonStyleMode.EMPHASIZED : ButtonStyleMode.NORMAL
        })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .constraintSize({ minHeight: 34 })
          .onClick((): void => {
            this.scriptsEnabled = !this.scriptsEnabled;
            this.attached = false;
            this.webGeneration++;
          })
          .id('file.html.scripts')

        Button(tr('rich_media_html_network_label'), {
          buttonStyle: this.networkEnabled ? ButtonStyleMode.EMPHASIZED : ButtonStyleMode.NORMAL
        })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .constraintSize({ minHeight: 34 })
          .onClick((): void => {
            this.networkEnabled = !this.networkEnabled;
            this.attached = false;
            this.webGeneration++;
          })
          .id('file.html.network')
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (!this.inlined) {
        Column() {
          LoadingProgress().width(Tokens.touch).height(Tokens.touch)
        }
        .layoutWeight(1)
        .width('100%')
        .justifyContent(FlexAlign.Center)
      } else {
        ForEach([this.webGeneration], (_gen: number) => {
          Web({ src: '', controller: this.controller, incognitoMode: true })
            .javaScriptAccess(this.scriptsEnabled)
            .fileAccess(false)
            .domStorageAccess(false)
            .databaseAccess(false)
            .geolocationAccess(false)
            .imageAccess(true)
            // ArkWeb suppresses inlined data:image/* siblings when onlineImageAccess is false;
            // remote HTTP/HTTPS fetches stay blocked by blockNetwork, CSP, and onInterceptRequest.
            .onlineImageAccess(true)
            .blockNetwork(!this.networkEnabled)
            .multiWindowAccess(false)
            .allowWindowOpenMethod(false)
            .onControllerAttached((): void => {
              this.attached = true;
              this.loadDocument();
            })
            .onLoadIntercept((event): boolean => {
              return this.handleLoadIntercept(event.data.getRequestUrl(), event.data.isMainFrame());
            })
            .onPageEnd((event): void => {
              const url = (event?.url || '').trim().toLowerCase();
              if (!url || url === 'about:blank') return;
              if (this.docPending) {
                this.docPending = false;
                this.allowBlankLoad = false;
              }
            })
            .onInterceptRequest((event): WebResourceResponse => {
              return this.handleInterceptRequest(event.request.getRequestUrl());
            })
            .onAlert((event): boolean => {
              event.result.handleCancel();
              return true;
            })
            .onConfirm((event): boolean => {
              event.result.handleCancel();
              return true;
            })
            .onPrompt((event): boolean => {
              event.result.handleCancel();
              return true;
            })
            .onPermissionRequest((event): void => {
              event.request.deny();
            })
            .width('100%')
            .layoutWeight(1)
            .borderRadius(Tokens.radiusControl)
            .clip(true)
            .id('file.html.web')
        }, (gen: number) => String(gen))
      }
    }
    .width('100%')
    .height('100%')
    .id('file.html.root')
  }
}
