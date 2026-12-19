// @vitest-environment jsdom
// The first screen's part of an incoming call (#20818's web side): nothing until the manager says a call rings here
// (urgent_call, state ringing) or a call notification's ?call=<id> opened the page, which leaves the address clean.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const hub = vi.hoisted(() => ({ handlers: [] as ((m: Record<string, unknown>) => void)[] }));
vi.mock("../../lib/store", async (orig) => ({
  ...(await orig<typeof import("../../lib/store")>()),
  onHubEvent: (_type: string, h: (m: Record<string, unknown>) => void) => {
    hub.handlers.push(h);
    return () => void (hub.handlers = hub.handlers.filter((x) => x !== h));
  },
}));
vi.mock("./IncomingCall", () => ({ IncomingCall: ({ id }: { id: string }) => <div data-testid="incoming" data-id={id} /> }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => await new Promise((r) => setTimeout(r, 0)));
};

beforeEach(() => {
  hub.handlers = [];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  history.replaceState(null, "", "/");
});

describe("the incoming call host", () => {
  it("draws nothing until a call rings, then the call", async () => {
    const { IncomingCallHost } = await import("../shell/overlays/IncomingCallHost");
    act(() => root.render(<IncomingCallHost />));
    await flush();
    expect(host.innerHTML).toBe("");
    act(() => hub.handlers.forEach((h) => h({ type: "urgent_call", id: "call_9", state: "answered" })));
    await flush();
    expect(host.innerHTML).toBe("");
    act(() => hub.handlers.forEach((h) => h({ type: "urgent_call", id: "call_9", state: "ringing" })));
    await flush();
    expect(host.querySelector('[data-testid="incoming"]')?.getAttribute("data-id")).toBe("call_9");
  });

  it("opens the call a notification's link names, and takes ?call out of the address", async () => {
    history.replaceState(null, "", "/persona/conv_1?call=call_7&at=x");
    const { IncomingCallHost } = await import("../shell/overlays/IncomingCallHost");
    act(() => root.render(<IncomingCallHost />));
    await flush();
    expect(host.querySelector('[data-testid="incoming"]')?.getAttribute("data-id")).toBe("call_7");
    expect(location.pathname + location.search).toBe("/persona/conv_1?at=x");
  });
});
