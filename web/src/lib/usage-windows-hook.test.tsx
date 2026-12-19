// @vitest-environment jsdom
// useUsageWindows with replies that come back out of order: the tab coming back to the front starts a second
// request while the first is still out, and only the newest one may decide what the bars show.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { UsageAccount } from "./usage-windows";

interface Deferred {
  path: string;
  resolve: (v: unknown) => void;
  reject: (e: unknown) => void;
}
const calls: Deferred[] = [];
// The store re-reads the to-do list whenever the tab comes back (#24205): that read is the store's, not usage's, so it
// stays out of `calls` and these tests count only usage's own requests.
vi.mock("./api", async (original) => ({
  ...(await original<typeof import("./api")>()),
  api: (path: string) =>
    new Promise((resolve, reject) => {
      if (path !== "/todos") calls.push({ path, resolve, reject });
    }),
}));
vi.mock("../views/UsageUnconnectedLoader", () => ({ UsageUnconnectedLoader: () => null }));

import { ApiError, setPairedToken, setToken } from "./api";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const account = (id: string): UsageAccount => ({ id, provider: "claude", name: id, windows: [], sampled_at: new Date().toISOString() });

let gate: typeof import("./first-screen-gate");
let usage: typeof import("./usage-windows");
let refreshUsageWindows: typeof import("./usage-refresh").refreshUsageWindows;
const usageCanRefresh = () => usage.usageCanRefresh();

function Bars() {
  const { useHiddenUsageProviders, useUsageWindows, useUsageWindowsReady } = usage;
  const accounts = useUsageWindows();
  const ready = useUsageWindowsReady();
  const hidden = useHiddenUsageProviders();
  return <p data-ready={String(ready)} data-hidden={hidden.join(",")}>{accounts.map((a) => a.id).join(",")}</p>;
}

let root: Root | undefined;
let host: HTMLDivElement;
let visibility: DocumentVisibilityState = "visible";

beforeEach(async () => {
  vi.resetModules();
  gate = await import("./first-screen-gate");
  usage = await import("./usage-windows");
  ({ refreshUsageWindows } = await import("./usage-refresh"));
  calls.length = 0;
  visibility = "visible";
  vi.spyOn(document, "visibilityState", "get").mockImplementation(() => visibility);
  host = document.createElement("div");
  root = createRoot(host);
});

afterEach(() => {
  act(() => root?.unmount());
  root = undefined;
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const backToFront = () => act(() => document.dispatchEvent(new Event("visibilitychange")));
const settle = async (f: () => void) => act(async () => f());

describe("usage on the first screen", () => {
  beforeEach(async () => {
    await import("../i18n/test-setup");
  });

  it.each(["first messages", "the items cap", "the absolute cap"])("shows the sidebar bar after %s", async (release) => {
    const { SidebarUsage } = await import("../views/UsageBars");
    vi.useFakeTimers();
    gate.openFirstScreenGateForRoute({ name: "persona" });
    act(() => root!.render(<SidebarUsage />));
    expect(calls).toHaveLength(0);
    backToFront();
    if (release === "the items cap") gate.startFirstScreenItemsCap();
    await vi.advanceTimersByTimeAsync(release === "the absolute cap" ? 9_999 : 3_999);
    expect(calls).toHaveLength(0);
    expect(host.querySelector("[data-usage-bars]")).toBeNull();

    await act(async () => {
      if (release === "first messages") gate.openFirstScreenGate();
      else await vi.advanceTimersByTimeAsync(1);
    });
    expect(calls.map((call) => call.path)).toEqual(["/usage/windows"]);
    await settle(() => calls[0].resolve({
      accounts: [{ ...account("Claude"), windows: [{ label: "5h", window_minutes: 300, used_percent: 95 }] }],
    }));
    expect(host.querySelector("[data-usage-bars]")?.textContent).toContain("Claude");
  });

  it("reads immediately when the usage panel opens from Settings", async () => {
    const { UsagePanel } = await import("../views/UsagePopover");
    gate.openFirstScreenGateForRoute({ name: "settings" });
    act(() => root!.render(<UsagePanel unconnected={[]} onClose={() => {}} />));
    expect(calls.filter((call) => call.path === "/usage/windows")).toHaveLength(1);
  });

  it("drops a deferred read after the last subscriber unmounts", async () => {
    act(() => root!.render(<Bars />));
    act(() => root!.unmount());
    root = undefined;
    await settle(gate.openFirstScreenGate);
    expect(calls).toHaveLength(0);
  });

  it("gives a disabled reader an empty snapshot while another subscriber polls", async () => {
    function Disabled() {
      return <output>{usage.useUsageWindows(false).map((a) => a.id).join(",")}</output>;
    }
    gate.openFirstScreenGate();
    act(() => root!.render(<Disabled />));
    expect(calls).toHaveLength(0);
    act(() => root!.render(<Bars />));
    await settle(() => calls[0].resolve({ accounts: [account("A")] }));
    act(() => root!.render(<><Bars /><Disabled /></>));
    expect(host.querySelector("p")?.textContent).toBe("A");
    expect(host.querySelector("output")?.textContent).toBe("");
  });
});

describe("useUsageWindows", () => {
  beforeEach(() => {
    gate.openFirstScreenGate();
    act(() => root!.render(<Bars />));
  });

  it("shares the request and response across consumers", async () => {
    act(() => root!.render(<><Bars /><Bars /></>));
    expect(calls).toHaveLength(1);
    await settle(() => calls[0].resolve({ accounts: [account("A")] }));
    expect(Array.from(host.querySelectorAll("p"), (p) => p.textContent)).toEqual(["A", "A"]);
    backToFront();
    expect(calls).toHaveLength(2);
  });

  it("passes on canonical hidden providers (#13179), and none from a hub without the field", async () => {
    await settle(() => calls[0].resolve({ accounts: [], hidden_providers: ["Claude", "codex", "agy"] }));
    expect(host.querySelector("p")?.getAttribute("data-hidden")).toBe("claude,codex,antigravity");
    backToFront();
    await settle(() => calls[1].resolve({ accounts: [] }));
    expect(host.querySelector("p")?.getAttribute("data-hidden")).toBe("");
  });

  it("keeps the newer reply when the older one lands after it", async () => {
    expect(calls).toHaveLength(1); // the mount's request, still out
    backToFront();
    expect(calls).toHaveLength(2);
    await settle(() => calls[1].resolve({ accounts: [account("B")] }));
    expect(host.textContent).toBe("B");
    await settle(() => calls[0].resolve({ accounts: [account("A")] }));
    expect(host.textContent).toBe("B");
  });

  it("keeps the bars when an older request fails after a newer one answered", async () => {
    backToFront();
    await settle(() => calls[1].resolve({ accounts: [account("B")] }));
    await settle(() => calls[0].reject(new Error("hub unreachable")));
    expect(host.textContent).toBe("B");
  });

  it("clears the bars only on a 404: an older hub has no such route, anything else keeps them", async () => {
    await settle(() => calls[0].resolve({ accounts: [account("A")] }));
    expect(host.textContent).toBe("A");
    backToFront();
    await settle(() => calls[1].reject(new TypeError("flaky link")));
    expect(host.textContent).toBe("A");
    backToFront();
    await settle(() => calls[2].reject(new ApiError(404, "no such route", {})));
    expect(host.textContent).toBe("");
  });

  it("joins Refresh now, skips the poll meanwhile and ignores an older poll's 404 after it", async () => {
    const receive = vi.fn();
    const again = vi.fn();
    const first = refreshUsageWindows(receive);
    expect(refreshUsageWindows(again)).toBe(first);
    backToFront();
    expect(calls).toHaveLength(2);
    const result = { accounts: [account("public")], hidden_providers: ["Claude"], details: [account("private")] };
    await settle(() => calls[1].resolve(result));
    expect(receive).toHaveBeenCalledWith(result);
    expect(again).toHaveBeenCalledWith(result);
    expect(host.textContent).toBe("public");
    expect(host.querySelector("p")?.getAttribute("data-hidden")).toBe("claude");
    expect(host.querySelector("p")?.getAttribute("data-ready")).toBe("true");
    await settle(() => calls[0].reject(new ApiError(404, "old", {})));
    expect(host.textContent).toBe("public");
    backToFront();
    expect(calls).toHaveLength(3);
  });

  it("keeps the last reading after a failed Refresh now and accepts a retry", async () => {
    await settle(() => calls[0].resolve({ accounts: [account("before")] }));
    const failed = refreshUsageWindows(vi.fn());
    const rejected = expect(failed).rejects.toThrow("no computer answered");
    await settle(() => calls[1].reject(new ApiError(503, "no computer answered", {})));
    await rejected;
    expect(host.textContent).toBe("before");
    const retry = refreshUsageWindows(vi.fn());
    await settle(() => calls[2].resolve({ accounts: [account("after")], details: [] }));
    await retry;
    expect(host.textContent).toBe("after");
  });

  it("offers Refresh now only while the hub's last answer announced it", async () => {
    expect(usageCanRefresh()).toBe(false);
    await settle(() => calls[0].resolve({ accounts: [], can_refresh: true }));
    expect(usageCanRefresh()).toBe(true);
    backToFront();
    await settle(() => calls[1].resolve({ accounts: [] })); // an older manager says nothing
    expect(usageCanRefresh()).toBe(false);
    backToFront();
    await settle(() => calls[2].resolve({ accounts: [], can_refresh: true }));
    backToFront();
    await settle(() => calls[3].reject(new ApiError(404, "no such route", {})));
    expect(usageCanRefresh()).toBe(false);
  });

  it("drops a refresh that lands after the strip went away", async () => {
    const receive = vi.fn();
    const request = refreshUsageWindows(receive);
    const superseded = expect(request).rejects.toThrow("Superseded");
    act(() => root!.unmount());
    root = undefined;
    await settle(() => calls[1].resolve({ accounts: [account("late")], details: [account("late")] }));
    await superseded;
    expect(receive).not.toHaveBeenCalled();
  });

  it("starts a new refresh once the strip came back, instead of joining the superseded one", async () => {
    const stale = refreshUsageWindows(vi.fn());
    const superseded = expect(stale).rejects.toThrow("Superseded");
    act(() => root!.unmount());
    root = createRoot(host);
    act(() => root!.render(<Bars />));
    expect(calls).toHaveLength(3); // the first poll, the refresh, the new poll
    const fresh = refreshUsageWindows(vi.fn());
    expect(fresh).not.toBe(stale);
    expect(calls).toHaveLength(4);
    await settle(() => calls[1].resolve({ accounts: [account("late")] }));
    await superseded;
    await settle(() => calls[3].resolve({ accounts: [account("fresh")] }));
    await fresh;
    expect(host.textContent).toBe("fresh");
  });

  it("drops a reply that lands after unmount", async () => {
    act(() => root!.unmount());
    root = undefined;
    await settle(() => calls[0].resolve({ accounts: [account("A")] }));
    expect(host.textContent).toBe("");
  });

  it("gates useUsageWindowsReady on a supported (non-404) response", async () => {
    const ready = () => host.querySelector("p")?.getAttribute("data-ready");
    expect(ready()).toBe("false");
    await settle(() => calls[0].reject(new ApiError(503, "assistant_offline", {})));
    expect(ready()).toBe("false");
    backToFront();
    await settle(() => calls[1].resolve({ accounts: [] }));
    expect(ready()).toBe("true");
    backToFront();
    await settle(() => calls[2].reject(new ApiError(404, "no such route", {})));
    expect(ready()).toBe("false");
  });

  it("does not ask while the tab is hidden", () => {
    visibility = "hidden";
    backToFront();
    expect(calls).toHaveLength(1);
  });

  it("clears usage state on sign-out and ignores stale poll responses from the previous credential", async () => {
    try {
      act(() => setToken("session-a"));
      backToFront();
      await settle(() => calls[calls.length - 1].resolve({ accounts: [account("A")], hidden_providers: ["claude"], can_refresh: true }));
      expect(host.textContent).toBe("A");
      expect(host.querySelector("p")?.getAttribute("data-hidden")).toBe("claude");
      expect(host.querySelector("p")?.getAttribute("data-ready")).toBe("true");
      expect(usageCanRefresh()).toBe(true);

      backToFront();
      const staleCall = calls[calls.length - 1];
      const countBeforeSignOut = calls.length;
      act(() => setToken(""));

      expect(host.textContent).toBe("");
      expect(host.querySelector("p")?.getAttribute("data-hidden")).toBe("");
      expect(host.querySelector("p")?.getAttribute("data-ready")).toBe("false");
      expect(usageCanRefresh()).toBe(false);
      expect(calls).toHaveLength(countBeforeSignOut);

      await settle(() => staleCall.resolve({ accounts: [account("stale-A")], hidden_providers: ["codex"], can_refresh: true }));
      expect(host.textContent).toBe("");
      expect(host.querySelector("p")?.getAttribute("data-hidden")).toBe("");
      expect(host.querySelector("p")?.getAttribute("data-ready")).toBe("false");
      expect(usageCanRefresh()).toBe(false);
    } finally {
      act(() => setToken(""));
    }
  });

  it("clears previous account state, re-fetches, and ignores stale polls when credentials switch", async () => {
    try {
      act(() => setPairedToken("session-1"));
      await settle(() => calls[calls.length - 1].resolve({ accounts: [account("acct-1")], hidden_providers: ["claude"], can_refresh: true }));
      expect(host.textContent).toBe("acct-1");

      backToFront();
      const staleAcct1Poll = calls[calls.length - 1];
      const beforeSwitch = calls.length;

      act(() => setPairedToken("session-2"));
      expect(host.textContent).toBe("");
      expect(host.querySelector("p")?.getAttribute("data-ready")).toBe("false");
      expect(calls).toHaveLength(beforeSwitch + 1);

      const acct2Poll = calls[calls.length - 1];
      await settle(() => acct2Poll.resolve({ accounts: [account("acct-2")], hidden_providers: ["codex"], can_refresh: false }));
      expect(host.textContent).toBe("acct-2");
      expect(host.querySelector("p")?.getAttribute("data-hidden")).toBe("codex");
      expect(usageCanRefresh()).toBe(false);

      await settle(() => staleAcct1Poll.resolve({ accounts: [account("acct-1-stale")], hidden_providers: ["claude"], can_refresh: true }));
      expect(host.textContent).toBe("acct-2");
      expect(host.querySelector("p")?.getAttribute("data-hidden")).toBe("codex");
      expect(usageCanRefresh()).toBe(false);
    } finally {
      act(() => setToken(""));
    }
  });
});
