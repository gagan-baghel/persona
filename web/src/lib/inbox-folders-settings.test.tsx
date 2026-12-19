// @vitest-environment jsdom
// Inbox folder settings store (lib/inbox-folders.ts): transient load failures retry,
// stale loads cannot overwrite newer saves, and credential / default-manager changes isolate cached settings.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setToken } from "./api";
import { resetManagerChoice, setRosterDefault } from "./manager-choice";
import {
  loadFolderSettings, resetFolderSettings, saveFolderSettings, useFolderSettings, type FolderSettings,
} from "./inbox-folders";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let seen: FolderSettings | null = null;
function Probe() {
  seen = useFolderSettings();
  return null;
}

describe("inbox folder settings store", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    seen = null;
    resetManagerChoice();
    setToken("tok-a");
    resetFolderSettings();
    host = document.createElement("div");
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    vi.unstubAllGlobals();
    resetManagerChoice();
    setToken("");
    resetFolderSettings();
  });

  it("retries after a transient load failure instead of staying stuck off, while caching 404 from an older hub", async () => {
    let calls = 0;
    vi.stubGlobal("fetch", vi.fn(async () => {
      calls++;
      if (calls === 1) return json({ error: "unavailable" }, 503);
      return json({ enabled: true, rules: "billing -> Finance" });
    }));

    await act(async () => root.render(<Probe />));
    expect(calls).toBe(1);
    expect(seen).toEqual({ enabled: false, rules: "" });

    // Re-loading after a transient 503 must retry and recover the real settings.
    await act(async () => loadFolderSettings());
    expect(calls).toBe(2);
    expect(seen).toEqual({ enabled: true, rules: "billing -> Finance" });

    // On an older hub returning 404, subsequent non-forced loads do not keep re-requesting.
    resetFolderSettings();
    let olderCalls = 0;
    vi.stubGlobal("fetch", vi.fn(async () => {
      olderCalls++;
      return json({ error: "not found" }, 404);
    }));
    await act(async () => loadFolderSettings());
    await act(async () => loadFolderSettings());
    expect(olderCalls).toBe(1);
    expect(seen).toEqual({ enabled: false, rules: "" });
  });

  it("does not let an earlier in-flight load overwrite a newer saveFolderSettings result", async () => {
    let resolveLoad!: (r: Response) => void;
    vi.stubGlobal("fetch", vi.fn((_url: string, init?: RequestInit) => {
      if (init?.method === "PUT") return Promise.resolve(json({ enabled: true, rules: "keep me" }));
      return new Promise<Response>((resolve) => {
        resolveLoad = resolve;
      });
    }));

    await act(async () => root.render(<Probe />));
    await act(async () => {
      await saveFolderSettings({ enabled: true, rules: "keep me" });
    });
    expect(seen).toEqual({ enabled: true, rules: "keep me" });

    // The earlier GET finishing after PUT must not clobber the saved settings.
    await act(async () => {
      resolveLoad(json({ enabled: false, rules: "stale pre-save" }));
    });
    expect(seen).toEqual({ enabled: true, rules: "keep me" });
  });

  it("clears cached settings, drops stale reads, and refetches on credential and default-manager changes", async () => {
    const pending: Array<{ auth: string | null; resolve: (r: Response) => void }> = [];
    vi.stubGlobal("fetch", vi.fn((_url: string, init?: RequestInit) => new Promise<Response>((resolve) => {
      pending.push({ auth: new Headers(init?.headers).get("Authorization"), resolve });
    })));

    await act(async () => root.render(<Probe />));
    expect(pending).toHaveLength(1);
    expect(pending[0].auth).toBe("Bearer tok-a");
    await act(async () => pending[0].resolve(json({ enabled: true, rules: "user-a rules" })));
    expect(seen).toEqual({ enabled: true, rules: "user-a rules" });

    // Start a forced reload under tok-a that will resolve late after switching to tok-b.
    let staleReload!: Promise<void>;
    act(() => {
      staleReload = loadFolderSettings(true);
    });
    expect(pending).toHaveLength(2);

    // Switching credentials immediately clears tok-a's rules and fetches under tok-b.
    await act(async () => setToken("tok-b"));
    expect(seen).toBeNull();
    expect(pending).toHaveLength(3);
    expect(pending[2].auth).toBe("Bearer tok-b");

    // Stale reload from tok-a must not populate tok-b's settings.
    await act(async () => {
      pending[1].resolve(json({ enabled: true, rules: "leaked-a" }));
      await staleReload;
    });
    expect(seen).toBeNull();

    await act(async () => pending[2].resolve(json({ enabled: false, rules: "user-b rules" })));
    expect(seen).toEqual({ enabled: false, rules: "user-b rules" });

    // Moving the roster default manager also clears and reloads default-scoped folder settings.
    await act(async () => setRosterDefault("m-primary"));
    expect(seen).toBeNull();
    expect(pending).toHaveLength(4);
    await act(async () => pending[3].resolve(json({ enabled: true, rules: "primary rules" })));
    expect(seen).toEqual({ enabled: true, rules: "primary rules" });
  });

  it("invalidates in-flight loads when resetFolderSettings is called", async () => {
    let resolveLoad!: (r: Response) => void;
    vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>((resolve) => {
      resolveLoad = resolve;
    })));

    await act(async () => root.render(<Probe />));
    await act(async () => resetFolderSettings());
    await act(async () => resolveLoad(json({ enabled: true, rules: "stale before reset" })));
    expect(seen).toBeNull();
  });
});
