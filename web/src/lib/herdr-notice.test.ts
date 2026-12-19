import { describe, expect, it, vi } from "vitest";
import { ApiError } from "./api";
import { HerdrWatch, herdrFailure, herdrFailureText, herdrWatched, type HerdrApi, type HerdrState } from "./herdr-notice";

const m = (id: string, online = true, engine?: string) => ({ id, online, engine });
const state = (running: boolean, known = true): HerdrState => ({ autostart: false, running, known });

/** A hub answering each machine's row from `rows`; a function throws or answers per call. */
function fakeHub(rows: Record<string, HerdrState | (() => HerdrState)>, start?: (id: string) => HerdrState) {
  const reads: string[] = [];
  const starts: string[] = [];
  const hub: HerdrApi = {
    read: async (id) => {
      reads.push(id);
      const r = rows[id];
      if (!r) throw new ApiError(404, "404 page not found", {});
      return typeof r === "function" ? r() : r;
    },
    start: async (id) => {
      starts.push(id);
      if (!start) throw new Error("no start");
      return start(id);
    },
  };
  return { hub, reads, starts, rows };
}

describe("herdrWatched", () => {
  it("only online machines on classic herdr", () => {
    expect(herdrWatched(m("a"))).toBe(true); // no engine: herdr
    expect(herdrWatched(m("a", true, "herdr-both"))).toBe(true);
    expect(herdrWatched(m("a", true, "herdr-core"))).toBe(false);
    expect(herdrWatched(m("a", true, "orca"))).toBe(false);
    expect(herdrWatched(m("a", false))).toBe(false);
  });

  it("follows the engine set, not only its default (#17037)", () => {
    const set = (hosts: string[], def: string) => ({ ...m("a", true, def), engine_hosts: hosts, engine_default: def });
    expect(herdrWatched(set(["herdr", "orca"], "orca"))).toBe(true); // herdr in the set, Orca the default
    expect(herdrWatched(set(["herdr-core", "orca"], "orca"))).toBe(false);
    expect(herdrWatched(set([], ""))).toBe(false); // no terminal engine
    expect(herdrWatched({ ...set(["herdr", "orca"], "orca"), online: false })).toBe(false);
  });
});

describe("HerdrWatch", () => {
  it("a row only when known not running; Herdr App is not asked", async () => {
    const f = fakeHub({ down: state(false), up: state(true), unsure: state(false, false) });
    const w = new HerdrWatch(f.hub);
    await w.refresh([m("down"), m("up"), m("unsure"), m("app", true, "herdr-core")]);
    expect([...w.snapshot().stopped]).toEqual(["down"]);
    expect(f.reads).not.toContain("app");
  });

  it("a lost read keeps the row, an older hub is not asked again, offline drops it", async () => {
    let fail = false;
    const f = fakeHub({ down: () => { if (fail) throw new ApiError(502, "node did not answer", {}); return state(false); } });
    const w = new HerdrWatch(f.hub);
    await w.refresh([m("down"), m("old")]);
    fail = true;
    await w.refresh([m("down"), m("old")]);
    expect([...w.snapshot().stopped]).toEqual(["down"]);
    expect(f.reads.filter((x) => x === "old")).toHaveLength(1);
    await w.refresh([m("down", false)]);
    expect(w.snapshot().stopped.size).toBe(0);
  });

  it("a start takes the row away even while the hub still says down, until it says running", async () => {
    const f = fakeHub({ mac: state(false) }, () => state(true));
    const w = new HerdrWatch(f.hub);
    await w.refresh([m("mac")]);
    const going = w.start("mac");
    expect(w.snapshot().starting.has("mac")).toBe(true);
    await going;
    expect(w.snapshot().stopped.size).toBe(0);
    expect(w.snapshot().starting.size).toBe(0);
    await w.refresh([m("mac")]); // a hub that only knew node.info
    expect(w.snapshot().stopped.size).toBe(0);
    f.rows.mac = state(true);
    await w.refresh([m("mac")]);
    f.rows.mac = state(false);
    await w.refresh([m("mac")]);
    expect([...w.snapshot().stopped]).toEqual(["mac"]);
    expect(f.starts).toEqual(["mac"]);
  });

  it("a failed start says why in words and keeps the row; the request id is only in the detail", async () => {
    const f = fakeHub({ mac: state(false) }, () => {
      throw new ApiError(502, "herdr server stopped right after starting: exit status 1", {}, true, "req-42");
    });
    const w = new HerdrWatch(f.hub);
    await w.refresh([m("mac")]);
    await w.start("mac");
    const failure = w.snapshot().failures.get("mac")!;
    expect(failure.text).toBe("Agent 服务刚启动就退出了。");
    expect(failure.text).not.toContain("req-42");
    expect(failure.detail).toContain("exit status 1");
    expect(failure.detail).toContain("req-42");
    expect([...w.snapshot().stopped]).toEqual(["mac"]);
  });

  it("a read that changes nothing tells nobody", async () => {
    const f = fakeHub({ down: state(false) });
    const w = new HerdrWatch(f.hub);
    let told = 0;
    w.subscribe(() => told++);
    await w.refresh([m("down")]);
    await w.refresh([m("down")]);
    expect(told).toBe(1);
  });

  it("ignores stale refresh() responses that settle after a newer refresh()", async () => {
    let resolveSlowA!: (s: HerdrState) => void;
    let firstRead = true;
    const hub: HerdrApi = {
      read: async (id) => {
        if (id === "a" && firstRead) {
          firstRead = false;
          return new Promise<HerdrState>((resolve) => {
            resolveSlowA = resolve;
          });
        }
        return state(true);
      },
      start: async () => state(true),
    };
    const w = new HerdrWatch(hub);
    const stale = w.refresh([m("a"), m("b")]);
    // Machine "a" goes offline and a newer refresh completes before poll #1 settles.
    await w.refresh([m("b")]);
    expect([...w.snapshot().stopped]).toEqual([]);

    resolveSlowA(state(false));
    await stale;
    expect([...w.snapshot().stopped]).toEqual([]);
  });

  it("does not resurrect a machine restarted by start() while a concurrent refresh() is in flight", async () => {
    let resolveB: ((s: HerdrState) => void) | null = null;
    let blockB = false;
    const hub: HerdrApi = {
      read: async (id) => {
        if (id === "b" && blockB) {
          return new Promise<HerdrState>((resolve) => {
            resolveB = resolve;
          });
        }
        return state(false);
      },
      start: async () => state(true),
    };
    const w = new HerdrWatch(hub);
    await w.refresh([m("a"), m("b")]);
    expect([...w.snapshot().stopped].sort()).toEqual(["a", "b"]);

    // Start a second refresh where "a" returns stopped immediately and "b" stays in flight.
    blockB = true;
    const refreshing = w.refresh([m("a"), m("b")]);
    await Promise.resolve();
    await Promise.resolve();

    // User restarts "a" while refresh is still awaiting "b".
    await w.start("a");
    expect([...w.snapshot().stopped]).toEqual(["b"]);

    resolveB!(state(false));
    await refreshing;
    expect([...w.snapshot().stopped]).toEqual(["b"]);
  });

  it("does not apply its own BroadcastChannel echo over newer local state while still syncing other tabs", async () => {
    const channels = new Set<FakeBC>();
    const pendingDeliveries: (() => void)[] = [];
    class FakeBC {
      onmessage: ((e: { data: unknown }) => void) | null = null;
      closed = false;
      constructor(readonly name: string) {
        channels.add(this);
      }
      postMessage(data: unknown) {
        // Spec behavior: deliver asynchronously to every OTHER open channel with the same name.
        for (const ch of channels) {
          if (ch !== this && !ch.closed && ch.name === this.name) {
            pendingDeliveries.push(() => {
              if (!ch.closed) ch.onmessage?.({ data });
            });
          }
        }
      }
      close() {
        this.closed = true;
        channels.delete(this);
      }
    }

    const storage = new Map<string, string>();
    vi.stubGlobal("window", { addEventListener: vi.fn(), removeEventListener: vi.fn() });
    vi.stubGlobal("localStorage", {
      getItem: (k: string) => storage.get(k) ?? null,
      setItem: (k: string, v: string) => void storage.set(k, v),
      removeItem: (k: string) => void storage.delete(k),
    });
    vi.stubGlobal("BroadcastChannel", FakeBC);
    try {
      const f = fakeHub({ a: state(false) });
      const w1 = new HerdrWatch(f.hub, { shared: true, storageKey: "test.herdr.echo" });
      const w2 = new HerdrWatch(f.hub, { shared: true, storageKey: "test.herdr.echo" });
      const off1 = w1.subscribe(() => {});
      const off2 = w2.subscribe(() => {});
      // Pre-seed w2's watched set with "a" (online, running) so cross-tab sync applies to it.
      f.rows.a = state(true);
      await w2.refresh([m("a")]);
      pendingDeliveries.length = 0;

      // w1 polls and discovers "a" is stopped; writeShared broadcasts while w1's own listener is open.
      f.rows.a = state(false);
      storage.clear();
      await w1.refresh([m("a")]);
      expect([...w1.snapshot().stopped]).toEqual(["a"]);

      // Before queued BroadcastChannel deliveries run, w1 transitions to a newer state where "a" is running.
      f.rows.a = state(true);
      storage.clear();
      const firstBatch = pendingDeliveries.splice(0);
      await w1.refresh([m("a")]);
      expect([...w1.snapshot().stopped]).toEqual([]);

      // Deliver the earlier broadcast: w2 should receive it, but w1 must NOT revert to stopped from its own echo.
      for (const deliver of firstBatch) deliver();
      expect([...w2.snapshot().stopped]).toEqual(["a"]);
      expect([...w1.snapshot().stopped]).toEqual([]);

      off1();
      off2();
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe("herdrFailureText", () => {
  it("identifies the service in recovery copy and retains raw errors for copying", () => {
    expect(herdrFailureText("herdr server stopped right after starting: signal: killed")).toBe("Agent 服务刚启动就退出了。");
    expect(herdrFailureText("herdr server stopped right after starting: exited")).toBe("Agent 服务刚启动就退出了。");
    expect(herdrFailureText("herdr is not installed (no herdr command in PATH or the login shell)")).toBe("这台电脑缺少 Agent 服务。");
    expect(herdrFailureText("herdr did not answer on /tmp/h.sock within 20s")).toBe("Agent 服务启动后没有响应。");
    expect(herdrFailureText("unknown method herdr.server.start")).toContain("更新");
    expect(herdrFailureText("MacBook: machine is offline")).toBe("这台电脑已离线。");
    expect(herdrFailureText("context deadline exceeded")).toContain("比平时长");
    expect(herdrFailure(new Error("herdr: unexpected error"))).toEqual({
      text: "无法重启 Agent 服务。请重试。", detail: "herdr: unexpected error",
    });
  });
});
