import { webview } from '@kit.ArkWeb';
import { util } from '@kit.ArkTS';
import {
  buildSandboxedHTMLDocument,
  clampHTMLCardHeight,
  encodeHtmlUtf8Base64,
  HTMLCardActionState,
  HTMLCardRequest,
  HTMLExecutionBudget,
  isAllowedSandboxSubresourceUrl,
  isSandboxInitialLoadUrl,
  parseHTMLCardBridgeMessage,
  parseHTMLCardDisplayModeMessage,
  parseHTMLCardResizeMessage,
  resolveHTMLCardThemeTokens,
  themeTokensToRecord
} from '../core/AssistantHTMLCard';
import type { HTMLCardDisplayMode, HTMLCardThemeTokens } from '../core/AssistantHTMLCard';
import {
  McpAppsHostBridge,
  StreamingHTMLMorphBuffer
} from '../core/McpAppsBridge';
import type { JsonRpcNotification, JsonRpcResponse, McpAppsHostContext } from '../core/McpAppsBridge';
import type { ExtensionPresentation } from '../core/ExtensionPresentation';
import type { ExtensionViewRecord } from '../core/ExtensionViewTree';
import { assistantViewOpenTarget } from '../models/AssistantView';
import { Wire } from '../models/Wire';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

class HTMLCardBridgeHost {
  private readonly onPost: (rawJson: string) => void;

  constructor(onPost: (rawJson: string) => void) {
    this.onPost = onPost;
  }

  post(rawJson: string): void {
    this.onPost(rawJson);
  }
}

/** Sandboxed HTML card renderer for AssistantViewModel with strict isolation, `--p-*` theming, adaptive height, and SEP-1865 bridge. */
@ComponentV2
export struct AssistantHTMLCard {
  @Require @Param model: ExtensionPresentation;
  @Require @Param item: ExtensionViewRecord;
  @Require @Param componentKey: string;
  @Param active: boolean = true;
  @Param autoRun: boolean = true;
  @Event onOpenLink: (address: string) => void = (_address: string): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private onScreen: boolean = false;
  @Local private stopped: boolean = false;
  @Local private running: boolean = false;
  @Local private expanded: boolean = false;
  @Local private budgetOwned: boolean = false;
  @Local private webEpoch: number = 0;
  @Local private adaptiveHeight: number | undefined = undefined;
  @Local private containerWidth: number = 360;

  private inlineController: webview.WebviewController = new webview.WebviewController();
  private modalController: webview.WebviewController = new webview.WebviewController();
  private inlineAttached: boolean = false;
  private modalAttached: boolean = false;
  private allowInlineBlankLoad: boolean = true;
  private allowModalBlankLoad: boolean = true;
  private inlineDocPending: boolean = false;
  private modalDocPending: boolean = false;
  private instanceNonce: string = '';
  private loadedSignature: string = '';
  private loadedHtmlSource: string = '';
  private executionOwner: string = util.generateRandomUUID();
  private actionState: HTMLCardActionState = new HTMLCardActionState();
  private mcpBridge: McpAppsHostBridge | undefined = undefined;
  private morphBuffer: StreamingHTMLMorphBuffer = new StreamingHTMLMorphBuffer();
  private unsubscribeBudget: (() => void) | undefined = undefined;
  private readonly bridgeProxy: HTMLCardBridgeHost = new HTMLCardBridgeHost((rawJson: string): void => {
    this.handleBridgePost(rawJson);
  });

  aboutToAppear(): void {
    this.unsubscribeBudget = HTMLExecutionBudget.shared.subscribe(() => {
      this.syncBudget();
    });
    this.syncBudget();
  }

  aboutToDisappear(): void {
    this.unsubscribeBudget?.();
    this.unsubscribeBudget = undefined;
    this.teardownExecution();
  }

  private isExecutionEnabled(): boolean {
    return this.model.htmlExecutionEnabled === true && this.model.visualAnswersDensity !== 'text_only';
  }

  private isDenoised(): boolean {
    return this.model.intelligentUIV1 === true;
  }

  private isBridgeEnabled(): boolean {
    return this.model.htmlBridgeEnabled === true && !!Wire.text(this.item, 'key');
  }

  private isAnswered(): boolean {
    return this.model.htmlAnswered === true;
  }

  private htmlSource(): string {
    return Wire.text(this.item, 'html');
  }

  private cardTitle(): string {
    return Wire.text(this.item, 'title');
  }

  private cardHeight(): number {
    if (this.adaptiveHeight !== undefined) return this.adaptiveHeight;
    const raw = this.item['height'];
    return clampHTMLCardHeight(typeof raw === 'number' ? raw as number : undefined);
  }

  private fallbackText(): string {
    return Wire.text(this.item, 'fallback') || this.model.htmlFallbackText || '';
  }

  private currentThemeTokens(): HTMLCardThemeTokens {
    return resolveHTMLCardThemeTokens(this.env.dark, {
      styleId: Colors.styleID,
      accentId: 'style',
      stylePage: Colors.stylePage,
      styleCard: Colors.styleCard,
      styleEdge: Colors.styleEdge,
      interfaceAccent: Colors.hasCustomAccent ? Colors.interfaceAccent : undefined
    });
  }

  private currentHostContext(): McpAppsHostContext {
    const mode: HTMLCardDisplayMode = this.expanded ? 'fullscreen' : 'inline';
    return {
      dark: this.env.dark,
      theme: this.currentThemeTokens(),
      locale: 'en-US',
      containerWidth: this.containerWidth,
      displayMode: mode,
      availableDisplayModes: ['inline', 'fullscreen']
    };
  }

  private isEligible(): boolean {
    return (
      this.isExecutionEnabled() &&
      this.active &&
      this.env.foreground &&
      this.onScreen &&
      (this.running || (this.autoRun && !this.stopped))
    );
  }

  private isExecuting(): boolean {
    return this.isEligible() && this.budgetOwned && HTMLExecutionBudget.shared.has(this.executionOwner);
  }

  private syncBudget(): void {
    const eligible = this.isEligible();
    if (eligible) {
      const acquired = HTMLExecutionBudget.shared.acquire(this.executionOwner);
      if (this.budgetOwned !== acquired) {
        this.budgetOwned = acquired;
        if (!acquired) {
          this.resetWebControllers();
        }
      }
    } else {
      if (this.budgetOwned || HTMLExecutionBudget.shared.has(this.executionOwner)) {
        this.teardownControllersOnly();
        HTMLExecutionBudget.shared.release(this.executionOwner);
      }
      this.budgetOwned = false;
    }
  }

  private teardownControllersOnly(): void {
    this.actionState.dismiss();
    this.instanceNonce = '';
    this.loadedSignature = '';
    this.loadedHtmlSource = '';
    this.adaptiveHeight = undefined;
    this.mcpBridge = undefined;
    this.morphBuffer.reset();
    this.resetControllerToBlank(this.inlineController, true);
    this.resetControllerToBlank(this.modalController, false);
  }

  private teardownExecution(): void {
    this.onScreen = false;
    this.running = false;
    this.expanded = false;
    this.teardownControllersOnly();
    this.budgetOwned = false;
    HTMLExecutionBudget.shared.release(this.executionOwner);
  }

  private resetWebControllers(): void {
    this.actionState.dismiss();
    this.instanceNonce = '';
    this.loadedSignature = '';
    this.loadedHtmlSource = '';
    this.adaptiveHeight = undefined;
    this.mcpBridge = undefined;
    this.morphBuffer.reset();
    this.resetControllerToBlank(this.inlineController, true);
    this.resetControllerToBlank(this.modalController, false);
  }

  private resetControllerToBlank(controller: webview.WebviewController, inline: boolean): void {
    const attached = inline ? this.inlineAttached : this.modalAttached;
    if (!attached) return;
    if (inline) {
      this.allowInlineBlankLoad = true;
      this.inlineDocPending = false;
    } else {
      this.allowModalBlankLoad = true;
      this.modalDocPending = false;
    }
    try {
      controller.stop();
      controller.loadUrl('about:blank');
    } catch (_) {}
  }

  private stopExecution(): void {
    this.running = false;
    this.stopped = true;
    this.expanded = false;
    this.syncBudget();
  }

  private startExecution(): void {
    this.stopped = false;
    this.running = true;
    this.actionState.restart();
    this.loadedSignature = '';
    this.loadedHtmlSource = '';
    this.adaptiveHeight = undefined;
    this.webEpoch++;
    this.syncBudget();
  }

  private activeController(): webview.WebviewController {
    return this.expanded ? this.modalController : this.inlineController;
  }

  private activeControllerAttached(): boolean {
    return this.expanded ? this.modalAttached : this.inlineAttached;
  }

  private pushThemeHotUpdate(): void {
    if (!this.isExecuting() || !this.activeControllerAttached()) return;
    const ctx = this.currentHostContext();
    const vars = themeTokensToRecord(ctx.theme);
    const scheme = ctx.dark ? 'dark' : 'light';
    const controller = this.activeController();
    try {
      controller.runJavaScript(
        'window.__personaApplyTheme&&window.__personaApplyTheme(' + JSON.stringify(vars) + ',' + JSON.stringify(scheme) + ');'
      ).catch(() => {});
    } catch (_) {}
    if (this.mcpBridge) {
      this.deliverHostRpc(this.mcpBridge.buildHostContextChangedNotification(ctx));
    }
  }

  private deliverHostRpc(payload: JsonRpcResponse | JsonRpcNotification | undefined): void {
    if (!payload || !this.activeControllerAttached()) return;
    const controller = this.activeController();
    try {
      controller.runJavaScript(
        'window.__personaDeliverRpc&&window.__personaDeliverRpc(' + JSON.stringify(JSON.stringify(payload)) + ');'
      ).catch(() => {});
    } catch (_) {}
  }

  /** Pushes a throttled `morphdom` incremental HTML chunk into the active ArkWeb sandbox without full reload. */
  private pushStreamingMorph(nextHtml: string, finalized: boolean): void {
    if (!this.isExecuting() || !this.activeControllerAttached()) return;
    const frame = finalized
      ? this.morphBuffer.finalize(nextHtml, Date.now())
      : this.morphBuffer.pushChunk(nextHtml, Date.now());
    if (!frame) return;
    const controller = this.activeController();
    try {
      controller.runJavaScript(
        'window.__personaApplyMorph&&window.__personaApplyMorph(' +
          JSON.stringify(frame.html) + ',' + (frame.finalized ? 'true' : 'false') + ');'
      ).catch(() => {});
    } catch (_) {}
  }

  @Monitor('active', 'env.foreground')
  visibilityOrForegroundChanged(): void {
    if (!this.active || !this.env.foreground) {
      this.expanded = false;
    }
    this.syncBudget();
  }

  @Monitor('env.dark')
  themeChanged(): void {
    if (this.isExecuting() && this.instanceNonce) {
      this.pushThemeHotUpdate();
    }
  }

  @Monitor('item', 'model.viewVersion', 'model.revision')
  sourceChanged(): void {
    this.actionState.dismiss();
    const nextHtml = this.htmlSource();
    if (this.isExecuting() && this.instanceNonce && this.loadedHtmlSource && nextHtml !== this.loadedHtmlSource) {
      const streaming = Wire.bool(this.item, 'streaming');
      this.loadedHtmlSource = nextHtml;
      this.pushStreamingMorph(nextHtml, !streaming);
      return;
    }
    this.loadedSignature = '';
    this.syncBudget();
    if (this.isExecuting()) {
      this.loadIntoController(this.activeController(), !this.expanded);
    }
  }

  private visibleAreaChanged(visible: boolean, ratio: number): void {
    const next = visible && ratio >= 0.25;
    if (this.onScreen === next) return;
    this.onScreen = next;
    if (!next && !this.expanded) {
      this.actionState.dismiss();
    }
    this.syncBudget();
  }

  private loadIntoController(controller: webview.WebviewController, inline: boolean): void {
    const attached = inline ? this.inlineAttached : this.modalAttached;
    if (!attached || !this.isExecuting()) return;
    const html = this.htmlSource();
    const theme = this.currentThemeTokens();
    const sig = JSON.stringify([html, this.model.viewVersion, this.env.dark, theme.surface, theme.accent, inline ? 'inline' : 'modal', this.webEpoch]);
    if (sig === this.loadedSignature && this.instanceNonce) return;
    this.loadedSignature = sig;
    this.loadedHtmlSource = html;
    this.instanceNonce = util.generateRandomUUID();
    this.morphBuffer.reset();
    this.mcpBridge = new McpAppsHostBridge(this.instanceNonce, this.currentHostContext());
    const doc = buildSandboxedHTMLDocument(html, this.instanceNonce, this.env.dark, {
      theme: theme,
      displayMode: inline ? 'inline' : 'fullscreen',
      displayModes: ['inline', 'fullscreen'],
      containerWidth: this.containerWidth,
      mcpAppsReady: true
    });
    if (inline) {
      this.allowInlineBlankLoad = true;
      this.inlineDocPending = true;
    } else {
      this.allowModalBlankLoad = true;
      this.modalDocPending = true;
    }
    try {
      controller.loadData(encodeHtmlUtf8Base64(doc), 'text/html', 'base64');
    } catch (_) {
      this.stopExecution();
    }
  }

  private handleLoadIntercept(reqUrl: string, isMainFrame: boolean, inline: boolean): boolean {
    const allowBlank = inline ? this.allowInlineBlankLoad : this.allowModalBlankLoad;
    if (isMainFrame && allowBlank && isSandboxInitialLoadUrl(reqUrl)) {
      return false;
    }
    return true;
  }

  private handlePageEnd(inline: boolean, url: string): void {
    const normalized = (url || '').trim().toLowerCase();
    if (!normalized || normalized === 'about:blank') return;
    if (inline) {
      if (this.inlineDocPending) {
        this.inlineDocPending = false;
        this.allowInlineBlankLoad = false;
      }
    } else {
      if (this.modalDocPending) {
        this.modalDocPending = false;
        this.allowModalBlankLoad = false;
      }
    }
  }

  private handleInterceptRequest(reqUrl: string): WebResourceResponse {
    if (isAllowedSandboxSubresourceUrl(reqUrl)) {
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

  private applyDisplayMode(mode: HTMLCardDisplayMode): void {
    const wantExpanded = mode === 'fullscreen' || mode === 'side_panel';
    if (this.expanded === wantExpanded) return;
    this.modalAttached = false;
    this.loadedSignature = '';
    this.expanded = wantExpanded;
  }

  private promptBridgeConfirmation(request: HTMLCardRequest): void {
    if (!this.isBridgeEnabled()) return;
    const answered = this.isAnswered();
    if (!this.actionState.receive(request, answered)) return;
    const capturedNonce = this.instanceNonce;
    const capturedVersion = this.model.viewVersion;
    const title = tr(request.kind === 'open' ? 'html_card_confirm_open_title' : 'html_card_confirm_reply_title');
    const message = request.kind === 'open' ? request.url : request.text;
    const confirmLabel = tr(request.kind === 'open' ? 'html_card_open_action' : 'html_card_send_action');

    this.getUIContext().showAlertDialog({
      title: title,
      message: message,
      cancel: (): void => {
        this.actionState.decline();
      },
      primaryButton: {
        value: tr('cancel'),
        action: (): void => {
          this.actionState.decline();
        }
      },
      secondaryButton: {
        value: confirmLabel,
        action: (): void => {
          this.confirmBridgeRequest(request, capturedNonce, capturedVersion);
        }
      }
    });
  }

  private handleBridgePost(rawJson: string): void {
    if (!this.isExecuting() || !this.instanceNonce) return;

    const resize = parseHTMLCardResizeMessage(rawJson, this.instanceNonce, true);
    if (resize) {
      if (!this.expanded && this.adaptiveHeight !== resize.height) {
        this.adaptiveHeight = resize.height;
      }
      return;
    }

    const displayModeEvt = parseHTMLCardDisplayModeMessage(rawJson, this.instanceNonce, true);
    if (displayModeEvt) {
      this.applyDisplayMode(displayModeEvt.mode);
      return;
    }

    if (this.mcpBridge) {
      const rpcAction = this.mcpBridge.handleGuestEnvelope(
        rawJson,
        true,
        (candidateUrl: string): boolean => !!assistantViewOpenTarget(candidateUrl)
      );
      if (rpcAction) {
        if (rpcAction.response) {
          this.deliverHostRpc(rpcAction.response);
        }
        if (rpcAction.kind === 'resize' && rpcAction.height !== undefined && !this.expanded) {
          this.adaptiveHeight = rpcAction.height;
        } else if (rpcAction.kind === 'display_mode' && rpcAction.displayMode) {
          this.applyDisplayMode(rpcAction.displayMode);
        } else if (rpcAction.kind === 'request' && rpcAction.request) {
          this.promptBridgeConfirmation(rpcAction.request);
        }
        return;
      }
    }

    if (!this.isBridgeEnabled()) return;
    const parsed = parseHTMLCardBridgeMessage(
      rawJson,
      this.instanceNonce,
      true,
      (candidateUrl: string): boolean => !!assistantViewOpenTarget(candidateUrl)
    );
    if (!parsed) return;
    this.promptBridgeConfirmation(parsed);
  }

  private confirmBridgeRequest(request: HTMLCardRequest, capturedNonce: string, capturedVersion: number): void {
    if (
      !this.isExecuting() ||
      this.instanceNonce !== capturedNonce ||
      this.model.viewVersion !== capturedVersion ||
      !this.actionState.approve(request, this.isAnswered())
    ) {
      this.actionState.decline();
      return;
    }
    if (!this.model.performHTMLAction) {
      this.actionState.complete(request, false);
      if (request.kind === 'open') {
        this.onOpenLink(request.url);
      }
      return;
    }
    this.model.performHTMLAction(Wire.text(this.item, 'key') || this.componentKey, request, capturedVersion)
      .then((ok: boolean): void => {
        this.actionState.complete(request, ok);
      })
      .catch((): void => {
        this.actionState.complete(request, false);
      });
  }

  @Builder
  private sandboxedWeb(controller: webview.WebviewController, inline: boolean, heightValue: number | string) {
    Web({ src: '', controller: controller, incognitoMode: true })
      .javaScriptAccess(true)
      .fileAccess(false)
      .domStorageAccess(false)
      .databaseAccess(false)
      .geolocationAccess(false)
      .onlineImageAccess(false)
      .blockNetwork(true)
      .multiWindowAccess(false)
      .allowWindowOpenMethod(false)
      .javaScriptProxy({
        object: this.bridgeProxy,
        name: '__personaHost',
        methodList: ['post'],
        controller: controller
      })
      .onControllerAttached((): void => {
        if (inline) this.inlineAttached = true;
        else this.modalAttached = true;
        this.loadIntoController(controller, inline);
      })
      .onLoadIntercept((event): boolean => {
        return this.handleLoadIntercept(event.data.getRequestUrl(), event.data.isMainFrame(), inline);
      })
      .onPageEnd((event): void => {
        this.handlePageEnd(inline, event?.url || '');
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
      .onRenderExited((_event): void => {
        this.stopExecution();
      })
      .width('100%')
      .height(heightValue)
      .borderRadius(inline && this.isDenoised() ? Tokens.radiusSheetCard : 12)
      .clip(true)
  }

  @Builder
  private floatingControls() {
    Row({ space: Tokens.fine }) {
      Text(tr('html_card_sandbox_badge'))
        .fontSize(Tokens.typeSize('label', true))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontColor(Colors.v35InkTertiary)
        .padding({ left: 8, right: 8, top: 3, bottom: 3 })
        .backgroundColor(Colors.v35Wash)
        .borderRadius(Tokens.radiusCapsule)
        .id('assistant.html.badge')
      if (this.isExecuting()) {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.arrow_up_left_and_arrow_down_right')).fontSize('15vp').fontColor([Colors.v35InkSecondary])
        }
        .width(28)
        .height(28)
        .padding(0)
        .backgroundColor(Colors.v35Wash)
        .responseRegion(ButtonStyles.touchRegion(28))
        .accessibilityText(tr('html_card_expand'))
        .bindTips(tr('html_card_expand'))
        .onClick((): void => {
          this.modalAttached = false;
          this.loadedSignature = '';
          this.expanded = true;
        })
        .id('assistant.html.expand')

        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(IconActions.symbol('knowledge_recording_stop')).fontSize('15vp').fontColor([Colors.v35Ink])
        }
        .width(28)
        .height(28)
        .padding(0)
        .backgroundColor(Colors.v35Wash)
        .responseRegion(ButtonStyles.touchRegion(28))
        .accessibilityText(tr('html_card_stop'))
        .bindTips(tr('html_card_stop'))
        .onClick((): void => {
          this.stopExecution();
        })
        .id('assistant.html.stop')
      }
    }
    .alignItems(VerticalAlign.Center)
    .padding(6)
  }

  @Builder
  private expandedModal() {
    Column({ space: 14 }) {
      Row({ space: Tokens.gap }) {
        Text(this.cardTitle() || tr('html_card_sandbox_badge'))
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.v35Ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(IconActions.symbol('close')).fontSize(Tokens.symbolFont).fontColor([Colors.v35Ink])
        }
        .attributeModifier(ButtonStyles.icon)
        .backgroundColor(Colors.v35ButtonBg)
        .accessibilityText(tr('close'))
        .bindTips(tr('close'))
        .onClick((): void => {
          this.expanded = false;
          this.modalAttached = false;
          this.loadedSignature = '';
        })
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      Text(tr('html_card_sandbox_badge'))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.v35InkTertiary)
        .width('100%')

      if (this.isExecuting()) {
        this.sandboxedWeb(this.modalController, false, '100%')
      }
    }
    .padding(Tokens.page)
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.v35Page)
  }

  build() {
    Column({ space: this.isDenoised() ? 8 : 12 }) {
      if (this.cardTitle()) {
        Text(this.cardTitle())
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.v35Ink)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .width('100%')
      }
      if (!this.isDenoised()) {
        Row({ space: Tokens.spaceSm }) {
          Text(tr('html_card_sandbox_badge'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.v35InkTertiary)
            .padding({ left: 8, right: 8, top: 3, bottom: 3 })
            .backgroundColor(Colors.v35Inset)
            .borderRadius(Tokens.radiusCapsule)
            .flexShrink(0)
            .id('assistant.html.badge')
          Blank().layoutWeight(1)
          if (this.isExecuting()) {
            Button({ type: ButtonType.Circle }) {
              SymbolGlyph($r('sys.symbol.arrow_up_left_and_arrow_down_right')).fontSize('17vp').fontColor([Colors.v35InkSecondary])
            }
            .width(32)
            .height(32)
            .padding(0)
            .backgroundColor(Colors.v35ButtonBg)
            .responseRegion(ButtonStyles.touchRegion(32))
            .accessibilityText(tr('html_card_expand'))
            .bindTips(tr('html_card_expand'))
            .onClick((): void => {
              this.modalAttached = false;
              this.loadedSignature = '';
              this.expanded = true;
            })
            .id('assistant.html.expand')

            Button({ type: ButtonType.Circle }) {
              SymbolGlyph(IconActions.symbol('knowledge_recording_stop')).fontSize('17vp').fontColor([Colors.v35Ink])
            }
            .width(32)
            .height(32)
            .padding(0)
            .backgroundColor(Colors.v35ButtonBg)
            .responseRegion(ButtonStyles.touchRegion(32))
            .accessibilityText(tr('html_card_stop'))
            .bindTips(tr('html_card_stop'))
            .onClick((): void => {
              this.stopExecution();
            })
            .id('assistant.html.stop')
          }
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      }

      if (this.isExecuting()) {
        if (!this.expanded) {
          Stack({ alignContent: Alignment.TopEnd }) {
            Column() {
              this.sandboxedWeb(this.inlineController, true, this.cardHeight())
            }
            .width('100%')
            .id('assistant.html.web')
            if (this.isDenoised()) {
              this.floatingControls()
            }
          }
          .width('100%')
        }
      } else {
        Column({ space: 10 }) {
          if (this.fallbackText()) {
            Text(this.fallbackText())
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.v35InkSecondary)
              .maxLines(this.isExecutionEnabled() ? 4 : 20)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .width('100%')
              .id('assistant.html.fallback')
          }
          if (this.isExecutionEnabled()) {
            Button(tr(this.autoRun ? 'html_card_retry' : 'html_card_run'), { type: ButtonType.Capsule, stateEffect: true })
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.v35InkInverse)
              .backgroundColor(Colors.v35Ink)
              .constraintSize({ minHeight: 38 })
              .responseRegion(ButtonStyles.barTouchRegion(38))
              .padding({ left: 16, right: 16, top: 8, bottom: 8 })
              .onClick((): void => {
                this.startExecution();
              })
              .id('assistant.html.run')
          }
          if (!this.isDenoised()) {
            Text(tr('html_card_fallback_note'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.v35InkTertiary)
              .width('100%')
          }
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      }
    }
    .width('100%')
    .padding(this.isDenoised() ? 0 : 12)
    .backgroundColor(Colors.v35Card)
    .borderRadius(Tokens.radiusSheetCard)
    .id('assistant.html.card')
    .onAreaChange((_old: Area, area: Area): void => {
      const w = Number(area.width);
      if (Number.isFinite(w) && w > 0 && Math.abs(w - this.containerWidth) > 1) {
        this.containerWidth = Math.round(w);
      }
    })
    .onVisibleAreaChange([0, 0.25, 1], (visible: boolean, ratio: number): void => {
      this.visibleAreaChanged(visible, ratio);
    })
    .bindContentCover($$this.expanded, this.expandedModal())
  }
}
