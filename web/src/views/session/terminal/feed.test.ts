// @vitest-environment jsdom
// The side panel's terminal while the hub link drops: the hub forgets who drives, so the page must not go on saying it
// does (keys would be dropped) until the hub grants it again.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const hub = vi.hoisted(() => ({
  open: true,
  conn: "online",
  sent: [] as Record<string, unknown>[],
  machines: [] as { id: string; name: string; online: boolean }[],
  features: ["terminal_stream", "terminal_control"],
  socketListeners: new Set<(connected: boolean) => void>(),
  listeners: new Map<string, Set<(msg: Record<string, unknown>) => void>>(),
}));

vi.mock("../../../lib/store", () => ({
  onAppSocket: (listener: (connected: boolean) => void) => {
    hub.socketListeners.add(listener);
    return () => hub.socketListeners.delete(listener);
  },
  getState: () => ({ features: hub.features, conn: hub.conn, machines: hub.machines }),
  isOpen: () => hub.open,
  appSocketReady: () => hub.open,
  send: (msg: Record<string, unknown>) => {
    if (hub.open) hub.sent.push(msg); // the real store drops what it cannot send
  },
  onHubEvent: (type: string, l: (msg: Record<string, unknown>) => void) => {
    const set = hub.listeners.get(type) ?? new Set();
    set.add(l);
    hub.listeners.set(type, set);
    return () => set.delete(l);
  },
}));

const typed = vi.hoisted(() => ({ onData: null as ((d: string) => void) | null, writes: [] as string[] }));

vi.mock("./xterm", () => {
  const disposable = { dispose() {} };
  class Terminal {
    options: Record<string, unknown>;
    cols = 80;
    rows = 24;
    element: HTMLElement | undefined;
    modes = { applicationCursorKeysMode: false };
    constructor(options: Record<string, unknown>) {
      this.options = { ...options };
    }
    loadAddon() {}
    open(host: HTMLElement) {
      this.element = host;
    }
    onData(cb: (d: string) => void) {
      typed.onData = cb;
      return disposable;
    }
    onResize() {
      return disposable;
    }
    onWriteParsed() {
      return disposable;
    }
    onSelectionChange() {
      return disposable;
    }
    attachCustomKeyEventHandler() {}
    attachCustomWheelEventHandler() {}
    resize(cols: number, rows: number) {
      this.cols = cols;
      this.rows = rows;
    }
    reset() {}
    write(bytes: Uint8Array, parsed: () => void) {
      typed.writes.push(new TextDecoder().decode(bytes).replace(/^\x18/, ""));
      parsed();
    }
    focus() {}
    blur() {}
    hasSelection() {
      return false;
    }
    clearSelection() {}
    dispose() {}
  }
  class FitAddon {
    proposeDimensions() {
      return { cols: 100, rows: 30 };
    }
  }
  class SearchAddon {
    onDidChangeResults() {
      return disposable;
    }
  }
  return { Terminal, FitAddon, SearchAddon, ClipboardAddon: class {}, WebLinksAddon: class {}, matchHerdrWidths: () => {} };
});

vi.mock("./cjk", () => ({ cjkFontStack: () => Promise.resolve(null), terminalFontReady: () => Promise.resolve() }));
vi.mock("../../../lib/api", async (load) => ({
  ...(await load<typeof import("../../../lib/api")>()),
  api: vi.fn(async () => ({ text: "terminal screen" })),
}));

import { TerminalFeed } from "./feed";
import { api } from "../../../lib/api";
import { TERMINAL_LOCAL_OUTPUT_KEY, writeTerminalLocalOutput } from "../../../lib/labs";
import { t } from "../../../i18n";

const TICK_MS = 250;

function emit(type: string, msg: Record<string, unknown>) {
  hub.listeners.get(type)?.forEach((l) => l(msg));
}

function inputs() {
  return hub.sent.filter((m) => m.type === "terminal_input" && "text" in m);
}

describe("the side panel's terminal when the hub link drops", () => {
  let feed: TerminalFeed;

  beforeEach(() => {
    vi.useFakeTimers();
    hub.open = true;
    hub.conn = "online";
    hub.sent = [];
    hub.machines = [];
    typed.onData = null;
    vi.mocked(api).mockClear();
    localStorage.clear();
    globalThis.ResizeObserver ??= class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver;
  });

  afterEach(() => {
    feed?.dispose();
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  it("keeps an unsupported stream's page subscribed while polling, then leaves on disposal", async () => {
    feed = new TerminalFeed("m1", "s1");
    await feed.mount(document.createElement("div"), document.createElement("div"));
    emit("terminal", { machine_id: "m1", session_id: "s1", error: "unsupported stream", unsupported: true });
    expect(feed.snapshot().mode).toBe("poll");
    hub.sent = [];

    await vi.advanceTimersByTimeAsync(11 * 60 * 1000);
    expect(api).toHaveBeenCalled();
    expect(vi.mocked(api).mock.calls.some(([path]) => String(path).includes("/screen?"))).toBe(true);
    expect(hub.sent).toEqual([]);

    feed.dispose();
    expect(hub.sent).toEqual([{ type: "terminal_unsubscribe", machine_id: "m1", session_id: "s1" }]);
    const calls = vi.mocked(api).mock.calls.length;
    await vi.advanceTimersByTimeAsync(TICK_MS * 4);
    expect(vi.mocked(api).mock.calls).toHaveLength(calls);
    feed.dispose();
    expect(hub.sent).toHaveLength(1);
  });

  it("starts watching when asked and keeps that choice to itself (the workspace's Terminal tab, #30419)", async () => {
    feed = new TerminalFeed("m1", "s1", { watch: true });
    await feed.mount(document.createElement("div"), document.createElement("div"));
    expect(feed.snapshot().wants).toBe(false);
    feed.setWants(true);
    expect(feed.snapshot().wants).toBe(true);
    expect(localStorage.getItem("persona.terminal.watch")).toBeNull();
    feed.setWants(false);
    expect(localStorage.getItem("persona.terminal.watch")).toBeNull();
    feed.dispose();
    // any other terminal still takes control as remembered
    feed = new TerminalFeed("m1", "s1");
    expect(feed.snapshot().wants).toBe(true);
  });

  it("restores a polling page's view-only presence when the hub reconnects", async () => {
    vi.stubGlobal("location", new URL("https://hub.example.com"));
    feed = new TerminalFeed("m1", "s1");
    await feed.mount(document.createElement("div"), document.createElement("div"));
    emit("terminal", { machine_id: "m1", session_id: "s1", error: "unsupported stream", unsupported: true });
    hub.sent = [];
    emit("hello", {});
    expect(feed.snapshot().mode).toBe("poll");
    // read by screen: not taken over through the hub (no control asked), typed into through /keys (#19343)
    expect(feed.snapshot().control).toBe("off");
    expect(feed.driving).toBe(true);
    expect(hub.sent).toEqual([{ type: "terminal_subscribe", machine_id: "m1", session_id: "s1", pace: "desktop_remote" }]);
  });

  it.each([
    { host: "localhost", coarse: true, pace: "mobile" },
    { host: "hub.example.com", coarse: true, pace: "mobile" },
    { host: "localhost", coarse: false, pace: "desktop_local" },
    { host: "127.0.0.1", coarse: false, pace: "desktop_local" },
    { host: "[::1]", coarse: false, pace: "desktop_local" },
    { host: "hub.example.com", coarse: false, pace: "desktop_remote" },
    { host: "host.localhost", coarse: false, pace: "desktop_remote" },
    { host: "192.0.2.10", coarse: false, pace: "desktop_remote" },
  ])("sends $pace for each subscription at $host (coarse: $coarse)", async ({ host, coarse, pace }) => {
    vi.stubGlobal("location", new URL(`https://${host}`));
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: coarse && query === "(pointer: coarse)", addEventListener() {}, removeEventListener() {},
    }));
    feed = new TerminalFeed("m1", "s1");
    const base = { type: "terminal_subscribe", machine_id: "m1", session_id: "s1", pace };
    const control = { cols: 100, rows: 30 };

    await feed.mount(document.createElement("div"), document.createElement("div"));
    expect(hub.sent).toEqual([{ ...base, control }]);

    hub.sent = [];
    // The UI offers fitting on touch only. Check the fitted request's payload for all profiles.
    feed["fitNow"]();
    expect(hub.sent).toEqual([{ ...base, control, fit: true }]);

    emit("terminal", { machine_id: "m1", session_id: "s1", error: "unsupported stream", unsupported: true });
    hub.sent = [];
    emit("hello", {});
    expect(hub.sent).toEqual([base]);
  });

  it("uses the host's selected mono family each time the single-pane terminal mounts", async () => {
    for (const family of ['"Menlo", monospace', '"Consolas", monospace']) {
      feed = new TerminalFeed("m1", "s1");
      const host = document.body.appendChild(document.createElement("div"));
      host.style.fontFamily = family;
      await feed.mount(host, document.createElement("div"));
      expect(feed.snapshot().fontFamily).toBe(family);
      feed.dispose(); host.remove();
    }
  });

  it("stops driving until the hub grants control again", async () => {
    feed = new TerminalFeed("m1", "s1");
    const host = document.createElement("div");
    await feed.mount(host, document.createElement("div"));
    expect(feed.snapshot().mode).toBe("stream"); // mount ticks once: it subscribes asking to drive
    expect(hub.sent.some((m) => m.type === "terminal_subscribe" && m.control)).toBe(true);

    emit("terminal_control", { machine_id: "m1", session_id: "s1", state: "active" });
    expect(feed.snapshot().control).toBe("active");
    expect(feed.driving).toBe(true);

    hub.open = false;
    hub.conn = "offline";
    vi.advanceTimersByTime(TICK_MS);
    expect(feed.snapshot().failure).not.toBeNull();
    expect(feed.snapshot().control).not.toBe("active");
    expect(feed.driving).toBe(false);

    hub.sent = [];
    hub.open = true; // the socket is back before the hub's hello: still nothing goes in
    typed.onData!("ls\r");
    feed.pressBare("ctrl+c");
    expect(inputs()).toEqual([]);

    hub.conn = "online";
    emit("hello", {});
    const sub = hub.sent.find((m) => m.type === "terminal_subscribe");
    expect(sub?.control).toEqual({ cols: 100, rows: 30 }); // it still asks to drive
    expect(feed.driving).toBe(false);

    emit("terminal_control", { machine_id: "m1", session_id: "s1", state: "active" });
    expect(feed.snapshot().control).toBe("active");
    expect(feed.driving).toBe(true);
    typed.onData!("ls\r");
    expect(inputs()).toEqual([{ type: "terminal_input", machine_id: "m1", session_id: "s1", text: "ls\r" }]);
  });
  it("stops driving when the hub says hello again before a tick sees the link drop", async () => {
    feed = new TerminalFeed("m1", "s1");
    await feed.mount(document.createElement("div"), document.createElement("div"));
    emit("terminal_control", { machine_id: "m1", session_id: "s1", state: "active" });
    expect(feed.driving).toBe(true);

    // The socket dropped and came back within one tick: no tick saw it down, only the hub's hello tells.
    hub.sent = [];
    emit("hello", {});
    expect(feed.snapshot().control).toBe("starting");
    expect(feed.driving).toBe(false);
    const sub = hub.sent.find((m) => m.type === "terminal_subscribe");
    expect(sub?.control).toEqual({ cols: 100, rows: 30 }); // it still asks to drive
    typed.onData!("ls\r");
    feed.pressBare("ctrl+c");
    expect(inputs()).toEqual([]);

    emit("terminal_control", { machine_id: "m1", session_id: "s1", state: "active" });
    expect(feed.driving).toBe(true);
    typed.onData!("ls\r");
    expect(inputs()).toEqual([{ type: "terminal_input", machine_id: "m1", session_id: "s1", text: "ls\r" }]);
  });
});

// A takeover the hub never answers (it went with a node connection that dropped: a deploy restarted the node) must not
// leave the page on "Taking over…" for good: within ten seconds it says why, and asking again makes the hub ask the
// node again (#6327).
describe("the terminal when nothing answers its takeover", () => {
  let feed: TerminalFeed;
  const types = () => hub.sent.map((m) => m.type);
  const subscribes = () => hub.sent.filter((m) => m.type === "terminal_subscribe");

  beforeEach(() => {
    vi.useFakeTimers();
    hub.open = true;
    hub.conn = "online";
    hub.sent = [];
    hub.machines = [{ id: "m1", name: "Mac Studio", online: true }];
    localStorage.clear();
    globalThis.ResizeObserver ??= class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver;
  });

  afterEach(() => {
    feed?.dispose();
    vi.useRealTimers();
  });

  it("gives up after ten seconds, says why, and subscribes afresh", async () => {
    feed = new TerminalFeed("m1", "pane:w1:p3");
    await feed.mount(document.createElement("div"), document.createElement("div"));
    expect(feed.snapshot().control).toBe("starting");
    expect(subscribes()).toHaveLength(1);

    vi.advanceTimersByTime(9_750);
    expect(feed.snapshot().failure).toBeNull(); // still within the wait: no reason yet
    hub.sent = [];
    vi.advanceTimersByTime(500);
    expect(feed.snapshot().failure).toBe(t("lib-terminal.not_answering", { name: "Mac Studio" }));
    expect(feed.snapshot().loaded).toBe(true); // the reason, not a spinner
    expect(feed.snapshot().control).toBe("starting"); // still taking it over between tries, not "View only"
    expect(types()).toEqual(["terminal_unsubscribe"]); // the hub drops it: the next one has it ask the node again

    vi.advanceTimersByTime(1_250); // the backoff's first second
    expect(subscribes()).toHaveLength(1);
    expect(subscribes()[0].control).toEqual({ cols: 100, rows: 30 });
    expect(subscribes()[0].epoch).toBeUndefined(); // from a whole frame
    expect(feed.snapshot().control).toBe("starting");

    emit("terminal_control", { machine_id: "m1", session_id: "pane:w1:p3", state: "active" });
    emit("terminal", { machine_id: "m1", session_id: "pane:w1:p3", epoch: "e1", seq: 1, full: true, cols: 100, rows: 30, data: btoa("$ ") });
    expect(feed.snapshot().failure).toBeNull();
    expect(feed.driving).toBe(true);
    hub.sent = [];
    vi.advanceTimersByTime(20_000);
    expect(types()).not.toContain("terminal_unsubscribe"); // answered: an idle shell that sends nothing is not given up on
  });

  it("Retry before any frame drops the unanswered subscription first", async () => {
    feed = new TerminalFeed("m1", "pane:w1:p3");
    await feed.mount(document.createElement("div"), document.createElement("div"));
    hub.sent = [];
    feed.retry();
    expect(types()).toEqual(["terminal_unsubscribe", "terminal_subscribe"]);
  });

  it("subscribes again as soon as the computer is back online", async () => {
    hub.machines = [{ id: "m1", name: "Mac Studio", online: false }];
    feed = new TerminalFeed("m1", "pane:w1:p3");
    await feed.mount(document.createElement("div"), document.createElement("div"));
    for (let i = 0; i < 4; i++) {
      // the hub answers each at once: its node is gone (the backoff grows: 1, 2, 4, 8 seconds)
      emit("terminal", { machine_id: "m1", session_id: "pane:w1:p3", error: "m1: offline" });
      vi.advanceTimersByTime(2 ** i * 1000 + 250);
    }
    emit("terminal", { machine_id: "m1", session_id: "pane:w1:p3", error: "m1: offline" });
    expect(feed.snapshot().failure).toBe(t("lib-terminal.offline", { name: "Mac Studio" })); // in the page's words, not the hub's
    expect(feed.snapshot().control).toBe("starting"); // it takes the terminal over once the computer is back
    hub.sent = [];
    vi.advanceTimersByTime(1_000);
    expect(subscribes()).toHaveLength(0); // the next try is 15 seconds away

    hub.machines = [{ id: "m1", name: "Mac Studio", online: true }];
    vi.advanceTimersByTime(250);
    expect(subscribes()).toHaveLength(1);
    expect(subscribes()[0].control).toEqual({ cols: 100, rows: 30 });
  });
});

describe("Single pane with the Desktop output experiment", () => {
  const ids = { machine_id: "m1", session_id: "s1" };
  const nonce = "A".repeat(43);
  const commitment = "B".repeat(42) + "A";
  const host = () => document.body.appendChild(document.createElement("div"));
  const frame = (seq: number, text: string, full = false) => ({ epoch: "epoch", seq, full, cols: 100, rows: 30, data: btoa(text) });
  const hubFrame = (seq: number, text: string, full = false) => emit("terminal", { ...ids, ...frame(seq, text, full) });
  let feed: TerminalFeed;
  const opened = new Set<TerminalFeed>();
  let desktop: ReturnType<typeof fakeDesktop>;

  function fakeDesktop() {
    const reads: ((reply: unknown) => void)[] = [];
    const terminalLocal = {
      prepare: vi.fn(async (_target: { machineId: string; sessionId: string }): Promise<unknown> => ({ ok: true, handle: "handle", machineId: "m1", nonce })),
      confirm: vi.fn(async () => ({ ok: true })),
      read: vi.fn(() => new Promise((resolve) => reads.push(resolve))),
      close: vi.fn(async () => {}),
    };
    Object.defineProperty(window, "personaDesktop", { configurable: true, value: { terminalLocal } });
    return { reads, ...terminalLocal };
  }

  async function start(enabled: boolean) {
    if (enabled) writeTerminalLocalOutput(true);
    feed = await openPane("s1");
  }

  async function openPane(sessionId: string, machineId = "m1") {
    const pane = new TerminalFeed(machineId, sessionId);
    opened.add(pane);
    await pane.mount(host(), host());
    emit("terminal", { machine_id: machineId, session_id: sessionId, ...frame(1, "Hub screen", true) });
    await vi.advanceTimersByTimeAsync(0);
    return pane;
  }

  async function admit() {
    emit("terminal_output_auth", { ...ids, nonce, status: "admitted", canonical_machine_id: "m1", commitment, lease_ms: 15000, renewal_ms: 5000 });
    await vi.advanceTimersByTimeAsync(0);
  }

  beforeEach(() => {
    vi.useFakeTimers();
    hub.open = true;
    hub.conn = "online";
    hub.features = ["terminal_stream", "terminal_control", "terminal_local_output", "terminal_replay"];
    hub.sent = [];
    hub.machines = [];
    localStorage.clear();
    writeTerminalLocalOutput(false);
    typed.writes = [];
    desktop = fakeDesktop();
  });

  afterEach(() => {
    opened.forEach((pane) => pane.dispose());
    opened.clear();
    Reflect.deleteProperty(window, "personaDesktop");
    document.body.replaceChildren();
    hub.features = ["terminal_stream", "terminal_control"];
    vi.useRealTimers();
  });

  it("skips prepare in a second remote pane only when its machine was already identified", async () => {
    desktop.prepare.mockResolvedValue({ ok: false, reason: "not_local" });
    await start(true);
    await openPane("s2");
    await vi.advanceTimersByTimeAsync(60_000);
    expect(desktop.prepare).toHaveBeenCalledExactlyOnceWith({ machineId: "m1", sessionId: "s1" });
    await openPane("s3", "m2");
    expect(desktop.prepare).toHaveBeenLastCalledWith({ machineId: "m2", sessionId: "s3" });
    expect(desktop.prepare).toHaveBeenCalledTimes(2);
    expect(hub.sent.some((msg) => msg.type === "terminal_output_auth")).toBe(false);
    expect(desktop.confirm).not.toHaveBeenCalled();
    expect(desktop.read).not.toHaveBeenCalled();
  });

  it.each(["Hub reconnect", "Labs re-enable"])("allows one fresh remote classification after %s with no open panes", async (event) => {
    desktop.prepare.mockResolvedValue({ ok: false, reason: "not_local" });
    await start(true);
    feed.dispose();
    if (event === "Hub reconnect") emit("hello", {});
    else {
      writeTerminalLocalOutput(false);
      writeTerminalLocalOutput(true);
    }
    await openPane("s2");
    await openPane("s3");
    await vi.advanceTimersByTimeAsync(60_000);
    expect(desktop.prepare.mock.calls).toEqual([[{ machineId: "m1", sessionId: "s1" }], [{ machineId: "m1", sessionId: "s2" }]]);
    expect(hub.sent.some((msg) => msg.type === "terminal_output_auth")).toBe(false);
  });

  it("invalidates the remote cache when queued cross-tab events arrive after Labs has already been re-enabled", async () => {
    desktop.prepare.mockResolvedValue({ ok: false, reason: "not_local" });
    await start(true);
    const key = TERMINAL_LOCAL_OUTPUT_KEY;
    window.dispatchEvent(new StorageEvent("storage", { key, oldValue: "1", newValue: null }));
    window.dispatchEvent(new StorageEvent("storage", { key, oldValue: null, newValue: "1" }));
    await vi.advanceTimersByTimeAsync(0);
    await openPane("s2");
    expect(desktop.prepare.mock.calls).toEqual([[{ machineId: "m1", sessionId: "s1" }], [{ machineId: "m1", sessionId: "s1" }]]);
    expect(hub.sent.some((msg) => msg.type === "terminal_output_auth")).toBe(false);
  });

  it("renders through Hub with zero bridge calls by default, then starts and stops on the live Lab preference", async () => {
    await start(false);
    await vi.advanceTimersByTimeAsync(4000);
    expect(typed.writes).toEqual(["Hub screen"]);
    expect(desktop.prepare).not.toHaveBeenCalled();
    expect(hub.sent.map((msg) => msg.type)).toEqual(["terminal_subscribe"]);
    writeTerminalLocalOutput(true);
    await vi.advanceTimersByTimeAsync(0);
    expect(hub.sent.at(-1)).toEqual({ type: "terminal_output_auth", ...ids, local_machine_id: "m1", nonce });
    await admit();
    expect(desktop.confirm).toHaveBeenCalledExactlyOnceWith("handle", commitment);
    desktop.reads.shift()!({ frames: [frame(2, "local output")] });
    await vi.advanceTimersByTimeAsync(0);
    writeTerminalLocalOutput(false);
    expect(desktop.close).toHaveBeenCalledExactlyOnceWith("handle");
    desktop.reads.shift()!({ closed: false, frames: [frame(3, "stale local output")] });
    await vi.advanceTimersByTimeAsync(0);
    hubFrame(3, "Hub output");
    expect(typed.writes).toEqual(["Hub screen", "local output", "Hub output"]);
    expect(hub.sent.filter((msg) => msg.type === "terminal_subscribe")).toHaveLength(1);
  });

  it("drops a local gap, replays on the current Hub watch, and keeps control on Hub", async () => {
    await start(true);
    expect(typed.writes).toEqual(["Hub screen"]);
    await admit();
    emit("terminal_control", { ...ids, state: "active" });
    typed.onData!("ls\r");
    expect(inputs()).toEqual([{ type: "terminal_input", ...ids, text: "ls\r" }]);
    desktop.reads.shift()!({ closed: false, frames: [frame(3, "local hole")] });
    await vi.advanceTimersByTimeAsync(0);
    expect(desktop.close).toHaveBeenCalledExactlyOnceWith("handle");
    const request = hub.sent.at(-1);
    expect(request).toEqual({ type: "terminal_replay", ...ids, epoch: "epoch", after_seq: 1, request_id: expect.any(String) });
    emit("terminal_replay", { ...ids, request_id: request?.request_id, status: "caught_up", epoch: "epoch", end_seq: 2, frames: [frame(2, "replayed")] });
    hubFrame(3, "Hub live");
    expect(typed.writes).toEqual(["Hub screen", "replayed", "Hub live"]);
    expect(hub.sent.map((msg) => msg.type)).toEqual(["terminal_subscribe", "terminal_output_auth", "terminal_input", "terminal_replay"]);
    expect(feed.driving).toBe(true);
  });

  it("closes local immediately when the authenticated Hub socket disconnects", async () => {
    await start(true);
    await admit();
    hub.open = false;
    hub.socketListeners.forEach((listener) => listener(false));
    expect(desktop.close).toHaveBeenCalledExactlyOnceWith("handle");
    desktop.reads.shift()!({ closed: false, frames: [frame(2, "stale local output")] });
    await vi.advanceTimersByTimeAsync(0);
    expect(typed.writes).toEqual(["Hub screen"]);
    hub.open = true;
    emit("hello", {});
    expect(hub.sent.at(-1)).toMatchObject({ type: "terminal_subscribe", epoch: "epoch", after_seq: 1 });
  });

  it("starts an ordinary subscription when replay reports watch_gone and keeps the current screen meanwhile", async () => {
    await start(true);
    await admit();
    hubFrame(4, "gap");
    const request = hub.sent.at(-1);
    expect(request?.type).toBe("terminal_replay");
    emit("terminal_replay", { ...ids, request_id: request?.request_id, status: "watch_gone", end_seq: 0, frames: [] });
    expect(hub.sent.slice(-2).map((msg) => msg.type)).toEqual(["terminal_unsubscribe", "terminal_subscribe"]);
    expect(hub.sent.at(-1)).not.toHaveProperty("epoch");
    expect(desktop.close).toHaveBeenCalledExactlyOnceWith("handle");
    hubFrame(1, "replayed old full", true);
    hubFrame(5, "old tail");
    expect(hub.sent.filter((msg) => msg.type === "terminal_subscribe")).toHaveLength(2);
    expect(typed.writes).toEqual(["Hub screen"]);
    emit("terminal", { ...ids, ...frame(1, "new screen", true), epoch: "replacement" });
    expect(typed.writes).toEqual(["Hub screen", "new screen"]);
  });

  it("tears down the local path immediately when the node's watch ends during replacement", async () => {
    await start(true);
    await admit();
    emit("terminal", { ...ids, error: "node restarting" });
    expect(desktop.close).toHaveBeenCalledExactlyOnceWith("handle");
    desktop.reads.shift()!({ closed: false, frames: [frame(2, "stale read")] });
    await vi.advanceTimersByTimeAsync(1250);
    expect(typed.writes).toEqual(["Hub screen"]);
    expect(hub.sent.at(-1)).toMatchObject({ type: "terminal_subscribe", ...ids });
    expect(hub.sent.at(-1)).not.toHaveProperty("epoch");
    hubFrame(1, "late full from before replacement", true);
    expect(typed.writes).toEqual(["Hub screen"]);
  });
});

describe("terminal mouse mode default and persistence", () => {
  beforeEach(() => {
    localStorage.clear();
  });

  afterEach(() => {
    localStorage.clear();
  });

  it("defaults to local selection, persists explicit program mode, and clears storage when returning to local", () => {
    const first = new TerminalFeed("m1", "s1");
    expect(first.snapshot().mouse).toBe("local");
    expect(localStorage.getItem("persona.terminal.mouse")).toBeNull();

    first.setMouse("program");
    expect(first.snapshot().mouse).toBe("program");
    expect(localStorage.getItem("persona.terminal.mouse")).toBe("program");

    const reloaded = new TerminalFeed("m1", "s1");
    expect(reloaded.snapshot().mouse).toBe("program");

    reloaded.setMouse("local");
    expect(reloaded.snapshot().mouse).toBe("local");
    expect(localStorage.getItem("persona.terminal.mouse")).toBeNull();
  });
});
