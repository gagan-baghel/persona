import { afterEach, describe, expect, it, vi } from "vitest";
import { createSurfaceHost } from "./surface-host";

const options = { id: "example/summary", enabled: true, search: "", version: 2, hostVersion: 2, storage: null };

function storage() {
  const records = new Map<string, string>();
  return {
    getItem: (key: string) => records.get(key) ?? null,
    setItem: (key: string, value: string) => { records.set(key, value); },
    removeItem: (key: string) => { records.delete(key); },
  };
}

afterEach(() => vi.useRealTimers());

describe("surface host", () => {
  it.each([
    ["safe-ui", { search: "?safe_ui=1" }],
    ["labs-off", { enabled: false }],
    ["incompatible", { version: 1 }],
  ])("starts on the built-in surface for %s without calling the loader", async (reason, override) => {
    const load = vi.fn(() => "summary");
    const host = createSurfaceHost<string>({ ...options, ...override });
    const result = host.load(load);
    expect(host.state).toEqual({ kind: "builtin", reason });
    expect(await result).toBe(host.state);
    expect(load).not.toHaveBeenCalled();
  });

  it("uses a compatible surface and returns to built-in when its runtime reports an error", async () => {
    const host = createSurfaceHost<string>(options);
    expect(await host.load(async () => "summary")).toEqual({ kind: "custom", value: "summary" });
    expect(host.reportRuntimeError()).toEqual({ kind: "builtin", reason: "error" });
    expect(host.state).toEqual({ kind: "builtin", reason: "error" });
  });

  it("falls back on both throws and rejections during setup", async () => {
    const host = createSurfaceHost<string>(options);
    const failure = new Error("surface setup failed");
    expect(await host.load(() => { throw failure; })).toEqual({ kind: "builtin", reason: "error" });
    expect(await host.load(async () => { throw failure; })).toEqual({ kind: "builtin", reason: "error" });
  });

  it("bounds startup, aborts a slow load and ignores a late result", async () => {
    vi.useFakeTimers();
    const host = createSurfaceHost<string>({ ...options, timeoutMs: 50 });
    let finish!: (value: string) => void;
    let signal!: AbortSignal;
    const pending = host.load((s) => {
      signal = s;
      return new Promise((resolve) => { finish = resolve; });
    });

    await vi.advanceTimersByTimeAsync(49);
    expect(signal.aborted).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    expect(await pending).toEqual({ kind: "builtin", reason: "timeout" });
    expect(signal.aborted).toBe(true);
    finish("late");
    await vi.advanceTimersByTimeAsync(0);
    expect(host.state).toEqual({ kind: "builtin", reason: "timeout" });
  });

  it("persists a disable per surface and resets only that record", async () => {
    const store = storage();
    const config = { ...options, storage: store };
    const host = createSurfaceHost<string>(config);
    const other = createSurfaceHost<string>({ ...config, id: "example/detail" });
    const load = vi.fn(() => "summary");
    host.disable();
    other.disable();
    const reopened = createSurfaceHost<string>(config);
    expect(await reopened.load(load)).toEqual({ kind: "builtin", reason: "disabled" });
    expect(load).not.toHaveBeenCalled();

    reopened.reset();
    expect(await createSurfaceHost<string>(config).load(load)).toEqual({ kind: "custom", value: "summary" });
    expect(await other.load(load)).toEqual({ kind: "builtin", reason: "disabled" });
  });

  it("honors disable and reset when storage access throws", async () => {
    const blocked = () => { throw new Error("storage blocked"); };
    const host = createSurfaceHost<string>({ ...options, storage: { getItem: blocked, setItem: blocked, removeItem: blocked } });
    host.disable();
    expect(await host.load(() => "summary")).toEqual({ kind: "builtin", reason: "disabled" });
    host.reset();
    expect(await host.load(() => "summary")).toEqual({ kind: "custom", value: "summary" });
  });

  it("settles an in-flight load when disabled and keeps the new attempt after reset", async () => {
    const host = createSurfaceHost<string>(options);
    let finish!: (value: string) => void;
    const pending = host.load(() => new Promise((resolve) => { finish = resolve; }));
    await Promise.resolve();
    host.disable();
    expect(await pending).toEqual({ kind: "builtin", reason: "disabled" });
    host.reset();
    expect(await host.load(() => "new")).toEqual({ kind: "custom", value: "new" });
    finish("old");
    await Promise.resolve();
    expect(host.state).toEqual({ kind: "custom", value: "new" });
  });
});
