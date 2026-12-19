import { EntryPreferences } from "../src/entry-preferences.js";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import test from "node:test";
import type { BrowserWindow } from "electron";
import { SETUP_URL } from "../src/setup-page.js";
import { parseHubAddress } from "../src/urls.js";

const STUB_KEY = "__personaDesktopSetupIpcStub";
let stubSeq = 0;

interface FakeWebContents {
  destroyed: boolean;
  isDestroyed(): boolean;
  readonly mainFrame: { readonly id: number };
  getURL(): string;
}

interface FakeSetupWindow {
  destroyed: boolean;
  isDestroyed(): boolean;
  readonly webContents: FakeWebContents;
}

function createFakeSetupWindow(url = SETUP_URL): { win: FakeSetupWindow; webContents: FakeWebContents } {
  const frame = { id: ++stubSeq };
  const webContents: FakeWebContents = {
    destroyed: false,
    isDestroyed() { return this.destroyed; },
    get mainFrame() {
      if (this.destroyed) throw new TypeError("Object has been destroyed");
      return frame;
    },
    getURL() {
      if (this.destroyed) throw new TypeError("Object has been destroyed");
      return url;
    },
  };
  const win: FakeSetupWindow = {
    destroyed: false,
    isDestroyed() { return this.destroyed; },
    get webContents() {
      if (this.destroyed) throw new TypeError("Object has been destroyed");
      return webContents;
    },
  };
  return { win, webContents };
}

interface StubState {
  ipcMain: {
    handlers: Map<string, (event: unknown, ...args: unknown[]) => Promise<unknown>>;
    handle(channel: string, fn: (event: unknown, ...args: unknown[]) => Promise<unknown>): void;
    removeHandler(channel: string): void;
  };
}

async function loadSetupIPCWithStubs(t: test.TestContext) {
  const handlers = new Map<string, (event: unknown, ...args: unknown[]) => Promise<unknown>>();
  const ipcMain = {
    handlers,
    handle(channel: string, fn: (event: unknown, ...args: unknown[]) => Promise<unknown>) {
      handlers.set(channel, fn);
    },
    removeHandler(channel: string) {
      handlers.delete(channel);
    },
  };
  const state: StubState = { ipcMain };
  (globalThis as Record<string, unknown>)[STUB_KEY] = state;

  const caseId = ++stubSeq;
  const electronUrl = `virtual:electron-setup-ipc?case=${caseId}`;
  const hooks = registerHooks({
    resolve(specifier, context, nextResolve) {
      if (specifier === "electron") return { url: electronUrl, shortCircuit: true };
      return nextResolve(specifier, context);
    },
    load(url, context, nextLoad) {
      if (url === electronUrl) {
        return {
          format: "module",
          shortCircuit: true,
          source: `const s = globalThis[${JSON.stringify(STUB_KEY)}];
export const ipcMain = s.ipcMain;
export const app = {
  isPackaged: true,
  getLocale: () => "en-US",
  getLoginItemSettings: () => ({ openAtLogin: true, status: "enabled" }),
  setLoginItemSettings: () => {},
};
export const net = { fetch: async () => new Response("") };
export const protocol = { handle: () => {} };
export const shell = { openExternal: async () => {} };`,
        };
      }
      return nextLoad(url, context);
    },
  });

  t.after(() => {
    hooks.deregister();
    delete (globalThis as Record<string, unknown>)[STUB_KEY];
  });

  const mod = await import(`../src/setup-ipc.js?case=${caseId}`) as typeof import("../src/setup-ipc.js");
  return { state, installSetupIPC: mod.installSetupIPC };
}

function makeDeps(hubUrl: string) {
  const hub = parseHubAddress(hubUrl);
  return {
    entries: new EntryPreferences("darwin", { update: async () => {} }),
    shortcutChanged: () => {},
    hub: () => hub,
    hasMainWindow: () => false,
    connectionFailed: () => false,
    connect: async () => ({ ok: true }),
  };
}

const SETUP_CHANNELS = [
  "desktop:hub-get",
  "desktop:hub-set",
  "desktop:open-external",
  "desktop:link-status",
  "desktop:link-command",
  "desktop:setup-login-get",
  "desktop:setup-login-set",
  "desktop:setup-shortcut-set",
] as const;

test("retired setup window cleanup does not remove a replacement setup window's IPC handlers", async (t) => {
  const { state, installSetupIPC } = await loadSetupIPCWithStubs(t);
  const first = createFakeSetupWindow();
  const second = createFakeSetupWindow();

  const cleanup1 = installSetupIPC(first.win as unknown as BrowserWindow, makeDeps("https://one.example/"));
  const cleanup2 = installSetupIPC(second.win as unknown as BrowserWindow, makeDeps("https://two.example/"));

  // Retired setup window closes after replacement already installed its handlers.
  first.win.destroyed = true;
  cleanup1();

  for (const channel of SETUP_CHANNELS) {
    assert.ok(state.ipcMain.handlers.has(channel), `replacement setup window must keep ${channel}`);
  }
  const loginHandler = state.ipcMain.handlers.get("desktop:setup-login-get");
  assert.ok(loginHandler);
  const res = await loginHandler({ sender: second.webContents, senderFrame: second.webContents.mainFrame });
  assert.deepEqual(res, { enabled: true, requiresApproval: false });

  // Active setup window cleanup removes all setup channels cleanly and is idempotent.
  cleanup2();
  for (const channel of SETUP_CHANNELS) {
    assert.equal(state.ipcMain.handlers.has(channel), false, `active cleanup must remove ${channel}`);
  }
  cleanup2();
});

test("setup IPC authorization returns false instead of throwing when the window or sender is already destroyed", async (t) => {
  const { state, installSetupIPC } = await loadSetupIPCWithStubs(t);
  const { win, webContents } = createFakeSetupWindow();
  const mainFrame = webContents.mainFrame;

  const cleanup = installSetupIPC(win as unknown as BrowserWindow, makeDeps("https://hub.example/"));
  const hubGet = state.ipcMain.handlers.get("desktop:hub-get");
  const loginGet = state.ipcMain.handlers.get("desktop:setup-login-get");
  assert.ok(hubGet && loginGet);

  // Destroyed BrowserWindow throws on window.webContents access in Electron.
  win.destroyed = true;
  assert.deepEqual(await hubGet({ sender: webContents, senderFrame: mainFrame }), { address: "" });
  assert.deepEqual(await loginGet({ sender: webContents, senderFrame: mainFrame }), { enabled: false });

  // Destroyed WebContents throws on mainFrame / getURL() access in Electron.
  win.destroyed = false;
  webContents.destroyed = true;
  assert.deepEqual(await hubGet({ sender: webContents, senderFrame: mainFrame }), { address: "" });
  assert.deepEqual(await loginGet({ sender: webContents, senderFrame: mainFrame }), { enabled: false });

  cleanup();
});

test("only the active local settings frame can change a registered shortcut and redraw its menu", async t => {
  const { state, installSetupIPC } = await loadSetupIPCWithStubs(t);
  const { win, webContents } = createFakeSetupWindow();
  const deps = makeDeps("https://hub.example/");
  const changed: string[] = [];
  const cleanup = installSetupIPC(win as unknown as BrowserWindow, { ...deps, shortcutChanged: surface => changed.push(surface) });
  t.after(cleanup);
  const set = state.ipcMain.handlers.get("desktop:setup-shortcut-set")!;
  const event = { sender: webContents, senderFrame: webContents.mainFrame };
  await assert.rejects(set({ ...event, senderFrame: {} }, "trayCall", true));
  await assert.rejects(set(event, "island", true));
  await assert.rejects(set(event, "trayCall", "true"));
  assert.deepEqual(changed, []);
  assert.equal(deps.entries.enabled("trayCall"), false);
  await set(event, "trayCall", true);
  await set(event, "locateInSidebar", true);
  assert.equal(deps.entries.enabled("trayCall"), true);
  assert.deepEqual(changed, ["tray", "view"]);
});
