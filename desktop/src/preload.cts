import { contextBridge, ipcRenderer } from "electron";
import type { DesktopBridge, DesktopDictationEvent, DesktopHtmlSandbox, DesktopHtmlSandboxEvent, DesktopHtmlSandboxOpenOptions, DesktopHtmlSandboxStatus, DesktopHtmlSandboxUpdateOptions, DesktopIslandState, DesktopLive, DesktopLiveAction, DesktopMeetingTranscriptionEvent, DesktopNotification, DesktopRing, DesktopRingAction, DesktopPresence, DesktopSurfaceStyle, DesktopThemeSource, DesktopWindowChrome } from "../../spec/desktop-bridge";
import type { DesktopTerminalLocal } from "../../spec/desktop-bridge";

// Fixed, self-contained CommonJS capabilities; no arbitrary IPC, tokens, socket messages or Node access.
// The annotation makes every version-1 capability, including its signature, a compile-time requirement.
// A route for this page waits in the main process until the page's app listens (page-routes.ts, #10282): a new
// document does not listen yet, and onOpenNotification says when it does, after its listener is in place.
ipcRenderer.send("desktop:page-started");

function readVerifiedHtmlSandbox(): DesktopHtmlSandbox | undefined {
  let raw: unknown;
  try {
    raw = ipcRenderer.sendSync("desktop:html-sandbox-status");
  } catch {
    return undefined;
  }
  if (!raw || typeof raw !== "object") return undefined;
  const status = raw as Partial<DesktopHtmlSandboxStatus>;
  if (
    status.mode !== "electron-webrequest" ||
    status.verified !== true ||
    typeof status.frameMarker !== "string" ||
    status.frameMarker.length === 0 ||
    status.partition !== "persona-assistant-html"
  ) {
    return undefined;
  }
  return Object.freeze({
    mode: status.mode,
    verified: true,
    frameMarker: status.frameMarker,
    partition: status.partition,
    openDetached(options: DesktopHtmlSandboxOpenOptions) {
      return ipcRenderer.invoke("desktop:html-sandbox-open", options);
    },
    updateDetached(options: DesktopHtmlSandboxUpdateOptions) {
      return ipcRenderer.invoke("desktop:html-sandbox-update", options);
    },
    closeDetached(id?: string) {
      return ipcRenderer.invoke("desktop:html-sandbox-close", id);
    },
    onEvent(callback: (event: DesktopHtmlSandboxEvent) => void): () => void {
      const listener = (_event: Electron.IpcRendererEvent, event: DesktopHtmlSandboxEvent) => callback(event);
      ipcRenderer.on("desktop:html-sandbox-event", listener);
      return () => { ipcRenderer.removeListener("desktop:html-sandbox-event", listener); };
    },
  });
}

const htmlSandbox = readVerifiedHtmlSandbox();
const terminalLocal = Object.freeze({
  prepare(target) {
    return ipcRenderer.invoke("desktop:terminal-local-prepare", target)
      .catch(() => ({ ok: false, reason: "unavailable" }));
  },
  confirm(handle, commitment) {
    return ipcRenderer.invoke("desktop:terminal-local-confirm", handle, commitment)
      .catch(() => ({ ok: false, reason: "closed" }));
  },
  read(handle) {
    return ipcRenderer.invoke("desktop:terminal-local-read", handle)
      .catch(() => ({ frames: [], closed: true, reason: "closed" }));
  },
  close(handle) {
    return ipcRenderer.invoke("desktop:terminal-local-close", handle).catch(() => undefined);
  },
} satisfies DesktopTerminalLocal);
const api = Object.freeze({
  version: 1,
  dictationSupported() { return ipcRenderer.sendSync("desktop:dictation-supported") === true; },
  startDictation(options?: { readonly lang?: string }) { return ipcRenderer.invoke("desktop:dictation-start", options); },
  stopDictation() { ipcRenderer.send("desktop:dictation-stop"); },
  cancelDictation() { ipcRenderer.send("desktop:dictation-cancel"); },
  onDictationEvent(callback: (event: DesktopDictationEvent) => void) {
    const listener = (_event: Electron.IpcRendererEvent, event: DesktopDictationEvent) => callback(event);
    ipcRenderer.on("desktop:dictation-event", listener);
    return () => { ipcRenderer.removeListener("desktop:dictation-event", listener); };
  },
  meetingTranscribeSupported() { return ipcRenderer.sendSync("desktop:meeting-transcribe-supported") === true; },
  startMeetingTranscription(options?: { readonly lang?: string }) { return ipcRenderer.invoke("desktop:meeting-transcribe-start", options); },
  pauseMeetingTranscription(paused: boolean) { ipcRenderer.send("desktop:meeting-transcribe-pause", paused); },
  stopMeetingTranscription() { ipcRenderer.send("desktop:meeting-transcribe-stop"); },
  cancelMeetingTranscription() { ipcRenderer.send("desktop:meeting-transcribe-cancel"); },
  onMeetingTranscriptionEvent(callback: (event: DesktopMeetingTranscriptionEvent) => void) {
    const listener = (_event: Electron.IpcRendererEvent, event: DesktopMeetingTranscriptionEvent) => callback(event);
    ipcRenderer.on("desktop:meeting-transcribe-event", listener);
    return () => { ipcRenderer.removeListener("desktop:meeting-transcribe-event", listener); };
  },
  platform: process.platform,
  deviceName: "Persona desktop",
  setBadge(count: number) { ipcRenderer.send("desktop:badge", count); },
  notificationPermission(): string { return ipcRenderer.sendSync("desktop:notification-permission"); },
  notify(notification: DesktopNotification): boolean {
    return ipcRenderer.sendSync("desktop:notify", notification) === true;
  },
  closeNotification(tag: string) { ipcRenderer.send("desktop:notification-close", tag); },
  clearNotifications() { ipcRenderer.send("desktop:notifications-clear"); },
  onOpenNotification(callback: (route: string) => void): () => void {
    const listener = (_event: Electron.IpcRendererEvent, route: string) => callback(route);
    ipcRenderer.on("desktop:notification-open", listener);
    ipcRenderer.send("desktop:notification-listening");
    return () => { ipcRenderer.removeListener("desktop:notification-open", listener); };
  },
  desktopPresence(): DesktopPresence { return ipcRenderer.sendSync("desktop:presence"); },
  onLocateInSidebar(callback: () => void): () => void {
    const listener = () => callback();
    ipcRenderer.on("desktop:locate-in-sidebar", listener);
    return () => { ipcRenderer.removeListener("desktop:locate-in-sidebar", listener); };
  },
  onPresenceChange(callback: (presence: DesktopPresence) => void): () => void {
    const listener = (_event: Electron.IpcRendererEvent, presence: DesktopPresence) => callback(presence);
    ipcRenderer.on("desktop:presence-changed", listener);
    return () => { ipcRenderer.removeListener("desktop:presence-changed", listener); };
  },
  setLaunchAtLogin(enabled: boolean) { return ipcRenderer.invoke("desktop:login-set", enabled); },
  getLaunchAtLogin() { return ipcRenderer.invoke("desktop:login-get"); },
  openLocalSettings() { ipcRenderer.send("desktop:open-local-settings"); },
  getIsland() { return ipcRenderer.invoke("desktop:island-get"); },
  setIslandEnabled(enabled: boolean) { return ipcRenderer.invoke("desktop:island-set", enabled); },
  setIslandState(state: DesktopIslandState) { ipcRenderer.send("desktop:island-state", state); },
  setDevDiagnostics(on: boolean) { return ipcRenderer.invoke("desktop:dev-diagnostics-set", on); },
  readDevDiagnostics() { return ipcRenderer.invoke("desktop:dev-diagnostics-read"); },
  windowChrome(): DesktopWindowChrome { return ipcRenderer.sendSync("desktop:window-chrome"); },
  onWindowChromeChange(callback: (chrome: DesktopWindowChrome) => void): () => void {
    const listener = (_event: Electron.IpcRendererEvent, chrome: DesktopWindowChrome) => callback(chrome);
    ipcRenderer.on("desktop:window-chrome-changed", listener);
    return () => { ipcRenderer.removeListener("desktop:window-chrome-changed", listener); };
  },
  setSurfaceStyle(style: DesktopSurfaceStyle) { ipcRenderer.send("desktop:surface-style", style); },
  setThemeSource(theme: DesktopThemeSource) { ipcRenderer.send("desktop:theme-source", theme); },
  setLive(live: DesktopLive) { ipcRenderer.send("desktop:live", live); },
  onLiveAction(callback: (action: DesktopLiveAction) => void): () => void {
    const listener = (_event: Electron.IpcRendererEvent, action: DesktopLiveAction) => callback(action);
    ipcRenderer.on("desktop:live-action", listener);
    return () => { ipcRenderer.removeListener("desktop:live-action", listener); };
  },
  // the main process grants the page's screen share (display-capture.ts, #21411); the system's sound comes with it on
  // Windows only
  displayCapture() { return { sound: process.platform === "win32" }; },
  ring(ring: DesktopRing) { ipcRenderer.send("desktop:ring", ring); },
  stopRing(id: string) { ipcRenderer.send("desktop:ring-stop", id); },
  onRingAction(callback: (id: string, action: DesktopRingAction) => void): () => void {
    const listener = (_event: Electron.IpcRendererEvent, id: string, action: DesktopRingAction) => callback(id, action);
    ipcRenderer.on("desktop:ring-action", listener);
    return () => { ipcRenderer.removeListener("desktop:ring-action", listener); };
  },
  ...(htmlSandbox ? { htmlSandbox } : {}),
  ...(process.platform === "darwin" && process.isMainFrame ? { terminalLocal } : {}),
} satisfies DesktopBridge);

contextBridge.exposeInMainWorld("personaDesktop", api);
