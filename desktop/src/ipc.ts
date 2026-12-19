import { app, ipcMain, Notification } from "electron";
import { DesktopDictation, dictationHelperPath } from "./dictation.js";
import { DesktopMeetingTranscription, meetingTranscriptionHelperPath } from "./meeting-transcription.js";
import { setBadge } from "./badge.js";
import type { BrowserWindow } from "electron";
import { inHub } from "./urls.js";
import { notificationRoute } from "./contract.cjs";
import { DesktopIPCOwner } from "./ipc-owner.js";
import type { HubAddress } from "./urls.js";
import type { IslandStatus } from "./island-model.js";
import type { PageRoutes } from "./page-routes.js";
import type { DesktopSurfaceStyle, DesktopThemeSource, DesktopWindowChrome } from "../../spec/desktop-bridge.js";
import { unverifiedHtmlSandboxStatus } from "./html-sandbox-policy.js";
import type { DesktopHtmlSandboxIPC } from "./html-sandbox-policy.js";
import { parseDesktopThemeSource } from "./theme-source.js";

function text(value: unknown, maximum: number): string {
  return typeof value === "string" ? value.trim().slice(0, maximum) : "";
}

export class DesktopNotifications {
  private readonly notifications = new Map<string, Notification>();
  constructor(private readonly open: (route: string) => void) {}

  show(value: unknown, hub: HubAddress | undefined): boolean {
    if (!value || typeof value !== "object") return false;
    const v = value as Record<string, unknown>;
    const title = text(v.title, 200), body = text(v.body, 500), tag = text(v.tag, 300);
    const route = typeof v.route === "string" ? notificationRoute(v.route) : undefined;
    if (!title || !tag || !route || !hub) return false;
    const target = new URL(route, hub.url);
    if (!inHub(hub, target)) return false;
    this.close(tag);
    const notification = new Notification({ title, body, silent: v.silent === true });
    this.notifications.set(tag, notification);
    notification.on("click", () => this.open(route));
    notification.on("close", () => {
      if (this.notifications.get(tag) === notification) this.notifications.delete(tag);
    });
    try {
      notification.show();
      return true;
    } catch {
      this.close(tag);
      return false;
    }
  }

  close(tag: string): void {
    this.notifications.get(tag)?.close();
    this.notifications.delete(tag);
  }

  closeAll(): void {
    for (const tag of [...this.notifications.keys()]) this.close(tag);
  }
}

const ipcOwner = new DesktopIPCOwner();

export function installDesktopIPC(window: BrowserWindow, deps: {
  readonly hub: () => HubAddress | undefined;
  readonly notifications: DesktopNotifications;
  readonly presence: () => { active: boolean; notifies: boolean };
  readonly openLocalSettings: () => void;
  /** This window's routes, which wait until its page listens (page-routes.ts, #10282). */
  readonly routes: PageRoutes;
  /** The island at the MacBook notch (#7669, island.ts): its status, turning it on or off (kept), the web's state. */
  readonly island: {
    readonly status: () => IslandStatus;
    readonly set: (enabled: boolean) => Promise<IslandStatus>;
    readonly state: (value: unknown) => void;
  };
  /** Unified macOS titlebar state & surface style (#16607, #16776). */
  readonly windowChrome: () => DesktopWindowChrome;
  readonly setSurfaceStyle: (style: DesktopSurfaceStyle) => void;
  readonly setThemeSource: (theme: DesktopThemeSource) => void;
  /** What the page keeps live (live.ts, #21379): what it sent, and nothing once its document is gone. */
  readonly live: { readonly set: (value: unknown) => void; readonly clear: () => void };
  /** Calls ringing in the page (ring.ts, #21403): rung, stopped, and all stopped once its document is gone. */
  readonly ring: { readonly ring: (value: unknown) => void; readonly stop: (id: unknown) => void; readonly stopAll: () => void };
  /** Electron Tier 1 native HTML sandbox controller (ADR-2); omitted defaults fail closed (`verified: false`). */
  readonly htmlSandbox?: DesktopHtmlSandboxIPC;
}): () => void {
  const webContentsAlive = (): boolean => !window.isDestroyed() && !window.webContents.isDestroyed();
  const authorized = (event: Electron.IpcMainEvent | Electron.IpcMainInvokeEvent): boolean => {
    if (!webContentsAlive() || event.sender !== window.webContents) return false;
    if (!event.senderFrame || event.senderFrame.detached || event.senderFrame !== event.sender.mainFrame) return false;
    const hub = deps.hub();
    return !!hub && inHub(hub, event.senderFrame.url);
  };
  const send = (channel: string, event: unknown): void => {
    if (webContentsAlive()) window.webContents.send(channel, event);
  };
  const dictation = new DesktopDictation(event => send("desktop:dictation-event", event), dictationHelperPath(app.getAppPath()));
  const meetingTranscription = new DesktopMeetingTranscription(event => send("desktop:meeting-transcribe-event", event), meetingTranscriptionHelperPath(app.getAppPath()));
  // A document that goes (navigated away, crashed, closed) takes its dictation, meeting transcription, calls, recordings and detached HTML views with it.
  const cleanupDictation = () => { dictation.cancel(); meetingTranscription.cancel(); deps.live.clear(); deps.ring.stopAll(); deps.htmlSandbox?.closeAll(); };
  const onNavigation = (_event: Electron.Event, _url: string, isInPlace: boolean, isMainFrame: boolean) => { if (isMainFrame && !isInPlace) cleanupDictation(); };
  window.webContents.on("did-start-navigation", onNavigation);
  window.webContents.on("render-process-gone", cleanupDictation);
  window.on("closed", cleanupDictation);
  const onQuit = (event: Electron.Event) => { if (!event.defaultPrevented) cleanupDictation(); }; // kept on: nothing ends
  app.on("before-quit", onQuit);
  const names = ["desktop:dictation-supported", "desktop:dictation-stop", "desktop:dictation-cancel", "desktop:meeting-transcribe-supported", "desktop:meeting-transcribe-pause", "desktop:meeting-transcribe-stop", "desktop:meeting-transcribe-cancel", "desktop:notification-permission", "desktop:badge", "desktop:notify", "desktop:notifications-clear", "desktop:notification-close", "desktop:presence", "desktop:open-local-settings", "desktop:island-state", "desktop:page-started", "desktop:notification-listening", "desktop:window-chrome", "desktop:surface-style", "desktop:theme-source", "desktop:live", "desktop:ring", "desktop:ring-stop", "desktop:html-sandbox-status"];
  const handlers = ["desktop:dictation-start", "desktop:meeting-transcribe-start", "desktop:login-get", "desktop:login-set", "desktop:island-get", "desktop:island-set", "desktop:html-sandbox-open", "desktop:html-sandbox-update", "desktop:html-sandbox-close"];
  const releaseOwnership = ipcOwner.install();
  for (const name of names) ipcMain.removeAllListeners(name);
  for (const name of handlers) ipcMain.removeHandler(name);
  const listen = (name: string, handler: Parameters<typeof ipcMain.on>[1]) => {
    ipcMain.on(name, handler);
  };
  listen("desktop:dictation-supported", event => { event.returnValue = authorized(event) && dictation.supported(); });
  listen("desktop:dictation-stop", event => { if (authorized(event)) dictation.stop(); });
  listen("desktop:dictation-cancel", event => { if (authorized(event)) dictation.cancel(); });
  ipcMain.handle("desktop:dictation-start", (event, options: unknown) => {
    if (!authorized(event)) return { ok: false, error: "unavailable" };
    const lang = options && typeof options === "object" && "lang" in options && typeof options.lang === "string" ? options.lang : undefined;
    return dictation.start(lang) ? { ok: true } : { ok: false, error: "unavailable" };
  });
  listen("desktop:meeting-transcribe-supported", event => { event.returnValue = authorized(event) && meetingTranscription.supported(); });
  listen("desktop:meeting-transcribe-pause", (event, paused: unknown) => { if (authorized(event) && typeof paused === "boolean") meetingTranscription.pause(paused); });
  listen("desktop:meeting-transcribe-stop", event => { if (authorized(event)) meetingTranscription.stop(); });
  listen("desktop:meeting-transcribe-cancel", event => { if (authorized(event)) meetingTranscription.cancel(); });
  ipcMain.handle("desktop:meeting-transcribe-start", (event, options: unknown) => {
    if (!authorized(event)) return { ok: false, error: "unavailable" };
    const lang = options && typeof options === "object" && "lang" in options && typeof options.lang === "string" ? options.lang : undefined;
    return meetingTranscription.start(lang) ? { ok: true } : { ok: false, error: "unavailable" };
  });
  listen("desktop:notification-permission", (event: Electron.IpcMainEvent) => {
    event.returnValue = authorized(event) && Notification.isSupported() ? "granted" : "denied";
  });
  listen("desktop:badge", (event: Electron.IpcMainEvent, value: unknown) => {
    if (!authorized(event)) return;
    if (typeof value !== "number" || !Number.isSafeInteger(value) || value < 0 || value > 1_000_000) return;
    setBadge(window, value);
  });
  listen("desktop:notify", (event: Electron.IpcMainEvent, value: unknown) => {
    event.returnValue = authorized(event) ? deps.notifications.show(value, deps.hub()) : false;
  });
  listen("desktop:notifications-clear", (event: Electron.IpcMainEvent) => {
    if (authorized(event)) deps.notifications.closeAll();
  });
  listen("desktop:notification-close", (event: Electron.IpcMainEvent, value: unknown) => {
    if (!authorized(event) || typeof value !== "string") return;
    deps.notifications.close(value);
  });
  listen("desktop:presence", (event: Electron.IpcMainEvent) => {
    event.returnValue = authorized(event) ? deps.presence() : { active: false, notifies: false };
  });
  listen("desktop:open-local-settings", (event: Electron.IpcMainEvent) => {
    // A request to show the separate local window only. No Link command, hub credential or local data crosses here.
    if (authorized(event)) deps.openLocalSettings();
  });
  // The preload: a new document started (its app does not listen yet), and its app now listens for routes.
  listen("desktop:page-started", (event: Electron.IpcMainEvent) => {
    if (authorized(event)) deps.routes.started();
  });
  listen("desktop:notification-listening", (event: Electron.IpcMainEvent) => {
    if (authorized(event)) deps.routes.listen();
  });
  ipcMain.handle("desktop:login-get", function loginGet(event) {
    if (!authorized(event)) return { enabled: false };
    const settings = app.getLoginItemSettings();
    return { enabled: settings.openAtLogin, requiresApproval: process.platform === "darwin" && settings.status === "requires-approval" };
  });
  ipcMain.handle("desktop:login-set", function loginSet(event, enabled: unknown) {
    if (!authorized(event)) return { enabled: false };
    if (typeof enabled !== "boolean") throw new TypeError("Launch at login expects a boolean");
    app.setLoginItemSettings({ openAtLogin: enabled });
    const settings = app.getLoginItemSettings();
    return { enabled: settings.openAtLogin, requiresApproval: process.platform === "darwin" && settings.status === "requires-approval" };
  });
  listen("desktop:island-state", (event: Electron.IpcMainEvent, value: unknown) => {
    if (authorized(event)) deps.island.state(value);
  });
  ipcMain.handle("desktop:island-get", function islandGet(event) {
    return authorized(event) ? deps.island.status() : { supported: false, enabled: false };
  });
  ipcMain.handle("desktop:island-set", function islandSet(event, enabled: unknown) {
    if (!authorized(event)) return { supported: false, enabled: false };
    if (typeof enabled !== "boolean") throw new TypeError("The island expects a boolean");
    return deps.island.set(enabled);
  });
  listen("desktop:window-chrome", (event: Electron.IpcMainEvent) => {
    event.returnValue = authorized(event) ? deps.windowChrome() : { unifiedTitlebar: false, fullScreen: false, focused: false };
  });
  listen("desktop:surface-style", (event: Electron.IpcMainEvent, value: unknown) => {
    if (!authorized(event)) return;
    if (value === "default" || value === "liquid-glass") deps.setSurfaceStyle(value);
  });
  listen("desktop:live", (event: Electron.IpcMainEvent, value: unknown) => {
    if (authorized(event)) deps.live.set(value);
  });
  listen("desktop:ring", (event: Electron.IpcMainEvent, value: unknown) => {
    if (authorized(event)) deps.ring.ring(value);
  });
  listen("desktop:ring-stop", (event: Electron.IpcMainEvent, id: unknown) => {
    if (authorized(event)) deps.ring.stop(id);
  });
  listen("desktop:theme-source", (event: Electron.IpcMainEvent, value: unknown) => {
    if (!authorized(event)) return;
    const theme = parseDesktopThemeSource(value);
    if (theme) deps.setThemeSource(theme);
  });
  listen("desktop:html-sandbox-status", (event: Electron.IpcMainEvent) => {
    event.returnValue = authorized(event) && deps.htmlSandbox
      ? deps.htmlSandbox.status()
      : unverifiedHtmlSandboxStatus();
  });
  ipcMain.handle("desktop:html-sandbox-open", (event, options: unknown) => {
    if (!authorized(event) || !deps.htmlSandbox) return { ok: false, error: "sandbox_unverified" };
    return deps.htmlSandbox.openDetached(options);
  });
  ipcMain.handle("desktop:html-sandbox-update", (event, options: unknown) => {
    if (!authorized(event) || !deps.htmlSandbox) return { ok: false, error: "sandbox_unverified" };
    return deps.htmlSandbox.updateDetached(options);
  });
  ipcMain.handle("desktop:html-sandbox-close", (event, id: unknown) => {
    if (!authorized(event) || !deps.htmlSandbox) return undefined;
    return deps.htmlSandbox.closeDetached(id);
  });
  return () => {
    cleanupDictation();
    if (webContentsAlive()) {
      window.webContents.removeListener("did-start-navigation", onNavigation);
      window.webContents.removeListener("render-process-gone", cleanupDictation);
    }
    window.removeListener("closed", cleanupDictation);
    app.removeListener("before-quit", onQuit);
    deps.notifications.closeAll();
    const release = releaseOwnership();
    if (!release) return;
    for (const name of names) ipcMain.removeAllListeners(name);
    for (const name of handlers) ipcMain.removeHandler(name);
  };
}
