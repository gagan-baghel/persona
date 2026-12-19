// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { isChunkError, reloadForStaleChunk, SHELL_CACHE_NAME } from "./chunk-recovery";
import { isStartupLoadError, recoverStartup, renderStartupFallback } from "./startup-recovery";
import { SHELL_CACHE } from "./sw-routes";

afterEach(() => {
  sessionStorage.clear();
  document.body.innerHTML = "";
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("startup and stale-chunk recovery", () => {
  it("keeps the page's shell cache name identical to the service worker's without importing sw-routes", () => {
    expect(SHELL_CACHE_NAME).toBe(SHELL_CACHE);
  });

  it("recognizes Chromium, Firefox, and Apple WebKit/Safari module import failures", () => {
    expect(isChunkError(new TypeError("Failed to fetch dynamically imported module: https://hub.example.com/assets/App-abc.js"))).toBe(true);
    expect(isChunkError(new TypeError("Importing a module script failed."))).toBe(true);
    expect(isChunkError(new TypeError("'text/html' is not a valid JavaScript MIME type for module script 'https://hub.example.com/assets/App-abc.js'."))).toBe(true);
    expect(isStartupLoadError(new TypeError("Load failed"))).toBe(true);
    expect(isStartupLoadError(new TypeError("Failed to fetch"))).toBe(true);
    expect(isStartupLoadError(new RangeError("unrelated bug"))).toBe(false);
  });

  it("clears the cached shell and reloads once on the first startup chunk failure, then renders a recovery UI instead of looping", async () => {
    const deleted: string[] = [];
    vi.stubGlobal("caches", { delete: async (name: string) => { deleted.push(name); return true; } });
    const consoleErr = vi.spyOn(console, "error").mockImplementation(() => {});
    const reload = vi.fn();
    const mount = document.createElement("div");
    mount.id = "root";
    document.body.appendChild(mount);

    const err = new TypeError("Importing a module script failed.");
    expect(recoverStartup(mount, err, reload)).toBe(true);
    await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
    expect(deleted).toEqual([SHELL_CACHE]);

    // Second failure inside the 60s reload window must not loop; it renders an interactive recovery UI.
    expect(recoverStartup(mount, err, reload)).toBe(false);
    expect(reload).toHaveBeenCalledTimes(1);
    const alert = mount.querySelector('[role="alert"][data-startup-fallback="1"]');
    expect(alert).not.toBeNull();
    const btn = alert?.querySelector("button");
    expect(btn).not.toBeNull();
    btn?.click();
    await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(2));
    expect(deleted).toEqual([SHELL_CACHE, SHELL_CACHE]);
    expect(consoleErr).toHaveBeenCalled();
  });

  it("does not loop-reload when sessionStorage is blocked and the current navigation is already a reload", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new DOMException("Blocked", "SecurityError"); });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("Blocked", "SecurityError"); });
    vi.spyOn(performance, "getEntriesByType").mockReturnValue([{ type: "reload" } as PerformanceNavigationTiming]);
    const reload = vi.fn();
    expect(reloadForStaleChunk(new TypeError("Importing a module script failed."), reload)).toBe(false);
    expect(reload).not.toHaveBeenCalled();
  });

  it("renders a non-empty recovery screen on fatal startup errors without reloading", () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    const reload = vi.fn();
    const mount = document.createElement("div");
    document.body.appendChild(mount);

    expect(recoverStartup(mount, new Error("fatal init error"), reload)).toBe(false);
    expect(reload).not.toHaveBeenCalled();
    expect(mount.querySelector('[role="alert"]')?.textContent?.trim().length).toBeGreaterThan(0);
    expect(mount.querySelector("button")).not.toBeNull();
  });

  it("renders cleanly when invoked directly with a WebKit MIME error", () => {
    const mount = document.createElement("div");
    renderStartupFallback(mount, new TypeError("'text/plain' is not a valid JavaScript MIME type"));
    expect(mount.childElementCount).toBe(1);
    expect(mount.querySelector("button")).not.toBeNull();
  });
});
