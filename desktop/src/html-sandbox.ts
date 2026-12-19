import { join } from "node:path";
import { WebContentsView, ipcMain, session } from "electron";
import type { BrowserWindow, OnBeforeRequestListenerDetails, Session, WebContents, WebFrameMain } from "electron";
import type {
  DesktopHtmlSandboxDisplayMode,
  DesktopHtmlSandboxEvent,
  DesktopHtmlSandboxResult,
  DesktopHtmlSandboxStatus,
} from "../../spec/desktop-bridge.js";
import type { HubPin } from "./tls-pin.js";
import {
  HTML_SANDBOX_FRAME_MARKER,
  HTML_SANDBOX_MAX_RESIZE_HEIGHT,
  HTML_SANDBOX_MAX_TEXT_LENGTH,
  HTML_SANDBOX_MAX_VIEWS,
  HTML_SANDBOX_MODE,
  HTML_SANDBOX_PARTITION,
  VALID_HTML_SANDBOX_VIEW_ID,
  allowDetachedSandboxRequest,
  allowHubSessionRequest,
  encodeDetachedHtmlDataURL,
  isAboutSrcdocURL,
  isAllowedBridgeOpenURL,
  isSandboxedFrame,
  parseOpenDetachedOptions,
  parseUpdateDetachedOptions,
  shouldBlockFrameNavigation,
  verifyHtmlSandboxPolicies,
} from "./html-sandbox-policy.js";
import type { DesktopHtmlSandboxIPC } from "./html-sandbox-policy.js";

export * from "./html-sandbox-policy.js";

interface PendingNavigation {
  readonly url: string;
}

interface DetachedViewEntry {
  readonly id: string;
  readonly nonce: string;
  displayMode: DesktopHtmlSandboxDisplayMode;
  readonly view: WebContentsView;
  readonly contents: WebContents;
  readonly pendingNavigations: Set<PendingNavigation>;
}

interface DocumentAuthorization {
  active: number;
  tokens: number;
}

export interface HtmlSandboxControllerOptions {
  readonly getPin?: () => HubPin | undefined;
  readonly onEvent?: (event: DesktopHtmlSandboxEvent) => void;
  readonly preloadPath?: string;
  readonly getDetachedSession?: () => Session;
  readonly createView?: (webPreferences: Electron.WebPreferences) => WebContentsView;
  readonly verifyOverride?: () => boolean;
  readonly ipc?: Pick<typeof ipcMain, "on" | "removeListener">;
}

/**
 * Owns Tier 1 native HTML sandbox enforcement for one hub `BrowserWindow`:
 *
 * 1. Inline sandboxed iframes inside `mainWindow` (`hubPartition`):
 *    - `webContents.on("will-frame-navigate")` blocks navigation escapes and `<meta http-equiv="refresh">`.
 *    - Unified `session.webRequest.onBeforeRequest` unconditionally cancels all network/file egress from
 *      sandboxed subframes while preserving existing `hubPartition` SPKI pinning for the hub itself.
 * 2. Detached `side_panel` / `fullscreen` views:
 *    - Hosted in `WebContentsView` backed by the non-persistent memory-only partition
 *      `session.fromPartition("persona-assistant-html")` (no `persist:` prefix, zero cookie/storage sharing).
 *    - Hardened with `webRequest.onBeforeRequest` one-shot document allowlist + full egress cancel,
 *      `will-navigate` / `will-frame-navigate` / `will-redirect` / `setWindowOpenHandler` deny.
 * 3. Fail-closed verification:
 *    - Reports `verified: true` only after every guard is installed and self-verified; any error sets
 *      `verified: false` so `preload.cts` omits `htmlSandbox` and Web falls back to Lane 2A.
 */
export class HtmlSandboxController implements DesktopHtmlSandboxIPC {
  private readonly trackedFrameIds = new Set<number>();
  private readonly views = new Map<string, DetachedViewEntry>();
  private readonly viewsByContents = new Map<WebContents, DetachedViewEntry>();
  private readonly authorizedDocuments = new Map<string, DocumentAuthorization>();
  private readonly preloadPath: string;
  private readonly getDetachedSession: () => Session;
  private readonly createView: (webPreferences: Electron.WebPreferences) => WebContentsView;
  private readonly onEvent: (event: DesktopHtmlSandboxEvent) => void;
  private readonly verifyOverride: (() => boolean) | undefined;
  private readonly ipc: Pick<typeof ipcMain, "on" | "removeListener">;

  private currentPin: HubPin | undefined;
  private detachedSession: Session | undefined;
  private hubWebRequestInstalled = false;
  private detachedWebRequestInstalled = false;
  private verified = false;
  private disposed = false;

  private readonly onWillFrameNavigate = (details: Electron.Event<Electron.WebContentsWillFrameNavigateEventParams>): void => {
    const blocked = shouldBlockFrameNavigation(details, this.trackedFrameIds);
    if (blocked) {
      details.preventDefault();
      return;
    }
    if (!details.isMainFrame && details.frame && (isAboutSrcdocURL(details.url) || isSandboxedFrame(details.frame, this.trackedFrameIds))) {
      this.trackedFrameIds.add(details.frame.frameTreeNodeId);
    }
  };

  private readonly onFrameCreated = (_event: Electron.Event, details: { frame: WebFrameMain | null }): void => {
    const frame = details.frame;
    if (!frame || frame.parent === null) return;
    if (isSandboxedFrame(frame, this.trackedFrameIds)) {
      this.trackedFrameIds.add(frame.frameTreeNodeId);
    }
  };

  private readonly onBridgeMessage = (event: Electron.IpcMainEvent, raw: unknown): void => {
    const entry = this.viewsByContents.get(event.sender);
    if (!entry) return;
    if (event.senderFrame !== event.sender.mainFrame) return;
    if (!raw || typeof raw !== "object") return;
    const msg = raw as Record<string, unknown>;
    if (msg.kind === "reply" && typeof msg.text === "string") {
      const text = msg.text.trim();
      if (!text || text.length > HTML_SANDBOX_MAX_TEXT_LENGTH) return;
      this.emit({ id: entry.id, nonce: entry.nonce, kind: "reply", text });
      return;
    }
    if (msg.kind === "open" && typeof msg.url === "string") {
      const url = msg.url.trim();
      if (!isAllowedBridgeOpenURL(url)) return;
      this.emit({ id: entry.id, nonce: entry.nonce, kind: "open", url });
      return;
    }
    if (msg.kind === "resize" && typeof msg.height === "number" && Number.isFinite(msg.height)) {
      const height = Math.max(0, Math.min(HTML_SANDBOX_MAX_RESIZE_HEIGHT, Math.round(msg.height)));
      this.emit({ id: entry.id, nonce: entry.nonce, kind: "resize", height });
    }
  };

  constructor(
    private readonly window: BrowserWindow,
    options: HtmlSandboxControllerOptions = {},
  ) {
    this.currentPin = options.getPin?.();
    this.onEvent = options.onEvent ?? (event => {
      if (!this.window.isDestroyed()) {
        this.window.webContents.send("desktop:html-sandbox-event", event);
      }
    });
    this.preloadPath = options.preloadPath ?? join(import.meta.dirname, "html-sandbox-preload.cjs");
    this.getDetachedSession = options.getDetachedSession ?? (() => session.fromPartition(HTML_SANDBOX_PARTITION));
    this.createView = options.createView ?? (webPreferences => new WebContentsView({ webPreferences }));
    this.verifyOverride = options.verifyOverride;
    this.ipc = options.ipc ?? ipcMain;
  }

  /** Install all inline & detached sandbox guards and verify them; fails closed (`verified = false`) on any error. */
  install(): DesktopHtmlSandboxStatus {
    this.verified = false;
    if (this.disposed || this.window.isDestroyed()) return this.status();
    try {
      const contents = this.window.webContents;
      contents.removeListener("will-frame-navigate", this.onWillFrameNavigate);
      contents.on("will-frame-navigate", this.onWillFrameNavigate);
      contents.removeListener("frame-created", this.onFrameCreated);
      contents.on("frame-created", this.onFrameCreated);

      this.installHubSessionRequestFilter(this.currentPin);
      this.installDetachedSessionGuards();

      this.ipc.removeListener("html-sandbox:bridge", this.onBridgeMessage);
      this.ipc.on("html-sandbox:bridge", this.onBridgeMessage);

      this.verified = this.verifyGuards();
    } catch {
      this.verified = false;
    }
    return this.status();
  }

  /**
   * Update the hub session's SPKI pin while keeping the HTML sandbox `onBeforeRequest` guard installed.
   * Called from `applySessionPin` so pin updates never clear sandbox egress blocking.
   */
  applySessionPin(pin: HubPin | undefined): void {
    this.currentPin = pin;
    if (this.disposed || this.window.isDestroyed()) return;
    try {
      this.installHubSessionRequestFilter(pin);
      this.verified = this.verifyGuards();
    } catch {
      this.hubWebRequestInstalled = false;
      this.verified = false;
    }
  }

  status(): DesktopHtmlSandboxStatus {
    return {
      mode: HTML_SANDBOX_MODE,
      verified: this.verified && !this.disposed,
      frameMarker: HTML_SANDBOX_FRAME_MARKER,
      partition: HTML_SANDBOX_PARTITION,
    };
  }

  async openDetached(raw: unknown): Promise<DesktopHtmlSandboxResult> {
    if (!this.verified || this.disposed || this.window.isDestroyed()) {
      return { ok: false, error: "sandbox_unverified" };
    }
    const options = parseOpenDetachedOptions(raw);
    if (!options) return { ok: false, error: "invalid_options" };

    if (this.views.has(options.id)) {
      this.destroyEntry(options.id, false);
    }
    if (this.views.size >= HTML_SANDBOX_MAX_VIEWS) {
      return { ok: false, error: "max_views_reached" };
    }

    const detachedSes = this.detachedSession;
    if (!detachedSes || detachedSes.isPersistent() || detachedSes === this.window.webContents.session) {
      this.verified = false;
      return { ok: false, error: "sandbox_unverified" };
    }

    let view: WebContentsView;
    try {
      view = this.createView({
        session: detachedSes,
        preload: this.preloadPath,
        contextIsolation: true,
        nodeIntegration: false,
        nodeIntegrationInWorker: false,
        nodeIntegrationInSubFrames: false,
        sandbox: true,
        webSecurity: true,
        allowRunningInsecureContent: false,
        webviewTag: false,
        devTools: false,
        spellcheck: false,
      });
    } catch {
      return { ok: false, error: "view_create_failed" };
    }

    const contents = view.webContents;
    const entry: DetachedViewEntry = {
      id: options.id,
      nonce: options.nonce,
      displayMode: options.displayMode,
      view,
      contents,
      pendingNavigations: new Set(),
    };
    this.hardenDetachedWebContents(entry);
    this.views.set(options.id, entry);
    this.viewsByContents.set(contents, entry);

    contents.on("render-process-gone", (_event, details) => {
      if (this.views.get(options.id) !== entry) return;
      this.destroyEntry(options.id, false);
      this.emit({ id: entry.id, nonce: entry.nonce, kind: "crashed", reason: details.reason || "crashed" });
    });

    view.setBackgroundColor(options.dark ? "#0b0b0c" : "#ffffff");
    view.setBounds(options.bounds);
    this.window.contentView.addChildView(view);

    const dataURL = encodeDetachedHtmlDataURL(options.html);
    const pendingNav: PendingNavigation = { url: dataURL };
    this.authorizeDocumentOnce(dataURL);
    entry.pendingNavigations.add(pendingNav);
    try {
      await contents.loadURL(dataURL);
    } catch (error) {
      // A blocked escape navigation (e.g. inline script calling location.href before did-finish-load)
      // rejects loadURL with ERR_ABORTED even though our authorized dataURL already committed.
      const blockedEscapeAfterCommit =
        !contents.isDestroyed() &&
        contents.getURL() === dataURL &&
        (error as { code?: unknown } | undefined)?.code === "ERR_ABORTED";
      if (!blockedEscapeAfterCommit) {
        if (this.views.get(options.id) === entry) {
          this.destroyEntry(options.id, false);
        }
        if (this.disposed || this.window.isDestroyed() || !this.verified) {
          return { ok: false, error: "sandbox_unverified" };
        }
        return { ok: false, error: "load_failed" };
      }
    } finally {
      entry.pendingNavigations.delete(pendingNav);
      this.releaseAuthorizedDocument(dataURL);
    }
    if (this.disposed || this.window.isDestroyed() || !this.verified) {
      if (this.views.get(options.id) === entry) {
        this.destroyEntry(options.id, false);
      }
      return { ok: false, error: "sandbox_unverified" };
    }
    if (this.views.get(options.id) !== entry || entry.contents.isDestroyed()) {
      return { ok: false, error: "load_failed" };
    }
    return { ok: true };
  }

  async updateDetached(raw: unknown): Promise<DesktopHtmlSandboxResult> {
    if (!this.verified || this.disposed || this.window.isDestroyed()) {
      return { ok: false, error: "sandbox_unverified" };
    }
    const options = parseUpdateDetachedOptions(raw);
    if (!options) return { ok: false, error: "invalid_options" };
    const entry = this.views.get(options.id);
    if (!entry || entry.contents.isDestroyed()) {
      return { ok: false, error: "not_found" };
    }
    if (options.displayMode) entry.displayMode = options.displayMode;
    if (options.dark !== undefined) {
      entry.view.setBackgroundColor(options.dark ? "#0b0b0c" : "#ffffff");
    }
    if (options.bounds) entry.view.setBounds(options.bounds);
    if (options.visible !== undefined) entry.view.setVisible(options.visible);
    if (options.html !== undefined) {
      const dataURL = encodeDetachedHtmlDataURL(options.html);
      const pendingNav: PendingNavigation = { url: dataURL };
      this.authorizeDocumentOnce(dataURL);
      entry.pendingNavigations.add(pendingNav);
      try {
        await entry.contents.loadURL(dataURL);
      } catch (error) {
        const blockedEscapeAfterCommit =
          !entry.contents.isDestroyed() &&
          entry.contents.getURL() === dataURL &&
          (error as { code?: unknown } | undefined)?.code === "ERR_ABORTED";
        if (!blockedEscapeAfterCommit) {
          if (this.disposed || this.window.isDestroyed() || !this.verified) {
            return { ok: false, error: "sandbox_unverified" };
          }
          if (this.views.get(options.id) !== entry || entry.contents.isDestroyed()) {
            return { ok: false, error: "not_found" };
          }
          return { ok: false, error: "load_failed" };
        }
      } finally {
        entry.pendingNavigations.delete(pendingNav);
        this.releaseAuthorizedDocument(dataURL);
      }
      if (this.disposed || this.window.isDestroyed() || !this.verified) {
        return { ok: false, error: "sandbox_unverified" };
      }
      if (this.views.get(options.id) !== entry || entry.contents.isDestroyed()) {
        return { ok: false, error: "not_found" };
      }
    }
    return { ok: true };
  }

  async closeDetached(id?: unknown): Promise<void> {
    if (id === undefined || id === null) {
      this.closeAll();
      return;
    }
    if (typeof id !== "string" || !VALID_HTML_SANDBOX_VIEW_ID.test(id)) return;
    this.destroyEntry(id, true);
  }

  closeAll(): void {
    for (const id of [...this.views.keys()]) {
      this.destroyEntry(id, true);
    }
  }

  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.verified = false;
    this.closeAll();
    this.authorizedDocuments.clear();
    this.trackedFrameIds.clear();
    this.ipc.removeListener("html-sandbox:bridge", this.onBridgeMessage);
    if (!this.window.isDestroyed()) {
      this.window.webContents.removeListener("will-frame-navigate", this.onWillFrameNavigate);
      this.window.webContents.removeListener("frame-created", this.onFrameCreated);
    }
  }

  private installHubSessionRequestFilter(pin: HubPin | undefined): void {
    const ses = this.window.webContents.session;
    ses.webRequest.onBeforeRequest((details: OnBeforeRequestListenerDetails, callback) => {
      const allowed = allowHubSessionRequest(details, pin, this.trackedFrameIds);
      callback({ cancel: !allowed });
    });
    this.hubWebRequestInstalled = true;
  }

  private installDetachedSessionGuards(): void {
    const ses = this.getDetachedSession();
    if (ses === this.window.webContents.session) {
      throw new Error("Detached HTML sandbox session must not share the hub session");
    }
    if (ses.isPersistent()) {
      throw new Error("Detached HTML sandbox session must be non-persistent");
    }
    ses.webRequest.onBeforeRequest((details: OnBeforeRequestListenerDetails, callback) => {
      const allowed = allowDetachedSandboxRequest(details, url => this.consumeAuthorizedDocument(url));
      callback({ cancel: !allowed });
    });
    ses.setPermissionRequestHandler((_contents, _permission, callback) => callback(false));
    ses.setPermissionCheckHandler(() => false);
    if (typeof ses.setDisplayMediaRequestHandler === "function") {
      ses.setDisplayMediaRequestHandler((_request, callback) => callback({}));
    }
    ses.setCertificateVerifyProc((_request, callback) => callback(-2));
    this.detachedSession = ses;
    this.detachedWebRequestInstalled = true;
  }

  private hardenDetachedWebContents(entry: DetachedViewEntry): void {
    const { contents } = entry;
    contents.setWindowOpenHandler(() => ({ action: "deny" }));
    contents.on("will-navigate", event => event.preventDefault());
    contents.on("will-redirect", event => event.preventDefault());
    contents.on("will-frame-navigate", details => {
      // Permit only a single host-initiated `loadURL(data:text/html;...)` navigation on mainFrame.
      if (details.isMainFrame && details.initiator == null) {
        for (const pendingNav of entry.pendingNavigations) {
          if (pendingNav.url === details.url) {
            entry.pendingNavigations.delete(pendingNav);
            return;
          }
        }
      }
      details.preventDefault();
    });
    contents.on("will-attach-webview", event => event.preventDefault());
  }

  private verifyGuards(): boolean {
    if (this.verifyOverride) {
      try {
        if (!this.verifyOverride()) return false;
      } catch {
        return false;
      }
    }
    if (this.window.isDestroyed()) return false;
    if (this.window.webContents.listenerCount("will-frame-navigate") < 1) return false;
    if (!this.hubWebRequestInstalled) return false;
    if (!this.detachedSession || this.detachedSession === this.window.webContents.session) return false;
    if (this.detachedSession.isPersistent()) return false;
    if (!this.detachedWebRequestInstalled) return false;
    return verifyHtmlSandboxPolicies();
  }

  private authorizeDocumentOnce(url: string): void {
    const state = this.authorizedDocuments.get(url);
    if (state) {
      state.active++;
      state.tokens++;
    } else {
      this.authorizedDocuments.set(url, { active: 1, tokens: 1 });
    }
  }

  private releaseAuthorizedDocument(url: string): void {
    const state = this.authorizedDocuments.get(url);
    if (!state) return;
    state.active--;
    if (state.active <= 0) {
      this.authorizedDocuments.delete(url);
      return;
    }
    if (state.tokens > state.active) {
      state.tokens = state.active;
    }
  }

  private consumeAuthorizedDocument(url: string): boolean {
    const state = this.authorizedDocuments.get(url);
    if (!state || state.tokens <= 0) return false;
    state.tokens--;
    return true;
  }

  private destroyEntry(id: string, emitClosed: boolean): void {
    const entry = this.views.get(id);
    if (!entry) return;
    entry.pendingNavigations.clear();
    this.views.delete(id);
    this.viewsByContents.delete(entry.contents);
    try {
      if (!this.window.isDestroyed()) {
        this.window.contentView.removeChildView(entry.view);
      }
    } catch { /* ignore teardown race */ }
    try {
      if (!entry.contents.isDestroyed()) {
        entry.contents.close();
      }
    } catch { /* ignore teardown race */ }
    if (emitClosed) {
      this.emit({ id: entry.id, nonce: entry.nonce, kind: "closed" });
    }
  }

  private emit(event: DesktopHtmlSandboxEvent): void {
    if (this.disposed) return;
    try {
      this.onEvent(event);
    } catch { /* ignore listener errors */ }
  }
}
