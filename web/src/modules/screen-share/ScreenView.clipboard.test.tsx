// @vitest-environment jsdom
// The live screen's clipboard and tab title on the web page (#34991): a Linux desktop's VNC copies onto this clipboard
// (or on the next click when the browser refused), Ctrl+V on the screen sends this clipboard before V, and the tab says
// which computer and whether it is connected.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

type KeyCall = [number, string | null, boolean | undefined];
type FakeRFB = EventTarget & { viewOnly: boolean; keys: KeyCall[]; pasted: string[]; canvas: HTMLCanvasElement };
const rfbs = vi.hoisted(() => [] as FakeRFB[]);
vi.mock("@novnc/novnc", () => ({
  default: class extends EventTarget {
    viewOnly = true;
    keys: KeyCall[] = [];
    pasted: string[] = [];
    canvas = document.createElement("canvas");
    constructor(target: HTMLElement) {
      super();
      this.canvas.tabIndex = -1;
      target.append(this.canvas);
      // noVNC listens on its canvas: a key that reaches it goes to the remote as it is
      this.canvas.addEventListener("keydown", (e) => this.keys.push([0, (e as KeyboardEvent).code, true]));
      rfbs.push(this as unknown as FakeRFB);
    }
    sendKey(keysym: number, code: string | null, down?: boolean) {
      this.keys.push([keysym, code, down]);
    }
    clipboardPasteFrom(text: string) {
      this.pasted.push(text);
    }
    focus() {}
    sendCredentials() {}
    disconnect() {
      this.canvas.remove();
    }
  },
}));
vi.mock("../../views/theme", () => ({}));
vi.mock("./aes", () => ({ ensureSubtleAES: () => {} }));
vi.mock("../../lib/api", async (actual) => {
  const { mockUrlSignResponse } = await import("../../test/url-sign-fixture");
  return {
    ...(await actual<typeof import("../../lib/api")>()),
    api: async (path: string, init?: { json?: unknown }) =>
      path === "/auth/url-sign" ? mockUrlSignResponse(init)
      : path === "/machines" ? { machines: [{ id: "studio", name: "Studio Desktop", online: true, desktop: { vnc: true, port: 5900 } }] }
      : { vnc: true, port: 5900, security_types: [1] },
  };
});
import { ScreenView } from "./ScreenView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let clipboard: { readText: ReturnType<typeof vi.fn>; writeText: ReturnType<typeof vi.fn> };
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const button = (text: string) => [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(text));
const open = async () => {
  act(() => root.render(<ScreenView target={{ mid: "studio", token: "tok", embedded: false, name: "studio", keep: "", unlock: false }} />));
  await flush();
  const r = rfbs.at(-1)!;
  act(() => void r.dispatchEvent(new CustomEvent("connect", { detail: {} })));
  await flush();
  return r;
};
const takeControl = async () => {
  act(() => button("接管")!.click());
  await flush();
};

beforeEach(() => {
  rfbs.length = 0;
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ left: 0, top: 0, right: 480, bottom: 400, width: 480, height: 400, x: 0, y: 0, toJSON() {} });
  clipboard = { readText: vi.fn(async () => "local text"), writeText: vi.fn(async () => {}) };
  Object.defineProperty(navigator, "clipboard", { value: clipboard, configurable: true });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  localStorage.clear();
  vi.restoreAllMocks();
});

describe("ScreenView clipboard", () => {
  it("puts what the remote copies on this clipboard", async () => {
    const r = await open();
    await takeControl();
    act(() => void r.dispatchEvent(new CustomEvent("clipboard", { detail: { text: "https://example.com/very/long?x=中文" } })));
    await flush();
    expect(clipboard.writeText).toHaveBeenCalledWith("https://example.com/very/long?x=中文");
  });

  it("writes a refused remote copy on the next click on the screen", async () => {
    clipboard.writeText.mockRejectedValueOnce(new DOMException("no gesture", "NotAllowedError"));
    const r = await open();
    await takeControl();
    act(() => void r.dispatchEvent(new CustomEvent("clipboard", { detail: { text: "copied there" } })));
    await flush();
    expect(clipboard.writeText).toHaveBeenCalledTimes(1);
    act(() => void r.canvas.dispatchEvent(new Event("pointerdown", { bubbles: true })));
    await flush();
    expect(clipboard.writeText).toHaveBeenCalledTimes(2);
    expect(clipboard.writeText).toHaveBeenLastCalledWith("copied there");
  });

  it("adds no control to the bar: the clipboard works by itself", async () => {
    await open();
    await takeControl();
    expect(host.querySelector("[data-testid=screen-clipboard]")).toBeNull();
    expect(host.querySelector("[data-testid=screen-keys]")).toBeNull();
  });

  it("Ctrl+V on the screen sends this clipboard, then V, and noVNC never sees the press (no native paste in jsdom: the read)", async () => {
    const r = await open();
    await takeControl();
    act(() => void r.canvas.dispatchEvent(new KeyboardEvent("keydown", { code: "KeyV", key: "v", ctrlKey: true, bubbles: true, cancelable: true })));
    await act(async () => { await new Promise((res) => setTimeout(res, 600)); });
    expect(clipboard.readText).toHaveBeenCalled();
    expect(r.pasted).toEqual(["local text"]);
    expect(r.keys).toEqual([[0x76, "KeyV", undefined]]);
    // any other key still reaches noVNC
    act(() => void r.canvas.dispatchEvent(new KeyboardEvent("keydown", { code: "KeyL", key: "l", ctrlKey: true, bubbles: true, cancelable: true })));
    expect(r.keys.at(-1)).toEqual([0, "KeyL", true]);
  });

});

describe("ScreenView tab title", () => {
  it("names the computer and VNC, with the state while not live", async () => {
    const r = await open();
    expect(document.title).toBe("Studio Desktop · 屏幕(VNC)");
    act(() => void r.dispatchEvent(new CustomEvent("disconnect", { detail: { clean: true } })));
    await flush();
    expect(document.title).toBe("Studio Desktop · 屏幕(VNC) · 已断开");
  });
});
