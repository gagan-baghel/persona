// @vitest-environment jsdom
// The Settings › launcher quota card must render the hub's 200 {unsupported:true} degradation (a launcher whose
// gateway cannot be inferred: Orca-wrapped / script-launched / default official) as a neutral per-launcher state,
// without the red 502 failure branch and without the refresh action; a real quota report still renders its bars and
// keeps refresh; a genuine 502 still shows its error on that one card only.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  const kept = new Map<string, string>();
  const g = globalThis as unknown as { localStorage: Pick<Storage, "getItem" | "setItem" | "removeItem"> };
  g.localStorage = {
    getItem: (k: string) => kept.get(k) ?? null,
    setItem: (k: string, v: string) => void kept.set(k, v),
    removeItem: (k: string) => void kept.delete(k),
  };
});

import { LauncherQuota } from "./LauncherQuota";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const flush = async (ms = 20) => {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, ms));
  });
};

function stubQuota(body: unknown, status = 200) {
  const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) =>
    new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }),
  );
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

describe("LauncherQuota unsupported degradation", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  });

  it("renders the 200 unsupported body as a neutral state and hides refresh", async () => {
    const fetchMock = stubQuota({
      machine: "test-machine",
      checked_at: new Date().toISOString(),
      error: "这个启动器没有设网关地址（用的是默认的官方接口）",
      unsupported: true,
    });

    await act(async () => {
      root.render(<LauncherQuota name="orca-claude" />);
    });
    await flush();

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(String(fetchMock.mock.calls[0]?.[0])).toContain("/api/v1/launchers/orca-claude/quota");
    expect(host.textContent).toContain("这个启动器没有设网关地址");
    // The red failure branch (an x icon + text-red paragraph) is not used for an explicit unsupported answer.
    expect(host.querySelector(".text-red")).toBeNull();
    // The refresh IconButton is hidden for unsupported answers (the header renders no button at all).
    expect(host.querySelectorAll("button")).toHaveLength(0);
    expect(host.querySelector('button[aria-label="刷新额度"]')).toBeNull();
  });

  it("renders a real quota report with its window and keeps the refresh action", async () => {
    stubQuota({
      checked_at: new Date().toISOString(),
      quota: {
        gateway: "example-gw",
        gateway_name: "Example Gateway",
        budget: [{ label: "每周", used_ratio: 0.5, unit: "percent" }],
      },
    });

    await act(async () => {
      root.render(<LauncherQuota name="claude" />);
    });
    await flush();

    expect(host.textContent).toContain("额度 · Example Gateway");
    expect(host.textContent).toContain("已用 50%");
    expect(host.querySelector('[role="meter"]')).not.toBeNull();
    expect(host.querySelectorAll("button")).toHaveLength(1);
    expect(host.querySelector('button[aria-label="刷新额度"]')).not.toBeNull();
  });

  it("shows a per-card error when the hub still answers 502 and does not crash the card", async () => {
    stubQuota({ code: "internal", error: "no such launcher", detail: "no such launcher" }, 502);

    await act(async () => {
      root.render(<LauncherQuota name="ghost-launcher" />);
    });
    await flush();

    // An internal 502 keeps the reader-facing generic line with the status (the raw detail is not interpolated).
    expect(host.textContent).toContain("HTTP 502");
    expect(host.querySelector(".text-red")).not.toBeNull();
    // The card root stays mounted with its test id; one card's failure does not unmount the panel.
    expect(host.querySelector("[data-testid='launcher-quota']")).not.toBeNull();
  });
});
