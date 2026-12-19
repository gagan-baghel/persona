// @vitest-environment jsdom
// Session-switch race tests for PreviewPanel: stale /preview/servers reads and /preview/start mutations from a prior
// session must not overwrite or fail the active session, and PreviewView must remount across sessions sharing a port.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PreviewServers } from "../../lib/preview";

type Deferred<T> = { promise: Promise<T>; resolve: (v: T) => void; reject: (e: unknown) => void };
const defer = <T,>(): Deferred<T> => {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
};

const hub = vi.hoisted(() => ({
  servers: new Map<string, Deferred<PreviewServers>>(),
  serverSignals: new Map<string, AbortSignal | undefined>(),
  starts: new Map<string, Deferred<{ pane: string; terminal: string; port: number }>>(),
  grants: new Map<string, { deferred: Deferred<unknown>; signal?: AbortSignal }>(),
  features: [] as string[],
  portsM1: undefined as { port: number; title?: string }[] | undefined,
  sockets: [] as { url: string; onmessage: ((ev: { data: string }) => void) | null; close: ReturnType<typeof vi.fn> }[],
}));

vi.mock("../../lib/api", async (original) => {
  const real = await original<typeof import("../../lib/api")>();
  const { mockUrlSignResponse } = await import("../../test/url-sign-fixture");
  return {
    ...real,
    getToken: () => "tok",
    api: vi.fn((path: string, init?: { signal?: AbortSignal; json?: unknown }) => {
      if (path === "/auth/url-sign") return Promise.resolve(mockUrlSignResponse(init));
      if (path.includes("/preview/servers")) {
        const d = defer<PreviewServers>();
        hub.servers.set(path, d);
        hub.serverSignals.set(path, init?.signal);
        return d.promise;
      }
      if (path.includes("/preview/start")) {
        const d = defer<{ pane: string; terminal: string; port: number }>();
        hub.starts.set(path, d);
        return d.promise;
      }
      if (path.includes("/preview/grant")) {
        const d = defer<unknown>();
        hub.grants.set(path, { deferred: d, signal: init?.signal });
        return d.promise;
      }
      if (path.includes("/ports/") && path.endsWith("/open")) {
        return Promise.resolve({});
      }
      return Promise.reject(new real.ApiError(404, "not found", {}));
    }),
  };
});

vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return {
    ...real,
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T => {
      const state = {
        ...real.getState(),
        features: hub.features,
        sessions: {
          m1: [{ machine_id: "m1", session_id: "s1", workspace_id: "w1", cwd: "/app-a", ports: hub.portsM1 }],
          m2: [{ machine_id: "m2", session_id: "s2", workspace_id: "w2", cwd: "/app-b" }],
        },
        machines: [
          { id: "m1", name: "box-a", online: true },
          { id: "m2", name: "box-b", online: true },
        ],
      };
      return select(state as unknown as ReturnType<typeof real.getState>);
    },
  };
});

vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

import { ApiError } from "../../lib/api";
import { t } from "../../i18n";
import { PreviewPanel } from "./PreviewPanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const button = (scope: ParentNode, label: string) =>
  [...scope.querySelectorAll("button")].find((b) => b.textContent?.trim() === label) as HTMLButtonElement;

beforeEach(() => {
  hub.servers.clear();
  hub.serverSignals.clear();
  hub.starts.clear();
  hub.grants.clear();
  hub.features = [];
  hub.portsM1 = undefined;
  hub.sockets = [];
  sessionStorage.clear();
  localStorage.clear();
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: false, media: query, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal(
    "ResizeObserver",
    class {
      cb: ResizeObserverCallback;
      constructor(cb: ResizeObserverCallback) { this.cb = cb; }
      observe(el: Element) {
        this.cb([{ contentRect: { width: 800, height: 600 }, target: el } as ResizeObserverEntry], this as unknown as ResizeObserver);
      }
      unobserve() {}
      disconnect() {}
    },
  );
  vi.stubGlobal(
    "WebSocket",
    class {
      static OPEN = 1;
      binaryType = "";
      readyState = 1;
      onopen: (() => void) | null = null;
      onmessage: ((ev: { data: string }) => void) | null = null;
      onclose: (() => void) | null = null;
      send = vi.fn();
      close = vi.fn();
      constructor(public url: string) {
        hub.sockets.push(this);
      }
    },
  );
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("PreviewPanel session-switch races", () => {
  it("ignores a stale initial /preview/servers rejection and resolution from a previous session", async () => {
    act(() => root.render(<PreviewPanel mid="m1" sid="s1" cwd="/app-a" onClose={() => {}} />));
    await flush();
    const req1 = hub.servers.get("/machines/m1/preview/servers?cwd=%2Fapp-a")!;
    expect(req1).toBeTruthy();

    act(() => root.render(<PreviewPanel mid="m2" sid="s2" cwd="/app-b" onClose={() => {}} />));
    await flush();
    const req2 = hub.servers.get("/machines/m2/preview/servers?cwd=%2Fapp-b")!;
    expect(req2).toBeTruthy();

    await act(async () => req2.resolve({ servers: [{ name: "beta", port: 4000, listening: true }] }));
    await flush();
    expect(host.textContent).toContain("box-b · localhost:4000");

    // Stale m1 request fails after m2 is already live: must not replace m2 with an error state.
    await act(async () => req1.reject(new ApiError(502, "m1 offline", { error: "m1 offline" })));
    await flush();
    expect(host.textContent).toContain("box-b · localhost:4000");
    expect(host.textContent).not.toContain(t("preview.load_failed"));
    expect(host.textContent).not.toContain("m1 offline");
  });

  it("ignores a stale /preview/start response after switching to another session", async () => {
    act(() => root.render(<PreviewPanel mid="m1" sid="s1" cwd="/app-a" onClose={() => {}} />));
    await flush();
    await act(async () =>
      hub.servers.get("/machines/m1/preview/servers?cwd=%2Fapp-a")!.resolve({
        servers: [{ name: "alpha", port: 5173, listening: false, command: ["npm", "run", "dev"] }],
      }),
    );
    await flush();

    await act(async () => button(host, t("preview.start_short")).click());
    await act(async () => button(document.body, t("preview.start")).click());
    await flush();
    const start1 = hub.starts.get("/machines/m1/preview/start")!;
    expect(start1).toBeTruthy();

    // Switch to m2/s2 before m1's /preview/start resolves.
    act(() => root.render(<PreviewPanel mid="m2" sid="s2" cwd="/app-b" onClose={() => {}} />));
    await flush();
    await act(async () =>
      hub.servers.get("/machines/m2/preview/servers?cwd=%2Fapp-b")!.resolve({
        servers: [{ name: "beta", port: 4000, listening: false, command: ["npm", "run", "dev"] }],
      }),
    );
    await flush();
    expect(host.textContent).toContain("beta");

    // m1's /preview/start finally resolves: must not switch m2 into starting alpha.
    await act(async () => start1.resolve({ pane: "p1", terminal: "t1", port: 5173 }));
    await flush();
    expect(host.textContent).not.toContain(t("preview.starting", { name: "alpha" }));
    expect(host.textContent).toContain("beta");
  });

  it("remounts PreviewView when switching sessions that share the same port", async () => {
    act(() => root.render(<PreviewPanel mid="m1" sid="s1" cwd="/app-a" onClose={() => {}} />));
    await flush();
    await act(async () =>
      hub.servers.get("/machines/m1/preview/servers?cwd=%2Fapp-a")!.resolve({
        servers: [{ name: "alpha", port: 5173, listening: true }],
      }),
    );
    await flush();

    // Simulate m1's page navigating to /alpha-secret so address bar holds /alpha-secret.
    expect(hub.sockets).toHaveLength(1);
    act(() => {
      hub.sockets[0].onmessage?.({ data: JSON.stringify({ t: "page", url: "http://localhost:5173/alpha-secret", title: "Alpha", loading: false }) });
    });
    await flush();
    const addressInput = () => host.querySelector<HTMLInputElement>("input[aria-label]")?.value ?? "";
    expect(addressInput()).toBe("/alpha-secret");

    // Switch to m2/s2 which also listens on port 5173: PreviewView must remount with a clean "/" address.
    act(() => root.render(<PreviewPanel mid="m2" sid="s2" cwd="/app-b" onClose={() => {}} />));
    await flush();
    await act(async () =>
      hub.servers.get("/machines/m2/preview/servers?cwd=%2Fapp-b")!.resolve({
        servers: [{ name: "beta", port: 5173, listening: true }],
      }),
    );
    await flush();
    expect(addressInput()).toBe("/");
  });

  it("aborts in-flight /preview/servers on scope change and shows loading while Retry is in flight", async () => {
    act(() => root.render(<PreviewPanel mid="m1" sid="s1" cwd="/app-a" onClose={() => {}} />));
    await flush();
    const sig1 = hub.serverSignals.get("/machines/m1/preview/servers?cwd=%2Fapp-a");
    expect(sig1).toBeInstanceOf(AbortSignal);
    expect(sig1?.aborted).toBe(false);

    // Switching scope must abort m1's in-flight /preview/servers request.
    act(() => root.render(<PreviewPanel mid="m2" sid="s2" cwd="/app-b" onClose={() => {}} />));
    await flush();
    expect(sig1?.aborted).toBe(true);

    // Fail m2's request, then click Retry: must immediately leave failed screen and show loading.
    await act(async () => hub.servers.get("/machines/m2/preview/servers?cwd=%2Fapp-b")!.reject(new ApiError(500, "boom", { error: "boom" })));
    await flush();
    expect(host.textContent).toContain(t("preview.load_failed"));

    await act(async () => button(host, t("preview.retry")).click());
    await flush();
    expect(host.textContent).not.toContain(t("preview.load_failed"));
    expect(host.textContent).toContain(t("preview.loading"));

    await act(async () => hub.servers.get("/machines/m2/preview/servers?cwd=%2Fapp-b")!.resolve({ servers: [{ name: "beta", port: 4000, listening: false }] }));
    await flush();
    expect(host.textContent).toContain("beta");
  });

  it("closes OtherPort dialog when switching sessions", async () => {
    act(() => root.render(<PreviewPanel mid="m1" sid="s1" cwd="/app-a" onClose={() => {}} />));
    await flush();
    await act(async () => hub.servers.get("/machines/m1/preview/servers?cwd=%2Fapp-a")!.resolve({ servers: [] }));
    await flush();

    await act(async () => button(host, t("preview.other_port")).click());
    await flush();
    expect(document.body.textContent).toContain(t("preview.other_title"));

    act(() => root.render(<PreviewPanel mid="m2" sid="s2" cwd="/app-b" onClose={() => {}} />));
    await flush();
    expect(document.body.textContent).not.toContain(t("preview.other_title"));
  });

  it("keeps starting poll alive across unrelated ports churn and opens immediately when target port appears", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "Date"] });
    try {
      act(() => root.render(<PreviewPanel mid="m1" sid="s1" cwd="/app-a" onClose={() => {}} />));
      await flush();
      await act(async () =>
        hub.servers.get("/machines/m1/preview/servers?cwd=%2Fapp-a")!.resolve({
          servers: [{ name: "alpha", port: 5173, listening: false, command: ["npm", "run", "dev"] }],
        }),
      );
      await flush();

      await act(async () => button(host, t("preview.start_short")).click());
      await act(async () => button(document.body, t("preview.start")).click());
      await flush();
      await act(async () => hub.starts.get("/machines/m1/preview/start")!.resolve({ pane: "p1", terminal: "t1", port: 5173 }));
      await flush();
      expect(host.textContent).toContain(t("preview.starting", { name: "alpha" }));

      // Advance 1.5s so the polling /preview/servers read is in flight.
      await act(async () => void vi.advanceTimersByTime(1500));
      await flush();
      const pollReq = hub.servers.get("/machines/m1/preview/servers?cwd=%2Fapp-a")!;

      // Unrelated session.ports update arrives while the poll is in flight: must NOT drop the poll!
      hub.portsM1 = [{ port: 9999, title: "other" }];
      act(() => root.render(<PreviewPanel mid="m1" sid="s1" cwd="/app-a" onClose={() => {}} />));
      await flush();

      await act(async () => pollReq.resolve({ servers: [{ name: "alpha", port: 5173, listening: true }] }));
      await flush();
      expect(host.textContent).toContain("box-a · localhost:5173");
    } finally {
      vi.useRealTimers();
    }
  });

  it("aborts in-flight direct preview grant on unmount", async () => {
    hub.features = ["preview_origin"];
    vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("pointer: fine"), media: query, addEventListener() {}, removeEventListener() {} }));
    act(() => root.render(<PreviewPanel mid="m1" sid="s1" cwd="/app-a" onClose={() => {}} />));
    await flush();
    await act(async () =>
      hub.servers.get("/machines/m1/preview/servers?cwd=%2Fapp-a")!.resolve({
        servers: [{ name: "alpha", port: 5173, listening: true }],
      }),
    );
    await flush();

    const grant = hub.grants.get("/machines/m1/preview/grant");
    expect(grant?.signal).toBeInstanceOf(AbortSignal);
    expect(grant?.signal?.aborted).toBe(false);

    act(() => root.unmount());
    expect(grant?.signal?.aborted).toBe(true);
    // Recreate root for afterEach cleanup.
    root = createRoot(host);
  });

  it("opens a starting server immediately when session.ports reports the target port", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "Date"] });
    try {
      act(() => root.render(<PreviewPanel mid="m1" sid="s1" cwd="/app-a" onClose={() => {}} />));
      await flush();
      await act(async () =>
        hub.servers.get("/machines/m1/preview/servers?cwd=%2Fapp-a")!.resolve({
          servers: [{ name: "alpha", port: 5173, listening: false, command: ["npm", "run", "dev"] }],
        }),
      );
      await flush();

      await act(async () => button(host, t("preview.start_short")).click());
      await act(async () => button(document.body, t("preview.start")).click());
      await flush();
      await act(async () => hub.starts.get("/machines/m1/preview/start")!.resolve({ pane: "p1", terminal: "t1", port: 5173 }));
      await flush();
      expect(host.textContent).toContain(t("preview.starting", { name: "alpha" }));

      // Target port appears in session.ports before the 1500ms interval fires.
      hub.portsM1 = [{ port: 5173, title: "alpha" }];
      act(() => root.render(<PreviewPanel mid="m1" sid="s1" cwd="/app-a" onClose={() => {}} />));
      await flush();
      expect(host.textContent).toContain("box-a · localhost:5173");
    } finally {
      vi.useRealTimers();
    }
  });
});
