// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import FRAME_SCRIPT from "./frame.js?raw";
import { runCard, type RunningCard, type RuntimeState } from "./host";
import { BODY_ID, type FromWorker, type ToWorker } from "./protocol";
import { FRAME_SANDBOX, frameShell } from "./sanitize";
import { P_TOKEN_NAMES } from "./theme-tokens";

interface FakeBitmap {
  readonly width: number;
  readonly height: number;
  close: ReturnType<typeof vi.fn>;
}

function makeBitmap(width = 64, height = 48): FakeBitmap {
  return { width, height, close: vi.fn() };
}

class FakeWorker {
  onmessage: ((e: MessageEvent<FromWorker>) => void) | null = null;
  onerror: ((e: Event) => void) | null = null;
  readonly posted: { msg: ToWorker; transfer: Transferable[] }[] = [];
  terminated = false;

  postMessage(msg: ToWorker, transfer: Transferable[] = []) {
    this.posted.push({ msg, transfer });
  }

  terminate() {
    this.terminated = true;
  }

  emit(data: FromWorker) {
    this.onmessage?.({ data } as MessageEvent<FromWorker>);
  }
}

function canvasInsertOps(id: number, width = "64", height = "48"): string {
  return JSON.stringify([["t", BODY_ID, 0, [id, "canvas", [["width", width], ["height", height]], [], ""]]]);
}

function divInsertOps(id: number): string {
  return JSON.stringify([["t", BODY_ID, 0, [id, "div", [], [], ""]]]);
}

function removeOps(id: number): string {
  return JSON.stringify([["r", id]]);
}

function extractNonce(srcdoc: string): string {
  const m = srcdoc.match(/script-src 'nonce-([A-Za-z0-9_-]+)'/);
  if (!m) throw new Error(`missing nonce in frame srcdoc: ${srcdoc}`);
  return m[1];
}

async function flushMicrotasks(): Promise<void> {
  for (let i = 0; i < 6; i++) await Promise.resolve();
}

describe("runCard canvas bitmap buffering", () => {
  const activeCards: RunningCard[] = [];
  const activeFrames: HTMLIFrameElement[] = [];

  beforeEach(() => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: true,
        clone: () => ({}),
        arrayBuffer: async () => new ArrayBuffer(0),
      }),
    );
    const fakeModule = {} as WebAssembly.Module;
    if ("compileStreaming" in WebAssembly) {
      vi.spyOn(WebAssembly, "compileStreaming").mockResolvedValue(fakeModule);
    }
    vi.spyOn(WebAssembly, "compile").mockResolvedValue(fakeModule);
  });

  afterEach(() => {
    while (activeCards.length) activeCards.pop()?.stop();
    while (activeFrames.length) activeFrames.pop()?.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  async function startCard() {
    const frame = document.createElement("iframe");
    frame.setAttribute("sandbox", FRAME_SANDBOX);
    document.body.appendChild(frame);
    activeFrames.push(frame);

    const contentWindow = frame.contentWindow;
    if (!contentWindow) throw new Error("jsdom iframe missing contentWindow");
    const sentToFrame: { msg: Record<string, unknown>; targetOrigin: string; transfer: Transferable[] | undefined }[] = [];
    const postSpy = vi
      .spyOn(contentWindow, "postMessage")
      .mockImplementation((msg: unknown, targetOrigin?: string | WindowPostMessageOptions, transfer?: Transferable[]) => {
        sentToFrame.push({
          msg: msg as Record<string, unknown>,
          targetOrigin: typeof targetOrigin === "string" ? targetOrigin : "",
          transfer,
        });
      });

    const worker = new FakeWorker();
    const states: RuntimeState[] = [];
    const card = runCard({
      frame,
      html: "<canvas></canvas>",
      info: { width: 320, height: 240, dpr: 1, lang: "en", dark: false },
      onBridge: async () => false,
      onState: (s) => states.push(s),
      worker: () => worker as unknown as Worker,
    });
    activeCards.push(card);

    await flushMicrotasks();
    expect(worker.posted.some((p) => p.msg.type === "start")).toBe(true);
    const nonce = extractNonce(frame.srcdoc);

    const markFrameReady = () => {
      window.dispatchEvent(new MessageEvent("message", { source: contentWindow, data: { n: nonce, ready: true } }));
    };

    return { frame, contentWindow, sentToFrame, postSpy, worker, states, card, nonce, markFrameReady };
  }

  it("buffers a canvas bitmap that arrives before iframe ready and transfers it after queued ops", async () => {
    const { worker, sentToFrame, markFrameReady } = await startCard();
    const bitmap = makeBitmap();

    worker.emit({ type: "ops", ops: canvasInsertOps(10) });
    worker.emit({ type: "bitmap", id: 10, bitmap: bitmap as unknown as ImageBitmap });

    expect(sentToFrame).toHaveLength(0);
    expect(bitmap.close).not.toHaveBeenCalled();

    markFrameReady();

    expect(sentToFrame).toHaveLength(2);
    expect(sentToFrame[0].msg.ops).toBeDefined();
    expect(sentToFrame[1].msg.bm).toBe(10);
    expect(sentToFrame[1].msg.b).toBe(bitmap);
    expect(sentToFrame[1].transfer).toEqual([bitmap]);
    expect(bitmap.close).not.toHaveBeenCalled();
  });

  it("replaces an earlier buffered bitmap for the same canvas id and closes the superseded one", async () => {
    const { worker, sentToFrame, markFrameReady } = await startCard();
    const first = makeBitmap();
    const second = makeBitmap();

    worker.emit({ type: "ops", ops: canvasInsertOps(11) });
    worker.emit({ type: "bitmap", id: 11, bitmap: first as unknown as ImageBitmap });
    worker.emit({ type: "bitmap", id: 11, bitmap: second as unknown as ImageBitmap });

    expect(first.close).toHaveBeenCalledTimes(1);
    expect(second.close).not.toHaveBeenCalled();

    markFrameReady();

    const bitmapMsgs = sentToFrame.filter((m) => "bm" in m.msg);
    expect(bitmapMsgs).toHaveLength(1);
    expect(bitmapMsgs[0].msg.bm).toBe(11);
    expect(bitmapMsgs[0].msg.b).toBe(second);
    expect(bitmapMsgs[0].transfer).toEqual([second]);
    expect(second.close).not.toHaveBeenCalled();
  });

  it("closes a buffered bitmap if its canvas node is removed before iframe ready", async () => {
    const { worker, sentToFrame, markFrameReady } = await startCard();
    const bitmap = makeBitmap();

    worker.emit({ type: "ops", ops: canvasInsertOps(12) });
    worker.emit({ type: "bitmap", id: 12, bitmap: bitmap as unknown as ImageBitmap });
    expect(bitmap.close).not.toHaveBeenCalled();

    worker.emit({ type: "ops", ops: removeOps(12) });
    expect(bitmap.close).toHaveBeenCalledTimes(1);

    markFrameReady();

    expect(sentToFrame.filter((m) => "bm" in m.msg)).toHaveLength(0);
    expect(bitmap.close).toHaveBeenCalledTimes(1);
  });

  it("closes buffered bitmaps when the card stops before iframe ready", async () => {
    const { worker, card, sentToFrame, markFrameReady } = await startCard();
    const bitmap = makeBitmap();

    worker.emit({ type: "ops", ops: canvasInsertOps(13) });
    worker.emit({ type: "bitmap", id: 13, bitmap: bitmap as unknown as ImageBitmap });
    expect(bitmap.close).not.toHaveBeenCalled();

    card.stop();
    expect(bitmap.close).toHaveBeenCalledTimes(1);

    markFrameReady();
    expect(sentToFrame).toHaveLength(0);
  });

  it("immediately closes bitmaps targeting non-canvas nodes or arriving after stop", async () => {
    const { worker, card, sentToFrame, markFrameReady } = await startCard();
    const divBitmap = makeBitmap();
    const lateBitmap = makeBitmap();

    worker.emit({ type: "ops", ops: divInsertOps(14) });
    worker.emit({ type: "bitmap", id: 14, bitmap: divBitmap as unknown as ImageBitmap });
    expect(divBitmap.close).toHaveBeenCalledTimes(1);

    markFrameReady();
    expect(sentToFrame.filter((m) => "bm" in m.msg)).toHaveLength(0);

    worker.emit({ type: "ops", ops: canvasInsertOps(15) });
    card.stop();
    worker.emit({ type: "bitmap", id: 15, bitmap: lateBitmap as unknown as ImageBitmap });
    expect(lateBitmap.close).toHaveBeenCalledTimes(1);
  });

  it("closes a bitmap instead of leaking when the iframe is detached or postMessage fails", async () => {
    const { frame, worker, sentToFrame, postSpy, markFrameReady } = await startCard();
    const detachedBitmap = makeBitmap();
    const failedTransferBitmap = makeBitmap();

    worker.emit({ type: "ops", ops: canvasInsertOps(16) });
    markFrameReady();
    sentToFrame.length = 0;

    postSpy.mockImplementationOnce(() => {
      throw new Error("transfer failed");
    });
    worker.emit({ type: "bitmap", id: 16, bitmap: failedTransferBitmap as unknown as ImageBitmap });
    expect(failedTransferBitmap.close).toHaveBeenCalledTimes(1);

    Object.defineProperty(frame, "contentWindow", { configurable: true, get: () => null });
    worker.emit({ type: "bitmap", id: 16, bitmap: detachedBitmap as unknown as ImageBitmap });
    expect(detachedBitmap.close).toHaveBeenCalledTimes(1);
    expect(sentToFrame).toHaveLength(0);
  });

  it("injects initial 25 --p-* themeVars and delivers queued + live updateTheme messages under profile extension_web without reloading srcdoc", async () => {
    const frame = document.createElement("iframe");
    frame.setAttribute("sandbox", FRAME_SANDBOX);
    document.body.appendChild(frame);
    activeFrames.push(frame);

    const contentWindow = frame.contentWindow!;
    const sentToFrame: Record<string, unknown>[] = [];
    vi.spyOn(contentWindow, "postMessage").mockImplementation((msg: unknown) => {
      sentToFrame.push(msg as Record<string, unknown>);
    });

    const initialVars = Object.fromEntries(P_TOKEN_NAMES.map((name, i) => [name, `rgb(${i} 10 20)`]));
    const worker = new FakeWorker();
    const card = runCard({
      frame,
      html: "<div>hello</div>",
      profile: "extension_web",
      info: { width: 720, height: 520, dpr: 1, lang: "en", dark: false, profile: "extension_web", bridge: "none" },
      themeVars: initialVars,
      onBridge: async () => false,
      onState: () => {},
      worker: () => worker as unknown as Worker,
    });
    activeCards.push(card);

    await flushMicrotasks();
    const initialSrcdoc = frame.srcdoc;
    for (const token of P_TOKEN_NAMES) {
      expect(initialSrcdoc, token).toContain(`${token}:`);
    }
    const nonce = extractNonce(initialSrcdoc);

    // Theme update before frame ready is queued and flushed on ready after hover enablement.
    const warmVars = { ...initialVars, "--p-page": "rgb(249 248 244)", "--p-accent": "rgb(201 99 60)" };
    card.updateTheme?.(false, warmVars);
    expect(sentToFrame).toHaveLength(0);

    window.dispatchEvent(new MessageEvent("message", { source: contentWindow, data: { n: nonce, ready: true } }));
    expect(sentToFrame).toEqual([
      { hover: true, n: nonce },
      { theme: { dark: false, vars: warmVars }, n: nonce },
    ]);

    // Subsequent live dark switch posts directly without mutating srcdoc or terminating the worker.
    const darkVars = { ...initialVars, "--p-page": "rgb(18 22 38)", "--p-ink": "rgb(242 242 244)" };
    card.updateTheme?.(true, darkVars);
    expect(sentToFrame.at(-1)).toEqual({ theme: { dark: true, vars: darkVars }, n: nonce });
    expect(frame.srcdoc).toBe(initialSrcdoc);
    expect(worker.terminated).toBe(false);
  });

  it("frame.js applyTheme updates color-scheme, meta tag, and safe --p-* vars while rejecting unsafe values", () => {
    const nonce = "NonceForFrameThemeTest01";
    const shell = frameShell(false, nonce, FRAME_SCRIPT, { "--p-page": "#f7f7f9" });
    expect(shell).toContain('<meta name="color-scheme" content="light">');

    const doc = document.implementation.createHTMLDocument("");
    const meta = doc.createElement("meta");
    meta.setAttribute("name", "color-scheme");
    meta.setAttribute("content", "light");
    doc.head.appendChild(meta);
    const scriptEl = doc.createElement("script");
    scriptEl.setAttribute("nonce", nonce);
    Object.defineProperty(scriptEl, "nonce", { value: nonce });
    doc.body.appendChild(scriptEl);
    Object.defineProperty(doc, "currentScript", { value: scriptEl, configurable: true });

    const fakeParent = { postMessage: vi.fn() };
    let onMessage: ((e: { source: unknown; data: unknown }) => void) | null = null;
    const fakeWin = {
      parent: fakeParent,
      addEventListener: (type: string, fn: (e: { source: unknown; data: unknown }) => void) => {
        if (type === "message") onMessage = fn;
      },
    };

    new Function("window", "document", FRAME_SCRIPT)(fakeWin, doc);
    expect(onMessage).not.toBeNull();
    expect(fakeParent.postMessage).toHaveBeenCalledWith({ ready: true, n: nonce }, "*");

    onMessage!({
      source: fakeParent,
      data: {
        n: nonce,
        theme: {
          dark: true,
          vars: {
            "--p-page": "#121626",
            "--p-accent": "expression(alert(1))",
            "--p-surface": "url(https://evil.invalid/x)",
            "--not-p-token": "#ffffff",
          },
        },
      },
    });

    expect(doc.documentElement.style.colorScheme).toBe("dark");
    expect(meta.getAttribute("content")).toBe("dark");
    expect(doc.documentElement.style.getPropertyValue("--p-page")).toBe("#121626");
    expect(doc.documentElement.style.getPropertyValue("--p-accent")).toBe("");
    expect(doc.documentElement.style.getPropertyValue("--p-surface")).toBe("");
    expect(doc.documentElement.style.getPropertyValue("--not-p-token")).toBe("");
  });
});
