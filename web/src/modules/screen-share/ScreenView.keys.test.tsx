// @vitest-environment jsdom
// Keys from an app that embeds the live screen (#21529): the headset's Type bar and chord buttons reach the Mac through
// window.personaScreen as keysyms, only while the user has taken control.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

type KeyCall = [number, string | null, boolean | undefined];
type FakeRFB = EventTarget & { viewOnly: boolean; keys: KeyCall[]; focused: number };
const rfbs = vi.hoisted(() => [] as FakeRFB[]);
vi.mock("@novnc/novnc", () => ({
  default: class extends EventTarget {
    viewOnly = true;
    keys: KeyCall[] = [];
    focused = 0;
    canvas = document.createElement("canvas");
    constructor(target: HTMLElement) {
      super();
      target.append(this.canvas);
      rfbs.push(this as unknown as FakeRFB);
    }
    sendKey(keysym: number, code: string | null, down?: boolean) {
      this.keys.push([keysym, code, down]);
    }
    focus() {
      this.focused++;
    }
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
      : path === "/machines" ? { machines: [{ id: "macbook", name: "MacBook", online: true }] } : { enabled: true, screen_sharing: true, displays: [] },
  };
});
import { ScreenView } from "./ScreenView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type PersonaScreen = {
  setControl(on: boolean): void;
  focus(): void;
  sendKeys(keysyms: number[]): void;
  pressKey(keysym: number, modifiers: number[]): void;
};

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const page = () => (window as unknown as { personaScreen?: PersonaScreen }).personaScreen!;
const open = async () => {
  act(() => root.render(<ScreenView target={{ mid: "macbook", token: "tok", embedded: true, name: "MacBook", keep: "", unlock: false }} />));
  await flush();
  act(() => void rfbs.at(-1)!.dispatchEvent(new CustomEvent("connect", { detail: {} })));
  await flush();
  return rfbs.at(-1)!;
};
const control = async (on: boolean) => {
  act(() => page().setControl(on));
  await flush();
};

beforeEach(() => {
  rfbs.length = 0;
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ left: 0, top: 0, right: 480, bottom: 400, width: 480, height: 400, x: 0, y: 0, toJSON() {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  delete (window as unknown as { personaScreen?: unknown }).personaScreen;
  localStorage.clear();
  vi.restoreAllMocks();
});

describe("ScreenView keys from the app", () => {
  it("sends keysyms only while the user has control", async () => {
    const r = await open();
    act(() => page().sendKeys([0x61, 0xff0d]));
    act(() => page().pressKey(0x63, [0xffeb]));
    expect(r.keys).toEqual([]);

    await control(true);
    act(() => page().sendKeys([0x61, 0x01004e2d, 0xff0d]));
    expect(r.keys).toEqual([[0x61, null, undefined], [0x01004e2d, null, undefined], [0xff0d, null, undefined]]);

    await control(false);
    act(() => page().sendKeys([0x62]));
    expect(r.keys).toHaveLength(3);
  });

  it("presses a chord with the modifiers down in order, the key, then the modifiers up in reverse", async () => {
    const r = await open();
    await control(true);
    act(() => page().pressKey(0x76, [0xffe1, 0xffeb]));
    expect(r.keys).toEqual([
      [0xffe1, null, true],
      [0xffeb, null, true],
      [0x76, null, undefined],
      [0xffeb, null, false],
      [0xffe1, null, false],
    ]);
  });

  it("focuses the screen for the app's keyboard", async () => {
    const r = await open();
    act(() => page().focus());
    expect(r.focused).toBe(1);
  });
});
