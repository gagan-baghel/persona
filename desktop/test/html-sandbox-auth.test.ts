import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { registerHooks } from "node:module";
import test from "node:test";
import type { BrowserWindow, OnBeforeRequestListenerDetails, Session, WebContentsView } from "electron";
import { HTML_SANDBOX_PARTITION, encodeDetachedHtmlDataURL } from "../src/html-sandbox-policy.js";

const STUB_KEY = "__personaDesktopHtmlSandboxAuthStub";
let stubSeq = 0;

interface FakeSession {
  readonly persistent: boolean;
  onBeforeRequestHandler: ((details: OnBeforeRequestListenerDetails, cb: (resp: { cancel?: boolean }) => void) => void) | null;
  isPersistent(): boolean;
  readonly webRequest: {
    onBeforeRequest(handler: FakeSession["onBeforeRequestHandler"]): void;
  };
  setPermissionRequestHandler(handler: (...args: unknown[]) => void): void;
  setPermissionCheckHandler(handler: (...args: unknown[]) => boolean): void;
  setDisplayMediaRequestHandler(handler: (...args: unknown[]) => void): void;
  setCertificateVerifyProc(handler: (...args: unknown[]) => void): void;
}

function createFakeSession(persistent: boolean): FakeSession {
  const ses: FakeSession = {
    persistent,
    onBeforeRequestHandler: null,
    isPersistent() { return ses.persistent; },
    webRequest: {
      onBeforeRequest(handler) { ses.onBeforeRequestHandler = handler; },
    },
    setPermissionRequestHandler() {},
    setPermissionCheckHandler() {},
    setDisplayMediaRequestHandler() {},
    setCertificateVerifyProc() {},
  };
  return ses;
}

function queryBeforeRequest(ses: FakeSession, url: string): boolean {
  assert.ok(ses.onBeforeRequestHandler, "expected detached webRequest.onBeforeRequest handler");
  let cancelled: boolean | undefined;
  ses.onBeforeRequestHandler(
    { url, resourceType: "mainFrame" } as OnBeforeRequestListenerDetails,
    resp => { cancelled = resp.cancel === true; },
  );
  assert.equal(typeof cancelled, "boolean");
  return !cancelled;
}

interface ControlledView {
  readonly webContents: EventEmitter & {
    readonly mainFrame: { url: string };
    destroyed: boolean;
    loadURL(url: string): Promise<void>;
    getURL(): string;
    isDestroyed(): boolean;
    close(): void;
    setWindowOpenHandler(handler: unknown): void;
  };
  setBounds(bounds: unknown): void;
  setBackgroundColor(color: string): void;
  setVisible(visible: boolean): void;
}

function createControlledView(
  detachedSession: FakeSession,
  beforeRequestHook?: (url: string) => Promise<"continue" | "fail-early">,
): ControlledView {
  const mainFrame = { url: "about:blank" };
  const webContents = Object.assign(new EventEmitter(), {
    mainFrame,
    destroyed: false,
    setWindowOpenHandler() {},
    getURL() { return mainFrame.url; },
    async loadURL(url: string) {
      if (beforeRequestHook) {
        const verdict = await beforeRequestHook(url);
        if (verdict === "fail-early") throw new Error("ERR_FAILED_EARLY");
      }
      let navPrevented = false;
      webContents.emit("will-frame-navigate", {
        url,
        isMainFrame: true,
        frame: mainFrame,
        initiator: null,
        preventDefault() { navPrevented = true; },
      });
      if (navPrevented) throw new Error("ERR_ABORTED");
      const allowed = queryBeforeRequest(detachedSession, url);
      if (!allowed) throw new Error("ERR_BLOCKED_BY_CLIENT");
      mainFrame.url = url;
    },
    isDestroyed() { return webContents.destroyed; },
    close() { webContents.destroyed = true; },
  });
  return {
    webContents,
    setBounds() {},
    setBackgroundColor() {},
    setVisible() {},
  };
}

function createFakeMainWindow(hubSession: FakeSession) {
  const childViews: ControlledView[] = [];
  const webContents = Object.assign(new EventEmitter(), {
    mainFrame: { parent: null, url: "https://hub.example:18662/", origin: "https://hub.example:18662", frameTreeNodeId: 1 },
    session: hubSession,
    getURL: () => "https://hub.example:18662/",
    send() {},
  });
  return Object.assign(new EventEmitter(), {
    webContents,
    contentView: {
      childViews,
      addChildView(view: ControlledView) {
        if (!childViews.includes(view)) childViews.push(view);
      },
      removeChildView(view: ControlledView) {
        const idx = childViews.indexOf(view);
        if (idx >= 0) childViews.splice(idx, 1);
      },
    },
    isDestroyed: () => false,
  });
}

async function loadController(t: test.TestContext) {
  const listeners = new Map<string, Array<(event: unknown, ...args: unknown[]) => void>>();
  const ipcMain = {
    on(channel: string, fn: (event: unknown, ...args: unknown[]) => void) {
      const list = listeners.get(channel) ?? [];
      list.push(fn);
      listeners.set(channel, list);
    },
    removeListener(channel: string, fn: (event: unknown, ...args: unknown[]) => void) {
      const list = listeners.get(channel);
      if (!list) return;
      const next = list.filter(item => item !== fn);
      if (next.length === 0) listeners.delete(channel);
      else listeners.set(channel, next);
    },
  };
  const partitions = new Map<string, FakeSession>();
  const session = {
    fromPartition(name: string) {
      let ses = partitions.get(name);
      if (!ses) {
        ses = createFakeSession(name.startsWith("persist:"));
        partitions.set(name, ses);
      }
      return ses;
    },
  };
  (globalThis as Record<string, unknown>)[STUB_KEY] = { ipcMain, session };
  const caseId = ++stubSeq;
  const electronUrl = `virtual:electron-html-sandbox-auth?case=${caseId}`;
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
export const session = s.session;
export class WebContentsView {}`,
        };
      }
      return nextLoad(url, context);
    },
  });
  t.after(() => {
    hooks.deregister();
    delete (globalThis as Record<string, unknown>)[STUB_KEY];
  });
  const mod = await import(`../src/html-sandbox.js?authCase=${caseId}`) as typeof import("../src/html-sandbox.js");
  return { ipcMain, session, HtmlSandboxController: mod.HtmlSandboxController };
}

test("concurrent openDetached with identical HTML does not revoke the second view's one-shot authorization", async t => {
  const { ipcMain, session, HtmlSandboxController } = await loadController(t);
  const hubSession = createFakeSession(true);
  const detachedSession = session.fromPartition(HTML_SANDBOX_PARTITION);
  const win = createFakeMainWindow(hubSession);

  let releaseSecondLoad!: () => void;
  const secondLoadGate = new Promise<void>(resolve => { releaseSecondLoad = resolve; });
  let createdCount = 0;

  const controller = new HtmlSandboxController(win as unknown as BrowserWindow, {
    onEvent() {},
    getDetachedSession: () => detachedSession as unknown as Session,
    createView: () => {
      const idx = ++createdCount;
      const view = createControlledView(detachedSession, async () => {
        if (idx === 2) await secondLoadGate;
        return "continue";
      });
      return view as unknown as WebContentsView;
    },
    ipc: ipcMain as unknown as typeof import("electron").ipcMain,
  });
  t.after(() => controller.dispose());
  assert.equal(controller.install().verified, true);

  const html = "<p>Shared card HTML</p>";
  const bounds = { x: 0, y: 0, width: 320, height: 240 };

  // Start View A and View B concurrently with identical HTML; View A completes (running finally) before View B reaches onBeforeRequest.
  const openA = controller.openDetached({ id: "card-a", displayMode: "side_panel", html, nonce: "n-a", bounds });
  const openB = controller.openDetached({ id: "card-b", displayMode: "side_panel", html, nonce: "n-b", bounds });

  assert.deepEqual(await openA, { ok: true });
  releaseSecondLoad();
  assert.deepEqual(await openB, { ok: true }, "View A's finally must not double-decrement and revoke View B's authorization");
  assert.equal(win.contentView.childViews.length, 2);

  // Neither view may replay the one-shot authorization after both loads finish.
  const dataURL = encodeDetachedHtmlDataURL(html);
  assert.equal(queryBeforeRequest(detachedSession, dataURL), false, "no stale authorization token may remain after both loads complete");
});

test("concurrent updateDetached with identical HTML works regardless of completion order and revokes unused tokens on early failure", async t => {
  const { ipcMain, session, HtmlSandboxController } = await loadController(t);
  const hubSession = createFakeSession(true);
  const detachedSession = session.fromPartition(HTML_SANDBOX_PARTITION);
  const win = createFakeMainWindow(hubSession);

  let pauseFirstUpdate = false;
  let failNextView = false;
  let releaseFirstUpdate!: () => void;
  const firstUpdateGate = new Promise<void>(resolve => { releaseFirstUpdate = resolve; });
  let createdCount = 0;

  const controller = new HtmlSandboxController(win as unknown as BrowserWindow, {
    onEvent() {},
    getDetachedSession: () => detachedSession as unknown as Session,
    createView: () => {
      const idx = ++createdCount;
      const view = createControlledView(detachedSession, async () => {
        if (failNextView) {
          failNextView = false;
          return "fail-early";
        }
        if (idx === 1 && pauseFirstUpdate) {
          pauseFirstUpdate = false;
          await firstUpdateGate;
        }
        return "continue";
      });
      return view as unknown as WebContentsView;
    },
    ipc: ipcMain as unknown as typeof import("electron").ipcMain,
  });
  t.after(() => controller.dispose());
  assert.equal(controller.install().verified, true);

  const bounds = { x: 0, y: 0, width: 320, height: 240 };
  assert.deepEqual(await controller.openDetached({ id: "u1", displayMode: "side_panel", html: "<p>v1</p>", nonce: "n1", bounds }), { ok: true });
  assert.deepEqual(await controller.openDetached({ id: "u2", displayMode: "side_panel", html: "<p>v2</p>", nonce: "n2", bounds }), { ok: true });

  // Concurrent updateDetached with identical HTML where View 2 completes BEFORE View 1 reaches onBeforeRequest (out-of-order).
  pauseFirstUpdate = true;
  const updatedHtml = "<p>Updated shared HTML</p>";
  const upd1 = controller.updateDetached({ id: "u1", html: updatedHtml });
  const upd2 = controller.updateDetached({ id: "u2", html: updatedHtml });

  assert.deepEqual(await upd2, { ok: true });
  releaseFirstUpdate();
  assert.deepEqual(await upd1, { ok: true }, "out-of-order completion of View 2 must not revoke View 1's authorization");
  assert.equal(queryBeforeRequest(detachedSession, encodeDetachedHtmlDataURL(updatedHtml)), false);

  // Early failure before onBeforeRequest must revoke its unused token so it cannot be replayed later.
  failNextView = true;
  const failedHtml = "<p>Failed load HTML</p>";
  assert.deepEqual(
    await controller.openDetached({ id: "u3", displayMode: "side_panel", html: failedHtml, nonce: "n3", bounds }),
    { ok: false, error: "load_failed" },
  );
  assert.equal(
    queryBeforeRequest(detachedSession, encodeDetachedHtmlDataURL(failedHtml)),
    false,
    "failed load before onBeforeRequest must revoke its unused authorization token",
  );
});

test("overlapping updateDetached calls on the same view with identical HTML do not clobber pending navigation authorization", async t => {
  const { ipcMain, session, HtmlSandboxController } = await loadController(t);
  const hubSession = createFakeSession(true);
  const detachedSession = session.fromPartition(HTML_SANDBOX_PARTITION);
  const win = createFakeMainWindow(hubSession);

  let loadSeq = 0;
  let releaseSecondUpdate!: () => void;
  const secondUpdateGate = new Promise<void>(resolve => { releaseSecondUpdate = resolve; });
  let createdView: ControlledView | undefined;

  const controller = new HtmlSandboxController(win as unknown as BrowserWindow, {
    onEvent() {},
    getDetachedSession: () => detachedSession as unknown as Session,
    createView: () => {
      createdView = createControlledView(detachedSession, async () => {
        loadSeq++;
        // Call 1 is openDetached, Call 2 is first updateDetached, Call 3 is overlapping second updateDetached.
        if (loadSeq === 3) await secondUpdateGate;
        return "continue";
      });
      return createdView as unknown as WebContentsView;
    },
    ipc: ipcMain as unknown as typeof import("electron").ipcMain,
  });
  t.after(() => controller.dispose());
  assert.equal(controller.install().verified, true);

  const bounds = { x: 0, y: 0, width: 320, height: 240 };
  assert.deepEqual(
    await controller.openDetached({ id: "same-view", displayMode: "side_panel", html: "<p>init</p>", nonce: "n1", bounds }),
    { ok: true },
  );

  const html = "<p>Shared update</p>";
  const upd1 = controller.updateDetached({ id: "same-view", html });
  const upd2 = controller.updateDetached({ id: "same-view", html });

  assert.deepEqual(await upd1, { ok: true });
  releaseSecondUpdate();
  assert.deepEqual(
    await upd2,
    { ok: true },
    "completing the first updateDetached must not clear the overlapping updateDetached's pending navigation allowance",
  );

  // Neither will-frame-navigate nor onBeforeRequest may permit a replay after both updates finish.
  const dataURL = encodeDetachedHtmlDataURL(html);
  let replayPrevented = false;
  createdView!.webContents.emit("will-frame-navigate", {
    url: dataURL,
    isMainFrame: true,
    frame: createdView!.webContents.mainFrame,
    initiator: null,
    preventDefault() { replayPrevented = true; },
  });
  assert.equal(replayPrevented, true, "will-frame-navigate must deny replay after pending navigations complete");
  assert.equal(queryBeforeRequest(detachedSession, dataURL), false);
});

test("openDetached and updateDetached do not return ok when the view is closed, replaced, or disposed during loadURL", async t => {
  const { ipcMain, session, HtmlSandboxController } = await loadController(t);
  const hubSession = createFakeSession(true);
  const detachedSession = session.fromPartition(HTML_SANDBOX_PARTITION);
  const win = createFakeMainWindow(hubSession);

  const gates: Array<() => void> = [];
  let pauseNextLoad = false;

  const controller = new HtmlSandboxController(win as unknown as BrowserWindow, {
    onEvent() {},
    getDetachedSession: () => detachedSession as unknown as Session,
    createView: () => {
      const view = createControlledView(detachedSession, async () => {
        if (pauseNextLoad) {
          pauseNextLoad = false;
          await new Promise<void>(resolve => { gates.push(resolve); });
        }
        return "continue";
      });
      return view as unknown as WebContentsView;
    },
    ipc: ipcMain as unknown as typeof import("electron").ipcMain,
  });
  t.after(() => controller.dispose());
  assert.equal(controller.install().verified, true);

  const bounds = { x: 0, y: 0, width: 320, height: 240 };

  // 1) View closed while openDetached is awaiting loadURL.
  pauseNextLoad = true;
  const closedOpen = controller.openDetached({ id: "v-close", displayMode: "side_panel", html: "<p>1</p>", nonce: "n1", bounds });
  await controller.closeDetached("v-close");
  gates.shift()!();
  assert.deepEqual(await closedOpen, { ok: false, error: "load_failed" });

  // 2) View replaced by a newer openDetached with the same id while the first openDetached is awaiting loadURL.
  pauseNextLoad = true;
  const staleOpen = controller.openDetached({ id: "v-replace", displayMode: "side_panel", html: "<p>old</p>", nonce: "n-old", bounds });
  const freshOpen = await controller.openDetached({ id: "v-replace", displayMode: "side_panel", html: "<p>new</p>", nonce: "n-new", bounds });
  assert.deepEqual(freshOpen, { ok: true });
  gates.shift()!();
  assert.deepEqual(await staleOpen, { ok: false, error: "load_failed" });
  assert.equal(win.contentView.childViews.length, 1, "replacement view must remain attached");

  // 3) View closed while updateDetached is awaiting loadURL.
  pauseNextLoad = true;
  const closedUpdate = controller.updateDetached({ id: "v-replace", html: "<p>updated</p>" });
  await controller.closeDetached("v-replace");
  gates.shift()!();
  assert.deepEqual(await closedUpdate, { ok: false, error: "not_found" });

  // 4) Controller disposed while openDetached is awaiting loadURL.
  pauseNextLoad = true;
  const disposedOpen = controller.openDetached({ id: "v-dispose", displayMode: "side_panel", html: "<p>dispose</p>", nonce: "n-d", bounds });
  controller.dispose();
  gates.shift()!();
  assert.deepEqual(await disposedOpen, { ok: false, error: "sandbox_unverified" });
});
