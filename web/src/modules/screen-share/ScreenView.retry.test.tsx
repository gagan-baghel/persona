// @vitest-environment jsdom
// The screen under the side panel's workspace tabs (#30419, #panel=1&retry=1): a dropped connection is tried again by
// itself on the terminal's back-off; a page of its own, or a screen closed on purpose, waits for Reconnect as before.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";

const rfbs = vi.hoisted(() => [] as EventTarget[]);
vi.mock("@novnc/novnc", () => ({
  default: class extends EventTarget {
    viewOnly = true;
    constructor() {
      super();
      rfbs.push(this);
    }
    sendCredentials() {}
    disconnect() {}
  },
}));
vi.mock("../../views/theme", () => ({})); // follows the system theme through matchMedia, which jsdom has none of
vi.mock("./aes", () => ({ ensureSubtleAES: () => {} }));
vi.mock("../../lib/api", async (actual) => {
  const { mockUrlSignResponse } = await import("../../test/url-sign-fixture");
  return {
    ...(await actual<typeof import("../../lib/api")>()),
    api: async (path: string, init?: { json?: unknown }) =>
      path === "/auth/url-sign" ? mockUrlSignResponse(init)
      : path === "/machines" ? { machines: [{ id: "mac", name: "Mac", online: true }] } : { enabled: true, screen_sharing: true },
  };
});
import { ScreenView } from "./ScreenView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const fire = (type: string, detail?: unknown) => act(() => void rfbs.at(-1)!.dispatchEvent(new CustomEvent(type, { detail })));

beforeEach(() => {
  rfbs.length = 0;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const panel = { mid: "mac", token: "tok", embedded: false, name: "Mac", keep: "", unlock: false, panel: true } as const;
const retryText = () => host.querySelector("[data-screen-retry]")?.textContent ?? null;

describe("a dropped screen", () => {
  afterEach(() => vi.useRealTimers());

  it("is tried again after a second under the workspace's tabs, saying so", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    act(() => root.render(<ScreenView target={{ ...panel, retry: true }} />));
    await flush();
    expect(rfbs).toHaveLength(1);
    fire("disconnect", { clean: false });
    expect(host.querySelector("[data-screen-phase]")!.getAttribute("data-screen-phase")).toBe("closed");
    expect(retryText()).toBe(t("lib-connection.retry_in", { count: 1 }));
    act(() => vi.advanceTimersByTime(1000));
    await flush();
    expect(rfbs).toHaveLength(2);
    expect(retryText()).toBeNull();
  });

  it("waits for Reconnect when it was closed on purpose, or on a page without the workspace", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    act(() => root.render(<ScreenView target={{ ...panel, retry: true }} />));
    await flush();
    fire("disconnect", { clean: true });
    expect(retryText()).toBeNull();
    act(() => root.render(<ScreenView key="plain" target={panel} />));
    await flush();
    fire("disconnect", { clean: false });
    expect(retryText()).toBeNull();
    const made = rfbs.length;
    act(() => vi.advanceTimersByTime(20_000));
    await flush();
    expect(rfbs).toHaveLength(made);
  });
});
