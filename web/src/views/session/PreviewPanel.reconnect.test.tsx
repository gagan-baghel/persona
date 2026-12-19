// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

interface MockSocket {
  url: string;
  readyState: number;
  sent: string[];
  onopen: (() => void) | null;
  onmessage: ((ev: { data: string | ArrayBuffer }) => void) | null;
  onclose: (() => void) | null;
  send: ReturnType<typeof vi.fn>;
  close: ReturnType<typeof vi.fn>;
  open: () => void;
  message: (msg: Record<string, unknown>) => void;
  drop: () => void;
}

const hub = vi.hoisted(() => ({ sockets: [] as MockSocket[] }));

vi.mock("../../lib/api", async (original) => {
  const real = await original<typeof import("../../lib/api")>();
  const { mockUrlSignResponse } = await import("../../test/url-sign-fixture");
  return {
    ...real,
    getToken: () => "tok",
    api: vi.fn((path: string, init?: { json?: unknown }) => {
      if (path === "/auth/url-sign") return Promise.resolve(mockUrlSignResponse(init));
      if (path.includes("/preview/servers")) return Promise.resolve({ servers: [{ name: "alpha", port: 5173, listening: true }] });
      if (path.includes("/ports/") && path.endsWith("/open")) return Promise.resolve({});
      return Promise.reject(new real.ApiError(404, "not found", {}));
    }),
  };
});

vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return {
    ...real,
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T => select({
      ...real.getState(),
      features: [],
      sessions: { m1: [{ machine_id: "m1", session_id: "s1", cwd: "/app", ports: [{ port: 5173, title: "alpha" }] }] },
      machines: [{ id: "m1", name: "box", online: true }],
    } as unknown as ReturnType<typeof real.getState>),
  };
});
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

import { PreviewPanel } from "./PreviewPanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const visible = (value: DocumentVisibilityState) => Object.defineProperty(document, "visibilityState", { configurable: true, value });
const event = (name: string) => act(() => { window.dispatchEvent(new Event(name)); });
const probes = (socket: MockSocket) => socket.sent.map((raw) => JSON.parse(raw) as Record<string, unknown>).filter((msg) => msg.t === "shot");

beforeEach(() => {
  vi.useFakeTimers();
  hub.sockets = [];
  visible("visible");
  sessionStorage.clear();
  localStorage.clear();
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: false, media: query, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal("ResizeObserver", class {
    cb: ResizeObserverCallback;
    constructor(cb: ResizeObserverCallback) { this.cb = cb; }
    observe(el: Element) { this.cb([{ contentRect: { width: 800, height: 600 }, target: el } as ResizeObserverEntry], this as unknown as ResizeObserver); }
    unobserve() {}
    disconnect() {}
  });
  vi.stubGlobal("WebSocket", class {
    static OPEN = 1;
    binaryType = "";
    readyState = 1;
    sent: string[] = [];
    onopen: (() => void) | null = null;
    onmessage: ((ev: { data: string | ArrayBuffer }) => void) | null = null;
    onclose: (() => void) | null = null;
    send = vi.fn((raw: string) => { this.sent.push(raw); });
    close = vi.fn(() => { this.readyState = 3; });
    constructor(public url: string) { hub.sockets.push(this as unknown as MockSocket); }
    open() { this.readyState = 1; this.onopen?.(); }
    message(msg: Record<string, unknown>) { this.onmessage?.({ data: JSON.stringify(msg) }); }
    drop() { this.readyState = 3; this.onclose?.(); }
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  visible("visible");
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

async function mount(): Promise<MockSocket> {
  act(() => root.render(<PreviewPanel mid="m1" sid="s1" cwd="/app" onClose={() => {}} />));
  await flush();
  expect(hub.sockets).toHaveLength(1);
  const socket = hub.sockets[0];
  act(() => {
    socket.open();
    socket.message({ t: "ready", browser: "chromium", w: 800, h: 600 });
  });
  await flush();
  return socket;
}

describe("PreviewPanel connection recovery", () => {
  it("keeps a healthy socket open when its read-only probe answers", async () => {
    const socket = await mount();
    event("online");
    expect(probes(socket)).toHaveLength(1);
    act(() => socket.message({ t: "ready", browser: "chromium", w: 800, h: 600 }));
    await act(async () => { await vi.advanceTimersByTimeAsync(4000); });
    await flush();
    expect(hub.sockets).toHaveLength(1);
    expect(socket.close).not.toHaveBeenCalled();
  });

  it("replaces a half-open socket once when the probe times out", async () => {
    const socket = await mount();
    event("online");
    expect(probes(socket)).toHaveLength(1);
    await act(async () => { await vi.advanceTimersByTimeAsync(4000); });
    await flush();
    expect(socket.close).toHaveBeenCalledTimes(1);
    expect(hub.sockets).toHaveLength(2);
  });

  it("waits for visibility and coalesces online with the visible event", async () => {
    const socket = await mount();
    visible("hidden");
    event("online");
    act(() => { document.dispatchEvent(new Event("visibilitychange")); });
    expect(probes(socket)).toHaveLength(0);
    visible("visible");
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"));
      window.dispatchEvent(new Event("online"));
    });
    expect(probes(socket)).toHaveLength(1);
  });

  it("uses the same recovery generation instead of adding a second backoff timer", async () => {
    const socket = await mount();
    act(() => socket.drop());
    event("online");
    await flush();
    expect(hub.sockets).toHaveLength(2);
    await act(async () => { await vi.advanceTimersByTimeAsync(15_000); });
    await flush();
    expect(hub.sockets).toHaveLength(2);
  });

  it("removes recovery listeners and cancels the probe on unmount", async () => {
    const socket = await mount();
    event("online");
    expect(probes(socket)).toHaveLength(1);
    act(() => root.unmount());
    await act(async () => { await vi.advanceTimersByTimeAsync(4000); });
    event("online");
    await flush();
    expect(socket.close).toHaveBeenCalledTimes(1);
    expect(hub.sockets).toHaveLength(1);
  });
});
