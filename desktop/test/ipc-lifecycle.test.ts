import assert from "node:assert/strict";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { EventEmitter } from "node:events";
import { registerHooks } from "node:module";
import { PassThrough } from "node:stream";
import test from "node:test";
import type { BrowserWindow } from "electron";
import { PageRoutes } from "../src/page-routes.js";
import { parseHubAddress } from "../src/urls.js";

const STUB_KEY = "__personaDesktopIpcLifecycleStub";
let stubSeq = 0;

class FakeChild extends EventEmitter {
  stdin = new PassThrough();
  stdout = new PassThrough();
  stderr = new PassThrough();
  killed = false;
  killedSignal: NodeJS.Signals | number | undefined;
  kill(signal?: NodeJS.Signals | number): boolean {
    this.killed = true;
    this.killedSignal = signal;
    return true;
  }
}

class FakeNotification extends EventEmitter {
  static isSupported(): boolean { return true; }
  shown = false;
  closed = false;
  constructor(public readonly options: unknown) {
    super();
    const state = (globalThis as Record<string, unknown>)[STUB_KEY] as StubState;
    state.notifications.push(this);
  }
  show(): void { this.shown = true; }
  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.emit("close");
  }
}

interface FakeFrame {
  url: string;
  detached?: boolean;
}

interface FakeWindow extends EventEmitter {
  readonly webContents: EventEmitter & {
    mainFrame: FakeFrame | null;
    destroyed: boolean;
    isDestroyed(): boolean;
    readonly sent: Array<{ channel: string; payload: unknown }>;
    send(channel: string, payload: unknown): void;
  };
  destroyed: boolean;
  isDestroyed(): boolean;
}

function createFakeWindow(url: string): FakeWindow {
  let currentMainFrame: FakeFrame | null = { url, detached: false };
  const sent: Array<{ channel: string; payload: unknown }> = [];
  const emitter = new EventEmitter();
  const baseRemoveListener = emitter.removeListener.bind(emitter);
  const webContents = Object.assign(emitter, {
    destroyed: false,
    isDestroyed() { return webContents.destroyed; },
    sent,
    send(channel: string, payload: unknown) {
      if (webContents.destroyed) throw new TypeError("Object has been destroyed");
      sent.push({ channel, payload });
    },
    removeListener(eventName: string | symbol, listener: (...args: unknown[]) => void) {
      if (webContents.destroyed) throw new TypeError("Object has been destroyed");
      return baseRemoveListener(eventName, listener);
    },
  });
  Object.defineProperty(webContents, "mainFrame", {
    enumerable: true,
    get() {
      if (webContents.destroyed) throw new TypeError("Object has been destroyed");
      return currentMainFrame;
    },
    set(value: FakeFrame | null) {
      currentMainFrame = value;
    },
  });
  const win = Object.assign(new EventEmitter(), {
    webContents: webContents as FakeWindow["webContents"],
    destroyed: false,
    isDestroyed() { return win.destroyed; },
  });
  return win;
}

interface StubState {
  notifications: FakeNotification[];
  children: FakeChild[];
  launch: () => ChildProcessWithoutNullStreams;
  app: EventEmitter & {
    getAppPath(): string;
    getLoginItemSettings(): { openAtLogin: boolean; status: string };
    setLoginItemSettings(): void;
    setBadgeCount(): boolean;
    dock: { setBadge(): void };
  };
  ipcMain: {
    listeners: Map<string, Array<(event: unknown, ...args: unknown[]) => void>>;
    handlers: Map<string, (event: unknown, ...args: unknown[]) => unknown>;
    on(channel: string, fn: (event: unknown, ...args: unknown[]) => void): void;
    removeAllListeners(channel: string): void;
    handle(channel: string, fn: (event: unknown, ...args: unknown[]) => unknown): void;
    removeHandler(channel: string): void;
  };
}

async function loadIPCWithStubs(t: test.TestContext) {
  const notifications: FakeNotification[] = [];
  const children: FakeChild[] = [];
  const listeners = new Map<string, Array<(event: unknown, ...args: unknown[]) => void>>();
  const handlers = new Map<string, (event: unknown, ...args: unknown[]) => unknown>();

  const app = Object.assign(new EventEmitter(), {
    getAppPath: () => "/fake/app",
    getLoginItemSettings: () => ({ openAtLogin: false, status: "not-registered" }),
    setLoginItemSettings: () => {},
    setBadgeCount: () => true,
    dock: { setBadge: () => {} },
  });

  const ipcMain = {
    listeners,
    handlers,
    on(channel: string, fn: (event: unknown, ...args: unknown[]) => void) {
      const list = listeners.get(channel) ?? [];
      list.push(fn);
      listeners.set(channel, list);
    },
    removeAllListeners(channel: string) {
      listeners.delete(channel);
    },
    handle(channel: string, fn: (event: unknown, ...args: unknown[]) => unknown) {
      handlers.set(channel, fn);
    },
    removeHandler(channel: string) {
      handlers.delete(channel);
    },
  };

  const state: StubState = {
    notifications,
    children,
    launch: () => {
      const child = new FakeChild();
      children.push(child);
      return child as unknown as ChildProcessWithoutNullStreams;
    },
    app,
    ipcMain,
  };
  (globalThis as Record<string, unknown>)[STUB_KEY] = state;

  const caseId = ++stubSeq;
  const electronUrl = `virtual:electron-ipc-lifecycle?case=${caseId}`;
  const dictationProxyUrl = `virtual:dictation-ipc-lifecycle?case=${caseId}`;
  const realDictationUrl = new URL("../src/dictation.js", import.meta.url).href;
  const meetingProxyUrl = `virtual:meeting-ipc-lifecycle?case=${caseId}`;
  const realMeetingUrl = new URL("../src/meeting-transcription.js", import.meta.url).href;

  const hooks = registerHooks({
    resolve(specifier, context, nextResolve) {
      if (specifier === "electron") return { url: electronUrl, shortCircuit: true };
      if (specifier === "./dictation.js" && context.parentURL?.includes("/src/ipc.js")) {
        return { url: dictationProxyUrl, shortCircuit: true };
      }
      if (specifier === "./meeting-transcription.js" && context.parentURL?.includes("/src/ipc.js")) {
        return { url: meetingProxyUrl, shortCircuit: true };
      }
      return nextResolve(specifier, context);
    },
    load(url, context, nextLoad) {
      if (url === electronUrl) {
        return {
          format: "module",
          shortCircuit: true,
          source: `const s = globalThis[${JSON.stringify(STUB_KEY)}];
export const app = s.app;
export const ipcMain = s.ipcMain;
export const Notification = s.Notification;
export const nativeImage = { createFromDataURL: () => ({}) };`,
        };
      }
      if (url === dictationProxyUrl) {
        return {
          format: "module",
          shortCircuit: true,
          source: `import { DesktopDictation as RealDesktopDictation, dictationHelperPath } from ${JSON.stringify(realDictationUrl)};
const s = globalThis[${JSON.stringify(STUB_KEY)}];
export { dictationHelperPath };
export class DesktopDictation extends RealDesktopDictation {
  constructor(send, helper) {
    super(send, helper, s.launch, () => true);
  }
}`,
        };
      }
      if (url === meetingProxyUrl) {
        return {
          format: "module",
          shortCircuit: true,
          source: `import { DesktopMeetingTranscription as RealMeetingTranscription, meetingTranscriptionHelperPath } from ${JSON.stringify(realMeetingUrl)};
const s = globalThis[${JSON.stringify(STUB_KEY)}];
export { meetingTranscriptionHelperPath };
export class DesktopMeetingTranscription extends RealMeetingTranscription {
  constructor(send, helper) {
    super(send, helper, s.launch, () => true);
  }
}`,
        };
      }
      return nextLoad(url, context);
    },
  });
  (state as unknown as Record<string, unknown>).Notification = FakeNotification;

  t.after(() => {
    hooks.deregister();
    delete (globalThis as Record<string, unknown>)[STUB_KEY];
  });

  const mod = await import(`../src/ipc.js?case=${caseId}`) as typeof import("../src/ipc.js");
  return { state, installDesktopIPC: mod.installDesktopIPC, DesktopNotifications: mod.DesktopNotifications };
}

function makeDeps(hubUrl: string, notifications: import("../src/ipc.js").DesktopNotifications, live: unknown[] = [], rings: unknown[] = []) {
  const hub = parseHubAddress(hubUrl);
  return {
    live: { set: (value: unknown) => void live.push(value), clear: () => void live.push("cleared") },
    ring: { ring: (value: unknown) => void rings.push(value), stop: (id: unknown) => void rings.push(`stop ${String(id)}`), stopAll: () => void rings.push("stop all") },
    hub: () => hub,
    notifications,
    presence: () => ({ active: true, notifies: true }),
    openLocalSettings: () => {},
    routes: new PageRoutes(() => {}),
    island: {
      status: () => ({ supported: false, enabled: false }),
      set: async () => ({ supported: false, enabled: false }),
      state: () => {},
    },
    windowChrome: () => ({ unifiedTitlebar: false, fullScreen: false, focused: true }),
    setSurfaceStyle: () => {},
    setThemeSource: () => {},
  };
}

function sendSync(state: StubState, win: FakeWindow, channel: string, ...args: unknown[]): unknown {
  const list = state.ipcMain.listeners.get(channel) ?? [];
  assert.ok(list.length > 0, `expected listener on ${channel}`);
  const event: { sender: FakeWindow["webContents"]; senderFrame: FakeWindow["webContents"]["mainFrame"]; returnValue?: unknown } = {
    sender: win.webContents,
    senderFrame: win.webContents.mainFrame,
  };
  for (const fn of list) fn(event, ...args);
  return event.returnValue;
}

async function invoke(state: StubState, win: FakeWindow, channel: string, ...args: unknown[]): Promise<unknown> {
  const fn = state.ipcMain.handlers.get(channel);
  assert.ok(fn, `expected handler on ${channel}`);
  return fn({ sender: win.webContents, senderFrame: win.webContents.mainFrame }, ...args);
}

test("retired hub-window cleanup still closes its own notifications after a replacement takes IPC ownership", async (t) => {
  const { state, installDesktopIPC, DesktopNotifications } = await loadIPCWithStubs(t);
  const hubUrl = "https://hub.example/";
  const win1 = createFakeWindow(hubUrl);
  const win2 = createFakeWindow(hubUrl);
  const opened: string[] = [];

  const notifications1 = new DesktopNotifications(route => { opened.push(`win1:${route}`); });
  const notifications2 = new DesktopNotifications(route => { opened.push(`win2:${route}`); });

  const cleanup1 = installDesktopIPC(win1 as unknown as BrowserWindow, makeDeps(hubUrl, notifications1));
  const shown1 = sendSync(state, win1, "desktop:notify", { title: "Alert 1", body: "body 1", tag: "t1", route: "/s/one" });
  assert.equal(shown1, true);
  assert.equal(state.notifications.length, 1);
  const notif1 = state.notifications[0]!;
  assert.equal(notif1.shown, true);
  assert.equal(notif1.closed, false);

  // A replacement hub window installs IPC before the retired window's cleanup runs.
  const cleanup2 = installDesktopIPC(win2 as unknown as BrowserWindow, makeDeps(hubUrl, notifications2));
  const shown2 = sendSync(state, win2, "desktop:notify", { title: "Alert 2", body: "body 2", tag: "t2", route: "/s/two" });
  assert.equal(shown2, true);
  assert.equal(state.notifications.length, 2);
  const notif2 = state.notifications[1]!;

  // Retired window closes: its notifications must be closed, while the replacement's IPC channels and notifications remain intact.
  win1.destroyed = true;
  cleanup1();
  assert.equal(notif1.closed, true, "retired window cleanup must close its own notifications even after losing IPC ownership");
  assert.equal(notif2.closed, false, "retired window cleanup must not close the replacement window's notifications");
  assert.ok(state.ipcMain.listeners.has("desktop:notify"), "replacement window must keep IPC channel listeners");
  assert.ok(state.ipcMain.handlers.has("desktop:dictation-start"), "replacement window must keep IPC invoke handlers");

  // Cleanup of the active replacement window closes its notifications and clears process-wide IPC channels.
  cleanup2();
  assert.equal(notif2.closed, true);
  assert.equal(state.ipcMain.listeners.has("desktop:notify"), false);
  assert.equal(state.ipcMain.handlers.has("desktop:dictation-start"), false);
  assert.deepEqual(opened, []);
});

test("renderer crash cancels active dictation helper and cleanup detaches the listener", async (t) => {
  const { state, installDesktopIPC, DesktopNotifications } = await loadIPCWithStubs(t);
  const hubUrl = "https://hub.example/";
  const win = createFakeWindow(hubUrl);
  const notifications = new DesktopNotifications(() => {});

  const cleanup = installDesktopIPC(win as unknown as BrowserWindow, makeDeps(hubUrl, notifications));
  const firstStart = await invoke(state, win, "desktop:dictation-start", { lang: "en-US" });
  assert.deepEqual(firstStart, { ok: true });
  assert.equal(state.children.length, 1);
  const child1 = state.children[0]!;
  assert.equal(child1.killed, false);

  // Renderer process crashes while dictation is active: helper must be killed and dictation must not remain wedged.
  win.webContents.emit("render-process-gone", {}, { reason: "crashed", exitCode: 1 });
  assert.equal(child1.killed, true, "render-process-gone must kill the active dictation helper process");
  assert.equal(child1.killedSignal, "SIGKILL");

  // After the renderer reloads, starting dictation again must succeed.
  const secondStart = await invoke(state, win, "desktop:dictation-start", { lang: "en-US" });
  assert.deepEqual(secondStart, { ok: true }, "dictation must be restartable after render-process-gone");
  assert.equal(state.children.length, 2);
  const child2 = state.children[1]!;

  // Cleanup on a live window must kill the active dictation child and remove webContents listeners.
  cleanup();
  assert.equal(child2.killed, true);
  assert.equal(win.webContents.listenerCount("render-process-gone"), 0);
  assert.equal(win.webContents.listenerCount("did-start-navigation"), 0);
  assert.equal(state.app.listenerCount("before-quit"), 0);
});

test("the page's live calls and recordings reach the shell, and a document that goes takes them with it (#21379)", async (t) => {
  const { state, installDesktopIPC, DesktopNotifications } = await loadIPCWithStubs(t);
  const hubUrl = "https://hub.example/";
  const win = createFakeWindow(hubUrl);
  const live: unknown[] = [];
  const cleanup = installDesktopIPC(win as unknown as BrowserWindow, makeDeps(hubUrl, new DesktopNotifications(() => {}), live));
  const value = { call: { name: "Persona", muted: false }, offers: { call: true, meeting: true } };
  sendSync(state, win, "desktop:live", value);
  assert.deepEqual(live, [value]);
  // A quit kept on (a call is live and the user said Cancel) ends nothing; one that goes does.
  state.app.emit("before-quit", { defaultPrevented: true });
  assert.deepEqual(live, [value]);
  state.app.emit("before-quit", { defaultPrevented: false });
  assert.deepEqual(live, [value, "cleared"]);
  // The page navigating away clears it too.
  win.webContents.emit("did-start-navigation", {}, hubUrl, false, true);
  assert.deepEqual(live, [value, "cleared", "cleared"]);
  cleanup();
});

test("a ringing call reaches the shell and stops as the page says, and a document that goes stops every ring (#21403)", async (t) => {
  const { state, installDesktopIPC, DesktopNotifications } = await loadIPCWithStubs(t);
  const hubUrl = "https://hub.example/";
  const win = createFakeWindow(hubUrl);
  const rings: unknown[] = [];
  const cleanup = installDesktopIPC(win as unknown as BrowserWindow, makeDeps(hubUrl, new DesktopNotifications(() => {}), [], rings));
  const ring = { id: "call_ring", title: "Urgent call", body: "x", answer: "Answer", decline: "Decline" };
  sendSync(state, win, "desktop:ring", ring);
  sendSync(state, win, "desktop:ring-stop", "call_ring");
  assert.deepEqual(rings, [ring, "stop call_ring"]);
  win.webContents.emit("did-start-navigation", {}, hubUrl, false, true);
  assert.deepEqual(rings.at(-1), "stop all");
  cleanup();
});

test("meeting transcription IPC forwards events to renderer and cancels helper on navigation, crash and cleanup", async (t) => {
  const { state, installDesktopIPC, DesktopNotifications } = await loadIPCWithStubs(t);
  const hubUrl = "https://hub.example/";
  const win = createFakeWindow(hubUrl);
  const cleanup = installDesktopIPC(win as unknown as BrowserWindow, makeDeps(hubUrl, new DesktopNotifications(() => {})));

  assert.equal(sendSync(state, win, "desktop:meeting-transcribe-supported"), true);
  assert.deepEqual(await invoke(state, win, "desktop:meeting-transcribe-start", { lang: "zh-CN" }), { ok: true });
  assert.equal(state.children.length, 1);
  const child1 = state.children[0]!;
  child1.stdout.write(JSON.stringify({ type: "ready" }) + "\n");
  child1.stdout.write(JSON.stringify({ type: "line", start: 0.5, end: 2.1, text: "会议测试。" }) + "\n");
  await new Promise(resolve => setTimeout(resolve, 20));
  assert.deepEqual(win.webContents.sent, [
    { channel: "desktop:meeting-transcribe-event", payload: { type: "ready" } },
    { channel: "desktop:meeting-transcribe-event", payload: { type: "line", start: 0.5, end: 2.1, text: "会议测试。" } },
  ]);

  // Renderer crash cancels active meeting transcription helper and allows restart.
  win.webContents.emit("render-process-gone", {}, { reason: "crashed", exitCode: 1 });
  assert.equal(child1.killed, true);
  assert.equal(child1.killedSignal, "SIGKILL");

  assert.deepEqual(await invoke(state, win, "desktop:meeting-transcribe-start", { lang: "zh-CN" }), { ok: true });
  const child2 = state.children[1]!;
  win.webContents.emit("did-start-navigation", {}, hubUrl, false, true);
  assert.equal(child2.killed, true);

  cleanup();
  assert.equal(state.ipcMain.listeners.has("desktop:meeting-transcribe-supported"), false);
  assert.equal(state.ipcMain.handlers.has("desktop:meeting-transcribe-start"), false);
});

test("IPC authorization rejects null or detached senderFrame without throwing", async (t) => {
  const { state, installDesktopIPC, DesktopNotifications } = await loadIPCWithStubs(t);
  const hubUrl = "https://hub.example/";
  const win = createFakeWindow(hubUrl);
  const cleanup = installDesktopIPC(win as unknown as BrowserWindow, makeDeps(hubUrl, new DesktopNotifications(() => {})));

  // Both senderFrame and mainFrame can be null when an IPC races with frame destruction/navigation.
  win.webContents.mainFrame = null;
  assert.deepEqual(sendSync(state, win, "desktop:presence"), { active: false, notifies: false });
  assert.equal(sendSync(state, win, "desktop:notify", { title: "Alert", body: "b", tag: "t", route: "/s/1" }), false);
  assert.deepEqual(await invoke(state, win, "desktop:dictation-start", { lang: "en-US" }), { ok: false, error: "unavailable" });
  assert.deepEqual(await invoke(state, win, "desktop:island-get"), { supported: false, enabled: false });

  // A detached main frame must not be authorized even if its last URL was on the hub origin.
  win.webContents.mainFrame = { url: hubUrl, detached: true };
  assert.deepEqual(sendSync(state, win, "desktop:presence"), { active: false, notifies: false });
  assert.equal(sendSync(state, win, "desktop:notify", { title: "Alert", body: "b", tag: "t", route: "/s/1" }), false);
  assert.deepEqual(await invoke(state, win, "desktop:dictation-start", { lang: "en-US" }), { ok: false, error: "unavailable" });
  assert.equal(state.children.length, 0);

  cleanup();
});

test("destroyed webContents does not throw during IPC authorization, helper event forwarding, or cleanup", async (t) => {
  const { state, installDesktopIPC, DesktopNotifications } = await loadIPCWithStubs(t);
  const hubUrl = "https://hub.example/";
  const win = createFakeWindow(hubUrl);
  const liveFrame = win.webContents.mainFrame;
  const cleanup = installDesktopIPC(win as unknown as BrowserWindow, makeDeps(hubUrl, new DesktopNotifications(() => {})));

  // Start both helpers while the window and webContents are alive.
  assert.deepEqual(await invoke(state, win, "desktop:dictation-start", { lang: "en-US" }), { ok: true });
  assert.deepEqual(await invoke(state, win, "desktop:meeting-transcribe-start", { lang: "en-US" }), { ok: true });
  assert.equal(state.children.length, 2);
  const dictationChild = state.children[0]!;
  const meetingChild = state.children[1]!;

  // Simulate webContents tearing down before BrowserWindow.isDestroyed() flips to true.
  win.webContents.destroyed = true;

  // IPC calls with the stale sender must return unauthorized fallbacks instead of throwing.
  const presenceEvent: { sender: FakeWindow["webContents"]; senderFrame: FakeFrame | null; returnValue?: unknown } = {
    sender: win.webContents,
    senderFrame: liveFrame,
  };
  for (const fn of state.ipcMain.listeners.get("desktop:presence") ?? []) fn(presenceEvent);
  assert.deepEqual(presenceEvent.returnValue, { active: false, notifies: false });
  const startHandler = state.ipcMain.handlers.get("desktop:dictation-start")!;
  assert.deepEqual(await startHandler({ sender: win.webContents, senderFrame: liveFrame }, { lang: "en-US" }), { ok: false, error: "unavailable" });

  // Helper stdout/close events arriving after webContents destruction must be dropped instead of throwing.
  assert.doesNotThrow(() => {
    dictationChild.stdout.write(JSON.stringify({ type: "ready" }) + "\n");
    meetingChild.stdout.write(JSON.stringify({ type: "ready" }) + "\n");
  });
  assert.deepEqual(win.webContents.sent, []);

  // Cleanup must not throw when removing listeners from an already-destroyed webContents,
  // while still cancelling helpers and releasing IPC channels.
  assert.doesNotThrow(() => cleanup());
  assert.equal(dictationChild.killed, true);
  assert.equal(meetingChild.killed, true);
  assert.equal(state.ipcMain.listeners.has("desktop:presence"), false);
  assert.equal(state.ipcMain.handlers.has("desktop:dictation-start"), false);
});
